package report

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/energy"
	"github.com/sampaio96/modsecur-ems/backend/internal/historian"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
)

func lisbon(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Skip("no time zone database")
	}
	return loc
}

func TestPeriods(t *testing.T) {
	loc := lisbon(t)
	at := func(s string) time.Time {
		tm, err := time.ParseInLocation("2006-01-02T15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	for _, c := range []struct {
		period, at, now, from, to, label string
	}{
		// Made at 06:00 on the day after: before it, the day before that.
		{"day", "06:00", "2026-10-26T07:00", "2026-10-25T00:00", "2026-10-26T00:00", "2026-10-25"},
		{"day", "06:00", "2026-10-26T05:59", "2026-10-24T00:00", "2026-10-25T00:00", "2026-10-24"},
		// Weeks run Monday to Sunday; 2026-11-30 is a Monday.
		{"week", "06:00", "2026-11-30T06:00", "2026-11-23T00:00", "2026-11-30T00:00", "2026-W48"},
		{"week", "06:00", "2026-11-29T23:00", "2026-11-16T00:00", "2026-11-23T00:00", "2026-W47"},
		// October 2026 has 31 days and a 25-hour day.
		{"month", "00:00", "2026-11-01T00:00", "2026-10-01T00:00", "2026-11-01T00:00", "2026-10"},
		{"month", "06:00", "2027-01-01T06:30", "2026-12-01T00:00", "2027-01-01T00:00", "2026-12"},
	} {
		sc := &config.ReportSchedule{Period: c.period, At: c.at}
		from, to := due(at(c.now), sc, loc)
		if !from.Equal(at(c.from)) || !to.Equal(at(c.to)) || label(from, c.period) != c.label {
			t.Errorf("%s at %s: %s to %s (%s), want %s to %s (%s)", c.period, c.now, from, to, label(from, c.period), c.from, c.to, c.label)
		}
	}
	if d := periodAdd(at("2026-10-01T00:00"), "month", 1).Sub(at("2026-10-01T00:00")); d != 31*24*time.Hour+time.Hour {
		t.Errorf("October 2026 in Lisbon lasts %s", d)
	}
}

const reportYAML = `
site: { id: lab, name: Laboratório Norte, timezone: Europe/Lisbon }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
devices:
  - { id: sim, name: Simulated room, driver: simulator, simulator: { profile: datacenter } }
envmon:
  zones:
    - { id: cold, name: Corredor frio, kind: cold_aisle, temperature: sim/zone1.cold.temperature, humidity: sim/zone1.cold.humidity }
alarms:
  - { id: cold-t, name: Cold aisle temperature, point: sim/zone1.cold.temperature, high: { warning: 27, critical: 32 } }
notifications:
  channels:
    - { id: mail, type: email, dry_run: true, email: { server: "127.0.0.1:2525", security: none, from: "ems@example.com", to: [ops@example.com] } }
reports:
  archive_dir: archive
  keep: 30d
  schedules:
    - { id: daily, name: Daily report, period: day, at: "06:00", channels: [mail] }
`

type rig struct {
	cfg  *config.Config
	db   *db.DB
	svc  *Service
	now  time.Time
	mu   sync.Mutex
	sent []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	loc := lisbon(t)
	dir := t.TempDir()
	cfg, err := config.Parse([]byte(reportYAML), dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(context.Background(), filepath.Join(dir, "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	r := &rig{cfg: cfg, db: d, now: time.Date(2026, 11, 29, 12, 0, 0, 0, loc)}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	// A grid meter's slots on 28 November, with prices.
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, loc)
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(d.W.ExecContext(ctx, `INSERT INTO energy_meters (id, grp, title) VALUES ('sim.grid', 'grid', 'Rede elétrica')`))
	for ts := day; ts.Before(day.Add(24 * time.Hour)); ts = ts.Add(15 * time.Minute) {
		must(d.W.ExecContext(ctx, `INSERT INTO energy_slots (meter, ts, energy, return_energy) VALUES ('sim.grid', ?, 0.5, 0.1)`, ts.Unix()))
		must(d.W.ExecContext(ctx, `INSERT INTO tariff_slots (ts, grid, feedin) VALUES (?, 0.2, 0.05)`, ts.Unix()))
	}
	en, err := energy.New(ctx, energy.Options{Config: &cfg.Energy, DB: d, Log: log, Now: func() time.Time { return r.now }})
	if err != nil {
		t.Fatal(err)
	}
	// Temperatures and the device's communication over that day, in the
	// historian's one-minute tier, rolled up to the end of the day.
	res, err := d.W.ExecContext(ctx, `INSERT INTO points (key) VALUES ('sim/zone1.cold.temperature')`)
	must(nil, err)
	tempID, _ := res.LastInsertId()
	res, err = d.W.ExecContext(ctx, `INSERT INTO points (key) VALUES ('sim/comm.online')`)
	must(nil, err)
	onlineID, _ := res.LastInsertId()
	for m := 0; m < 24*60; m++ {
		ms := day.Add(time.Duration(m) * time.Minute).UnixMilli()
		temp := 22.0
		if m >= 600 && m < 620 {
			temp = 28 // 20 minutes over the 27 °C warning
		}
		online := 1.0
		if m >= 720 && m < 780 {
			online = 0 // an hour without answers
		}
		must(d.W.ExecContext(ctx, `INSERT INTO samples_1m (point_id, ts, vmin, vmax, vavg, n) VALUES (?, ?, ?, ?, ?, 60), (?, ?, ?, ?, ?, 60)`,
			tempID, ms, temp, temp, temp, onlineID, ms, online, online, online))
	}
	must(nil, d.SetKV(ctx, "rollup_1m_until", strconv.FormatInt(day.Add(24*time.Hour).UnixMilli(), 10)))
	hist := historian.New(d, log, metrics.New(), historian.Options{})
	r.db = d
	r.cfg = cfg
	r.svc = NewService(Options{Sources: Sources{Config: cfg, Energy: en, Currency: "EUR", Historian: hist, Version: "test",
		Now: func() time.Time { return r.now }}, DB: d, Log: log,
		Send: func(ch []string, subject, _ string, att notification.Attachment) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.sent = append(r.sent, subject+" | "+att.Name)
			return nil
		}})
	return r
}

func checkPDF(t *testing.T, b []byte) int {
	t.Helper()
	if !bytes.HasPrefix(b, []byte("%PDF-1.")) || !bytes.Contains(b[len(b)-64:], []byte("%%EOF")) {
		t.Fatalf("not a PDF: %.20q ... %q", b, b[max(0, len(b)-30):])
	}
	m := regexp.MustCompile(`/Type /Pages\n/Kids \[[^\]]*\]\n/Count (\d+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no page tree")
	}
	n, _ := strconv.Atoi(string(m[1]))
	return n
}

func TestWrite(t *testing.T) {
	r := newRig(t)
	loc := r.cfg.Location()
	var buf bytes.Buffer
	from := time.Date(2026, 11, 28, 0, 0, 0, 0, loc)
	if err := r.svc.Generate(context.Background(), &buf, from, from.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	if n := checkPDF(t, buf.Bytes()); n < 1 {
		t.Fatalf("%d pages", n)
	}
	// What the environment and availability tables show.
	limit := 27.0
	st, ok, err := r.svc.src.Historian.Summarize(context.Background(), "sim/zone1.cold.temperature", from, from.AddDate(0, 0, 1), &limit)
	if err != nil || !ok || st.MinutesAbove != 20 || st.Max != 28 {
		t.Fatalf("temperature %+v %v %v", st, ok, err)
	}
	st, ok, err = r.svc.src.Historian.Summarize(context.Background(), "sim/comm.online", from, from.AddDate(0, 0, 1), nil)
	if err != nil || !ok || st.Minutes != 1440 || st.Share != 1380 {
		t.Fatalf("availability %+v %v %v", st, ok, err)
	}
	if os.Getenv("REPORT_OUT") != "" {
		_ = os.WriteFile(os.Getenv("REPORT_OUT"), buf.Bytes(), 0o644)
	}
	if err := r.svc.Generate(context.Background(), &buf, from, from); err != ErrRange {
		t.Fatalf("an empty period: %v", err)
	}
}

func TestSchedule(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.svc.Run(ctx); close(done) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done
	// A new schedule starts with the day in progress: nothing is sent
	// for the 28th.
	if len(r.sent) != 0 {
		t.Fatalf("sent %v", r.sent)
	}
	if v, _, _ := r.db.GetKV(context.Background(), kvKey("daily")); v != "2026-11-28" {
		t.Fatalf("first period %q", v)
	}
	// The 29th is made on the 30th at 06:00, and once only.
	r.now = time.Date(2026, 11, 30, 6, 0, 30, 0, r.cfg.Location())
	for range 2 {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { r.svc.Run(ctx); close(done) }()
		time.Sleep(300 * time.Millisecond)
		cancel()
		<-done
	}
	if len(r.sent) != 1 || r.sent[0] != "[Laboratório Norte] Daily report: Sunday 29 November 2026 | lab-daily-2026-11-29.pdf" {
		t.Fatalf("sent %q", r.sent)
	}
	files, err := r.svc.Archive()
	if err != nil || len(files) != 1 || files[0].Name != "lab-daily-2026-11-29.pdf" {
		t.Fatalf("archive %+v %v", files, err)
	}
	f, err := r.svc.Open(files[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	checkPDF(t, b)
	if info, _ := os.Stat(filepath.Join(r.cfg.Resolve("archive"), files[0].Name)); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", info.Mode())
	}
	for _, bad := range []string{"../r.db", "lab-daily-2026-11-29.pdf/..", ".report-x.pdf", "a/b.pdf", "x.txt"} {
		if _, err := r.svc.Open(bad); err != ErrNoFile {
			t.Errorf("open %q: %v", bad, err)
		}
	}
	st := r.svc.Schedules(context.Background())
	if len(st) != 1 || st[0].LastPeriod != "2026-11-29" || st[0].Last == nil || st[0].Last.Bytes == 0 ||
		!st[0].Next.Equal(time.Date(2026, 12, 1, 6, 0, 0, 0, r.cfg.Location())) {
		t.Fatalf("status %+v", st)
	}
	// A run on demand makes the latest due period again.
	run, err := r.svc.RunNow(context.Background(), "daily", "admin")
	if err != nil || run.Period != "2026-11-29" || len(r.sent) != 2 {
		t.Fatalf("run now %+v %v", run, err)
	}
	if _, err := r.svc.RunNow(context.Background(), "nope", "admin"); err != ErrNoSchedule {
		t.Fatal(err)
	}
	// Archived reports past keep are removed.
	old := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(r.cfg.Resolve("archive"), files[0].Name), old, old); err != nil {
		t.Fatal(err)
	}
	r.svc.prune(time.Now())
	if files, _ := r.svc.Archive(); len(files) != 0 {
		t.Fatalf("not pruned: %+v", files)
	}
}
