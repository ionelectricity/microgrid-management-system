// Package app wires the parts of dc-ems together and runs them.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/drivers"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/evcc"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/ocpp"
	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/api"
	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/circuit"
	"github.com/sampaio96/modsecur-ems/backend/internal/collector"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/dcgrid"
	"github.com/sampaio96/modsecur-ems/backend/internal/energy"
	"github.com/sampaio96/modsecur-ems/backend/internal/envmon"
	"github.com/sampaio96/modsecur-ems/backend/internal/historian"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
	"github.com/sampaio96/modsecur-ems/backend/internal/plan"
	"github.com/sampaio96/modsecur-ems/backend/internal/planner"
	"github.com/sampaio96/modsecur-ems/backend/internal/report"
	"github.com/sampaio96/modsecur-ems/backend/internal/schedule"
	"github.com/sampaio96/modsecur-ems/backend/internal/selfmon"
	"github.com/sampaio96/modsecur-ems/backend/internal/snmp"
	"github.com/sampaio96/modsecur-ems/backend/internal/sntp"
	"github.com/sampaio96/modsecur-ems/backend/internal/tariff"
	"github.com/sampaio96/modsecur-ems/backend/internal/timer"
)

// App is a running instance.
type App struct {
	Services *api.Services
	Handler  http.Handler
	Addrs    []string // the addresses actually listened on

	log       *slog.Logger
	listeners []net.Listener
	tls       *tls.Config
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	http      *http.Server
	ocpp      *ocpp.CentralSystem
	ocppLns   []net.Listener
}

