// Package notification tells people and other systems about alarms: by
// e-mail, SMS through an HTTP gateway, webhook, SNMP trap, or only the log.
//
// A policy picks the alarms it applies to and says who is told, when and
// how often. The first message waits for the policy's delay, so that an
// alarm acknowledged or cleared quickly sends nothing (tender item 21).
// While the alarm stays active and unacknowledged the message repeats at
// the policy's period, and the escalation levels bring in more channels as
// time passes. Acknowledging stops the repeats and the escalation;
// everyone already told hears when the alarm clears, and, if the policy
// says so, when it was acknowledged. Silence schedules hold messages back.
//
// Every message, sent or not, is written to the notification log with its
// text, recipients, result and number of attempts (tender item 27). Each
// channel sends from its own queue, so a slow mail server never delays an
// SMS. A failed send is retried twice; channel failures are visible to the
// EMS's self-monitoring (tender item 26).
package notification

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Options configures a dispatcher.
type Options struct {
	Config  *config.Config
	Store   *Store
	Journal *journal.Journal
	Log     *slog.Logger
	Metrics *metrics.Registry
	// Senders are prebuilt senders by channel id, for the channel types
	// this package does not build (snmp_trap).
	Senders map[string]Sender
	// Silenced reports whether a silence schedule holds an alarm's
	// messages back at a time.
	Silenced func(rule string, point model.PointKey, at time.Time) bool
	// Active returns the alarm list, to resume after a restart.
	Active func() []alarm.Alarm
	// RetryDelays are the waits before the second and third attempt.
	RetryDelays []time.Duration
}

type channel struct {
	cfg    config.Channel
	sender Sender
	queue  chan *job

	mu   sync.Mutex
	last ChannelHealth
}

// ChannelHealth is the last result of a channel.
type ChannelHealth struct {
	LastSent    *time.Time `json:"lastSent,omitempty"`
	LastFailure *time.Time `json:"lastFailure,omitempty"`
	LastError   string     `json:"lastError,omitempty"`
	// Failing is true when the last attempt failed.
	Failing bool `json:"failing"`
	Queued  int  `json:"queued"`
}

type job struct {
	msg  Message
	rec  Record
	done chan Record // for tests and Test; may be nil
}

type tracked struct {
	alarm    alarm.Alarm
	policy   *config.Policy
	start    time.Time // when the delay started counting
	level    int       // highest escalation level told, -1 none
	lastSent time.Time
	repeats  int
	told     []string // channels told, in order
	shelved  bool
}

// Dispatcher turns alarm transitions into messages.
type Dispatcher struct {
	o        Options
	cfg      *config.Notifications
	loc      *time.Location
	channels map[string]*channel
	order    []string
	in       chan alarm.Transition
	now      func() time.Time
	sent     metrics.Vec
	lost     *metrics.Value

	mu      sync.Mutex
	tracked map[string]*tracked
	wg      sync.WaitGroup
}

// New returns a dispatcher. cfg.Notifications may be nil: then nothing is
// sent, but Test answers that no channel exists.
func New(o Options) (*Dispatcher, error) {
	if o.Metrics == nil {
		o.Metrics = metrics.New()
	}
	if len(o.RetryDelays) == 0 {
		o.RetryDelays = []time.Duration{5 * time.Second, 30 * time.Second}
	}
	d := &Dispatcher{o: o, cfg: o.Config.Notifications, loc: o.Config.Location(), channels: map[string]*channel{},
		in: make(chan alarm.Transition, 1024), now: time.Now, tracked: map[string]*tracked{},
		sent: o.Metrics.CounterVec("dcems_notifications_total", "Notifications by channel and status.", "channel", "status"),
		lost: o.Metrics.Counter("dcems_notifications_lost_total", "Alarm changes dropped because the notification queue was full.")}
	if d.cfg == nil {
		d.cfg = &config.Notifications{}
	}
	for i := range d.cfg.Channels {
		ch := d.cfg.Channels[i]
		s := o.Senders[ch.ID]
		if s == nil {
			var err error
			if s, err = NewSender(&ch, o.Config, o.Log); err != nil {
				return nil, fmt.Errorf("notification channel %s: %w", ch.ID, err)
			}
		}
		d.channels[ch.ID] = &channel{cfg: ch, sender: s, queue: make(chan *job, 256)}
		d.order = append(d.order, ch.ID)
	}
	return d, nil
}

