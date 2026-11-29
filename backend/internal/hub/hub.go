// Package hub keeps the live value of every point and tells interested
// parties when values change.
//
// Two kinds of consumers exist. Listeners (the historian, the alarm engine,
// the DC and environment modules) receive every published batch, in order.
// Subscribers (WebSocket clients, the MQTT bridge) only learn that something
// changed and then ask for the changes since the version they last saw, so a
// slow client never holds up the publishers and never builds up a backlog.
package hub

import (
	"slices"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Listener receives every published batch. It runs in the publisher's
// goroutine and must not block.
type Listener func(batch []model.Sample)

type entry struct {
	state   model.PointState
	version uint64
	// sampled is when the value was last refreshed, even if unchanged.
	sampled time.Time
}

// Hub is safe for concurrent use.
type Hub struct {
	mu        sync.RWMutex
	points    map[model.PointKey]*entry
	meta      map[model.PointKey]model.PointMeta
	version   uint64
	subs      map[chan struct{}]struct{}
	listeners []Listener
}

// New returns an empty hub.
func New() *Hub {
	return &Hub{
		points: map[model.PointKey]*entry{},
		meta:   map[model.PointKey]model.PointMeta{},
		subs:   map[chan struct{}]struct{}{},
	}
}

// Describe registers point metadata.
func (h *Hub) Describe(metas ...model.PointMeta) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range metas {
		h.meta[m.Key] = m
		if e, ok := h.points[m.Key]; ok && e.state.Unit != m.Unit {
			e.state.Unit = m.Unit
			h.version++
			e.version = h.version
		}
	}
}

// Meta returns the metadata of a point.
func (h *Hub) Meta(k model.PointKey) (model.PointMeta, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	m, ok := h.meta[k]
	return m, ok
}

// AllMeta returns the metadata of every described point, sorted by key.
func (h *Hub) AllMeta() []model.PointMeta {
	h.mu.RLock()
	out := make([]model.PointMeta, 0, len(h.meta))
	for _, m := range h.meta {
		out = append(out, m)
	}
	h.mu.RUnlock()
	slices.SortFunc(out, func(a, b model.PointMeta) int { return cmpKey(a.Key, b.Key) })
	return out
}

// OnPublish registers a listener. Register listeners before publishing
// starts.
func (h *Hub) OnPublish(l Listener) {
	h.mu.Lock()
	h.listeners = append(h.listeners, l)
	h.mu.Unlock()
}

// Publish stores a batch of samples and passes it to the listeners. A point
// gets a new version only when its value or quality changes.
func (h *Hub) Publish(batch []model.Sample) {
	if len(batch) == 0 {
		return
	}
	h.mu.Lock()
	changed := false
	for _, s := range batch {
		e, ok := h.points[s.Key]
		if !ok {
			e = &entry{state: model.PointState{Key: s.Key, Unit: h.meta[s.Key].Unit}}
			h.points[s.Key] = e
		}
		e.sampled = s.Time
		ts := model.UnixMilli(s.Time)
		if ok && e.state.Value.Equal(s.Value) && e.state.Quality == s.Quality {
			e.state.TS = ts
			continue
		}
		e.state.Value, e.state.Quality, e.state.TS = s.Value, s.Quality, ts
		h.version++
		e.version = h.version
		changed = true
	}
	listeners := h.listeners
	if changed {
		h.notifyLocked()
	}
	h.mu.Unlock()
	for _, l := range listeners {
		l(batch)
	}
}

func (h *Hub) notifyLocked() {
	for c := range h.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// SweepStale marks good and simulated values stale when they have not been
// refreshed for longer than staleAfter returns for their device. It returns
// the keys that turned stale.
func (h *Hub) SweepStale(now time.Time, staleAfter func(device string) time.Duration) []model.PointKey {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []model.PointKey
	for k, e := range h.points {
		if !e.state.Quality.Usable() {
			continue
		}
		limit := staleAfter(k.Device())
		if limit <= 0 || now.Sub(e.sampled) <= limit {
			continue
		}
		e.state.Quality = model.QualityStale
		h.version++
		e.version = h.version
		out = append(out, k)
	}
	if len(out) > 0 {
		h.notifyLocked()
	}
	return out
}

// Get returns the live state of a point.
func (h *Hub) Get(k model.PointKey) (model.PointState, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	e, ok := h.points[k]
	if !ok {
		return model.PointState{}, false
	}
	return e.state, true
}

// Number returns the numeric value of a point if it exists, has a number
// and has a usable quality.
func (h *Hub) Number(k model.PointKey) (float64, bool) {
	s, ok := h.Get(k)
	if !ok || !s.Quality.Usable() {
		return 0, false
	}
	return s.Value.Float()
}

// Version returns the current version.
func (h *Hub) Version() uint64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.version
}

// Snapshot returns every point and the version it reflects.
func (h *Hub) Snapshot() (uint64, []model.PointState) {
	return h.ChangesSince(0)
}

// ChangesSince returns the points changed after version v, and the current
// version.
func (h *Hub) ChangesSince(v uint64) (uint64, []model.PointState) {
	h.mu.RLock()
	out := make([]model.PointState, 0, 16)
	for _, e := range h.points {
		if e.version > v {
			out = append(out, e.state)
		}
	}
	cur := h.version
	h.mu.RUnlock()
	slices.SortFunc(out, func(a, b model.PointState) int { return cmpKey(a.Key, b.Key) })
	return cur, out
}

// Select returns the live state of the given points, skipping unknown ones.
func (h *Hub) Select(keys []model.PointKey) []model.PointState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]model.PointState, 0, len(keys))
	for _, k := range keys {
		if e, ok := h.points[k]; ok {
			out = append(out, e.state)
		}
	}
	return out
}

// Subscribe returns a channel that receives a signal, coalesced, whenever
// something changes, and a function that ends the subscription.
func (h *Hub) Subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}
}

// Subscribers returns the number of subscribers.
func (h *Hub) Subscribers() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

// Len returns the number of points.
func (h *Hub) Len() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.points)
}

func cmpKey(a, b model.PointKey) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
