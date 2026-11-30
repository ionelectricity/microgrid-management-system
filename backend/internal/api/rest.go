package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/collector"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/historian"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

func (srv *Server) routes() {
	v, op, adm := auth.RoleViewer, auth.RoleOperator, auth.RoleAdmin
	srv.mux.HandleFunc("GET /health", srv.health)
	srv.mux.HandleFunc("GET /metrics", srv.metrics)

	srv.route("POST /api/v1/auth/login", "", srv.login)
	srv.route("POST /api/v1/auth/logout", v, srv.logout)
	srv.route("GET /api/v1/auth/me", v, srv.me)
	srv.route("POST /api/v1/auth/password", v, srv.changePassword)

	srv.route("GET /api/v1/users", adm, srv.listUsers)
	srv.route("POST /api/v1/users", adm, srv.createUser)
	srv.route("PATCH /api/v1/users/{id}", adm, srv.updateUser)
	srv.route("DELETE /api/v1/users/{id}", adm, srv.deleteUser)

	srv.route("GET /api/v1/site", v, srv.site)
	srv.route("GET /api/v1/devices", v, srv.devices)
	srv.route("GET /api/v1/devices/{id}", v, srv.device)
	srv.route("GET /api/v1/points", v, srv.points)
	srv.route("GET /api/v1/history", v, srv.history)
	srv.route("GET /api/v1/history.csv", v, srv.historyCSV)

	srv.route("GET /api/v1/alarms", v, srv.alarms)
	srv.route("GET /api/v1/alarms/history", v, srv.alarmHistory)
	srv.route("GET /api/v1/alarms/rules", v, srv.alarmRules)
	srv.route("POST /api/v1/alarms/{key}/ack", op, srv.ackAlarm)
	srv.route("POST /api/v1/alarms/{key}/shelve", op, srv.shelveAlarm)
	srv.route("POST /api/v1/alarms/{key}/unshelve", op, srv.unshelveAlarm)

	srv.route("GET /api/v1/events", v, srv.events)
	srv.route("GET /api/v1/commands", v, srv.commandLog)
	srv.route("POST /api/v1/commands", op, srv.command)

	srv.route("GET /api/v1/dc", v, srv.dc)
	srv.route("GET /api/v1/env", v, srv.env)
	srv.route("GET /api/v1/energy", v, srv.energyGet)
	srv.route("GET /api/v1/energy.csv", v, srv.energyCSV)
	srv.route("GET /api/v1/energy/meters", v, srv.energyMeters)
	srv.route("GET /api/v1/tariffs", v, srv.tariffs)
	srv.route("GET /api/v1/plans", v, srv.plans)
	srv.route("GET /api/v1/circuits", v, srv.circuits)
	srv.route("GET /api/v1/floorplans", v, srv.listFloorPlans)
	srv.route("GET /api/v1/floorplans/{id}/image", v, srv.floorPlanImage)
	srv.route("GET /api/v1/reports", v, srv.reports)
	srv.route("GET /api/v1/reports/site.pdf", v, srv.sitePDF)
	srv.route("GET /api/v1/reports/archive/{name}", v, srv.archivedReport)
	srv.route("POST /api/v1/reports/{id}/run", auth.RoleMaintenance, srv.runReport)
	srv.route("POST /api/v1/circuits/{id}/limits", op, srv.circuitLimits)

	srv.route("GET /api/v1/notifications", v, srv.notificationLog)
	srv.route("GET /api/v1/notifications/status", v, srv.notificationStatus)
	srv.route("POST /api/v1/notifications/test", adm, srv.notificationTest)
	srv.route("GET /api/v1/schedules", v, srv.schedules)
	srv.route("GET /api/v1/timers", v, srv.timers)
	srv.route("GET /api/v1/audit", v, srv.auditHead)
	srv.route("GET /api/v1/audit/verify", auth.RoleMaintenance, srv.auditVerify)
	srv.route("GET /api/v1/system", v, srv.system)

	srv.route("POST /api/v1/rpc", v, srv.rpcHTTP)
	srv.mux.HandleFunc("GET /api/v1/ws", srv.ws)

	srv.route("/api/", "", func(w http.ResponseWriter, r *http.Request) error {
		return errNotFound(fmt.Sprintf("no route %s %s", r.Method, r.URL.Path))
	})
	srv.static()
}

