package report

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
)

// Sender sends a report over notification channels;
// (*notification.Dispatcher).Report is one.
type Sender func(channels []string, subject, body string, att notification.Attachment) error

// Service makes reports: on demand, and for the schedules once each
// period has ended. A report missed while dc-ems was stopped is made when
// it starts again, the latest period only; a new schedule starts with the
// period in progress. A failed report is tried again 15 minutes later. At
// most two reports are made at once.
type Service struct {
	src     Sources
	cfg     *config.Reports // nil without schedules
	dir     string
	db      *db.DB
	send    Sender
	journal *journal.Journal
	log     *slog.Logger
	loc     *time.Location
	gate    chan struct{}

	mu      sync.Mutex
	last    map[string]*Run
	retryAt map[string]time.Time
	pruned  time.Time
}

// Run is one making of a scheduled report.
type Run struct {
	Period string    `json:"period"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	At     time.Time `json:"at"`
	File   string    `json:"file,omitempty"`
	Bytes  int       `json:"bytes"`
	Sent   []string  `json:"sent,omitempty"`
	Error  string    `json:"error,omitempty"`
}

// Options configures the service.
type Options struct {
	Sources Sources
	DB      *db.DB
	Send    Sender
	Journal *journal.Journal
	Log     *slog.Logger
}

// NewService returns the report service.
func NewService(o Options) *Service {
	if o.Sources.Now == nil {
		o.Sources.Now = time.Now
	}
	c := o.Sources.Config
	s := &Service{src: o.Sources, cfg: c.Reports, db: o.DB, send: o.Send, journal: o.Journal, log: o.Log, loc: c.Location(),
		gate: make(chan struct{}, 2), last: map[string]*Run{}, retryAt: map[string]time.Time{}}
	if s.cfg != nil && s.cfg.ArchiveDir != "" {
		s.dir = c.Resolve(s.cfg.ArchiveDir)
	}
	return s
}

// Generate writes the report for [from, to).
func (s *Service) Generate(ctx context.Context, out io.Writer, from, to time.Time) error {
	select {
	case s.gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.gate }()
	return Write(ctx, out, s.src, from, to)
}

// periodStart returns the start of the period that t is in.
func periodStart(t time.Time, period string, loc *time.Location) time.Time {
	l := t.In(loc)
	day := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
	switch period {
	case config.PeriodWeek:
		return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
	case config.PeriodMonth:
		return time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
	}
	return day
}

func periodAdd(t time.Time, period string, n int) time.Time {
	switch period {
	case config.PeriodWeek:
		return t.AddDate(0, 0, 7*n)
	case config.PeriodMonth:
		return t.AddDate(0, n, 0)
	}
	return t.AddDate(0, 0, n)
}

// label names a period: 2026-11-29, 2026-W48 or 2026-11.
func label(start time.Time, period string) string {
	switch period {
	case config.PeriodWeek:
		y, w := start.ISOWeek()
		return fmt.Sprintf("%d-W%02d", y, w)
	case config.PeriodMonth:
		return start.Format("2006-01")
	}
	return start.Format("2006-01-02")
}

func longLabel(start time.Time, period string) string {
	switch period {
	case config.PeriodWeek:
		y, w := start.ISOWeek()
		return fmt.Sprintf("week %d of %d (%s to %s)", w, y, start.Format("2 Jan"), start.AddDate(0, 0, 6).Format("2 Jan 2006"))
	case config.PeriodMonth:
		return start.Format("January 2006")
	}
	return start.Format("Monday 2 January 2006")
}

// genTime is when the report of the period ending at end is made.
func genTime(end time.Time, at string, loc *time.Location) time.Time {
	m, _ := config.ParseClock(at)
	return time.Date(end.Year(), end.Month(), end.Day(), m/60, m%60, 0, 0, loc)
}

// due returns the latest period whose report is due at now.
func due(now time.Time, sc *config.ReportSchedule, loc *time.Location) (from, to time.Time) {
	to = periodStart(now, sc.Period, loc)
	from = periodAdd(to, sc.Period, -1)
	if genTime(to, sc.At, loc).After(now) {
		to, from = from, periodAdd(from, sc.Period, -1)
	}
	return from, to
}

func kvKey(id string) string { return "report." + id + ".last" }

// Run makes the scheduled reports as they fall due, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if s.cfg == nil || len(s.cfg.Schedules) == 0 {
		return
	}
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		now := s.src.Now()
		for i := range s.cfg.Schedules {
			sc := &s.cfg.Schedules[i]
			s.mu.Lock()
			wait := now.Before(s.retryAt[sc.ID])
			s.mu.Unlock()
			if wait {
				continue
			}
			from, to := due(now, sc, s.loc)
			v, ok, err := s.db.GetKV(ctx, kvKey(sc.ID))
			if err != nil || ok && v == label(from, sc.Period) {
				continue
			}
			if !ok {
				// A new schedule starts with the period in progress; it
				// does not report one that ended before it existed.
				_ = s.db.SetKV(ctx, kvKey(sc.ID), label(from, sc.Period))
				continue
			}
			if _, err := s.make(ctx, sc, from, to, ""); err != nil && ctx.Err() == nil {
				s.mu.Lock()
				s.retryAt[sc.ID] = now.Add(15 * time.Minute)
				s.mu.Unlock()
			}
		}
		if now.Sub(s.pruned) >= 24*time.Hour {
			s.prune(now)
			s.pruned = now
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// RunNow makes a schedule's latest due report at once, for a user.
func (s *Service) RunNow(ctx context.Context, id, actor string) (*Run, error) {
	if s.cfg != nil {
		for i := range s.cfg.Schedules {
			if sc := &s.cfg.Schedules[i]; sc.ID == id {
				from, to := due(s.src.Now(), sc, s.loc)
				return s.make(ctx, sc, from, to, actor)
			}
		}
	}
	return nil, ErrNoSchedule
}

// ErrNoSchedule is an unknown schedule.
var ErrNoSchedule = errors.New("no such report schedule")

// make writes a schedule's report for a period, keeps it and sends it.
func (s *Service) make(ctx context.Context, sc *config.ReportSchedule, from, to time.Time, actor string) (*Run, error) {
	lbl := label(from, sc.Period)
	run := &Run{Period: lbl, From: from, To: to, At: s.src.Now()}
	var buf bytes.Buffer
	err := s.Generate(ctx, &buf, from, to)
	name := fmt.Sprintf("%s-%s-%s.pdf", s.src.Config.Site.ID, sc.ID, lbl)
	if err == nil && s.dir != "" {
		err = writeFile(s.dir, name, buf.Bytes())
		run.File = name
	}
	if err == nil {
		run.Bytes = buf.Len()
		err = s.db.SetKV(ctx, kvKey(sc.ID), lbl)
	}
	if err == nil && len(sc.Channels) > 0 && s.send != nil {
		site := s.src.Config.Site.Name
		subject := fmt.Sprintf("[%s] %s: %s", site, sc.Name, longLabel(from, sc.Period))
		body := fmt.Sprintf("The site report of %s for %s is attached.\n\nPeriod: %s to %s (%s)\nMade by dc-ems %s at %s.\n",
			site, longLabel(from, sc.Period), from.In(s.loc).Format("2006-01-02 15:04"), to.In(s.loc).Format("2006-01-02 15:04"),
			s.loc, s.src.Version, run.At.In(s.loc).Format("2006-01-02 15:04 MST"))
		if serr := s.send(sc.Channels, subject, body, notification.Attachment{Name: name, Type: "application/pdf", Data: buf.Bytes()}); serr != nil {
			run.Error = serr.Error()
		} else {
			run.Sent = sc.Channels
		}
	}
	if err != nil {
		run.Error = err.Error()
	}
	s.mu.Lock()
	s.last[sc.ID] = run
	s.mu.Unlock()
	if s.journal != nil {
		sev, msg := journal.Info, fmt.Sprintf("site report %s for %s made", sc.ID, lbl)
		if err != nil {
			sev, msg = journal.Warning, fmt.Sprintf("site report %s for %s failed: %v", sc.ID, lbl, err)
		}
		s.journal.Post(journal.Event{Kind: journal.KindSystem, Severity: sev, Source: "report/" + sc.ID, Actor: actor, Message: msg,
			Data: map[string]any{"period": lbl, "file": run.File, "bytes": run.Bytes, "channels": run.Sent}})
	}
	if err != nil && s.log != nil {
		s.log.Error("site report failed", "schedule", sc.ID, "period", lbl, "err", err)
	}
	return run, err
}

// writeFile writes a file atomically, readable by the service's group.
func writeFile(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".report-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o640); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

var archiveName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,150}\.pdf$`)