// OnTransition is the alarm engine hook. It never blocks.
func (d *Dispatcher) OnTransition(t alarm.Transition) {
	select {
	case d.in <- t:
	default:
		d.lost.Inc()
		d.o.Log.Error("notification queue full; an alarm change was not considered for notification", "alarm", t.Alarm.Key, "change", t.Kind)
	}
}

// Run dispatches until ctx ends. Queued messages still go out, within a
// few seconds, before it returns.
func (d *Dispatcher) Run(ctx context.Context) {
	d.startWorkers(ctx)
	d.restore(ctx)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			d.wg.Wait()
			return
		case t := <-d.in:
			d.handle(t)
		case now := <-tick.C:
			d.tick(now)
		}
	}
}

func (d *Dispatcher) startWorkers(ctx context.Context) {
	for _, id := range d.order {
		ch := d.channels[id]
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			d.worker(ctx, ch)
		}()
	}
}

func (d *Dispatcher) policyFor(a *alarm.Alarm) *config.Policy {
	for i := range d.cfg.Policies {
		p := &d.cfg.Policies[i]
		if p.Match.Matches(string(a.Severity), a.RuleID, a.Point) {
			return p
		}
	}
	return nil
}

// restore resumes the alarms that were open before a restart, from what
// the log says was already sent.
func (d *Dispatcher) restore(ctx context.Context) {
	if d.o.Active == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.o.Active() {
		p := d.policyFor(&a)
		if p == nil {
			continue
		}
		tr := &tracked{alarm: a, policy: p, start: a.RaisedAt, level: -1, shelved: a.State == alarm.StateShelved}
		if a.ID > 0 {
			if pr, ok, err := d.o.Store.progress(ctx, a.ID); err == nil && ok {
				tr.level, tr.lastSent, tr.repeats, tr.told = pr.level, pr.lastSent, pr.repeats, pr.channels
			}
		}
		d.tracked[a.Key] = tr
	}
}

func (d *Dispatcher) handle(t alarm.Transition) {
	d.mu.Lock()
	defer d.mu.Unlock()
	a := t.Alarm
	tr := d.tracked[a.Key]
	switch t.Kind {
	case alarm.TRaise, alarm.TReturn, alarm.TUnshelve:
		p := d.policyFor(&a)
		if p == nil {
			delete(d.tracked, a.Key)
			return
		}
		if tr == nil || tr.alarm.ID != a.ID || t.Kind == alarm.TRaise {
			tr = &tracked{level: -1}
			d.tracked[a.Key] = tr
		}
		// A returned or unshelved alarm starts its delay afresh, and is
		// told again from the first level.
		tr.alarm, tr.policy, tr.start, tr.shelved = a, p, t.Time, false
		tr.level, tr.repeats = -1, 0
		// Without a delay the first level goes out now, not at the next
		// tick: an acknowledgement a moment later must not cancel it.
		now := d.now()
		if t.Time.After(now) {
			now = t.Time
		}
		d.stepLocked(tr, now)
	case alarm.TEscalate, alarm.TDeescalate:
		p := d.policyFor(&a)
		if tr == nil {
			if p == nil {
				return
			}
			tr = &tracked{alarm: a, policy: p, start: t.Time, level: -1}
			d.tracked[a.Key] = tr
			return
		}
		tr.alarm = a
		if p != tr.policy {
			// Another policy applies now: it starts from its first level,
			// after its own delay. Whoever was told keeps hearing about
			// the clearing.
			tr.policy, tr.start, tr.level, tr.repeats = p, t.Time, -1, 0
		}
		if len(tr.told) > 0 && (p == nil || t.Kind == alarm.TEscalate || p.ClearNotified()) {
			ev := EventEscalate
			if t.Kind == alarm.TDeescalate {
				ev = EventDeescalate
			}
			d.sendLocked(tr, ev, tr.told, max(tr.level, 0), t.Actor, t.Time)
		}
		if p == nil && len(tr.told) == 0 {
			delete(d.tracked, a.Key)
		}
	case alarm.TAck:
		if tr == nil {
			return
		}
		tr.alarm = a
		if tr.policy != nil && tr.policy.NotifyAck && len(tr.told) > 0 {
			d.sendLocked(tr, EventAck, tr.told, max(tr.level, 0), t.Actor, t.Time)
		}
	case alarm.TClear:
		if tr == nil {
			return
		}
		tr.alarm = a
		if len(tr.told) > 0 && (tr.policy == nil || tr.policy.ClearNotified()) {
			d.sendLocked(tr, EventClear, tr.told, max(tr.level, 0), t.Actor, t.Time)
		}
	case alarm.TShelve:
		if tr != nil {
			tr.alarm, tr.shelved = a, true
		}
	case alarm.TClose:
		delete(d.tracked, a.Key)
	}
}

