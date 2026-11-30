package alarm

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

func f(v float64) *float64 { return &v }

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func setup(t *testing.T, rules ...Rule) (*Engine, *clock, *db.DB) {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return newEngine(t, d, rules...)
}

func newEngine(t *testing.T, d *db.DB, rules ...Rule) (*Engine, *clock, *db.DB) {
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	e := NewEngine(rules, d, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	e.now = c.now
	if err := e.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	return e, c, d
}

const key = model.PointKey("room/temp")

func feed(e *Engine, c *clock, v float64) {
	c.t = c.t.Add(time.Second)
	e.OnSamples([]model.Sample{{Key: key, Value: model.Number(v), Time: c.t, Quality: model.QualityGood}})
}

func only(t *testing.T, e *Engine) *Alarm {
	t.Helper()
	l := e.List()
	if len(l) != 1 {
		t.Fatalf("want one alarm, got %d: %+v", len(l), l)
	}
	return &l[0]
}

func TestThresholdsWithDeadbandAndEscalation(t *testing.T) {
	e, c, _ := setup(t, Rule{ID: "t", Name: "Temperature", Key: key, High: &Limits{Warning: f(27), Critical: f(32)}, Deadband: 0.5, Unit: "°C"})
	feed(e, c, 26.9)
	if len(e.List()) != 0 {
		t.Fatal("below the warning limit nothing raises")
	}
	feed(e, c, 27)
	a := only(t, e)
	if a.Severity != Warning || a.State != StateActiveUnacked || *a.Limit != 27 {
		t.Fatalf("got %+v", a)
	}
	feed(e, c, 26.7) // within the deadband: stays
	if only(t, e).ClearedAt != nil {
		t.Fatal("the deadband must hold the alarm")
	}
	if _, err := e.Acknowledge("t", "op", "seen"); err != nil {
		t.Fatal(err)
	}
	feed(e, c, 33)
	a = only(t, e)
	if a.Severity != Critical || a.State != StateActiveUnacked {
		t.Fatalf("escalation needs a new acknowledgement: %+v", a)
	}
	feed(e, c, 26)
	a = only(t, e)
	if a.State != StateClearedUnacked {
		t.Fatalf("cleared but unacknowledged stays listed: %s", a.State)
	}
	if _, err := e.Acknowledge("t", "op", ""); err != nil {
		t.Fatal(err)
	}
	if len(e.List()) != 0 {
		t.Fatal("cleared and acknowledged leaves the list")
	}
}

func TestLowLimitsAndMessages(t *testing.T) {
	e, c, _ := setup(t, Rule{ID: "iso", Name: "Insulation", Key: key, Low: &Limits{Warning: f(500), Critical: f(100)}, Unit: "kΩ"})
	feed(e, c, 90)
	a := only(t, e)
	if a.Severity != Critical || a.Message != "Insulation: 90 kΩ, at or below the critical limit of 100 kΩ" {
		t.Fatalf("got %q (%s)", a.Message, a.Severity)
	}
}

func TestDelayAndClearDelay(t *testing.T) {
	e, c, _ := setup(t, Rule{ID: "t", Name: "T", Key: key, High: &Limits{Warning: f(27)}, Delay: 3 * time.Second, ClearDelay: 2 * time.Second})
	feed(e, c, 30)
	feed(e, c, 30)
	if len(e.List()) != 0 {
		t.Fatal("must wait for the delay")
	}
	feed(e, c, 30)
	feed(e, c, 30)
	only(t, e)
	feed(e, c, 20)
	if only(t, e).ClearedAt != nil {
		t.Fatal("must wait for the clear delay")
	}
	feed(e, c, 20)
	feed(e, c, 20)
	if only(t, e).ClearedAt == nil {
		t.Fatal("must clear after the clear delay")
	}
}

func TestBadQualityIsIgnored(t *testing.T) {
	e, c, _ := setup(t, Rule{ID: "t", Name: "T", Key: key, High: &Limits{Warning: f(27)}})
	c.t = c.t.Add(time.Second)
	e.OnSamples([]model.Sample{{Key: key, Value: model.Number(99), Time: c.t, Quality: model.QualityStale}})
	if len(e.List()) != 0 {
		t.Fatal("a stale value must not raise an alarm")
	}
}

func TestStatesAndEquals(t *testing.T) {
	e, c, _ := setup(t,
		Rule{ID: "state", Name: "Sector", Key: key, States: map[string]Severity{"9": Critical}},
		Rule{ID: "leak", Name: "Leak", Key: "room/leak", Equals: &Match{Value: model.Bool(true), Severity: Critical}})
	feed(e, c, 4)
	feed(e, c, 9)
	e.OnSamples([]model.Sample{{Key: "room/leak", Value: model.Bool(true), Time: c.t, Quality: model.QualityGood}})
	if len(e.List()) != 2 {
		t.Fatalf("want two alarms, got %+v", e.List())
	}
}

func TestShelvingAndRestore(t *testing.T) {
	e, c, d := setup(t, Rule{ID: "t", Name: "T", Key: key, High: &Limits{Warning: f(27)}})
	feed(e, c, 30)
	if _, err := e.Shelve("t", "op", "", time.Hour); err == nil {
		t.Fatal("shelving needs a reason")
	}
	if _, err := e.Shelve("t", "op", "sensor being replaced", 30*time.Second); err == nil {
		t.Fatal("shelving needs at least a minute")
	}
	if _, err := e.Shelve("t", "op", "sensor being replaced", time.Hour); err != nil {
		t.Fatal(err)
	}
	if only(t, e).State != StateShelved {
		t.Fatal("want shelved")
	}

	// A restart keeps the alarm and its shelving.
	e2, c2, _ := newEngine(t, d, Rule{ID: "t", Name: "T", Key: key, High: &Limits{Warning: f(27)}})
	c2.t = c.t
	a := only(t, e2)
	if a.ShelvedUntil == nil || a.ShelvedBy != "op" {
		t.Fatalf("restored %+v", a)
	}
	// Shelving ends: the alarm needs acknowledging again.
	c2.t = c2.t.Add(2 * time.Hour)
	e2.Tick(c2.t)
	if only(t, e2).State != StateActiveUnacked {
		t.Fatalf("after shelving: %s", only(t, e2).State)
	}
	hist, err := e2.History(context.Background(), HistoryFilter{From: c.t.Add(-time.Hour), To: c2.t})
	if err != nil || len(hist) != 1 {
		t.Fatalf("history %+v %v", hist, err)
	}
}

func TestRestoreClosesAlarmsOfRemovedRules(t *testing.T) {
	e, c, d := setup(t, Rule{ID: "gone", Name: "G", Key: key, High: &Limits{Warning: f(27)}})
	feed(e, c, 30)
	e2, _, _ := newEngine(t, d)
	if len(e2.List()) != 0 {
		t.Fatal("an alarm whose rule is gone must be closed on restore")
	}
}
