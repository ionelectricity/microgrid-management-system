package sntp

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Monitor point keys, under the EMS's own device "site".
var (
	KeyOffset    = model.Key("site", "clock.offset")
	KeyOffsetAbs = model.Key("site", "clock.offset_abs")
	KeyDelay     = model.Key("site", "clock.delay")
	KeyStratum   = model.Key("site", "clock.upstream_stratum")
	KeySource    = model.Key("site", "clock.source")
	KeyReachable = model.Key("site", "clock.upstream_reachable")
)

// Monitor measures the host clock against upstream servers.
type Monitor struct {
	cfg   *config.SNTPMonitor
	hub   *hub.Hub
	log   *slog.Logger
	query func(ctx context.Context, server string) (Result, error)

	mu      sync.Mutex
	best    *Result
	results map[string]ServerStatus
	last    []model.Sample
}

// ServerStatus is the last exchange with one server.
type ServerStatus struct {
	Server string    `json:"server"`
	OK     bool      `json:"ok"`
	Error  string    `json:"error,omitempty"`
	Result *Result   `json:"result,omitempty"`
	At     time.Time `json:"at"`
}

// NewMonitor returns a monitor.
func NewMonitor(cfg *config.SNTPMonitor, h *hub.Hub, log *slog.Logger) *Monitor {
	return &Monitor{cfg: cfg, hub: h, log: log, query: Query, results: map[string]ServerStatus{}}
}

// Meta describes the points.
func (m *Monitor) Meta() []model.PointMeta {
	return []model.PointMeta{
		{Key: KeyOffset, Name: "EMS clock offset to the upstream time server (positive: EMS behind)", Unit: "ms", Kind: model.KindNumber, Historize: true},
		{Key: KeyOffsetAbs, Name: "EMS clock offset, magnitude", Unit: "ms", Kind: model.KindNumber, Historize: true},
		{Key: KeyDelay, Name: "Round-trip delay to the upstream time server", Unit: "ms", Kind: model.KindNumber, Historize: true},
		{Key: KeyStratum, Name: "Upstream time server stratum", Kind: model.KindNumber},
		{Key: KeySource, Name: "Upstream time server in use", Kind: model.KindString},
		{Key: KeyReachable, Name: "An upstream time server answers", Kind: model.KindBool, Historize: true},
	}
}

// Rules returns the clock offset alarm.
func (m *Monitor) Rules(sys config.System) []alarm.Rule {
	w, c := float64(sys.ClockWarning.D().Milliseconds()), float64(sys.ClockCritical.D().Milliseconds())
	return []alarm.Rule{
		{ID: "ems-clock-offset", Name: "EMS clock offset", Key: KeyOffsetAbs, Unit: "ms", Builtin: true, Deadband: w / 10,
			High: &alarm.Limits{Warning: &w, Critical: &c}},
		{ID: "ems-time-server", Name: "Upstream time server", Key: KeyReachable, Builtin: true, Delay: 2 * m.cfg.Interval.D(),
			Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Warning},
			Describe: func(model.Value, alarm.Severity) string {
				return "EMS clock: no upstream time server answers; the clock is not being checked"
			}},
	}
}

// Upstream returns the best server of the last round, for the SNTP server.
func (m *Monitor) Upstream() (Upstream, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.best == nil || time.Since(m.best.At) > 3*m.cfg.Interval.D() {
		return Upstream{}, false
	}
	b := m.best
	return Upstream{Stratum: b.Stratum, IP: b.IP, RootDelay: b.RootDelay + b.Delay, RootDispersion: b.RootDispersion, At: b.At}, true
}

// Status returns the last exchange with each server.
func (m *Monitor) Status() []ServerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ServerStatus, 0, len(m.cfg.Servers))
	for _, s := range m.cfg.Servers {
		if st, ok := m.results[s]; ok {
			out = append(out, st)
		} else {
			out = append(out, ServerStatus{Server: s})
		}
	}
	return out
}

// Run checks at the configured interval, and republishes every second so
// the points stay fresh, until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	m.round(ctx)
	check := time.NewTicker(m.cfg.Interval.D())
	defer check.Stop()
	fresh := time.NewTicker(time.Second)
	defer fresh.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-check.C:
			m.round(ctx)
		case now := <-fresh.C:
			m.republish(now)
		}
	}
}

// round queries every server and keeps the one with the shortest delay.
func (m *Monitor) round(ctx context.Context) {
	var best *Result
	for _, s := range m.cfg.Servers {
		qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		r, err := m.query(qctx, s)
		cancel()
		st := ServerStatus{Server: s, At: time.Now()}
		if err != nil {
			st.Error = err.Error()
		} else {
			st.OK, st.Result = true, &r
			if best == nil || r.Delay < best.Delay {
				rr := r
				best = &rr
			}
		}
		m.mu.Lock()
		m.results[s] = st
		m.mu.Unlock()
	}
	now := time.Now()
	out := []model.Sample{{Key: KeyReachable, Value: model.Bool(best != nil)}}
	if best != nil {
		off := float64(best.Offset.Microseconds()) / 1000
		out = append(out,
			model.Sample{Key: KeyOffset, Value: model.Number(off)},
			model.Sample{Key: KeyOffsetAbs, Value: model.Number(math.Abs(off))},
			model.Sample{Key: KeyDelay, Value: model.Number(float64(best.Delay.Microseconds()) / 1000)},
			model.Sample{Key: KeyStratum, Value: model.Number(float64(best.Stratum))},
			model.Sample{Key: KeySource, Value: model.String(best.Server)})
	} else if m.log != nil {
		m.log.Warn("no upstream time server answered", "servers", m.cfg.Servers)
	}
	m.mu.Lock()
	if best != nil {
		m.best = best
	}
	m.last = out
	m.mu.Unlock()
	m.republish(now)
}

func (m *Monitor) republish(now time.Time) {
	m.mu.Lock()
	out := make([]model.Sample, len(m.last))
	copy(out, m.last)
	m.mu.Unlock()
	for i := range out {
		out[i].Time, out[i].Quality = now, model.QualityGood
	}
	m.hub.Publish(out)
}