// due reports whether an alarm may be told about now.
func (d *Dispatcher) due(tr *tracked, now time.Time) bool {
	a := &tr.alarm
	if tr.policy == nil || tr.shelved || a.ClearedAt != nil || a.AckedAt != nil {
		return false
	}
	if d.o.Silenced != nil && d.o.Silenced(a.RuleID, a.Point, now) {
		// Held back; the delay counts from the end of the silence.
		tr.start = now
		return false
	}
	return true
}

func (d *Dispatcher) tick(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, tr := range d.tracked {
		d.stepLocked(tr, now)
	}
}

// stepLocked sends what an alarm is due at now: the escalation levels
// whose time has come, or a repeat.
func (d *Dispatcher) stepLocked(tr *tracked, now time.Time) {
	if !d.due(tr, now) {
		return
	}
	p := tr.policy
	elapsed := now.Sub(tr.start) - p.Delay.D()
	if elapsed < 0 {
		return
	}
	escalated := false
	for lvl := tr.level + 1; lvl < len(p.Escalation); lvl++ {
		if elapsed < p.Escalation[lvl].After.D() {
			break
		}
		ev := EventRaise
		if lvl > 0 {
			ev = EventEscalate
		}
		d.sendLocked(tr, ev, p.Escalation[lvl].Channels, lvl, "", now)
		tr.level, tr.lastSent, escalated = lvl, now, true
	}
	if escalated || tr.level < 0 || p.Repeat.D() <= 0 || now.Sub(tr.lastSent) < p.Repeat.D() {
		return
	}
	if p.MaxRepeats > 0 && tr.repeats >= p.MaxRepeats {
		return
	}
	var chans []string
	for lvl := 0; lvl <= tr.level && lvl < len(p.Escalation); lvl++ {
		chans = append(chans, p.Escalation[lvl].Channels...)
	}
	d.sendLocked(tr, EventRepeat, chans, tr.level, "", now)
	tr.repeats++
	tr.lastSent = now
}

// sendLocked queues a message to channels, once each.
func (d *Dispatcher) sendLocked(tr *tracked, event string, chans []string, level int, actor string, at time.Time) {
	seen := map[string]bool{}
	a := tr.alarm
	policy := ""
	if tr.policy != nil {
		policy = tr.policy.ID
	}
	for _, id := range chans {
		if seen[id] {
			continue
		}
		seen[id] = true
		ch := d.channels[id]
		if ch == nil {
			continue
		}
		if !slices.Contains(tr.told, id) {
			tr.told = append(tr.told, id)
		}
		m := Message{Event: event, Alarm: &a, Actor: actor, Site: d.o.Config.Site, Time: at, Link: d.link(), Policy: policy, Level: level}
		compose(&m, d.loc)
		rec := Record{Time: at, AlarmKey: a.Key, AlarmID: a.ID, Event: event, Policy: policy, Level: level + 1, Channel: id,
			Subject: m.Subject, Body: m.Body}
		d.enqueue(ch, &job{msg: m, rec: rec})
	}
}

func (d *Dispatcher) link() string {
	if d.cfg.BaseURL == "" {
		return ""
	}
	return strings.TrimRight(d.cfg.BaseURL, "/") + "/alarms"
}

func (d *Dispatcher) enqueue(ch *channel, j *job) {
	select {
	case ch.queue <- j:
	default:
		j.rec.Status, j.rec.Error = StatusFailed, "the channel's queue is full; the message was not sent"
		d.finish(ch, j)
	}
}