// Build creates every part from a configuration but starts nothing that
// talks to devices or clients.
func Build(ctx context.Context, cfg *config.Config, log *slog.Logger, version string) (*App, error) {
	d, err := db.Open(ctx, cfg.Resolve(cfg.Storage.Path))
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			d.Close()
		}
	}()
	started := time.Now()
	reg := metrics.New()
	reg.RegisterRuntime()
	reg.GaugeFunc("dcems_uptime_seconds", "Seconds since start.", func() float64 { return time.Since(started).Seconds() })
	reg.GaugeFunc("dcems_database_bytes", "Size of the database files.", func() float64 { return float64(d.Size()) })
	reg.GaugeVec("dcems_build_info", "Build information.", "version").With(version).Set(1)

	j := journal.New(d, log)
	if cfg.Audit.KeySecret != "" {
		j.SetKey([]byte(cfg.Secret(cfg.Audit.KeySecret)))
	}
	if err := j.Init(ctx); err != nil {
		return nil, fmt.Errorf("audit chain: %w", err)
	}
	events := &api.EventFanout{}
	j.OnEvent(events.Publish)
	h := hub.New()
	reg.GaugeFunc("dcems_points", "Points in the live table.", func() float64 { return float64(h.Len()) })

	cs := ocpp.New(cfg, d, log)
	ads := map[string]adapter.Adapter{}
	for i := range cfg.Devices {
		dev := &cfg.Devices[i]
		if dev.Disabled {
			continue
		}
		ad, err := drivers.New(cfg, dev, log, drivers.Deps{OCPP: cs})
		if err != nil {
			return nil, fmt.Errorf("device %s: %w", dev.ID, err)
		}
		ads[dev.ID] = ad
	}
	col := collector.New(cfg, ads, h, j, log, reg)

	var dc *dcgrid.Module
	if cfg.DCGrid != nil {
		dc = dcgrid.New(cfg.DCGrid, h)
		h.Describe(dc.Meta()...)
	}
	var env *envmon.Module
	if cfg.EnvMon != nil {
		env = envmon.New(cfg.EnvMon, h)
		h.Describe(env.Meta()...)
	}

	hist := historian.New(d, log, reg, historian.Options{
		RawRetention: cfg.Storage.Retention.Raw.D(), MinuteRetention: cfg.Storage.Retention.Minute.D(),
		Historize: func(k model.PointKey) bool {
			m, ok := h.Meta(k)
			return !ok || m.Historize
		},
	})
	en, err := energy.New(ctx, energy.Options{Config: &cfg.Energy, DB: d, Log: log, Retention: cfg.Storage.Retention.Energy.D(),
		Units: func(k model.PointKey) (string, bool) {
			m, ok := h.Meta(k)
			return m.Unit, ok && m.Unit != ""
		},
		DeviceName: func(id string) string {
			if dev := cfg.Device(id); dev != nil && dev.Name != "" {
				return dev.Name
			}
			return id
		}})
	if err != nil {
		return nil, fmt.Errorf("energy accounting: %w", err)
	}
	nstore := notification.NewStore(d)
	var disp *notification.Dispatcher
	self := selfmon.New(cfg, selfmon.Sources{DB: d, Hub: h, Journal: j, Collector: col, HistorianDropped: hist.Dropped,
		FailingChannels: func() []string {
			if disp == nil {
				return nil
			}
			return disp.Failing()
		}}, log)
	h.Describe(self.Meta()...)

	var traps *snmp.Receiver
	if cfg.SNMP != nil && cfg.SNMP.Traps != nil {
		if traps, err = snmp.NewReceiver(cfg, h, j, log); err != nil {
			return nil, err
		}
		h.Describe(traps.Meta()...)
	}
	var clockMon *sntp.Monitor
	var sntpSrv *sntp.Server
	if cfg.SNTP != nil {
		if cfg.SNTP.Monitor != nil {
			clockMon = sntp.NewMonitor(cfg.SNTP.Monitor, h, log)
			h.Describe(clockMon.Meta()...)
		}
		if cfg.SNTP.Server != nil {
			var up func() (sntp.Upstream, bool)
			if clockMon != nil {
				up = clockMon.Upstream
			}
			sntpSrv = sntp.NewServer(cfg.SNTP.Server, up, log)
		}
	}

	rules := alarm.FromConfig(cfg.Alarms)
	for i := range rules {
		if m, ok := h.Meta(rules[i].Key); ok {
			rules[i].Unit = m.Unit
		}
	}
	if dc != nil {
		rules = append(rules, dc.AlarmRules()...)
	}
	circ := circuit.New(cfg, h, nil, d, log)
	h.Describe(circ.Meta()...)
	rules = append(rules, circ.AlarmRules()...)
	rules = append(rules, self.Rules(cfg.Notifications != nil && len(cfg.Notifications.Channels) > 0)...)
	if clockMon != nil && cfg.System.AlarmsEnabled() {
		rules = append(rules, clockMon.Rules(cfg.System)...)
	}
	if cfg.SNTP != nil && cfg.SNTP.Relays != nil && cfg.SNTP.Relays.CheckEvery != nil && cfg.SNTP.Relays.CheckEvery.D() > 0 {
		limit := cfg.SNTP.Relays.MaxOffset.D().Seconds()
		for i := range cfg.Devices {
			dev := cfg.Devices[i]
			if dev.Disabled || dev.Driver != config.DriverIonLAN {
				continue
			}
			rules = append(rules, alarm.Rule{ID: "clock-" + dev.ID, Name: dev.Name + " clock", Key: model.Key(dev.ID, "clock.offset_abs"),
				Unit: "s", Builtin: true, High: &alarm.Limits{Warning: &limit}, Deadband: 0.5, Delay: 2 * time.Minute})
		}
	}
	for i := range cfg.Devices {
		dev := cfg.Devices[i]
		if dev.Disabled || !dev.CommsAlarmEnabled() {
			continue
		}
		rules = append(rules, alarm.Rule{
			ID: "comms-" + dev.ID, Name: dev.Name + " communication", Key: model.Key(dev.ID, collector.QtyOnline),
			Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Critical}, Builtin: true,
			Describe: func(model.Value, alarm.Severity) string {
				return dev.Name + ": no answer from the device; its values are stale and commands to it are blocked"
			},
		})
	}
	eng := alarm.NewEngine(rules, d, j, log, reg)
	if err := eng.Restore(ctx); err != nil {
		return nil, fmt.Errorf("restore alarms: %w", err)
	}
	scheds, err := schedule.NewAlarmSchedules(cfg.AlarmSchedules, cfg.Location())
	if err != nil {
		return nil, err
	}
	eng.SetSuppressor(func(r *alarm.Rule, at time.Time) bool { return scheds.Ignored(r.ID, r.Key, at) })
	// One SNMP engine for the agent and the trap channels, so that a
	// manager knows dc-ems by one engine ID.
	needEngine := cfg.SNMP != nil && cfg.SNMP.Agent != nil
	if cfg.Notifications != nil {
		for _, ch := range cfg.Notifications.Channels {
			needEngine = needEngine || ch.SNMPTrap != nil
		}
	}
	var snmpEngine *snmp.Engine
	if needEngine {
		if snmpEngine, err = snmp.LoadEngine(ctx, d); err != nil {
			return nil, fmt.Errorf("snmp engine: %w", err)
		}
		log.Info("snmp engine", "engine_id", fmt.Sprintf("%x", snmpEngine.ID), "boots", snmpEngine.Boots)
	}
	senders := map[string]notification.Sender{}
	if cfg.Notifications != nil {
		for i := range cfg.Notifications.Channels {
			ch := &cfg.Notifications.Channels[i]
			if ch.SNMPTrap != nil {
				s, err := snmp.NewTrapSender(ch.SNMPTrap, cfg, snmpEngine)
				if err != nil {
					return nil, fmt.Errorf("notification channel %s: %w", ch.ID, err)
				}
				senders[ch.ID] = s
			}
		}
	}
	disp, err = notification.New(notification.Options{Config: cfg, Store: nstore, Journal: j, Log: log, Metrics: reg,
		Senders: senders, Silenced: scheds.Silenced, Active: eng.List})
	if err != nil {
		return nil, err
	}
	eng.OnTransition(disp.OnTransition)
	// Derived points first, then alarms, then storage.
	if dc != nil {
		h.OnPublish(dc.OnSamples)
	}
	if env != nil {
		h.OnPublish(env.OnSamples)
	}
	h.OnPublish(eng.OnSamples)
	h.OnPublish(hist.Write)
	h.OnPublish(en.OnSamples)

	authSvc, err := auth.NewService(d, cfg.Auth, j, log)
	if err != nil {
		return nil, err
	}
	haveUsers, err := authSvc.Bootstrap(ctx, cfg.Secrets.BootstrapAdmin)
	if err != nil {
		return nil, fmt.Errorf("bootstrap administrator: %w", err)
	}
	if !haveUsers {
		log.Warn("there are no users yet; create one with: dc-ems user add --config <file> --username <name> --role admin")
	}
	cmds := command.NewService(d, h, col, dc, j, log, reg, cfg.Poll.CommandTTL.D())
	circ.SetExecutor(cmds)
	timers, err := timer.New(cfg, cmds, d, log)
	if err != nil {
		return nil, err
	}
	var tariffs *tariff.Service
	var rates plan.Rates
	if cfg.Tariffs != nil {
		tariffs = tariff.New(tariff.Options{Config: cfg.Tariffs, Loc: cfg.Location(), DB: d, Log: log,
			Fetch: func(ctx context.Context, dev, name string) (planner.Rates, error) {
				e, ok := ads[dev].(*evcc.Device)
				if !ok {
					return nil, fmt.Errorf("%s is not a running evcc device", dev)
				}
				return e.Tariff(ctx, name)
			}})
		rates = tariffs
	}
	plans, err := plan.New(cfg, rates, cmds, d, log)
	if err != nil {
		return nil, err
	}
	currency := ""
	if tariffs != nil {
		currency = tariffs.Currency()
	}
	reports := report.NewService(report.Options{Sources: report.Sources{Config: cfg, Energy: en, Currency: currency, Historian: hist,
		Alarms: eng, Notifications: nstore, Commands: cmds, Version: version}, DB: d, Send: disp.Report, Journal: j, Log: log})
	var agent *snmp.Agent
	if cfg.SNMP != nil && cfg.SNMP.Agent != nil {
		agent, err = snmp.NewAgent(ctx, snmp.Sources{Config: cfg, Hub: h, Alarms: eng, Journal: j, Version: version,
			Interval: col.PollInterval, Engine: snmpEngine}, d, log)
		if err != nil {
			return nil, fmt.Errorf("snmp agent: %w", err)
		}
	}

	addrs, ips, err := listenAddrs(cfg)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := api.TLSConfig(cfg, ips, log)
	if err != nil {
		return nil, err
	}
	s := &api.Services{Config: cfg, DB: d, Hub: h, Collector: col, Historian: hist, Journal: j, Alarms: eng,
		Auth: authSvc, Commands: cmds, DC: dc, Env: env, Metrics: reg, Events: events, Version: version,
		Started: started, TLS: tlsCfg != nil, Notifications: disp, NotificationLog: nstore, Schedules: scheds,
		SelfMon: self, SNMPAgent: agent, Traps: traps, SNTPServer: sntpSrv, ClockMonitor: clockMon, Timers: timers, Energy: en,
		Tariffs: tariffs, Plans: plans, Circuits: circ, Reports: reports}
	a := &App{Services: s, Handler: api.New(s, log).Handler(), Addrs: addrs, log: log, tls: tlsCfg, ocpp: cs}
	ok = true
	return a, nil
}

