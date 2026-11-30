package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// The WebSocket protocol.
//
// On connect the server sends "hello" and a full "snapshot". Then it sends
// "delta" messages with the points that changed, at most ten per second,
// "alarms" when the alarm list changes, "devices" when a device's
// communication changes, "dc" when a DC point changed (at most once a
// second), and "event" for each journal entry. Clients may send JSON-RPC
// 2.0 requests over the same socket and get responses in order of
// completion. The server closes with code 4401 when the session ends.

const (
	deltaEvery   = 100 * time.Millisecond
	dcEvery      = time.Second
	sessionCheck = 30 * time.Second
	pingEvery    = 30 * time.Second
	writeTimeout = 10 * time.Second
)

// EventFanout delivers journal events to live clients.
type EventFanout struct {
	mu   sync.Mutex
	subs map[chan journal.Event]struct{}
}

// Publish delivers an event without blocking; a slow client misses it.
func (f *EventFanout) Publish(e journal.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.subs {
		select {
		case c <- e:
		default:
		}
	}
}

// Subscribe returns a channel of events and a function ending it.
func (f *EventFanout) Subscribe() (<-chan journal.Event, func()) {
	c := make(chan journal.Event, 64)
	f.mu.Lock()
	if f.subs == nil {
		f.subs = map[chan journal.Event]struct{}{}
	}
	f.subs[c] = struct{}{}
	f.mu.Unlock()
	return c, func() {
		f.mu.Lock()
		delete(f.subs, c)
		f.mu.Unlock()
	}
}

func (srv *Server) ws(w http.ResponseWriter, r *http.Request) {
	if !srv.originAllowed(r) {
		srv.fail(w, r, errForbidden("the WebSocket comes from an origin that is not allowed"))
		return
	}
	sess, err := srv.authenticate(r)
	if err != nil {
		srv.fail(w, r, err)
		return
	}
	cookie, _ := r.Cookie(CookieName)
	// The origin was checked above, against the trusted origins too.
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	srv.wsConns.Add(1)
	defer srv.wsConns.Add(-1)
	c.SetReadLimit(256 << 10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan any, 32)
	send := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		wctx, wcancel := context.WithTimeout(ctx, writeTimeout)
		defer wcancel()
		return c.Write(wctx, websocket.MessageText, b)
	}

	// Reader: JSON-RPC requests, each in its own goroutine, at most four
	// at a time.
	sem := make(chan struct{}, 4)
	remote := remoteIP(r)
	go func() {
		defer cancel()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var probe struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &probe) == nil && probe.Type == "ping" {
				select {
				case out <- map[string]any{"type": "pong"}:
				default:
				}
				continue
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			go func() {
				defer func() { <-sem }()
				if res := srv.handleRPC(ctx, sess, remote, data); res != nil {
					select {
					case out <- res:
					case <-ctx.Done():
					}
				}
			}()
		}
	}()

	hubCh, unsubHub := srv.s.Hub.Subscribe()
	defer unsubHub()
	alarmCh, unsubAlarms := srv.s.Alarms.Subscribe()
	defer unsubAlarms()
	devCh, unsubDev := srv.s.Collector.Subscribe()
	defer unsubDev()
	evCh, unsubEv := srv.s.Events.Subscribe()
	defer unsubEv()

	var dcKeys map[model.PointKey]bool
	if srv.s.DC != nil {
		dcKeys = map[model.PointKey]bool{}
		for _, k := range srv.s.DC.Watched() {
			dcKeys[k] = true
		}
	}

	if err := send(map[string]any{"type": "hello", "version": srv.s.Version, "serverTime": time.Now().UTC(), "user": sess.User}); err != nil {
		return
	}
	seq, points := srv.s.Hub.Snapshot()
	snap := map[string]any{"type": "snapshot", "seq": seq, "points": points,
		"alarms":  map[string]any{"version": srv.s.Alarms.Version(), "alarms": srv.s.Alarms.List()},
		"devices": srv.s.Collector.Health()}
	if srv.s.DC != nil {
		snap["dc"] = srv.s.DC.View()
	}
	if err := send(snap); err != nil {
		return
	}

	var lastDelta, lastDC time.Time
	dcDirty := false
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	timerSet := false
	checks := time.NewTicker(sessionCheck)
	defer checks.Stop()
	pings := time.NewTicker(pingEvery)
	defer pings.Stop()

	flush := func() error {
		var changed []model.PointState
		seq, changed = srv.s.Hub.ChangesSince(seq)
		if len(changed) > 0 {
			lastDelta = time.Now()
			if err := send(map[string]any{"type": "delta", "seq": seq, "points": changed}); err != nil {
				return err
			}
			for _, p := range changed {
				if dcKeys[p.Key] {
					dcDirty = true
					break
				}
			}
		}
		if dcDirty && time.Since(lastDC) >= dcEvery {
			dcDirty, lastDC = false, time.Now()
			return send(map[string]any{"type": "dc", "dc": srv.s.DC.View()})
		}
		return nil
	}

	for {
		var err error
		select {
		case <-ctx.Done():
			c.Close(websocket.StatusNormalClosure, "")
			return
		case <-hubCh:
			if wait := deltaEvery - time.Since(lastDelta); wait > 0 {
				if !timerSet {
					timer.Reset(wait)
					timerSet = true
				}
				continue
			}
			err = flush()
		case <-timer.C:
			timerSet = false
			err = flush()
			if err == nil && dcDirty && !timerSet {
				timer.Reset(dcEvery)
				timerSet = true
			}
		case <-alarmCh:
			err = send(map[string]any{"type": "alarms", "version": srv.s.Alarms.Version(), "alarms": srv.s.Alarms.List()})
		case <-devCh:
			err = send(map[string]any{"type": "devices", "devices": srv.s.Collector.Health()})
		case e := <-evCh:
			err = send(map[string]any{"type": "event", "event": e})
		case m := <-out:
			err = send(m)
		case <-checks.C:
			if _, aerr := srv.s.Auth.Authenticate(ctx, cookie.Value); aerr != nil {
				c.Close(websocket.StatusCode(4401), "session ended")
				return
			}
		case <-pings.C:
			pctx, pcancel := context.WithTimeout(ctx, writeTimeout)
			err = c.Ping(pctx)
			pcancel()
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				c.Close(websocket.StatusGoingAway, "write failed")
			}
			return
		}
	}
}
