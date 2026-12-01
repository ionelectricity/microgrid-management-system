package timer

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

type fakeExec struct {
	reqs  []command.Request
	users []string
}

func (f *fakeExec) Execute(_ context.Context, sess *auth.Session, _ string, req command.Request) (command.Record, error) {
	f.reqs = append(f.reqs, req)
	f.users = append(f.users, sess.User.Username+"/"+string(sess.User.Role))
	return command.Record{Status: command.StatusConfirmed, Message: "ok"}, nil
}

func TestTimers(t *testing.T) {
	cfg, err := config.Parse([]byte(`
site: { id: lab, name: Lab, timezone: Europe/Lisbon }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
timers:
  - id: lights-on
    at: "07:30"
    days: [weekdays]
    command: { action: relay.set, target: relay-a, channel: 2, value: true }
  - id: once
    dates: ["2026-12-24T18:00"]
    role: maintenance
    command: { action: point.write, target: hvac, point: setpoint, value: 21.5 }
`), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ex := &fakeExec{}
	s, err := New(cfg, ex, d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	loc := cfg.Location()
	at := func(v string) time.Time {
		tm, _ := time.ParseInLocation("2006-01-02 15:04:05", v, loc)
		return tm
	}
	ctx := context.Background()
	s.check(ctx, at("2026-11-30 07:29:59")) // Monday, a minute early
	s.check(ctx, at("2026-11-30 07:30:00"))
	s.check(ctx, at("2026-11-30 07:30:30")) // same minute: once
	s.check(ctx, at("2026-12-05 07:30:00")) // Saturday: not a weekday
	if len(ex.reqs) != 1 || ex.reqs[0].Action != "relay.set" || ex.reqs[0].Channel != 2 || !ex.reqs[0].Value.IsTrue() || !ex.reqs[0].Confirm {
		t.Fatalf("%+v", ex.reqs)
	}
	if ex.users[0] != "timer:lights-on/operator" {
		t.Fatal(ex.users)
	}
	// A restart in the same minute does not fire it again.
	s2, _ := New(cfg, ex, d, nil)
	if v, ok, _ := d.GetKV(ctx, kvKey("lights-on")); ok {
		s2.last["lights-on"] = Fired{Slot: v}
	}
	s2.check(ctx, at("2026-11-30 07:30:40"))
	if len(ex.reqs) != 1 {
		t.Fatal("fired twice across a restart")
	}
	// The one-off date fires in its minute, as maintenance.
	s.check(ctx, at("2026-12-24 18:00:10"))
	if len(ex.reqs) != 2 || ex.users[1] != "timer:once/maintenance" {
		t.Fatalf("%v", ex.users)
	}
	s.now = func() time.Time { return at("2026-12-04 20:00:00") } // Friday evening
	st := s.List()
	if st[0].Next == nil || !st[0].Next.Equal(at("2026-12-07 07:30:00")) {
		t.Fatalf("next %v", st[0].Next)
	}
	if st[1].Next == nil || !st[1].Next.Equal(at("2026-12-24 18:00:00")) || st[1].Last == nil {
		t.Fatalf("%+v", st[1])
	}
}