// listenAddrs returns the listen addresses and the IPs they bind.
func listenAddrs(cfg *config.Config) ([]string, []net.IP, error) {
	s := cfg.Server
	if len(s.Listen) > 0 {
		var ips []net.IP
		for _, l := range s.Listen {
			host, _, _ := net.SplitHostPort(l)
			if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
				ips = append(ips, ip)
			}
		}
		return s.Listen, ips, nil
	}
	ifc, err := net.InterfaceByName(s.Interface)
	if err != nil {
		return nil, nil, fmt.Errorf("server.interface %s: %w", s.Interface, err)
	}
	as, err := ifc.Addrs()
	if err != nil {
		return nil, nil, err
	}
	var addrs []string
	var ips []net.IP
	for _, a := range as {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLinkLocalUnicast() && ipn.IP.To4() == nil {
			continue
		}
		ips = append(ips, ipn.IP)
		addrs = append(addrs, net.JoinHostPort(ipn.IP.String(), strconv.Itoa(s.Port)))
	}
	if len(addrs) == 0 {
		return nil, nil, fmt.Errorf("server.interface %s has no address yet", s.Interface)
	}
	return addrs, ips, nil
}

// Start opens the listeners and starts polling, storage and serving.
func (a *App) Start() error {
	for _, addr := range a.Addrs {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			a.closeListeners()
			return err
		}
		if a.tls != nil {
			ln = tls.NewListener(ln, a.tls)
		}
		a.listeners = append(a.listeners, ln)
	}
	if a.ocpp != nil {
		for _, addr := range a.Services.Config.OCPP.Listen {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				a.closeListeners()
				return fmt.Errorf("ocpp: %w", err)
			}
			if a.Services.Config.OCPP.TLS && a.tls != nil {
				ln = tls.NewListener(ln, a.tls)
			}
			a.ocppLns = append(a.ocppLns, ln)
		}
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	s := a.Services
	if err := s.SelfMon.Begin(a.ctx); err != nil {
		a.closeListeners()
		return fmt.Errorf("self-monitoring: %w", err)
	}
	if s.SNMPAgent != nil {
		if err := s.SNMPAgent.Start(a.ctx); err != nil {
			a.closeListeners()
			return err
		}
	}
	if s.Traps != nil {
		if err := s.Traps.Start(a.ctx); err != nil {
			a.closeListeners()
			return err
		}
	}
	if s.SNTPServer != nil {
		if err := s.SNTPServer.Start(a.ctx); err != nil {
			a.closeListeners()
			return err
		}
	}
	a.goRun(func(ctx context.Context) { s.Journal.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Historian.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Collector.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Notifications.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.SelfMon.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Timers.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Energy.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Plans.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Circuits.Run(ctx) })
	a.goRun(func(ctx context.Context) { s.Reports.Run(ctx) })
	if s.Tariffs != nil {
		a.goRun(func(ctx context.Context) { s.Tariffs.Run(ctx) })
	}
	if s.ClockMonitor != nil {
		a.goRun(func(ctx context.Context) { s.ClockMonitor.Run(ctx) })
	}
	a.goRun(a.housekeeping)
	if a.ocpp != nil {
		a.ocpp.Start(a.ocppLns)
		for _, ln := range a.ocppLns {
			scheme := "ws"
			if s.Config.OCPP.TLS {
				scheme = "wss"
			}
			a.log.Info("ocpp central system listening", "url", scheme+"://"+ln.Addr().String()+s.Config.OCPP.Path+"<station_id>")
		}
	}
	a.http = &http.Server{Handler: a.Handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		ErrorLog: slog.NewLogLogger(a.log.Handler(), slog.LevelDebug)}
	for _, ln := range a.listeners {
		ln := ln
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			if err := a.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				a.log.Error("server stopped", "addr", ln.Addr().String(), "err", err)
			}
		}()
		a.log.Info("listening", "addr", ln.Addr().String(), "tls", a.tls != nil)
	}
	s.Journal.Post(journal.Event{Kind: journal.KindSystem, Severity: journal.Info, Message: "dc-ems started",
		Data: map[string]any{"version": s.Version, "devices": len(s.Config.Devices)}})
	return nil
}

