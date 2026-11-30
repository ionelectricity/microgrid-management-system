// Package collector polls every device in its own goroutine and passes
// the values to the hub.
//
// A device that fails never holds up another: each has its own loop,
// timeout and reconnect back-off. Commands go through the same loop as the
// polls, so the two never overlap on the wire, and a command that waited
// past its deadline is dropped instead of being sent late.
package collector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/notify"
)

// Device statuses.
const (
	StatusOK         = "ok"
	StatusDegraded   = "degraded"
	StatusDown       = "down"
	StatusConnecting = "connecting"
	StatusDisabled   = "disabled"
)

// Communication points every device publishes.
const (
	QtyOnline  = "comm.online"
	QtyLatency = "comm.latency"
)

// Errors returned by Execute.
var (
	ErrNoDevice = errors.New("no such device")
	ErrDisabled = errors.New("the device is disabled in the configuration")
	ErrOffline  = errors.New("the device is not communicating; nothing was sent")
	ErrExpired  = errors.New("the command waited past its deadline and was not sent")
)

// Health is a device's communication state.
type Health struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Driver      string           `json:"driver"`
	Category    string           `json:"category,omitempty"`
	Location    string           `json:"location,omitempty"`
	Status      string           `json:"status"`
	Simulated   bool             `json:"simulated"`
	LastPoll    *time.Time       `json:"lastPoll,omitempty"`
	LastSuccess *time.Time       `json:"lastSuccess,omitempty"`
	LastError   string           `json:"lastError,omitempty"`
	LatencyMs   float64          `json:"latencyMs"`
	Failures    int              `json:"consecutiveFailures"`
	Points      int              `json:"points"`
	IntervalMs  int64            `json:"pollIntervalMs"`
	Actions     []adapter.Action `json:"actions"`
}

type request struct {
	ctx   context.Context
	cmd   adapter.Command
	reply chan reply
}

type reply struct {
	res adapter.Result
	err error
}

type device struct {
	cfg  *config.Device
	ad   adapter.Adapter
	cmds chan *request
	mu   sync.Mutex
	h    Health
}

// Collector runs the device loops.
type Collector struct {
	devices map[string]*device
	order   []string
	hub     *hub.Hub
	journal *journal.Journal
	log     *slog.Logger
	poll    config.Poll
	now     func() time.Time
	changes notify.Notifier

	up       metrics.Vec
	polls    metrics.Vec
	duration metrics.Vec
}

// New returns a collector for the given adapters, keyed by device id.
func New(cfg *config.Config, ads map[string]adapter.Adapter, h *hub.Hub, j *journal.Journal, log *slog.Logger, reg *metrics.Registry) *Collector {
	c := &Collector{devices: map[string]*device{}, hub: h, journal: j, log: log, poll: cfg.Poll, now: time.Now,
		up:       reg.GaugeVec("dcems_device_up", "1 while the device communicates.", "device"),
		polls:    reg.CounterVec("dcems_device_polls_total", "Polls by result.", "device", "result"),
		duration: reg.GaugeVec("dcems_device_poll_seconds", "Duration of the last poll.", "device"),
	}
	for i := range cfg.Devices {
		d := &cfg.Devices[i]
		dev := &device{cfg: d, ad: ads[d.ID], cmds: make(chan *request),
			h: Health{ID: d.ID, Name: d.Name, Driver: d.Driver, Category: d.Category, Location: d.Location, Status: StatusConnecting,
				IntervalMs: d.PollInterval.D().Milliseconds(),
				Simulated:  d.Driver == config.DriverSimulator}}
		if d.Disabled || dev.ad == nil {
			dev.h.Status = StatusDisabled
		} else {
			dev.h.Actions = dev.ad.Actions()
			if disc, ok := dev.ad.(adapter.Discoverer); ok {
				dev := dev
				disc.OnDiscover(func(m []model.PointMeta) {
					h.Describe(m...)
					dev.mu.Lock()
					dev.h.Points = len(m)
					dev.mu.Unlock()
					c.changes.Notify()
				})
			}
			metas := dev.ad.Points()
			dev.h.Points = len(metas)
			metas = append(metas,
				model.PointMeta{Key: model.Key(d.ID, QtyOnline), Name: d.Name + " communicating", Kind: model.KindBool, Historize: true},
				model.PointMeta{Key: model.Key(d.ID, QtyLatency), Name: d.Name + " poll latency", Unit: "ms", Kind: model.KindNumber, Historize: true})
			h.Describe(metas...)
		}
		c.devices[d.ID] = dev
		c.order = append(c.order, d.ID)
	}
	return c
}

