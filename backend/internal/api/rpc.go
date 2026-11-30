package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/historian"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// JSON-RPC 2.0 error codes. The -320xx codes mirror HTTP statuses.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternal       = -32603
	rpcUnauthorized   = -32001
	rpcForbidden      = -32003
	rpcNotFound       = -32004
	rpcConflict       = -32009
	rpcThrottled      = -32029
)

type rpcCall struct {
	ctx    context.Context
	sess   *auth.Session
	remote string
	params json.RawMessage
}

func (c rpcCall) bind(v any) error {
	if len(c.params) == 0 || string(c.params) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(c.params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBadRequest("params: " + err.Error())
	}
	return nil
}

type rpcMethod struct {
	min auth.Role
	fn  func(c rpcCall) (any, error)
}

type rangeParams struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Limit int    `json:"limit"`
}

func (p rangeParams) times(defFrom time.Duration) (time.Time, time.Time, error) {
	to, err := parseTime(p.To, time.Now())
	if err != nil {
		return time.Time{}, time.Time{}, invalid("to: %v", err)
	}
	def := time.Time{}
	if defFrom > 0 {
		def = to.Add(-defFrom)
	}
	from, err := parseTime(p.From, def)
	if err != nil {
		return time.Time{}, time.Time{}, invalid("from: %v", err)
	}
	return from, to, nil
}