func (d *Dispatcher) worker(ctx context.Context, ch *channel) {
	for {
		select {
		case j := <-ch.queue:
			d.deliver(ctx, ch, j)
		case <-ctx.Done():
			// Deliver what is queued, with a short deadline each.
			for {
				select {
				case j := <-ch.queue:
					sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					d.deliver(sctx, ch, j)
					cancel()
				default:
					return
				}
			}
		}
	}
}

func (d *Dispatcher) deliver(ctx context.Context, ch *channel, j *job) {
	if ch.cfg.DryRun {
		j.rec.Status, j.rec.Recipients = StatusDryRun, recipients(&ch.cfg)
		d.finish(ch, j)
		return
	}
	var err error
	for attempt := 0; ; attempt++ {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		var to string
		to, err = ch.sender.Send(sctx, &j.msg)
		cancel()
		j.rec.Attempts = attempt + 1
		if to != "" {
			j.rec.Recipients = to
		}
		if err == nil || attempt >= len(d.o.RetryDelays) || j.done != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(d.o.RetryDelays[attempt]):
		}
		if ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		j.rec.Status, j.rec.Error = StatusFailed, err.Error()
	} else {
		j.rec.Status = StatusSent
	}
	d.finish(ch, j)
}

// recipients describes a channel's addressees for dry runs.
func recipients(c *config.Channel) string {
	switch {
	case c.Email != nil:
		return strings.Join(c.Email.To, ", ")
	case c.SMS != nil:
		return strings.Join(c.SMS.To, ", ")
	case c.Webhook != nil:
		return c.Webhook.URL
	case c.SNMPTrap != nil:
		return c.SNMPTrap.Target
	}
	return c.Type
}

func (d *Dispatcher) finish(ch *channel, j *job) {
	now := d.now()
	ch.mu.Lock()
	switch j.rec.Status {
	case StatusFailed:
		ch.last.LastFailure, ch.last.LastError, ch.last.Failing = &now, j.rec.Error, true
	case StatusSent:
		ch.last.LastSent, ch.last.Failing = &now, false
	}
	ch.mu.Unlock()
	d.sent.With(ch.cfg.ID, j.rec.Status).Inc()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id, err := d.o.Store.Insert(ctx, j.rec)
	if err != nil {
		d.o.Log.Error("notification log write failed", "err", err)
	}
	j.rec.ID = id
	if j.rec.Status == StatusFailed {
		d.o.Log.Warn("notification failed", "channel", ch.cfg.ID, "alarm", j.rec.AlarmKey, "err", j.rec.Error)
	}
	if d.o.Journal != nil && j.rec.Event != EventTest {
		sev := journal.Info
		if j.rec.Status == StatusFailed {
			sev = journal.Warning
		}
		d.o.Journal.Post(journal.Event{Kind: journal.KindNotification, Severity: sev, Source: j.rec.AlarmKey,
			Message: fmt.Sprintf("%s via %s: %s (%s)", j.rec.Event, ch.cfg.ID, j.rec.Subject, j.rec.Status),
			Data:    map[string]any{"channel": ch.cfg.ID, "status": j.rec.Status, "recipients": j.rec.Recipients, "notification": id}})
	}
	if j.done != nil {
		j.done <- j.rec
	}
}

// ErrNoChannel is returned by Test for an unknown channel.
var ErrNoChannel = errors.New("no such notification channel")

// Test sends a test message over a channel now and returns its log record.
func (d *Dispatcher) Test(ctx context.Context, channelID, actor string) (Record, error) {
	ch := d.channels[channelID]
	if ch == nil {
		return Record{}, ErrNoChannel
	}
	now := d.now()
	m := Message{Event: EventTest, Actor: actor, Site: d.o.Config.Site, Time: now, Link: d.link()}
	compose(&m, d.loc)
	j := &job{msg: m, rec: Record{Time: now, Event: EventTest, Channel: channelID, Subject: m.Subject, Body: m.Body}, done: make(chan Record, 1)}
	d.deliver(ctx, ch, j)
	rec := <-j.done
	if d.o.Journal != nil {
		d.o.Journal.Post(journal.Event{Kind: journal.KindNotification, Severity: journal.Info, Actor: actor,
			Message: fmt.Sprintf("test message via %s: %s", channelID, rec.Status), Data: map[string]any{"channel": channelID, "notification": rec.ID}})
	}
	return rec, nil
}