// File is an archived report.
type File struct {
	Name     string    `json:"name"`
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
}

// Archive lists the archived reports, newest first.
func (s *Service) Archive() ([]File, error) {
	out := []File{}
	if s.dir == "" {
		return out, nil
	}
	ents, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.Type().IsRegular() || !archiveName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, File{Name: e.Name(), Bytes: info.Size(), Modified: info.ModTime()})
	}
	slices.SortFunc(out, func(a, b File) int { return b.Modified.Compare(a.Modified) })
	return out, nil
}

// ErrNoFile is a report that is not in the archive.
var ErrNoFile = errors.New("no such report in the archive")

// Open opens an archived report, within the archive only.
func (s *Service) Open(name string) (*os.File, error) {
	if s.dir == "" || !archiveName.MatchString(name) {
		return nil, ErrNoFile
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, ErrNoFile
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, ErrNoFile
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNoFile
	}
	return f, nil
}

func (s *Service) prune(now time.Time) {
	files, err := s.Archive()
	if err != nil || s.cfg == nil {
		return
	}
	prefix := s.src.Config.Site.ID + "-"
	for _, f := range files {
		if strings.HasPrefix(f.Name, prefix) && now.Sub(f.Modified) > s.cfg.Keep.D() {
			if err := os.Remove(filepath.Join(s.dir, f.Name)); err != nil && s.log != nil {
				s.log.Warn("report archive pruning failed", "file", f.Name, "err", err)
			}
		}
	}
}

