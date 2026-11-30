package journal

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

func openDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// write posts n events and stores them.
func write(t *testing.T, j *Journal, n int, at time.Time) {
	t.Helper()
	batch := make([]Event, n)
	for i := range batch {
		batch[i] = Event{Time: at.Add(time.Duration(i) * time.Millisecond), Kind: KindAlarm, Severity: Warning, Source: "dev/x",
			Actor: "ana", Message: "message " + string(rune('a'+i%26)), Data: map[string]any{"i": i}}
	}
	if err := j.write(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func verify(t *testing.T, j *Journal) VerifyResult {
	t.Helper()
	r, err := j.Verify(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestChainVerifies(t *testing.T) {
	d := openDB(t)
	j := New(d, quiet())
	write(t, j, 10, time.Now())
	write(t, j, 5, time.Now())
	r := verify(t, j)
	if !r.OK || r.Checked != 15 || r.Head != j.Head().Hash {
		t.Fatalf("%+v", r)
	}
	list, err := j.List(context.Background(), Filter{Actor: "ana", Limit: 3})
	if err != nil || len(list) != 3 || list[0].Hash == "" {
		t.Fatalf("%v %+v", err, list)
	}
}

func TestChainFindsTampering(t *testing.T) {
	for name, tamper := range map[string]string{
		"changed":  `UPDATE events SET message = 'nothing happened' WHERE id = 4`,
		"removed":  `DELETE FROM events WHERE id = 4`,
		"reworded": `UPDATE events SET data = '{"i":99}' WHERE id = 4`,
	} {
		t.Run(name, func(t *testing.T) {
			d := openDB(t)
			j := New(d, quiet())
			write(t, j, 8, time.Now())
			if _, err := d.W.Exec(tamper); err != nil {
				t.Fatal(err)
			}
			r := verify(t, j)
			if r.OK || (r.BrokenAt != 4 && r.BrokenAt != 5) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestChainFindsRemovedTail(t *testing.T) {
	d := openDB(t)
	j := New(d, quiet())
	write(t, j, 6, time.Now())
	if _, err := d.W.Exec(`DELETE FROM events WHERE id > 4`); err != nil {
		t.Fatal(err)
	}
	r := verify(t, j)
	if r.OK || !strings.Contains(r.Problem, "newest events were removed") {
		t.Fatalf("%+v", r)
	}
}

func TestPruneKeepsTheChain(t *testing.T) {
	d := openDB(t)
	j := New(d, quiet())
	old := time.Now().Add(-48 * time.Hour)
	write(t, j, 5, old)
	write(t, j, 5, time.Now())
	n, err := j.Prune(context.Background(), time.Now().Add(-24*time.Hour))
	if err != nil || n != 5 {
		t.Fatal(n, err)
	}
	write(t, j, 2, time.Now())
	r := verify(t, j)
	if !r.OK || r.StartAfter != 5 || r.Checked != 7 {
		t.Fatalf("%+v", r)
	}
	// A fresh journal on the same database resumes the chain.
	j2 := New(d, quiet())
	if err := j2.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	write(t, j2, 1, time.Now())
	if r := verify(t, j2); !r.OK || r.Checked != 8 {
		t.Fatalf("%+v", r)
	}
}

func TestKeyedChain(t *testing.T) {
	d := openDB(t)
	j := New(d, quiet())
	j.SetKey([]byte("first key"))
	write(t, j, 3, time.Now())
	if r := verify(t, j); !r.OK || !r.Keyed {
		t.Fatalf("%+v", r)
	}
	// Without the key the same rows do not verify.
	plain := New(d, quiet())
	if err := plain.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Init saw a different key and moved the start after the newest entry.
	if r := verify(t, plain); !r.OK || r.StartAfter != 3 {
		t.Fatalf("%+v", r)
	}
	write(t, plain, 2, time.Now())
	if r := verify(t, plain); !r.OK || r.Checked != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestLegacyRowsBeforeTheChain(t *testing.T) {
	d := openDB(t)
	if _, err := d.W.Exec(`INSERT INTO events (ts, kind, severity, message) VALUES (1, 'system', 'info', 'before the audit chain')`); err != nil {
		t.Fatal(err)
	}
	j := New(d, quiet())
	write(t, j, 2, time.Now())
	r := verify(t, j)
	if !r.OK || r.Legacy != 1 || r.Checked != 2 {
		t.Fatalf("%+v", r)
	}
}
