// Command dc-ems is the supervisory backend for DC microgrids and data
// centre environment monitoring: it polls the devices once a second, keeps
// the history and the alarms, and serves the web applications over HTTPS.
//
//	dc-ems run      --config /etc/dc-ems/config.yaml
//	dc-ems validate --config /etc/dc-ems/config.yaml
//	dc-ems user add    --config ... --username NAME --role admin
//	dc-ems user passwd --config ... --username NAME
//	dc-ems user list   --config ...
//	dc-ems version
//
// SIGINT and SIGTERM stop the service cleanly. SIGHUP reloads the
// configuration: a valid new configuration restarts the service in place,
// an invalid one is logged and ignored.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/sampaio96/modsecur-ems/backend/internal/app"
	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const defaultConfig = "/etc/dc-ems/config.yaml"

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "run":
		err = run(args)
	case "validate":
		err = validate(args)
	case "user":
		err = user(args)
	case "audit":
		err = audit(args)
	case "version":
		fmt.Println("dc-ems", version)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dc-ems:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `usage:
  dc-ems run      --config FILE         run the service (the default command)
  dc-ems validate --config FILE         check a configuration and exit
  dc-ems user add    --config FILE --username NAME --role ROLE [--display-name TEXT] [--email ADDRESS]
  dc-ems user passwd --config FILE --username NAME
  dc-ems user list   --config FILE
  dc-ems audit verify --config FILE     check the audit chain of the journal
  dc-ems version
roles: viewer, operator, maintenance, admin
`)
}

func configFlag(fs *flag.FlagSet) *string {
	return fs.String("config", envOr("DCEMS_CONFIG", defaultConfig), "the configuration file")
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func newLogger(c *config.Config) *slog.Logger {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(c.Log.Level))
	opts := &slog.HandlerOptions{Level: lvl}
	if c.Log.Format == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	path := configFlag(fs)
	_ = fs.Parse(args)

	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	log := newLogger(cfg)
	log.Info("starting dc-ems", "version", version, "config", *path, "site", cfg.Site.ID)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	for {
		a, err := app.Build(context.Background(), cfg, log, version)
		if err != nil {
			return err
		}
		if err := a.Start(); err != nil {
			_ = a.Stop(time.Second)
			return err
		}
		var next *config.Config
		for next == nil {
			sig := <-signals
			if sig != syscall.SIGHUP {
				log.Info("stopping", "signal", sig.String())
				return a.Stop(4 * time.Second)
			}
			c, err := config.Load(*path)
			if err != nil {
				log.Error("reload refused: the new configuration is invalid; still running the old one", "err", err)
				a.Services.Journal.Post(journal.Event{Kind: journal.KindConfig, Severity: journal.Warning, Message: "reload refused: " + err.Error()})
				continue
			}
			next = c
		}
		log.Info("reloading the configuration")
		a.Services.Journal.Post(journal.Event{Kind: journal.KindConfig, Severity: journal.Info, Message: "configuration reloaded"})
		if err := a.Stop(4 * time.Second); err != nil {
			log.Warn("stop before reload", "err", err)
		}
		cfg = next
		log = newLogger(cfg)
	}
}