// Subscribe signals device health changes.
func (c *Collector) Subscribe() (<-chan struct{}, func()) { return c.changes.Subscribe() }

// Health returns every device's state, in configuration order.
func (c *Collector) Health() []Health {
	out := make([]Health, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.devices[id].health())
	}
	return out
}

// DeviceHealth returns one device's state.
func (c *Collector) DeviceHealth(id string) (Health, bool) {
	d, ok := c.devices[id]
	if !ok {
		return Health{}, false
	}
	return d.health(), true
}

// Action returns a device's action description.
func (c *Collector) Action(id, action string) (adapter.Action, bool) {
	d, ok := c.devices[id]
	if !ok || d.ad == nil {
		return adapter.Action{}, false
	}
	i := slices.IndexFunc(d.h.Actions, func(a adapter.Action) bool { return a.Name == action })
	if i < 0 {
		return adapter.Action{}, false
	}
	return d.h.Actions[i], true
}

func (d *device) health() Health {
	d.mu.Lock()
	defer d.mu.Unlock()
	h := d.h
	h.Actions = slices.Clone(d.h.Actions)
	return h
}

// PollInterval returns a device's poll interval, or the default for module
// points.
func (c *Collector) PollInterval(id string) time.Duration {
	if d, ok := c.devices[id]; ok {
		return d.cfg.PollInterval.D()
	}
	return c.poll.Interval.D()
}

// StaleAfter returns how long a device's values stay fresh.
func (c *Collector) StaleAfter(id string) time.Duration {
	if d, ok := c.devices[id]; ok {
		return max(c.poll.StaleAfter.D(), 3*d.cfg.PollInterval.D())
	}
	return c.poll.StaleAfter.D()
}

// Run polls until ctx ends.
func (c *Collector) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, id := range c.order {
		d := c.devices[id]
		if d.h.Status == StatusDisabled {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.loop(ctx, d)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.sweep(ctx)
	}()
	wg.Wait()
}

// sweep marks values stale and devices down when time passes without
// fresh data.
func (c *Collector) sweep(ctx context.Context) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			c.hub.SweepStale(now, c.StaleAfter)
			for _, id := range c.order {
				d := c.devices[id]
				d.mu.Lock()
				lost := (d.h.Status == StatusOK || d.h.Status == StatusDegraded) &&
					(d.h.LastSuccess == nil || now.Sub(*d.h.LastSuccess) > c.poll.CommLossAfter.D())
				if lost {
					d.h.Status = StatusDown
				}
				d.mu.Unlock()
				if lost {
					c.commLost(d, now)
				}
			}
		}
	}
}

func (c *Collector) commLost(d *device, now time.Time) {
	c.up.With(d.cfg.ID).Set(0)
	c.hub.Publish([]model.Sample{{Key: model.Key(d.cfg.ID, QtyOnline), Value: model.Bool(false), Time: now, Quality: model.QualityGood}})
	h := d.health()
	c.journal.Post(journal.Event{Kind: journal.KindDevice, Severity: journal.Warning, Source: d.cfg.ID,
		Message: "communication lost: " + h.LastError})
	c.changes.Notify()
}

func (c *Collector) loop(ctx context.Context, d *device) {
	interval := d.cfg.PollInterval.D()
	timeout := d.cfg.Timeout.D()
	backoff := time.Second
	connected := false
	failures := 0
	everConnected := false
	tick := time.NewTicker(interval)
	defer tick.Stop()
	defer func() {
		if connected {
			_ = d.ad.Close()
		}
	}()
	for {
		if !connected {
			cctx, cancel := context.WithTimeout(ctx, max(5*time.Second, timeout))
			err := d.ad.Connect(cctx)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				c.connectFailed(d, err, everConnected)
				if !c.wait(ctx, d, backoff) {
					return
				}
				backoff = min(backoff*2, 30*time.Second)
				continue
			}
			connected, everConnected, backoff, failures = true, true, time.Second, 0
			c.log.Info("device connected", "device", d.cfg.ID)
			c.pollOnce(ctx, d, timeout, &failures)
		}
		select {
		case <-ctx.Done():
			return
		case req := <-d.cmds:
			ok := c.execute(d, req)
			if ok {
				// Show the effect at once rather than at the next tick.
				c.pollOnce(ctx, d, timeout, &failures)
			}
		case <-tick.C:
			c.pollOnce(ctx, d, timeout, &failures)
		}
		if failures >= 2 {
			// Two failed polls in a row: start the connection afresh.
			_ = d.ad.Close()
			connected = false
		}
	}
}