// Report sends a report over channels, as a message with an attachment,
// through each channel's queue: with its retries, its dry run and the
// notification log. It returns an error for an unknown channel; delivery
// failures are in the log.
func (d *Dispatcher) Report(channelIDs []string, subject, body string, att Attachment) error {
	now := d.now()
	for _, id := range channelIDs {
		if d.channels[id] == nil {
			return fmt.Errorf("%w: %s", ErrNoChannel, id)
		}
	}
	for _, id := range channelIDs {
		m := Message{Event: EventReport, Site: d.o.Config.Site, Time: now, Subject: subject, Text: subject, Body: body,
			Attachments: []Attachment{att}}
		d.enqueue(d.channels[id], &job{msg: m, rec: Record{Time: now, Event: EventReport, Channel: id, Subject: subject, Body: body}})
	}
	return nil
}

// ChannelInfo describes a channel for the API.
type ChannelInfo struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Type       string        `json:"type"`
	DryRun     bool          `json:"dryRun"`
	Recipients string        `json:"recipients"`
	Health     ChannelHealth `json:"health"`
}

// Channels describes the channels and their last results.
func (d *Dispatcher) Channels() []ChannelInfo {
	out := make([]ChannelInfo, 0, len(d.order))
	for _, id := range d.order {
		ch := d.channels[id]
		ch.mu.Lock()
		h := ch.last
		ch.mu.Unlock()
		h.Queued = len(ch.queue)
		out = append(out, ChannelInfo{ID: id, Name: ch.cfg.Name, Type: ch.cfg.Type, DryRun: ch.cfg.DryRun, Recipients: recipients(&ch.cfg), Health: h})
	}
	return out
}

// Policies returns the configured policies.
func (d *Dispatcher) Policies() []config.Policy { return d.cfg.Policies }

// Failing returns the channels whose last attempt failed.
func (d *Dispatcher) Failing() []string {
	var out []string
	for _, c := range d.Channels() {
		if c.Health.Failing {
			out = append(out, c.ID)
		}
	}
	return out
}

// Pending describes an alarm the dispatcher follows.
type Pending struct {
	AlarmKey string    `json:"alarmKey"`
	Policy   string    `json:"policy"`
	Level    int       `json:"level"`
	Told     []string  `json:"told"`
	NextAt   time.Time `json:"nextAt,omitzero"`
	Repeats  int       `json:"repeats"`
	Held     string    `json:"held,omitempty"`
}

// Pending lists the alarms being followed and when each is next told.
func (d *Dispatcher) Pending() []Pending {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	out := []Pending{}
	for k, tr := range d.tracked {
		p := Pending{AlarmKey: k, Level: tr.level + 1, Told: append([]string{}, tr.told...), Repeats: tr.repeats}
		if tr.policy != nil {
			p.Policy = tr.policy.ID
		}
		a := &tr.alarm
		switch {
		case tr.policy == nil:
		case tr.shelved:
			p.Held = "shelved"
		case a.AckedAt != nil:
			p.Held = "acknowledged"
		case a.ClearedAt != nil:
			p.Held = "cleared"
		case d.o.Silenced != nil && d.o.Silenced(a.RuleID, a.Point, now):
			p.Held = "silenced by a schedule"
		default:
			pl := tr.policy
			if tr.level+1 < len(pl.Escalation) {
				p.NextAt = tr.start.Add(pl.Delay.D() + pl.Escalation[tr.level+1].After.D())
			}
			if tr.level >= 0 && pl.Repeat.D() > 0 && (pl.MaxRepeats == 0 || tr.repeats < pl.MaxRepeats) {
				r := tr.lastSent.Add(pl.Repeat.D())
				if p.NextAt.IsZero() || r.Before(p.NextAt) {
					p.NextAt = r
				}
			}
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Pending) int { return strings.Compare(a.AlarmKey, b.AlarmKey) })
	return out
}