func validate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	path := configFlag(fs)
	_ = fs.Parse(args)
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "site\t%s (%s), time zone %s\n", cfg.Site.Name, cfg.Site.ID, cfg.Site.Timezone)
	if len(cfg.Server.Listen) > 0 {
		fmt.Fprintf(w, "listen\t%s, TLS %s\n", strings.Join(cfg.Server.Listen, ", "), cfg.Server.TLS.Mode)
	} else {
		fmt.Fprintf(w, "listen\tinterface %s port %d, TLS %s\n", cfg.Server.Interface, cfg.Server.Port, cfg.Server.TLS.Mode)
	}
	fmt.Fprintf(w, "database\t%s\n", cfg.Resolve(cfg.Storage.Path))
	for _, d := range cfg.Devices {
		state := ""
		if d.Disabled {
			state = " (disabled)"
		}
		detail := ""
		switch {
		case d.IonLAN != nil:
			detail = d.IonLAN.URL
		case d.Modbus != nil:
			detail = fmt.Sprintf("%s unit %d, %d points from %s", d.Modbus.URL, d.Modbus.UnitID, len(d.Modbus.RegisterMap.Points), d.Modbus.Map)
		case d.Simulator != nil:
			detail = "profile " + d.Simulator.Profile + ", values flagged simulated"
		case d.SNMP != nil:
			detail = fmt.Sprintf("%s %s, %d objects from %s", d.SNMP.Target, d.SNMP.Version, len(d.SNMP.OIDMap.Points), d.SNMP.Map)
		case d.SunSpec != nil:
			detail = fmt.Sprintf("%s unit %d, models found when it connects", d.SunSpec.URL, d.SunSpec.UnitID)
		case d.EVCC != nil:
			detail = d.EVCC.URL
		case d.Mbmd != nil:
			detail = fmt.Sprintf("%s unit %d, %s meter as %s", d.Mbmd.URL, d.Mbmd.UnitID, d.Mbmd.Model, d.Mbmd.Role)
		case d.OCPP != nil:
			auth := "no password"
			if d.OCPP.PasswordSecret != "" {
				auth = "password " + d.OCPP.PasswordSecret
			}
			detail = fmt.Sprintf("station %s, %d connectors, %g-%g A, %s", d.OCPP.StationID, d.OCPP.Connectors, d.OCPP.MinCurrent, d.OCPP.MaxCurrent, auth)
		}
		fmt.Fprintf(w, "device %s\t%s, every %s: %s%s\n", d.ID, d.Driver, d.PollInterval, detail, state)
	}
	fmt.Fprintf(w, "alarms\t%d configured\n", len(cfg.Alarms))
	if g := cfg.DCGrid; g != nil {
		fmt.Fprintf(w, "dcgrid\tvariant %d V, %d sectors\n", g.Variant, len(g.Sectors))
	}
	if e := cfg.EnvMon; e != nil {
		fmt.Fprintf(w, "envmon\t%d zones\n", len(e.Zones))
	}
	if len(cfg.AlarmSchedules) > 0 {
		fmt.Fprintf(w, "alarm schedules\t%d\n", len(cfg.AlarmSchedules))
	}
	if n := cfg.Notifications; n != nil {
		dry := 0
		for _, c := range n.Channels {
			if c.DryRun {
				dry++
			}
		}
		fmt.Fprintf(w, "notifications\t%d channels (%d dry runs), %d policies\n", len(n.Channels), dry, len(n.Policies))
	}
	if len(cfg.Timers) > 0 {
		fmt.Fprintf(w, "timers\t%d\n", len(cfg.Timers))
	}
	if s := cfg.SNMP; s != nil {
		if s.Agent != nil {
			fmt.Fprintf(w, "snmp agent\t%s, %d communities, %d v3 users\n", strings.Join(s.Agent.Listen, ", "), len(s.Agent.CommunitySecrets), len(s.Agent.Users))
		}
		if s.Traps != nil {
			fmt.Fprintf(w, "snmp traps\t%s, %d rules\n", strings.Join(s.Traps.Listen, ", "), len(s.Traps.Rules))
		}
	}
	if s := cfg.SNTP; s != nil {
		if s.Server != nil {
			fmt.Fprintf(w, "sntp server\t%s\n", strings.Join(s.Server.Listen, ", "))
		}
		if s.Monitor != nil {
			fmt.Fprintf(w, "sntp monitor\t%s every %s\n", strings.Join(s.Monitor.Servers, ", "), s.Monitor.Interval)
		}
		if s.Relays != nil {
			fmt.Fprintf(w, "relay time\tservers %s, tz %q\n", strings.Join(s.Relays.Servers, ", "), s.Relays.TZ)
		}
	}
	if cfg.Audit.KeySecret != "" {
		fmt.Fprintf(w, "audit\tchain keyed with secret %s\n", cfg.Audit.KeySecret)
	}
	if cfg.Energy.AutoEnabled() || len(cfg.Energy.Meters) > 0 {
		fmt.Fprintf(w, "energy\tmeters found by name: %t, %d configured, %d excluded patterns\n", cfg.Energy.AutoEnabled(), len(cfg.Energy.Meters), len(cfg.Energy.Exclude))
	}
	if t := cfg.Tariffs; t != nil {
		kind := func(tf *config.Tariff) string {
			switch {
			case tf == nil:
				return "none"
			case tf.Fixed != nil:
				return "fixed"
			case tf.EVCC != "":
				return "from evcc " + tf.EVCC
			}
			return fmt.Sprintf("%d time-of-use periods", len(tf.Periods))
		}
		fmt.Fprintf(w, "tariffs\t%s: grid %s, feed-in %s\n", t.Currency, kind(t.Grid), kind(t.FeedIn))
	}
	if len(cfg.Plans) > 0 {
		fmt.Fprintf(w, "plans\t%d\n", len(cfg.Plans))
	}
	if o := cfg.OCPP; o != nil {
		scheme := "ws"
		if o.TLS {
			scheme = "wss"
		}
		fmt.Fprintf(w, "ocpp\t%s on %s, path %s<station_id>\n", scheme, strings.Join(o.Listen, ", "), o.Path)
	}
	if len(cfg.Circuits) > 0 {
		fmt.Fprintf(w, "circuits\t%d\n", len(cfg.Circuits))
	}
	if len(cfg.FloorPlans) > 0 {
		fmt.Fprintf(w, "floor plans\t%d\n", len(cfg.FloorPlans))
	}
	if r := cfg.Reports; r != nil {
		dir := "not archived"
		if r.ArchiveDir != "" {
			dir = "archived in " + cfg.Resolve(r.ArchiveDir)
		}
		fmt.Fprintf(w, "reports\t%d schedules, %s\n", len(r.Schedules), dir)
	}
	_ = w.Flush()
	fmt.Println("the configuration is valid")
	return nil
}

