// Package selfmon is the EMS watching itself (tender item 26: notify on the
// failure of equipment or of the EMS itself). It publishes points under
// the reserved device "site" and adds built-in alarms on them, so a failing
// database, a full disk, samples or events being lost, failing
// notification channels, an unsynchronized clock or a restart after a
// crash reach people through the same alarm list and notification
// policies as any field alarm.
//
// A crash cannot announce itself; the next start does. A marker in the
// database is set while dc-ems runs and removed on a clean stop: finding it
// at start means the last run ended unexpectedly (power cut, kill, panic),
// and the "ems-restart" alarm says when it was last seen alive.
package selfmon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/collector"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/sysclock"
)

// Device is the reserved device id of the EMS's own points.
const Device = "site"

// Point keys.
var (
	KeyDatabaseOK      = model.Key(Device, "ems.database_ok")
	KeyDiskFree        = model.Key(Device, "ems.disk_free")
	KeyDiskFreeMB      = model.Key(Device, "ems.disk_free_mb")
	KeyHistorianOK     = model.Key(Device, "ems.historian_ok")
	KeyJournalOK       = model.Key(Device, "ems.journal_ok")
	KeyNotificationsOK = model.Key(Device, "ems.notifications_ok")
	KeyUncleanRestart  = model.Key(Device, "ems.unclean_restart")
	KeyDevicesDown     = model.Key(Device, "ems.devices_down")
	KeyUptime          = model.Key(Device, "ems.uptime")
	KeyMemory          = model.Key(Device, "ems.memory")
	KeyClockSynced     = model.Key(Device, "clock.synced")
	KeyClockMaxError   = model.Key(Device, "clock.max_error")
)

const kvRunning = "ems.running"

// Sources are what the monitor looks at. Any may be nil.
type Sources struct {
	DB        *db.DB
	Hub       *hub.Hub
	Journal   *journal.Journal
	Collector *collector.Collector
	// HistorianDropped returns the samples lost since the start.
	HistorianDropped func() float64
	// FailingChannels returns the notification channels whose last send
	// failed.
	FailingChannels func() []string
}

// Monitor publishes the EMS's health.
type Monitor struct {
	cfg     *config.Config
	src     Sources
	log     *slog.Logger
	started time.Time
	now     func() time.Time

	mu        sync.Mutex
	unclean   bool
	lastAlive string
	dbOK      bool
	dbErr     string
	diskPct   float64
	diskMB    float64
	haveDisk  bool
	histLast  float64
	histAt    time.Time
	jourLast  int64
	jourAt    time.Time
	failing   []string
}

// New returns a monitor. Call Begin before Run.
func New(cfg *config.Config, src Sources, log *slog.Logger) *Monitor {
	return &Monitor{cfg: cfg, src: src, log: log, started: time.Now(), now: time.Now, dbOK: true}
}

type marker struct {
	Started   time.Time `json:"started"`
	Heartbeat time.Time `json:"heartbeat"`
	PID       int       `json:"pid,omitempty"`
}

// Begin checks whether the last run ended cleanly and marks this one as
// running.
func (m *Monitor) Begin(ctx context.Context) error {
	v, ok, err := m.src.DB.GetKV(ctx, kvRunning)
	if err != nil {
		return err
	}
	if ok {
		var last marker
		_ = json.Unmarshal([]byte(v), &last)
		m.unclean = true
		if !last.Heartbeat.IsZero() {
			m.lastAlive = last.Heartbeat.In(m.cfg.Location()).Format("2006-01-02 15:04:05 MST")
		}
		m.log.Warn("the last run of dc-ems ended without a clean stop", "last_seen", m.lastAlive)
		if m.src.Journal != nil {
			m.src.Journal.Post(journal.Event{Kind: journal.KindSystem, Severity: journal.Warning, Source: "ems",
				Message: "dc-ems restarted after an unexpected stop; last seen running " + m.lastAlive})
		}
	}
	return m.heartbeat(ctx)
}

