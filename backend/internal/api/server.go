// Package api serves the HTTPS interface of dc-ems: the REST API under
// /api/v1, JSON-RPC 2.0 at /api/v1/rpc, live data over the WebSocket at
// /api/v1/ws, /health, /metrics, and the built web applications.
//
// Every API route except login, /health and /metrics needs a session.
// Requests that change anything must also carry the session's CSRF token in
// the X-CSRF-Token header and, from browsers, an allowed Origin. Errors are
// RFC 7807 problem documents ({"title", "status", "detail"}).
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/circuit"
	"github.com/sampaio96/modsecur-ems/backend/internal/collector"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/dcgrid"
	"github.com/sampaio96/modsecur-ems/backend/internal/energy"
	"github.com/sampaio96/modsecur-ems/backend/internal/envmon"
	"github.com/sampaio96/modsecur-ems/backend/internal/historian"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
	"github.com/sampaio96/modsecur-ems/backend/internal/plan"
	"github.com/sampaio96/modsecur-ems/backend/internal/report"
	"github.com/sampaio96/modsecur-ems/backend/internal/schedule"
	"github.com/sampaio96/modsecur-ems/backend/internal/selfmon"
	"github.com/sampaio96/modsecur-ems/backend/internal/snmp"
	"github.com/sampaio96/modsecur-ems/backend/internal/sntp"
	"github.com/sampaio96/modsecur-ems/backend/internal/tariff"
	"github.com/sampaio96/modsecur-ems/backend/internal/timer"
)

// CookieName is the session cookie.
const CookieName = "dcems_session"

// Services are what the API serves.
type Services struct {
	Config    *config.Config
	DB        *db.DB
	Hub       *hub.Hub
	Collector *collector.Collector
	Historian *historian.Historian
	Journal   *journal.Journal
	Alarms    *alarm.Engine
	Auth      *auth.Service
	Commands  *command.Service
	DC        *dcgrid.Module // nil without the dcgrid module
	Env       *envmon.Module // nil without the envmon module
	Metrics   *metrics.Registry
	Events    *EventFanout
	Version   string
	Started   time.Time
	// TLS is true when the server terminates TLS itself.
	TLS bool

	Notifications   *notification.Dispatcher
	NotificationLog *notification.Store
	Schedules       *schedule.AlarmSchedules
	SelfMon         *selfmon.Monitor
	SNMPAgent       *snmp.Agent    // nil without snmp.agent
	Traps           *snmp.Receiver // nil without snmp.traps
	SNTPServer      *sntp.Server   // nil without sntp.server
	ClockMonitor    *sntp.Monitor  // nil without sntp.monitor
	Timers          *timer.Service
	Energy          *energy.Service
	Tariffs         *tariff.Service // nil without tariffs
	Plans           *plan.Service
	Circuits        *circuit.Service
	Reports         *report.Service
}

// Server is the HTTP handler.
type Server struct {
	s       *Services
	log     *slog.Logger
	mux     *http.ServeMux
	origins map[string]bool
	nets    []*net.IPNet
	rpc     map[string]rpcMethod
	reqs    metrics.Vec
	wsConns atomic.Int64
}

// New builds the handler.
func New(s *Services, log *slog.Logger) *Server {
	srv := &Server{s: s, log: log, mux: http.NewServeMux(), origins: map[string]bool{},
		reqs: s.Metrics.CounterVec("dcems_http_requests_total", "HTTP requests by status class.", "code")}
	for _, o := range s.Config.Server.TrustedOrigins {
		srv.origins[strings.TrimRight(o, "/")] = true
	}
	for _, n := range s.Config.Server.MetricsAllow {
		if _, ipn, err := net.ParseCIDR(n); err == nil {
			srv.nets = append(srv.nets, ipn)
		}
	}
	s.Metrics.GaugeFunc("dcems_ws_clients", "Open WebSocket connections.", func() float64 { return float64(srv.wsConns.Load()) })
	srv.routes()
	srv.rpc = srv.rpcMethods()
	return srv
}

// Handler returns the root handler with the middleware applied.
func (srv *Server) Handler() http.Handler {
	return srv.recoverer(srv.logRequests(srv.secure(srv.mux)))
}

type ctxKey int

const sessionKey ctxKey = 1

func sessionOf(r *http.Request) *auth.Session {
	s, _ := r.Context().Value(sessionKey).(*auth.Session)
	return s
}

// handler is an API handler that returns an error to report.
type handler func(w http.ResponseWriter, r *http.Request) error

// route registers an API route. min is the lowest role allowed; "" means
// no session needed.
func (srv *Server) route(pattern string, min auth.Role, h handler) {
	srv.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if isUnsafe(r.Method) && !srv.originAllowed(r) {
			srv.fail(w, r, errForbidden("the request comes from an origin that is not allowed"))
			return
		}
		if min != "" {
			sess, err := srv.authenticate(r)
			if err != nil {
				srv.fail(w, r, err)
				return
			}
			if !sess.User.Role.AtLeast(min) {
				srv.fail(w, r, errForbidden(fmt.Sprintf("this needs the %s role or higher", min)))
				return
			}
			if isUnsafe(r.Method) && !csrfOK(r, sess) {
				srv.fail(w, r, errForbidden("missing or wrong X-CSRF-Token header"))
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), sessionKey, sess))
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := h(w, r); err != nil {
			srv.fail(w, r, err)
		}
	})
}