func (srv *Server) rpcMethods() map[string]rpcMethod {
	v, op := auth.RoleViewer, auth.RoleOperator
	return map[string]rpcMethod{
		"auth.me": {v, func(c rpcCall) (any, error) {
			return meResponse{User: c.sess.User, CSRFToken: c.sess.CSRF, ExpiresAt: c.sess.ExpiresAt}, nil
		}},
		"site.get": {v, func(rpcCall) (any, error) { return srv.siteInfo(), nil }},
		"notifications.status": {v, func(rpcCall) (any, error) {
			return NotificationStatus{Channels: srv.s.Notifications.Channels(), Policies: srv.s.Notifications.Policies(),
				Pending: srv.s.Notifications.Pending(), Schedules: srv.s.Schedules.Status(time.Now())}, nil
		}},
		"notifications.test": {auth.RoleAdmin, func(c rpcCall) (any, error) {
			var p struct {
				Channel string `json:"channel"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			return srv.s.Notifications.Test(c.ctx, p.Channel, c.sess.User.Username)
		}},
		"audit.head":   {v, func(rpcCall) (any, error) { return srv.s.Journal.Head(), nil }},
		"audit.verify": {auth.RoleMaintenance, func(c rpcCall) (any, error) { return srv.s.Journal.Verify(c.ctx) }},
		"timers.list": {v, func(rpcCall) (any, error) {
			if srv.s.Timers == nil {
				return []any{}, nil
			}
			return srv.s.Timers.List(), nil
		}},
		"devices.list": {v, func(rpcCall) (any, error) { return srv.s.Collector.Health(), nil }},
		"energy.query": {v, func(c rpcCall) (any, error) {
			var p energyParams
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			return srv.energyQuery(c.ctx, p)
		}},
		"tariffs.get": {v, func(c rpcCall) (any, error) {
			var p rangeParams
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			return srv.tariffsInfo(p.From, p.To)
		}},
		"circuits.list":   {v, func(rpcCall) (any, error) { return srv.s.Circuits.List(), nil }},
		"floorplans.list": {v, func(rpcCall) (any, error) { return srv.floorPlans(), nil }},
		"reports.list": {v, func(c rpcCall) (any, error) {
			files, err := srv.s.Reports.Archive()
			if err != nil {
				return nil, err
			}
			return map[string]any{"schedules": srv.s.Reports.Schedules(c.ctx), "archive": files}, nil
		}},
		"plans.list": {v, func(rpcCall) (any, error) {
			if srv.s.Plans == nil {
				return []any{}, nil
			}
			return srv.s.Plans.List(), nil
		}},
		"energy.meters": {v, func(rpcCall) (any, error) {
			if srv.s.Energy == nil {
				return []any{}, nil
			}
			return srv.s.Energy.Meters(), nil
		}},
		"points.get": {v, func(c rpcCall) (any, error) {
			var p struct {
				Keys   []string `json:"keys"`
				Device string   `json:"device"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			ver, all := srv.s.Hub.Snapshot()
			switch {
			case len(p.Keys) > 0:
				ks := make([]model.PointKey, len(p.Keys))
				for i, k := range p.Keys {
					ks[i] = model.PointKey(k)
				}
				all = srv.s.Hub.Select(ks)
			case p.Device != "":
				all = srv.devicePoints(p.Device)
			}
			return map[string]any{"version": ver, "points": all}, nil
		}},
		"history.query": {v, func(c rpcCall) (any, error) {
			var p struct {
				Points []string `json:"points"`
				From   string   `json:"from"`
				To     string   `json:"to"`
				Step   string   `json:"step"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			q := historian.Query{}
			for _, k := range p.Points {
				pk, err := model.ParseKey(k)
				if err != nil {
					return nil, invalid("%v", err)
				}
				q.Keys = append(q.Keys, pk)
			}
			if len(q.Keys) == 0 || len(q.Keys) > 50 {
				return nil, invalid("give 1-50 points")
			}
			var err error
			if q.From, q.To, err = (rangeParams{From: p.From, To: p.To}).times(time.Hour); err != nil {
				return nil, err
			}
			if p.Step != "" {
				if q.Step, err = config.ParseDuration(p.Step); err != nil {
					return nil, invalid("step: %v", err)
				}
			}
			return srv.s.Historian.Query(c.ctx, q)
		}},
		"alarms.list": {v, func(rpcCall) (any, error) {
			return map[string]any{"version": srv.s.Alarms.Version(), "alarms": srv.s.Alarms.List()}, nil
		}},
		"alarms.history": {v, func(c rpcCall) (any, error) {
			var p struct {
				rangeParams
				Severity string `json:"severity"`
				Point    string `json:"point"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			from, to, err := p.times(7 * 24 * time.Hour)
			if err != nil {
				return nil, err
			}
			return srv.s.Alarms.History(c.ctx, alarm.HistoryFilter{From: from, To: to, Severity: alarm.Severity(p.Severity), Point: p.Point, Limit: p.Limit})
		}},
		"alarms.ack": {op, func(c rpcCall) (any, error) {
			var p struct {
				Key     string `json:"key"`
				Comment string `json:"comment"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			return srv.s.Alarms.Acknowledge(p.Key, c.sess.User.Username, p.Comment)
		}},
		"alarms.shelve": {op, func(c rpcCall) (any, error) {
			var p struct {
				Key     string `json:"key"`
				Minutes int    `json:"minutes"`
				Reason  string `json:"reason"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			a, err := srv.s.Alarms.Shelve(p.Key, c.sess.User.Username, p.Reason, time.Duration(p.Minutes)*time.Minute)
			if err != nil && err.Error() == "give a reason for shelving" {
				return nil, invalid("%v", err)
			}
			return a, err
		}},
		"alarms.unshelve": {op, func(c rpcCall) (any, error) {
			var p struct {
				Key string `json:"key"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			return srv.s.Alarms.Unshelve(p.Key, c.sess.User.Username)
		}},
		"events.list": {v, func(c rpcCall) (any, error) {
			var p struct {
				rangeParams
				Kinds  []string `json:"kinds"`
				Source string   `json:"source"`
				Before int64    `json:"before"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			from, to, err := p.times(0)
			if err != nil {
				return nil, err
			}
			return srv.s.Journal.List(c.ctx, journal.Filter{From: from, To: to, Kinds: p.Kinds, Source: p.Source, Limit: p.Limit, Before: p.Before})
		}},
		"commands.list": {v, func(c rpcCall) (any, error) {
			var p struct {
				rangeParams
				Target string `json:"target"`
				Before int64  `json:"before"`
			}
			if err := c.bind(&p); err != nil {
				return nil, err
			}
			from, to, err := p.times(0)
			if err != nil {
				return nil, err
			}
			return srv.s.Commands.List(c.ctx, command.Filter{From: from, To: to, Target: p.Target, Limit: p.Limit, Before: p.Before})
		}},
		"commands.execute": {op, func(c rpcCall) (any, error) {
			var req command.Request
			if err := c.bind(&req); err != nil {
				return nil, err
			}
			return srv.s.Commands.Execute(c.ctx, c.sess, c.remote, req)
		}},
		"dc.get": {v, func(rpcCall) (any, error) {
			if srv.s.DC == nil {
				return nil, errNotFound("the DC microgrid module is not configured")
			}
			return srv.s.DC.View(), nil
		}},
		"env.get": {v, func(rpcCall) (any, error) {
			if srv.s.Env == nil {
				return nil, errNotFound("the environment module is not configured")
			}
			return srv.s.Env.View(), nil
		}},
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func rpcErrorOf(err error) *rpcError {
	he := asHTTP(err)
	code := rpcInternal
	switch he.status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		code = rpcInvalidParams
	case http.StatusUnauthorized:
		code = rpcUnauthorized
	case http.StatusForbidden:
		code = rpcForbidden
	case http.StatusNotFound:
		code = rpcNotFound
	case http.StatusConflict:
		code = rpcConflict
	case http.StatusTooManyRequests:
		code = rpcThrottled
	}
	return &rpcError{Code: code, Message: he.detail, Data: map[string]any{"title": he.title, "status": he.status}}
}

// respond builds a response object.
func respond(id json.RawMessage, result any, e *rpcError) map[string]any {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	m := map[string]any{"jsonrpc": "2.0", "id": id}
	if e != nil {
		m["error"] = e
	} else {
		m["result"] = result
	}
	return m
}

// dispatch runs one request. It returns nil for a notification.
func (srv *Server) dispatch(ctx context.Context, sess *auth.Session, remote string, raw json.RawMessage) any {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		return respond(req.ID, nil, &rpcError{Code: rpcInvalidRequest, Message: "not a JSON-RPC 2.0 request"})
	}
	m, ok := srv.rpc[req.Method]
	var result any
	var e *rpcError
	switch {
	case !ok:
		e = &rpcError{Code: rpcMethodNotFound, Message: "no method " + req.Method}
	case !sess.User.Role.AtLeast(m.min):
		e = &rpcError{Code: rpcForbidden, Message: "this needs the " + string(m.min) + " role or higher"}
	default:
		r, err := m.fn(rpcCall{ctx: ctx, sess: sess, remote: remote, params: req.Params})
		if err != nil {
			e = rpcErrorOf(err)
			if e.Code == rpcInternal {
				srv.log.Error("rpc failed", "method", req.Method, "err", err)
			}
		} else {
			result = r
		}
	}
	if len(req.ID) == 0 {
		return nil
	}
	return respond(req.ID, result, e)
}

// handleRPC handles a request or a batch.
func (srv *Server) handleRPC(ctx context.Context, sess *auth.Session, remote string, body []byte) any {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return respond(nil, nil, &rpcError{Code: rpcInvalidRequest, Message: "empty request"})
	}
	if body[0] != '[' {
		if !json.Valid(body) {
			return respond(nil, nil, &rpcError{Code: rpcParseError, Message: "not valid JSON"})
		}
		return srv.dispatch(ctx, sess, remote, body)
	}
	var batch []json.RawMessage
	if err := json.Unmarshal(body, &batch); err != nil {
		return respond(nil, nil, &rpcError{Code: rpcParseError, Message: "not valid JSON"})
	}
	if len(batch) == 0 || len(batch) > 50 {
		return respond(nil, nil, &rpcError{Code: rpcInvalidRequest, Message: "a batch holds 1-50 requests"})
	}
	out := []any{}
	for _, raw := range batch {
		if r := srv.dispatch(ctx, sess, remote, raw); r != nil {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (srv *Server) rpcHTTP(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	res := srv.handleRPC(r.Context(), sessionOf(r), remoteIP(r), body)
	if res == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return writeJSON(w, http.StatusOK, res)
}