func (c *Collector) connectFailed(d *device, err error, everConnected bool) {
	now := c.now()
	d.mu.Lock()
	first := d.h.LastError != err.Error()
	wasUp := d.h.Status == StatusOK || d.h.Status == StatusDegraded
	d.h.LastError = err.Error()
	d.h.LastPoll = &now
	if d.h.LastSuccess == nil || now.Sub(*d.h.LastSuccess) > c.poll.CommLossAfter.D() {
		d.h.Status = StatusDown
	}
	down := d.h.Status == StatusDown
	d.mu.Unlock()
	if first {
		c.log.Warn("device connection failed", "device", d.cfg.ID, "err", err)
	}
	if down {
		c.up.With(d.cfg.ID).Set(0)
		c.hub.Publish([]model.Sample{{Key: model.Key(d.cfg.ID, QtyOnline), Value: model.Bool(false), Time: now, Quality: model.QualityGood}})
		if first && !wasUp && !everConnected {
			c.journal.Post(journal.Event{Kind: journal.KindDevice, Severity: journal.Warning, Source: d.cfg.ID, Message: "cannot connect: " + err.Error()})
		}
	}
	c.changes.Notify()
}

// wait sleeps for d, refusing commands meanwhile. It returns false if ctx
// ended.
func (c *Collector) wait(ctx context.Context, dev *device, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		case req := <-dev.cmds:
			req.reply <- reply{err: ErrOffline}
		}
	}
}

func (c *Collector) pollOnce(ctx context.Context, d *device, timeout time.Duration, failures *int) {
	pctx, cancel := context.WithTimeout(ctx, timeout)
	start := c.now()
	samples, err := d.ad.Poll(pctx)
	cancel()
	if ctx.Err() != nil {
		return
	}
	end := c.now()
	latency := end.Sub(start)
	c.duration.With(d.cfg.ID).Set(latency.Seconds())

	d.mu.Lock()
	prev := d.h.Status
	d.h.LastPoll = &end
	d.h.LatencyMs = float64(latency.Microseconds()) / 1000
	if err != nil {
		*failures++
		d.h.Failures = *failures
		d.h.LastError = err.Error()
		if prev == StatusOK {
			d.h.Status = StatusDegraded
		}
	} else {
		*failures = 0
		d.h.Failures = 0
		d.h.LastSuccess = &end
		d.h.LastError = ""
		d.h.Status = StatusOK
	}
	status := d.h.Status
	latencyMs := d.h.LatencyMs
	d.mu.Unlock()

	if err != nil {
		c.polls.With(d.cfg.ID, "error").Inc()
		if *failures == 1 {
			c.log.Warn("poll failed", "device", d.cfg.ID, "err", err)
		}
	} else {
		c.polls.With(d.cfg.ID, "ok").Inc()
		c.up.With(d.cfg.ID).Set(1)
		samples = append(samples,
			model.Sample{Key: model.Key(d.cfg.ID, QtyOnline), Value: model.Bool(true), Time: end, Quality: model.QualityGood},
			model.Sample{Key: model.Key(d.cfg.ID, QtyLatency), Value: model.Number(latencyMs), Time: end, Quality: model.QualityGood})
		c.hub.Publish(samples)
		if prev == StatusDown || prev == StatusConnecting {
			c.journal.Post(journal.Event{Kind: journal.KindDevice, Severity: journal.Info, Source: d.cfg.ID, Message: "communication established"})
		}
	}
	if status != prev {
		c.changes.Notify()
	}
}

// execute runs a command from the loop. It reports whether the device
// accepted it.
func (c *Collector) execute(d *device, req *request) bool {
	if err := req.ctx.Err(); err != nil {
		req.reply <- reply{err: ErrExpired}
		return false
	}
	res, err := d.ad.Execute(req.ctx, req.cmd)
	req.reply <- reply{res: res, err: err}
	return err == nil
}

// Execute sends a command to a device and waits for its answer, at most
// until ctx ends.
func (c *Collector) Execute(ctx context.Context, id string, cmd adapter.Command) (adapter.Result, error) {
	d, ok := c.devices[id]
	if !ok {
		return adapter.Result{}, ErrNoDevice
	}
	h := d.health()
	switch h.Status {
	case StatusDisabled:
		return adapter.Result{}, ErrDisabled
	case StatusDown, StatusConnecting:
		return adapter.Result{}, ErrOffline
	}
	req := &request{ctx: ctx, cmd: cmd, reply: make(chan reply, 1)}
	select {
	case d.cmds <- req:
	case <-ctx.Done():
		return adapter.Result{}, ErrExpired
	}
	select {
	case r := <-req.reply:
		return r.res, r.err
	case <-ctx.Done():
		// The device loop holds the request; it will not start it late.
		return adapter.Result{}, fmt.Errorf("no answer from the device in time: %w", ctx.Err())
	}
}