// --- health and metrics

func (srv *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	counts := map[string]int{}
	simulated := false
	for _, h := range srv.s.Collector.Health() {
		counts[h.Status]++
		simulated = simulated || (h.Simulated && h.Status != collector.StatusDisabled)
	}
	status, code := "ok", http.StatusOK
	if counts[collector.StatusDown]+counts[collector.StatusDegraded]+counts[collector.StatusConnecting] > 0 {
		status = "degraded"
	}
	dbState := "ok"
	if err := srv.s.DB.Ping(ctx); err != nil {
		status, code, dbState = "down", http.StatusServiceUnavailable, "unavailable"
	}
	w.Header().Set("Cache-Control", "no-store")
	_ = writeJSON(w, code, map[string]any{
		"status": status, "version": srv.s.Version, "uptimeSeconds": int(time.Since(srv.s.Started).Seconds()),
		"devices": counts, "database": dbState, "simulated": simulated,
	})
}

func (srv *Server) metrics(w http.ResponseWriter, r *http.Request) {
	ip := net.ParseIP(remoteIP(r))
	allowed := ip != nil && ip.IsLoopback()
	for _, n := range srv.nets {
		allowed = allowed || (ip != nil && n.Contains(ip))
	}
	if !allowed {
		srv.fail(w, r, errForbidden("this address may not read /metrics; add its network to server.metrics_allow"))
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = srv.s.Metrics.WriteTo(w)
}

// --- auth

type meResponse struct {
	User      auth.User `json:"user"`
	CSRFToken string    `json:"csrfToken"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (srv *Server) login(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	token, sess, err := srv.s.Auth.Login(r.Context(), body.Username, body.Password, remoteIP(r), r.UserAgent())
	if err != nil {
		return err
	}
	http.SetCookie(w, srv.sessionCookie(token, int(time.Until(sess.ExpiresAt).Seconds())))
	return writeJSON(w, http.StatusOK, meResponse{User: sess.User, CSRFToken: sess.CSRF, ExpiresAt: sess.ExpiresAt})
}

func (srv *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if err := srv.s.Auth.Logout(r.Context(), sessionOf(r)); err != nil {
		return err
	}
	http.SetCookie(w, srv.sessionCookie("", -1))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (srv *Server) me(w http.ResponseWriter, r *http.Request) error {
	s := sessionOf(r)
	return writeJSON(w, http.StatusOK, meResponse{User: s.User, CSRFToken: s.CSRF, ExpiresAt: s.ExpiresAt})
}

func (srv *Server) changePassword(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	err := srv.s.Auth.ChangePassword(r.Context(), sessionOf(r), body.CurrentPassword, body.NewPassword)
	if errors.Is(err, auth.ErrBadCredentials) {
		return invalid("the current password is wrong")
	}
	if err != nil && !errors.Is(err, auth.ErrWeakPassword) && strings.Contains(err.Error(), "password") {
		return invalid("%v", err)
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- users

func (srv *Server) listUsers(w http.ResponseWriter, r *http.Request) error {
	us, err := srv.s.Auth.Users(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, us)
}

func userError(err error) error {
	if err == nil || errors.Is(err, auth.ErrExists) || errors.Is(err, auth.ErrLastAdmin) || errors.Is(err, auth.ErrNotFound) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "password") || strings.Contains(msg, "role") || strings.Contains(msg, "user name") {
		return invalid("%s", msg)
	}
	return err
}

func (srv *Server) createUser(w http.ResponseWriter, r *http.Request) error {
	var n auth.NewUser
	if err := decode(r, &n); err != nil {
		return err
	}
	u, err := srv.s.Auth.CreateUser(r.Context(), n, sessionOf(r).User.Username)
	if err != nil {
		return userError(err)
	}
	return writeJSON(w, http.StatusCreated, u)
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, errNotFound("no such user")
	}
	return id, nil
}

func (srv *Server) updateUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var up auth.UserUpdate
	if err := decode(r, &up); err != nil {
		return err
	}
	if id == sessionOf(r).User.ID && ((up.Role != nil && *up.Role != sessionOf(r).User.Role) || (up.Disabled != nil && *up.Disabled)) {
		return errConflict("you cannot change your own role or disable yourself")
	}
	u, err := srv.s.Auth.UpdateUser(r.Context(), id, up, sessionOf(r).User.Username)
	if err != nil {
		return userError(err)
	}
	return writeJSON(w, http.StatusOK, u)
}

func (srv *Server) deleteUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if id == sessionOf(r).User.ID {
		return errConflict("you cannot delete yourself")
	}
	if err := srv.s.Auth.DeleteUser(r.Context(), id, sessionOf(r).User.Username); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- site, devices, points

// SiteInfo describes the installation.
type SiteInfo struct {
	Site       config.Site         `json:"site"`
	Version    string              `json:"version"`
	ServerTime time.Time           `json:"serverTime"`
	Modules    map[string]bool     `json:"modules"`
	Simulated  bool                `json:"simulated"`
	Roles      []auth.Role         `json:"roles"`
	Devices    []collector.Health  `json:"devices"`
	Points     []model.PointMeta   `json:"points"`
	AlarmRules []alarm.Rule        `json:"alarmRules"`
	Retention  map[string]string   `json:"retention"`
	Sectors    []map[string]string `json:"sectors,omitempty"`
	// Apps are the web applications this server serves, for links
	// between them.
	Apps []WebApp `json:"apps"`
}

// WebApp is a served web application.
type WebApp struct {
	App  string `json:"app"`
	Path string `json:"path"`
}

func (srv *Server) siteInfo() SiteInfo {
	devs := srv.s.Collector.Health()
	sim := false
	for _, d := range devs {
		sim = sim || (d.Simulated && d.Status != collector.StatusDisabled)
	}
	ret := srv.s.Config.Storage.Retention
	info := SiteInfo{
		Site: srv.s.Config.Site, Version: srv.s.Version, ServerTime: time.Now().UTC(),
		Modules: map[string]bool{"dcgrid": srv.s.DC != nil, "envmon": srv.s.Env != nil,
			"notifications": srv.s.Config.Notifications != nil && len(srv.s.Config.Notifications.Channels) > 0,
			"snmpAgent":     srv.s.SNMPAgent != nil, "snmpTraps": srv.s.Traps != nil,
			"sntpServer": srv.s.SNTPServer != nil, "sntpMonitor": srv.s.ClockMonitor != nil,
			"timers": len(srv.s.Config.Timers) > 0, "alarmSchedules": len(srv.s.Config.AlarmSchedules) > 0},
		Simulated: sim, Roles: auth.Roles, Devices: devs, Points: srv.s.Hub.AllMeta(), AlarmRules: srv.s.Alarms.Rules(),
		Retention: map[string]string{"raw": ret.Raw.String(), "minute": ret.Minute.String(), "events": ret.Events.String()},
		Apps:      []WebApp{},
	}
	for _, m := range srv.s.Config.Server.Web {
		info.Apps = append(info.Apps, WebApp{App: m.AppName(), Path: m.Path})
	}
	if srv.s.Config.DCGrid != nil {
		for _, s := range srv.s.Config.DCGrid.Sectors {
			info.Sectors = append(info.Sectors, map[string]string{"id": s.ID, "name": s.Name, "device": s.Device})
		}
	}
	return info
}

func (srv *Server) site(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, srv.siteInfo())
}

func (srv *Server) devices(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, srv.s.Collector.Health())
}

func (srv *Server) device(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	h, ok := srv.s.Collector.DeviceHealth(id)
	if !ok {
		return errNotFound("no device " + id)
	}
	return writeJSON(w, http.StatusOK, map[string]any{"device": h, "points": srv.devicePoints(id)})
}

func (srv *Server) devicePoints(id string) []model.PointState {
	_, all := srv.s.Hub.Snapshot()
	out := []model.PointState{}
	for _, p := range all {
		if p.Key.Device() == id {
			out = append(out, p)
		}
	}
	return out
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (srv *Server) points(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	ver, all := srv.s.Hub.Snapshot()
	if keys := splitList(q.Get("keys")); len(keys) > 0 {
		pk := make([]model.PointKey, len(keys))
		for i, k := range keys {
			pk[i] = model.PointKey(k)
		}
		all = srv.s.Hub.Select(pk)
	} else if d := q.Get("device"); d != "" {
		all = srv.devicePoints(d)
	}
	return writeJSON(w, http.StatusOK, map[string]any{"version": ver, "points": all})
}

// --- history

// parseTime reads RFC 3339, Unix milliseconds, or an offset from now such
// as -15m or -7d.
func parseTime(s string, def time.Time) (time.Time, error) {
	if s == "" {
		return def, nil
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		d, err := config.ParseDuration(s[1:])
		if err != nil {
			return time.Time{}, err
		}
		if s[0] == '-' {
			d = -d
		}
		return time.Now().Add(d), nil
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms), nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not RFC 3339, Unix milliseconds, or an offset such as -1h or +6h", s)
	}
	return t, nil
}

func historyQuery(r *http.Request) (historian.Query, error) {
	q := r.URL.Query()
	keys := splitList(q.Get("points"))
	if len(keys) == 0 || len(keys) > 50 {
		return historian.Query{}, invalid("give 1-50 point keys in points=, separated by commas")
	}
	hq := historian.Query{}
	for _, k := range keys {
		pk, err := model.ParseKey(k)
		if err != nil {
			return hq, invalid("%v", err)
		}
		hq.Keys = append(hq.Keys, pk)
	}
	var err error
	if hq.To, err = parseTime(q.Get("to"), time.Now()); err != nil {
		return hq, invalid("to: %v", err)
	}
	if hq.From, err = parseTime(q.Get("from"), hq.To.Add(-time.Hour)); err != nil {
		return hq, invalid("from: %v", err)
	}
	if s := q.Get("step"); s != "" {
		if hq.Step, err = config.ParseDuration(s); err != nil {
			return hq, invalid("step: %v", err)
		}
	}
	if hq.To.Sub(hq.From) > 2*366*24*time.Hour {
		return hq, invalid("the range may span at most two years")
	}
	return hq, nil
}

func (srv *Server) history(w http.ResponseWriter, r *http.Request) error {
	q, err := historyQuery(r)
	if err != nil {
		return err
	}
	series, err := srv.s.Historian.Query(r.Context(), q)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"from": q.From.UTC(), "to": q.To.UTC(), "series": series})
}

func (srv *Server) historyCSV(w http.ResponseWriter, r *http.Request) error {
	q, err := historyQuery(r)
	if err != nil {
		return err
	}
	series, err := srv.s.Historian.Query(r.Context(), q)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%s-history-%s.csv", srv.s.Config.Site.ID, q.From.UTC().Format("20060102T1504Z"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	return historian.WriteCSV(w, series)
}

// --- alarms

func (srv *Server) alarms(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, map[string]any{"version": srv.s.Alarms.Version(), "alarms": srv.s.Alarms.List()})
}

func (srv *Server) alarmHistory(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := alarm.HistoryFilter{Severity: alarm.Severity(q.Get("severity")), Point: q.Get("point")}
	var err error
	if f.To, err = parseTime(q.Get("to"), time.Now()); err != nil {
		return invalid("to: %v", err)
	}
	if f.From, err = parseTime(q.Get("from"), f.To.Add(-7*24*time.Hour)); err != nil {
		return invalid("from: %v", err)
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	list, err := srv.s.Alarms.History(r.Context(), f)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, list)
}

func (srv *Server) alarmRules(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, srv.s.Alarms.Rules())
}

func (srv *Server) ackAlarm(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Comment string `json:"comment"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			return err
		}
	}
	a, err := srv.s.Alarms.Acknowledge(r.PathValue("key"), sessionOf(r).User.Username, body.Comment)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