// Bound returns the addresses the server listens on, after Start.
func (a *App) Bound() []string {
	out := make([]string, 0, len(a.listeners))
	for _, ln := range a.listeners {
		out = append(out, ln.Addr().String())
	}
	return out
}

func (a *App) goRun(fn func(ctx context.Context)) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		fn(a.ctx)
	}()
}

func (a *App) closeListeners() {
	for _, ln := range a.listeners {
		_ = ln.Close()
	}
	a.listeners = nil
	for _, ln := range a.ocppLns {
		_ = ln.Close()
	}
	a.ocppLns = nil
}

// housekeeping ends shelving, prunes old records and sessions.
func (a *App) housekeeping(ctx context.Context) {
	s := a.Services
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			s.Alarms.Tick(now)
			if now.Sub(last) < time.Hour {
				continue
			}
			last = now
			r := s.Config.Storage.Retention
			if err := s.Auth.PruneSessions(ctx); err != nil {
				a.log.Warn("session pruning failed", "err", err)
			}
			if _, err := s.Journal.Prune(ctx, now.Add(-r.Events.D())); err != nil {
				a.log.Warn("event pruning failed", "err", err)
			}
			if err := s.Commands.Prune(ctx, now.Add(-r.Commands.D())); err != nil {
				a.log.Warn("command log pruning failed", "err", err)
			}
			if err := s.Alarms.Prune(ctx, now.Add(-r.Events.D())); err != nil {
				a.log.Warn("alarm pruning failed", "err", err)
			}
			if err := s.NotificationLog.Prune(ctx, now.Add(-r.Events.D())); err != nil {
				a.log.Warn("notification log pruning failed", "err", err)
			}
		}
	}
}

// Stop shuts down within the timeout: it stops serving, stops polling,
// flushes the historian and the journal, and closes the database.
func (a *App) Stop(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if a.http != nil {
		_ = a.http.Shutdown(ctx)
	}
	s := a.Services
	if a.ocpp != nil {
		a.ocpp.Stop()
	}
	s.Journal.Post(journal.Event{Kind: journal.KindSystem, Severity: journal.Info, Message: "dc-ems stopping"})
	if a.cancel != nil {
		a.cancel()
	}
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		a.log.Warn("shutdown timed out; some work may be lost")
	}
	a.closeListeners()
	if a.ctx != nil {
		ectx, ecancel := context.WithTimeout(context.Background(), 2*time.Second)
		s.SelfMon.End(ectx)
		ecancel()
	}
	return s.DB.Close()
}