func isUnsafe(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func csrfOK(r *http.Request, sess *auth.Session) bool {
	got := r.Header.Get("X-CSRF-Token")
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) == 1
}

func (srv *Server) authenticate(r *http.Request) (*auth.Session, error) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return nil, errUnauthorized(auth.ErrNoSession.Error())
	}
	sess, err := srv.s.Auth.Authenticate(r.Context(), c.Value)
	if errors.Is(err, auth.ErrNoSession) {
		return nil, errUnauthorized(err.Error())
	}
	return sess, err
}

// originAllowed checks the Origin header of browser requests: the server's
// own origin and the trusted origins pass. Requests without Origin come
// from programs, not browsers, and pass; they still need the session and
// the CSRF token.
func (srv *Server) originAllowed(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	if srv.origins[o] {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// httpError is an error with an HTTP status.
type httpError struct {
	status int
	title  string
	detail string
	retry  time.Duration
}

func (e *httpError) Error() string { return e.title + ": " + e.detail }

func errBadRequest(detail string) error {
	return &httpError{http.StatusBadRequest, "Bad request", detail, 0}
}
func errUnauthorized(detail string) error {
	return &httpError{http.StatusUnauthorized, "Not logged in", detail, 0}
}
func errForbidden(detail string) error {
	return &httpError{http.StatusForbidden, "Forbidden", detail, 0}
}
func errNotFound(detail string) error { return &httpError{http.StatusNotFound, "Not found", detail, 0} }
func errConflict(detail string) error { return &httpError{http.StatusConflict, "Conflict", detail, 0} }

// asHTTP maps errors to statuses.
func asHTTP(err error) *httpError {
	var he *httpError
	if errors.As(err, &he) {
		return he
	}
	var th *auth.ThrottledError
	var le *circuit.LimitError
	var mbe *http.MaxBytesError
	var ve *validationError
	switch {
	case errors.As(err, &th):
		return &httpError{http.StatusTooManyRequests, "Too many attempts", err.Error(), th.RetryAfter}
	case errors.Is(err, auth.ErrBadCredentials):
		return &httpError{http.StatusUnauthorized, "Login failed", err.Error(), 0}
	case errors.Is(err, auth.ErrNotFound), errors.Is(err, alarm.ErrNoAlarm), errors.Is(err, notification.ErrNoChannel):
		return &httpError{http.StatusNotFound, "Not found", err.Error(), 0}
	case errors.Is(err, auth.ErrExists), errors.Is(err, auth.ErrLastAdmin), errors.Is(err, alarm.ErrNotUnacked):
		return &httpError{http.StatusConflict, "Conflict", err.Error(), 0}
	case errors.Is(err, auth.ErrWeakPassword), errors.As(err, &ve), errors.As(err, &le), errors.Is(err, alarm.ErrBadDuration), errors.Is(err, historian.ErrRange),
		errors.Is(err, energy.ErrQuery):
		return &httpError{http.StatusUnprocessableEntity, "Invalid value", err.Error(), 0}
	case errors.As(err, &mbe):
		return &httpError{http.StatusRequestEntityTooLarge, "Request too large", err.Error(), 0}
	}
	return &httpError{http.StatusInternalServerError, "Internal error", "the server failed; the error is in its log", 0}
}

// validationError is a 422 from a handler.
type validationError struct{ msg string }

func (e *validationError) Error() string { return e.msg }

func invalid(format string, args ...any) error { return &validationError{fmt.Sprintf(format, args...)} }

func (srv *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	he := asHTTP(err)
	if he.status >= 500 {
		srv.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	if he.retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(he.retry.Seconds())+1))
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(he.status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": he.title, "status": he.status, "detail": he.detail})
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// decode reads a JSON body strictly.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		if errors.Is(err, io.EOF) {
			return errBadRequest("the request needs a JSON body")
		}
		return errBadRequest("the body is not valid JSON for this request: " + err.Error())
	}
	return nil
}

// secure sets the security headers.
func (srv *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if srv.s.TLS {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/health" || r.URL.Path == "/metrics" {
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		} else {
			h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; "+
				"font-src 'self' data:; script-src 'self'; connect-src 'self'; media-src 'self' blob:; "+
				"frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController and the WebSocket upgrade reach the
// underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (srv *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		srv.reqs.With(strconv.Itoa(sw.status/100) + "xx").Inc()
		level := slog.LevelInfo
		if r.URL.Path == "/health" || r.URL.Path == "/metrics" || !strings.HasPrefix(r.URL.Path, "/api/") {
			level = slog.LevelDebug
		}
		if sw.status >= 500 {
			level = slog.LevelWarn
		}
		srv.log.Log(r.Context(), level, "http", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"ms", time.Since(start).Milliseconds(), "bytes", sw.bytes, "remote", remoteIP(r))
	})
}

func (srv *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				srv.log.Error("panic", "path", r.URL.Path, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// sessionCookie returns the session cookie for a token.
func (srv *Server) sessionCookie(token string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: srv.s.TLS, SameSite: http.SameSiteStrictMode}
}