func (srv *Server) shelveAlarm(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Minutes int    `json:"minutes"`
		Reason  string `json:"reason"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	a, err := srv.s.Alarms.Shelve(r.PathValue("key"), sessionOf(r).User.Username, body.Reason, time.Duration(body.Minutes)*time.Minute)
	if err != nil {
		if strings.Contains(err.Error(), "reason") {
			return invalid("%v", err)
		}
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

func (srv *Server) unshelveAlarm(w http.ResponseWriter, r *http.Request) error {
	a, err := srv.s.Alarms.Unshelve(r.PathValue("key"), sessionOf(r).User.Username)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

// --- events and commands

func listFilter(r *http.Request) (from, to time.Time, limit int, before int64, err error) {
	q := r.URL.Query()
	if to, err = parseTime(q.Get("to"), time.Time{}); err != nil {
		return from, to, 0, 0, invalid("to: %v", err)
	}
	if from, err = parseTime(q.Get("from"), time.Time{}); err != nil {
		return from, to, 0, 0, invalid("from: %v", err)
	}
	limit, _ = strconv.Atoi(q.Get("limit"))
	before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	return from, to, limit, before, nil
}

func (srv *Server) events(w http.ResponseWriter, r *http.Request) error {
	from, to, limit, before, err := listFilter(r)
	if err != nil {
		return err
	}
	list, err := srv.s.Journal.List(r.Context(), journal.Filter{From: from, To: to, Kinds: splitList(r.URL.Query().Get("kind")),
		Source: r.URL.Query().Get("source"), Actor: r.URL.Query().Get("actor"), Limit: limit, Before: before})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, list)
}

func (srv *Server) commandLog(w http.ResponseWriter, r *http.Request) error {
	from, to, limit, before, err := listFilter(r)
	if err != nil {
		return err
	}
	list, err := srv.s.Commands.List(r.Context(), command.Filter{From: from, To: to, Target: r.URL.Query().Get("target"), Limit: limit, Before: before})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, list)
}

func (srv *Server) command(w http.ResponseWriter, r *http.Request) error {
	var req command.Request
	if err := decode(r, &req); err != nil {
		return err
	}
	rec, err := srv.s.Commands.Execute(r.Context(), sessionOf(r), remoteIP(r), req)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, rec)
}

// --- modules

func (srv *Server) dc(w http.ResponseWriter, _ *http.Request) error {
	if srv.s.DC == nil {
		return errNotFound("the DC microgrid module is not configured (dcgrid in config.yaml)")
	}
	return writeJSON(w, http.StatusOK, srv.s.DC.View())
}

// EnvView adds the alarm limits of each zone point to the module's view.
type EnvView struct {
	Zones  any                     `json:"zones"`
	PUE    any                     `json:"pue,omitempty"`
	Limits map[string][]alarm.Rule `json:"limits"`
}

func (srv *Server) env(w http.ResponseWriter, _ *http.Request) error {
	if srv.s.Env == nil {
		return errNotFound("the environment module is not configured (envmon in config.yaml)")
	}
	v := srv.s.Env.View()
	out := EnvView{Zones: v.Zones, Limits: map[string][]alarm.Rule{}}
	if v.PUE != nil {
		out.PUE = v.PUE
	}
	for _, z := range v.Zones {
		for _, k := range z.Keys {
			if rules := srv.s.Alarms.RulesFor(k); len(rules) > 0 {
				out.Limits[string(k)] = rules
			}
		}
	}
	return writeJSON(w, http.StatusOK, out)
}