func (m *Monitor) heartbeat(ctx context.Context) error {
	now := m.now()
	b, _ := json.Marshal(marker{Started: m.started, Heartbeat: now})
	err := m.src.DB.SetKV(ctx, kvRunning, string(b))
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if m.dbOK {
			m.log.Error("database write failed", "err", err)
		}
		m.dbOK, m.dbErr = false, err.Error()
	} else {
		m.dbOK, m.dbErr = true, ""
	}
	return err
}

// End marks a clean stop. Call it before the database closes.
func (m *Monitor) End(ctx context.Context) {
	if _, err := m.src.DB.W.ExecContext(ctx, `DELETE FROM kv WHERE k = ?`, kvRunning); err != nil {
		m.log.Warn("could not mark the clean stop", "err", err)
	}
}

// Meta describes the points.
func (m *Monitor) Meta() []model.PointMeta {
	b := func(k model.PointKey, name string) model.PointMeta {
		return model.PointMeta{Key: k, Name: name, Kind: model.KindBool, Historize: true}
	}
	n := func(k model.PointKey, name, unit string) model.PointMeta {
		return model.PointMeta{Key: k, Name: name, Unit: unit, Kind: model.KindNumber, Historize: true}
	}
	return []model.PointMeta{
		b(KeyDatabaseOK, "EMS database writable"),
		n(KeyDiskFree, "EMS disk free", "%"),
		n(KeyDiskFreeMB, "EMS disk free", "MB"),
		b(KeyHistorianOK, "EMS historian storing every sample"),
		b(KeyJournalOK, "EMS journal storing every event"),
		b(KeyNotificationsOK, "EMS notification channels working"),
		b(KeyUncleanRestart, "EMS restarted after an unexpected stop"),
		n(KeyDevicesDown, "Devices not communicating", ""),
		n(KeyUptime, "EMS uptime", "s"),
		n(KeyMemory, "EMS memory in use", "MB"),
		b(KeyClockSynced, "EMS clock synchronized"),
		n(KeyClockMaxError, "EMS clock maximum error", "ms"),
	}
}

// Rules returns the built-in EMS alarms.
func (m *Monitor) Rules(withNotifications bool) []alarm.Rule {
	if !m.cfg.System.AlarmsEnabled() {
		return nil
	}
	f := func(x float64) *float64 { return &x }
	sys := m.cfg.System
	rules := []alarm.Rule{
		{ID: "ems-database", Name: "EMS database", Key: KeyDatabaseOK, Builtin: true,
			Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Critical},
			Describe: func(model.Value, alarm.Severity) string {
				m.mu.Lock()
				defer m.mu.Unlock()
				return "EMS database: writes fail (" + m.dbErr + "); history, events and the alarm list are not being saved"
			}},
		{ID: "ems-disk", Name: "EMS disk space", Key: KeyDiskFree, Unit: "%", Builtin: true, Deadband: 1,
			Low: &alarm.Limits{Warning: f(sys.DiskWarningPct), Critical: f(sys.DiskCriticalPct)}},
		{ID: "ems-historian", Name: "EMS historian", Key: KeyHistorianOK, Builtin: true, ClearDelay: time.Minute,
			Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Warning},
			Describe: func(model.Value, alarm.Severity) string {
				return "EMS historian: samples were lost in the last 5 minutes (queue full or write failed); see the log"
			}},
		{ID: "ems-journal", Name: "EMS journal", Key: KeyJournalOK, Builtin: true, ClearDelay: time.Minute,
			Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Warning},
			Describe: func(model.Value, alarm.Severity) string {
				return "EMS journal: events were lost in the last 5 minutes; the audit trail has a gap"
			}},
		{ID: "ems-restart", Name: "EMS unexpected restart", Key: KeyUncleanRestart, Builtin: true,
			Equals: &alarm.Match{Value: model.Bool(true), Severity: alarm.Warning},
			Describe: func(model.Value, alarm.Severity) string {
				return "dc-ems restarted after an unexpected stop (power cut, crash or kill); last seen running " + m.lastAliveText()
			}},
	}
	if withNotifications {
		rules = append(rules, alarm.Rule{ID: "ems-notifications", Name: "EMS notification channels", Key: KeyNotificationsOK, Builtin: true,
			Delay: 10 * time.Second, Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Warning},
			Describe: func(model.Value, alarm.Severity) string {
				m.mu.Lock()
				defer m.mu.Unlock()
				return fmt.Sprintf("EMS notifications: the last send failed on %v; see the notification log", m.failing)
			}})
	}
	if sys.ClockSyncAlarm {
		rules = append(rules, alarm.Rule{ID: "ems-clock-sync", Name: "EMS clock synchronization", Key: KeyClockSynced, Builtin: true,
			Delay: time.Minute, Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Warning},
			Describe: func(model.Value, alarm.Severity) string {
				return "EMS clock: the operating system reports it is not synchronized; check chrony or systemd-timesyncd"
			}})
	}
	return rules
}