func audit(args []string) error {
	if len(args) == 0 || args[0] != "verify" {
		return errors.New("usage: dc-ems audit verify --config FILE")
	}
	fs := flag.NewFlagSet("audit verify", flag.ExitOnError)
	path := configFlag(fs)
	_ = fs.Parse(args[1:])
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.Resolve(cfg.Storage.Path))
	if err != nil {
		return err
	}
	defer d.Close()
	j := journal.New(d, newLogger(cfg))
	if cfg.Audit.KeySecret != "" {
		j.SetKey([]byte(cfg.Secret(cfg.Audit.KeySecret)))
	}
	res, err := j.Verify(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("checked %d events (ids %d-%d), %d before the chain, start after %d, keyed %v, in %s\n",
		res.Checked, res.FirstID, res.LastID, res.Legacy, res.StartAfter, res.Keyed, res.Duration)
	fmt.Println("head", res.Head)
	if !res.OK {
		return fmt.Errorf("the audit chain is broken at event %d: %s", res.BrokenAt, res.Problem)
	}
	fmt.Println("the audit chain is intact")
	return nil
}

func user(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("user needs add, passwd or list")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("user "+sub, flag.ExitOnError)
	path := configFlag(fs)
	name := fs.String("username", "", "the user name")
	role := fs.String("role", "", "viewer, operator, maintenance or admin")
	display := fs.String("display-name", "", "the full name")
	email := fs.String("email", "", "the e-mail address")
	_ = fs.Parse(args)

	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.Resolve(cfg.Storage.Path))
	if err != nil {
		return err
	}
	defer d.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	j := journal.New(d, log)
	jctx, stop := context.WithCancel(ctx)
	go j.Run(jctx)
	defer func() {
		stop()
		j.Wait()
	}()
	svc, err := auth.NewService(d, cfg.Auth, j, log)
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		us, err := svc.Users(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "USER\tROLE\tSTATE\tLAST LOGIN")
		for _, u := range us {
			state, last := "active", "never"
			if u.Disabled {
				state = "disabled"
			}
			if u.LastLoginAt != nil {
				last = u.LastLoginAt.Local().Format(time.DateTime)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", u.Username, u.Role, state, last)
		}
		return w.Flush()
	case "add":
		if *name == "" || *role == "" {
			return errors.New("user add needs --username and --role")
		}
		pw, err := readPassword()
		if err != nil {
			return err
		}
		must := false
		u, err := svc.CreateUser(ctx, auth.NewUser{Username: *name, DisplayName: *display, Email: *email,
			Role: auth.Role(*role), Password: pw, MustChangePassword: &must}, "cli")
		if err != nil {
			return err
		}
		fmt.Printf("created %s with role %s\n", u.Username, u.Role)
		return nil
	case "passwd":
		if *name == "" {
			return errors.New("user passwd needs --username")
		}
		pw, err := readPassword()
		if err != nil {
			return err
		}
		if err := svc.SetPassword(ctx, *name, pw); err != nil {
			return err
		}
		fmt.Printf("changed the password of %s and ended their sessions\n", *name)
		return nil
	}
	usage()
	return fmt.Errorf("unknown user command %q", sub)
}

// readPassword asks twice on a terminal, or reads one line from a pipe.
func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprintf(os.Stderr, "Password (at least %d characters): ", auth.MinPasswordLen)
	a, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Again: ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("the passwords differ")
	}
	return string(a), nil
}
