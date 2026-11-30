package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
	"github.com/sampaio96/modsecur-ems/backend/internal/schedule"
	"github.com/sampaio96/modsecur-ems/backend/internal/sntp"
	"github.com/sampaio96/modsecur-ems/backend/internal/sysclock"
	"github.com/sampaio96/modsecur-ems/backend/internal/timer"
)

// --- notifications

func (srv *Server) notificationLog(w http.ResponseWriter, r *http.Request) error {
	from, to, limit, before, err := listFilter(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	list, err := srv.s.NotificationLog.List(r.Context(), notification.Filter{From: from, To: to, AlarmKey: q.Get("alarm"),
		Channel: q.Get("channel"), Status: q.Get("status"), Limit: limit, Before: before})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, list)
}

// NotificationStatus is what the notification page shows.
type NotificationStatus struct {
	Channels  []notification.ChannelInfo `json:"channels"`
	Policies  any                        `json:"policies"`
	Pending   []notification.Pending     `json:"pending"`
	Schedules []schedule.Status          `json:"schedules"`
}

func (srv *Server) notificationStatus(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, NotificationStatus{Channels: srv.s.Notifications.Channels(), Policies: srv.s.Notifications.Policies(),
		Pending: srv.s.Notifications.Pending(), Schedules: srv.s.Schedules.Status(time.Now())})
}

func (srv *Server) notificationTest(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Channel string `json:"channel"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	rec, err := srv.s.Notifications.Test(r.Context(), body.Channel, sessionOf(r).User.Username)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, rec)
}

func (srv *Server) schedules(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, srv.s.Schedules.Status(time.Now()))
}

func (srv *Server) timers(w http.ResponseWriter, _ *http.Request) error {
	list := []timer.Status{}
	if srv.s.Timers != nil {
		list = srv.s.Timers.List()
	}
	return writeJSON(w, http.StatusOK, list)
}

// --- audit

func (srv *Server) auditHead(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, srv.s.Journal.Head())
}

func (srv *Server) auditVerify(w http.ResponseWriter, r *http.Request) error {
	res, err := srv.s.Journal.Verify(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, res)
}

// --- the EMS itself

// SystemStatus is the EMS's view of its own services.
type SystemStatus struct {
	Version   string              `json:"version"`
	Started   time.Time           `json:"started"`
	Clock     sysclock.State      `json:"clock"`
	Journal   any                 `json:"journal"`
	Audit     any                 `json:"audit"`
	SNMPAgent *SNMPAgentInfo      `json:"snmpAgent,omitempty"`
	Traps     *TrapsInfo          `json:"snmpTraps,omitempty"`
	SNTP      *sntp.State         `json:"sntpServer,omitempty"`
	Upstream  []sntp.ServerStatus `json:"timeServers,omitempty"`
}

// SNMPAgentInfo describes the SNMP agent.
type SNMPAgentInfo struct {
	Addrs    []string `json:"addrs"`
	EngineID string   `json:"engineId"`
	Users    []string `json:"users"`
	V2c      bool     `json:"v2c"`
}

// TrapsInfo describes the trap receiver.
type TrapsInfo struct {
	Listen   []string `json:"listen"`
	Received uint64   `json:"received"`
	Rules    int      `json:"rules"`
}

func (srv *Server) system(w http.ResponseWriter, _ *http.Request) error {
	st := SystemStatus{Version: srv.s.Version, Started: srv.s.Started, Clock: sysclock.Read(), Journal: srv.s.Journal.Stats(),
		Audit: srv.s.Journal.Head()}
	if a := srv.s.SNMPAgent; a != nil {
		info := &SNMPAgentInfo{Addrs: a.Addrs(), EngineID: a.EngineID(), V2c: len(srv.s.Config.SNMP.Agent.CommunitySecrets) > 0}
		for _, u := range srv.s.Config.SNMP.Agent.Users {
			info.Users = append(info.Users, u.Name+" ("+strings.ToUpper(u.Auth)+"/"+strings.ToUpper(u.Priv)+")")
		}
		st.SNMPAgent = info
	}
	if t := srv.s.Traps; t != nil {
		st.Traps = &TrapsInfo{Listen: srv.s.Config.SNMP.Traps.Listen, Received: t.Received(), Rules: len(srv.s.Config.SNMP.Traps.Rules)}
	}
	if s := srv.s.SNTPServer; s != nil {
		state := s.Status()
		st.SNTP = &state
	}
	if m := srv.s.ClockMonitor; m != nil {
		st.Upstream = m.Status()
	}
	return writeJSON(w, http.StatusOK, st)
}