// Status is a schedule for the API.
type Status struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Period   string    `json:"period"`
	At       string    `json:"at"`
	Channels []string  `json:"channels"`
	Next     time.Time `json:"next"`
	Last     *Run      `json:"last,omitempty"`
	// LastPeriod is the last period made, kept across restarts.
	LastPeriod string `json:"lastPeriod,omitempty"`
}

// Schedules returns the schedules with their next and last run.
func (s *Service) Schedules(ctx context.Context) []Status {
	out := []Status{}
	if s.cfg == nil {
		return out
	}
	now := s.src.Now()
	for _, sc := range s.cfg.Schedules {
		st := Status{ID: sc.ID, Name: sc.Name, Period: sc.Period, At: sc.At, Channels: sc.Channels}
		if st.Channels == nil {
			st.Channels = []string{}
		}
		cur := periodStart(now, sc.Period, s.loc)
		st.Next = genTime(cur, sc.At, s.loc)
		if !st.Next.After(now) {
			st.Next = genTime(periodAdd(cur, sc.Period, 1), sc.At, s.loc)
		}
		if v, ok, err := s.db.GetKV(ctx, kvKey(sc.ID)); err == nil && ok {
			st.LastPeriod = v
		}
		s.mu.Lock()
		st.Last = s.last[sc.ID]
		s.mu.Unlock()
		out = append(out, st)
	}
	return out
}