func (m *Monitor) lastAliveText() string {
	if m.lastAlive == "" {
		return "at an unknown time"
	}
	return m.lastAlive
}

// Run publishes the points every second until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if n%30 == 0 {
				hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				_ = m.heartbeat(hctx)
				cancel()
			}
			if n%10 == 0 {
				m.checkDisk()
			}
			n++
			m.publish(now)
		}
	}
}

func (m *Monitor) checkDisk() {
	free, total, err := diskSpace(filepath.Dir(m.src.DB.Path))
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil || total == 0 {
		m.haveDisk = false
		return
	}
	m.haveDisk, m.diskPct, m.diskMB = true, 100*float64(free)/float64(total), float64(free)/(1<<20)
}

// publish samples the sources and publishes the points.
func (m *Monitor) publish(now time.Time) {
	m.mu.Lock()
	histOK, jourOK := true, true
	if f := m.src.HistorianDropped; f != nil {
		d := f()
		if d != m.histLast {
			m.histLast, m.histAt = d, now
		}
		histOK = m.histAt.IsZero() || now.Sub(m.histAt) > 5*time.Minute
	}
	if j := m.src.Journal; j != nil {
		s := j.Stats()
		lost := s.Dropped + s.Failed
		if lost != m.jourLast {
			m.jourLast, m.jourAt = lost, now
		}
		jourOK = m.jourAt.IsZero() || now.Sub(m.jourAt) > 5*time.Minute
	}
	if f := m.src.FailingChannels; f != nil {
		m.failing = f()
	}
	unclean := m.unclean && now.Sub(m.started) < 15*time.Minute
	out := []model.Sample{
		{Key: KeyDatabaseOK, Value: model.Bool(m.dbOK)},
		{Key: KeyHistorianOK, Value: model.Bool(histOK)},
		{Key: KeyJournalOK, Value: model.Bool(jourOK)},
		{Key: KeyNotificationsOK, Value: model.Bool(len(m.failing) == 0)},
		{Key: KeyUncleanRestart, Value: model.Bool(unclean)},
		{Key: KeyUptime, Value: model.Number(float64(int(now.Sub(m.started).Seconds())))},
	}
	if m.haveDisk {
		out = append(out, model.Sample{Key: KeyDiskFree, Value: model.Number(round1(m.diskPct))},
			model.Sample{Key: KeyDiskFreeMB, Value: model.Number(float64(int(m.diskMB)))})
	}
	m.mu.Unlock()
	if c := m.src.Collector; c != nil {
		down := 0
		for _, h := range c.Health() {
			if h.Status == collector.StatusDown {
				down++
			}
		}
		out = append(out, model.Sample{Key: KeyDevicesDown, Value: model.Number(float64(down))})
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	out = append(out, model.Sample{Key: KeyMemory, Value: model.Number(round1(float64(ms.Sys) / (1 << 20)))})
	if st := sysclock.Read(); st.Known {
		out = append(out, model.Sample{Key: KeyClockSynced, Value: model.Bool(st.Synced)},
			model.Sample{Key: KeyClockMaxError, Value: model.Number(float64(st.MaxError.Milliseconds()))})
	}
	for i := range out {
		out[i].Time, out[i].Quality = now, model.QualityGood
	}
	m.src.Hub.Publish(out)
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }
