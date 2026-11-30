package notification

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/mail"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

const baseYAML = `
site: { id: test, name: Test site, timezone: Europe/Lisbon }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: test.db }
`

func parse(t *testing.T, extra string) *config.Config {
	t.Helper()
	dir := t.TempDir()
	secrets := "secrets:\n  hook_key: s3cret\n  sms_token: Bearer t0k3n\n"
	if err := os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte(secrets), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse([]byte(baseYAML+"secrets_file: secrets.yaml\n"+extra), dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type fakeSender struct {
	mu   sync.Mutex
	got  []Message
	fail error
	ch   chan Message
}

func newFake() *fakeSender { return &fakeSender{ch: make(chan Message, 64)} }

func (f *fakeSender) Send(_ context.Context, m *Message) (string, error) {
	f.mu.Lock()
	err := f.fail
	f.got = append(f.got, *m)
	f.mu.Unlock()
	f.ch <- *m
	return "fake", err
}

// next waits for the next message, or fails.
func (f *fakeSender) next(t *testing.T) Message {
	t.Helper()
	select {
	case m := <-f.ch:
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("no message")
	}
	return Message{}
}

func (f *fakeSender) none(t *testing.T) {
	t.Helper()
	select {
	case m := <-f.ch:
		t.Fatalf("unexpected message %q (%s)", m.Subject, m.Event)
	case <-time.After(50 * time.Millisecond):
	}
}

type rig struct {
	d     *Dispatcher
	store *Store
	ops   *fakeSender
	sms   *fakeSender
	t0    time.Time
	alarm alarm.Alarm
}

func newRig(t *testing.T, policy string, silenced func(string, model.PointKey, time.Time) bool) *rig {
	t.Helper()
	cfg := parse(t, `
notifications:
  base_url: https://ems.lan:8443/
  channels:
    - { id: ops, type: log }
    - { id: sms, type: log }
  policies:
`+policy)
	d0, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d0.Close() })
	r := &rig{store: NewStore(d0), ops: newFake(), sms: newFake(), t0: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	r.d, err = New(Options{Config: cfg, Store: r.store, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Senders: map[string]Sender{"ops": r.ops, "sms": r.sms}, Silenced: silenced, RetryDelays: []time.Duration{time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	// The clock stands at the raise; the tests pass the tick times.
	r.d.now = func() time.Time { return r.t0 }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r.d.startWorkers(ctx)
	v := model.Bool(true)
	r.alarm = alarm.Alarm{ID: 7, Key: "zone1-leak", RuleID: "zone1-leak", Name: "Zone 1 water leak", Point: "room/zone1.leak",
		Severity: alarm.Critical, Message: "Zone 1 water leak: true", Value: &v, RaisedAt: r.t0}
	return r
}

func (r *rig) at(d time.Duration) time.Time { return r.t0.Add(d) }

func (r *rig) raise() {
	r.d.handle(alarm.Transition{Kind: alarm.TRaise, Alarm: r.alarm, Time: r.t0})
}

func TestNothingIsSentWhenAcknowledgedWithinTheDelay(t *testing.T) {
	r := newRig(t, `    - { id: p, delay: 30s, escalation: [{ after: 0s, channels: [ops] }] }`, nil)
	r.raise()
	r.d.tick(r.at(10 * time.Second))
	acked := r.alarm
	ackAt := r.at(20 * time.Second)
	acked.AckedAt, acked.AckedBy = &ackAt, "ana"
	r.d.handle(alarm.Transition{Kind: alarm.TAck, Alarm: acked, Actor: "ana", Time: ackAt})
	r.d.tick(r.at(40 * time.Second))
	r.ops.none(t)
}

func TestWithoutDelayTheFirstMessageGoesOutAtTheRaise(t *testing.T) {
	r := newRig(t, `    - { id: p, escalation: [{ after: 0s, channels: [ops] }, { after: 10m, channels: [sms] }] }`, nil)
	r.raise()
	// No tick: an acknowledgement right after the raise must not stop it.
	acked := r.alarm
	ackAt := r.at(200 * time.Millisecond)
	acked.AckedAt, acked.AckedBy = &ackAt, "ana"
	r.d.handle(alarm.Transition{Kind: alarm.TAck, Alarm: acked, Actor: "ana", Time: ackAt})
	if m := r.ops.next(t); m.Event != EventRaise {
		t.Fatal(m.Event)
	}
	r.d.tick(r.at(11 * time.Minute))
	r.ops.none(t)
	r.sms.none(t)
}

func TestEscalationRepeatAndClear(t *testing.T) {
	r := newRig(t, `
    - id: critical
      match: { severities: [critical] }
      delay: 10s
      repeat: 5m
      max_repeats: 2
      escalation:
        - { after: 0s, channels: [ops] }
        - { after: 15m, channels: [sms] }
`, nil)
	r.raise()
	r.d.tick(r.at(5 * time.Second))
	r.ops.none(t)
	r.d.tick(r.at(10 * time.Second))
	m := r.ops.next(t)
	if m.Event != EventRaise || !strings.Contains(m.Subject, "CRITICAL alarm: Zone 1 water leak") || !strings.Contains(m.Body, "https://ems.lan:8443/alarms") {
		t.Fatalf("%+v", m)
	}
	r.d.tick(r.at(5*time.Minute + 10*time.Second))
	if m := r.ops.next(t); m.Event != EventRepeat {
		t.Fatal(m.Event)
	}
	r.d.tick(r.at(10*time.Minute + 10*time.Second))
	if m := r.ops.next(t); m.Event != EventRepeat {
		t.Fatal(m.Event)
	}
	r.d.tick(r.at(15*time.Minute + 10*time.Second))
	if m := r.sms.next(t); m.Event != EventEscalate || m.Level != 1 {
		t.Fatalf("%+v", m)
	}
	r.d.tick(r.at(25 * time.Minute))
	r.ops.none(t)
	r.sms.none(t)
	cleared := r.alarm
	ct := r.at(26 * time.Minute)
	cleared.ClearedAt = &ct
	r.d.handle(alarm.Transition{Kind: alarm.TClear, Alarm: cleared, Time: ct})
	if m := r.ops.next(t); m.Event != EventClear {
		t.Fatal(m.Event)
	}
	if m := r.sms.next(t); m.Event != EventClear {
		t.Fatal(m.Event)
	}
	// The log has every message.
	time.Sleep(50 * time.Millisecond)
	recs, err := r.store.List(context.Background(), Filter{AlarmKey: "zone1-leak"})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 6 {
		t.Fatalf("%d records", len(recs))
	}
	for _, rec := range recs {
		if rec.Status != StatusSent || rec.AlarmID != 7 || rec.Policy != "critical" {
			t.Fatalf("%+v", rec)
		}
	}
}

func TestSilenceHoldsMessagesBack(t *testing.T) {
	var until time.Time
	silenced := func(string, model.PointKey, time.Time) bool { return true }
	r := newRig(t, `    - { id: p, delay: 1m, escalation: [{ after: 0s, channels: [ops] }] }`, func(rule string, p model.PointKey, at time.Time) bool {
		return silenced(rule, p, at) && at.Before(until)
	})
	until = r.at(time.Hour)
	r.raise()
	r.d.tick(r.at(2 * time.Minute))
	r.d.tick(r.at(59*time.Minute + 59*time.Second))
	r.ops.none(t)
	// The window ends at 60 min; the delay counts from then.
	r.d.tick(r.at(60*time.Minute + 30*time.Second))
	r.ops.none(t)
	r.d.tick(r.at(61*time.Minute + time.Second))
	if m := r.ops.next(t); m.Event != EventRaise {
		t.Fatal(m.Event)
	}
}

func TestRestartResumesWithoutRepeatingTheFirstMessage(t *testing.T) {
	r := newRig(t, `    - { id: p, delay: 0s, repeat: 10m, escalation: [{ after: 0s, channels: [ops] }] }`, nil)
	if _, err := r.store.Insert(context.Background(), Record{Time: r.at(time.Minute), AlarmKey: "zone1-leak", AlarmID: 7,
		Event: EventRaise, Policy: "p", Level: 1, Channel: "ops", Subject: "s", Body: "b", Status: StatusSent, Attempts: 1}); err != nil {
		t.Fatal(err)
	}
	r.alarm.State = alarm.StateActiveUnacked
	r.d.o.Active = func() []alarm.Alarm { return []alarm.Alarm{r.alarm} }
	r.d.restore(context.Background())
	r.d.tick(r.at(5 * time.Minute))
	r.ops.none(t)
	r.d.tick(r.at(11*time.Minute + time.Second))
	if m := r.ops.next(t); m.Event != EventRepeat {
		t.Fatal(m.Event)
	}
	p := r.d.Pending()
	if len(p) != 1 || p[0].Level != 1 || !p[0].NextAt.Equal(r.at(21*time.Minute+time.Second)) {
		t.Fatalf("%+v", p)
	}
}

func TestFailedSendIsRetriedAndLogged(t *testing.T) {
	r := newRig(t, `    - { id: p, escalation: [{ after: 0s, channels: [ops] }] }`, nil)
	r.ops.fail = io.ErrUnexpectedEOF
	r.raise()
	r.d.tick(r.at(time.Second))
	r.ops.next(t)
	r.ops.next(t)
	time.Sleep(50 * time.Millisecond)
	recs, _ := r.store.List(context.Background(), Filter{})
	if len(recs) != 1 || recs[0].Status != StatusFailed || recs[0].Attempts != 2 {
		t.Fatalf("%+v", recs)
	}
	if f := r.d.Failing(); len(f) != 1 || f[0] != "ops" {
		t.Fatal(f)
	}
}

func TestTestMessageAndDryRun(t *testing.T) {
	cfg := parse(t, `
notifications:
  channels:
    - { id: hook, type: webhook, dry_run: true, webhook: { url: "https://noc.lan/hook" } }
`)
	d0, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d0.Close()
	d, err := New(Options{Config: cfg, Store: NewStore(d0), Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := d.Test(context.Background(), "hook", "ana")
	if err != nil || rec.Status != StatusDryRun || rec.Recipients != "https://noc.lan/hook" || !strings.Contains(rec.Body, "sent") {
		t.Fatalf("%v %+v", err, rec)
	}
	if _, err := d.Test(context.Background(), "nope", "ana"); err != ErrNoChannel {
		t.Fatal(err)
	}
}

func TestWebhookSignsTheBody(t *testing.T) {
	var got struct {
		sig  string
		body []byte
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.sig = r.Header.Get("X-DCEMS-Signature")
		got.body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	cfg := parse(t, `
notifications:
  channels:
    - { id: hook, type: webhook, webhook: { url: "`+srv.URL+`", signing_secret: hook_key } }
`)
	s, err := NewSender(&cfg.Notifications.Channels[0], cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := &Message{Event: EventTest, Site: cfg.Site, Time: time.Now(), Subject: "subject", Body: "body"}
	if _, err := s.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(got.body)
	if got.sig != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("bad signature", got.sig)
	}
	var wb WebhookBody
	if err := json.Unmarshal(got.body, &wb); err != nil || wb.Subject != "subject" || wb.Site.ID != "test" {
		t.Fatalf("%v %+v", err, wb)
	}
}

func TestSMSGatewayTemplate(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, r.Header.Get("Authorization")+" "+string(b))
	}))
	defer srv.Close()
	cfg := parse(t, `
notifications:
  channels:
    - id: sms
      type: sms
      sms:
        url: "`+srv.URL+`/send"
        to: ["+351910000001", "+351910000002"]
        header_secrets: { Authorization: sms_token }
        max_length: 30
`)
	s, err := NewSender(&cfg.Notifications.Channels[0], cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	to, err := s.Send(context.Background(), &Message{Text: `Leak "zone 1" in the cold aisle, act now please`})
	if err != nil || to != "+351910000001, +351910000002" {
		t.Fatal(to, err)
	}
	if len(bodies) != 2 || bodies[0] != `Bearer t0k3n {"to": "+351910000001", "text": "Leak \"zone 1\" in the cold ais…"}` {
		t.Fatalf("%q", bodies)
	}
}

// fakeSMTP is just enough of an SMTP server for net/smtp.
func fakeSMTP(t *testing.T) (string, chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	out := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		rd := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 fake ESMTP")
		var data strings.Builder
		inData := false
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					say("250 queued")
					continue
				}
				data.WriteString(line)
				continue
			}
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-fake")
				say("250 8BITMIME")
			case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"):
				say("250 ok")
			case cmd == "DATA":
				inData = true
				say("354 go ahead")
			case cmd == "QUIT":
				say("221 bye")
				out <- data.String()
				return
			default:
				say("502 not implemented")
			}
		}
	}()
	return ln.Addr().String(), out
}

func TestEmail(t *testing.T) {
	addr, got := fakeSMTP(t)
	cfg := parse(t, `
notifications:
  channels:
    - id: mail
      type: email
      email: { server: "`+addr+`", security: none, from: "dc-ems <ems@example.com>", to: [ops@example.com] }
`)
	s, err := NewSender(&cfg.Notifications.Channels[0], cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := &Message{Time: time.Now(), Subject: "[Test site] CRITICAL alarm: Zone 1 água", Body: "Line one\nLine two\n"}
	to, err := s.Send(context.Background(), m)
	if err != nil || to != "ops@example.com" {
		t.Fatal(to, err)
	}
	mail := <-got
	if !strings.Contains(mail, "Subject: =?utf-8?q?") || !strings.Contains(mail, "Line one\r\nLine two") || !strings.Contains(mail, "Auto-Submitted: auto-generated") {
		t.Fatal(mail)
	}
}

func TestEmailAttachment(t *testing.T) {
	addr, got := fakeSMTP(t)
	cfg := parse(t, `
notifications:
  channels:
    - id: mail
      type: email
      email: { server: "`+addr+`", security: none, from: "dc-ems <ems@example.com>", to: [ops@example.com] }
`)
	s, err := NewSender(&cfg.Notifications.Channels[0], cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	pdf := []byte("%PDF-1.4\n" + strings.Repeat("x", 200) + "\n%%EOF\n")
	m := &Message{Time: time.Now(), Subject: "[Test site] site report, November 2026", Body: "Attached.\n",
		Attachments: []Attachment{{Name: "test-monthly-2026-11.pdf", Type: "application/pdf", Data: pdf}}}
	if _, err := s.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	raw := <-got
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/mixed" {
		t.Fatalf("content type %q %v", msg.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	text, err := mr.NextPart()
	if err != nil || !strings.HasPrefix(text.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("text part %v %v", text, err)
	}
	att, err := mr.NextPart()
	if err != nil || att.FileName() != "test-monthly-2026-11.pdf" {
		t.Fatalf("attachment %v %v", att, err)
	}
	data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, att))
	if err != nil || !bytes.Equal(data, pdf) {
		t.Fatalf("attachment data %q %v", data, err)
	}
}

func TestPlainSMTPIsRefusedForRemoteServers(t *testing.T) {
	_, err := config.Parse([]byte(baseYAML+`
notifications:
  channels:
    - id: mail
      type: email
      email: { server: "mail.example.com:25", security: none, from: "ems@example.com", to: [ops@example.com] }
`), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "only accepted for a mail server on this host") {
		t.Fatal(err)
	}
}
