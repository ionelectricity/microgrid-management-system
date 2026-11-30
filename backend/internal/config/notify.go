package config

import (
	"fmt"
	"net"
	"net/mail"
	"path"
	"strings"
	"text/template"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Audit configures the audit chain over the journal.
type Audit struct {
	// KeySecret names the secret that keys the chain (HMAC-SHA-256). Without
	// it the chain uses plain SHA-256: it still shows any change made by
	// someone who does not recompute the whole chain.
	KeySecret string `yaml:"key_secret"`
}

// System configures the EMS's monitoring of itself.
type System struct {
	// Alarms turns the built-in EMS alarms on or off. On by default.
	Alarms *bool `yaml:"alarms"`
	// DiskWarningPct and DiskCriticalPct are the free space, in percent, on
	// the file system of the database below which an alarm raises.
	DiskWarningPct  float64 `yaml:"disk_warning_pct"`
	DiskCriticalPct float64 `yaml:"disk_critical_pct"`
	// ClockSyncAlarm raises an alarm while the operating system reports its
	// clock as not synchronized. Off by default: an isolated LAN may have
	// no time source at all.
	ClockSyncAlarm bool `yaml:"clock_sync_alarm"`
	// ClockWarning and ClockCritical are the clock offsets, measured by the
	// SNTP monitor, at which an alarm raises.
	ClockWarning  Duration `yaml:"clock_warning"`
	ClockCritical Duration `yaml:"clock_critical"`
}

// AlarmsEnabled reports whether the built-in EMS alarms are wanted.
func (s *System) AlarmsEnabled() bool { return s.Alarms == nil || *s.Alarms }

func (s *System) applyDefaults() {
	if s.DiskWarningPct == 0 {
		s.DiskWarningPct = 15
	}
	if s.DiskCriticalPct == 0 {
		s.DiskCriticalPct = 5
	}
	setDur(&s.ClockWarning, 2*time.Second)
	setDur(&s.ClockCritical, 30*time.Second)
}

func (s *System) validate(v *validator) {
	if s.DiskCriticalPct <= 0 || s.DiskWarningPct < s.DiskCriticalPct || s.DiskWarningPct >= 100 {
		v.add("system", "needs 0 < disk_critical_pct <= disk_warning_pct < 100")
	}
	if s.ClockCritical.D() < s.ClockWarning.D() {
		v.add("system.clock_critical", "must be at least clock_warning")
	}
}

// Channel types.
const (
	ChannelLog      = "log"
	ChannelEmail    = "email"
	ChannelSMS      = "sms"
	ChannelWebhook  = "webhook"
	ChannelSNMPTrap = "snmp_trap"
)

// Notifications configures how alarms reach people and other systems.
type Notifications struct {
	// BaseURL is the address people open the dashboard at, such as
	// https://192.168.10.5:8443/. Messages link to the alarm list there.
	BaseURL  string    `yaml:"base_url"`
	Channels []Channel `yaml:"channels"`
	Policies []Policy  `yaml:"policies"`
}

// Channel is one way to deliver a message.
type Channel struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	Type string `yaml:"type"`
	// DryRun writes the message to the notification log without sending
	// it: for commissioning, and to validate the texts.
	DryRun   bool             `yaml:"dry_run"`
	Email    *EmailChannel    `yaml:"email"`
	SMS      *SMSChannel      `yaml:"sms"`
	Webhook  *WebhookChannel  `yaml:"webhook"`
	SNMPTrap *SNMPTrapChannel `yaml:"snmp_trap"`
}

// Email security modes.
const (
	EmailStartTLS = "starttls"
	EmailTLS      = "tls"
	EmailNone     = "none"
)

// EmailChannel sends mail through an SMTP server.
type EmailChannel struct {
	// Server is host:port, such as mail.example.com:587.
	Server string `yaml:"server"`
	// Security is starttls (default), tls (implicit, usually port 465) or
	// none, which is only accepted for a server on the same host.
	Security string   `yaml:"security"`
	From     string   `yaml:"from"`
	To       []string `yaml:"to"`
	Username string   `yaml:"username"`
	// PasswordSecret names the secret holding the SMTP password.
	PasswordSecret string `yaml:"password_secret"`
	// CAFile pins the CA of a server with a private certificate.
	CAFile string `yaml:"ca_file"`
}

// SMSChannel sends text messages through an HTTP SMS gateway on the LAN.
// One request is made per recipient.
type SMSChannel struct {
	URL    string   `yaml:"url"`
	Method string   `yaml:"method"`
	To     []string `yaml:"to"`
	// ContentType of the body. Default application/json.
	ContentType string `yaml:"content_type"`
	// Body is a Go text/template with .To and .Text; {{json .Text}}
	// writes a JSON string, {{query .Text}} a URL-encoded one. Default
	// {"to": {{json .To}}, "text": {{json .Text}}}.
	Body string `yaml:"body"`
	// Headers are sent as given; HeaderSecrets maps a header to the name
	// of the secret holding its value, such as an API token.
	Headers       map[string]string `yaml:"headers"`
	HeaderSecrets map[string]string `yaml:"header_secrets"`
	// MaxLength cuts longer texts. Default 160.
	MaxLength int    `yaml:"max_length"`
	CAFile    string `yaml:"ca_file"`
}

// WebhookChannel posts the alarm as JSON.
type WebhookChannel struct {
	URL string `yaml:"url"`
	// SigningSecret names the secret with which the body is signed:
	// HMAC-SHA-256 in hex, in the X-DCEMS-Signature header.
	SigningSecret string            `yaml:"signing_secret"`
	Headers       map[string]string `yaml:"headers"`
	HeaderSecrets map[string]string `yaml:"header_secrets"`
	CAFile        string            `yaml:"ca_file"`
}

// SNMPTrapChannel sends SNMP notifications (traps) to a management system.
type SNMPTrapChannel struct {
	// Target is host:port; the port defaults to 162.
	Target string `yaml:"target"`
	// Version is v2c (default) or v3.
	Version         string    `yaml:"version"`
	CommunitySecret string    `yaml:"community_secret"`
	User            *SNMPUser `yaml:"user"`
}

// Policy decides which alarms notify whom, when, and how often.
type Policy struct {
	ID    string      `yaml:"id" json:"id,omitempty"`
	Name  string      `yaml:"name" json:"name,omitempty"`
	Match PolicyMatch `yaml:"match" json:"match,omitempty"`
	// Delay is how long an alarm must stay active and unacknowledged
	// before the first message goes out; an alarm acknowledged or cleared
	// sooner sends nothing.
	Delay Duration `yaml:"delay" json:"delay,omitempty"`
	// Repeat resends the message at this period while the alarm stays
	// active and unacknowledged. 0 sends once.
	Repeat Duration `yaml:"repeat" json:"repeat,omitempty"`
	// MaxRepeats bounds the repeats; 0 is no bound.
	MaxRepeats int `yaml:"max_repeats" json:"maxRepeats,omitempty"`
	// NotifyClear tells everyone notified when the alarm clears. On by
	// default.
	NotifyClear *bool `yaml:"notify_clear" json:"notifyClear,omitempty"`
	// NotifyAck tells everyone notified when someone acknowledges it.
	NotifyAck bool `yaml:"notify_ack" json:"notifyAck,omitempty"`
	// Escalation lists who is told, and after how long without an
	// acknowledgement. The first level's after is usually 0.
	Escalation []Escalation `yaml:"escalation" json:"escalation,omitempty"`
}

// ClearNotified reports whether clearing is announced.
func (p *Policy) ClearNotified() bool { return p.NotifyClear == nil || *p.NotifyClear }

// PolicyMatch selects alarms. Every field given must match; patterns use
// path.Match syntax, such as zone*-leak or sim-room/*.
type PolicyMatch struct {
	Severities []string `yaml:"severities" json:"severities,omitempty"`
	Rules      []string `yaml:"rules" json:"rules,omitempty"`
	Points     []string `yaml:"points" json:"points,omitempty"`
}

// Escalation is a level of a policy.
type Escalation struct {
	After    Duration `yaml:"after" json:"after,omitempty"`
	Channels []string `yaml:"channels" json:"channels,omitempty"`
}

// Matches reports whether an alarm falls under the match.
func (m *PolicyMatch) Matches(severity, rule string, point model.PointKey) bool {
	if len(m.Severities) > 0 && !contains(m.Severities, severity) {
		return false
	}
	if len(m.Rules) > 0 && !MatchAny(m.Rules, rule) {
		return false
	}
	if len(m.Points) > 0 && !MatchAny(m.Points, string(point)) {
		return false
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// MatchAny reports whether s matches any of the path.Match patterns.
func MatchAny(patterns []string, s string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, s); ok {
			return true
		}
	}
	return false
}

func checkPatterns(v *validator, at string, patterns []string) {
	for i, p := range patterns {
		if _, err := path.Match(p, ""); err != nil {
			v.add(fmt.Sprintf("%s[%d]", at, i), "%q is not a valid pattern", p)
		}
	}
}

func (n *Notifications) applyDefaults() {
	for i := range n.Channels {
		c := &n.Channels[i]
		if c.Name == "" {
			c.Name = c.ID
		}
		if c.Email != nil && c.Email.Security == "" {
			c.Email.Security = EmailStartTLS
		}
		if c.SMS != nil {
			if c.SMS.Method == "" {
				c.SMS.Method = "POST"
			}
			if c.SMS.ContentType == "" {
				c.SMS.ContentType = "application/json"
			}
			if c.SMS.Body == "" {
				c.SMS.Body = `{"to": {{json .To}}, "text": {{json .Text}}}`
			}
			if c.SMS.MaxLength == 0 {
				c.SMS.MaxLength = 160
			}
		}
		if c.SNMPTrap != nil && c.SNMPTrap.Version == "" {
			c.SNMPTrap.Version = "v2c"
		}
	}
	for i := range n.Policies {
		if n.Policies[i].Name == "" {
			n.Policies[i].Name = n.Policies[i].ID
		}
	}
}

// TemplateFuncs are the functions SMS body templates may use; the
// notification package defines them, validation only needs their names.
var TemplateFuncs = template.FuncMap{"json": func(any) string { return "" }, "query": func(string) string { return "" }}

func isLoopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func checkURL(v *validator, at, u string) {
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		v.add(at, "%q must start with https:// or http://", u)
	}
}

func (n *Notifications) validate(v *validator) {
	if n.BaseURL != "" {
		checkURL(v, "notifications.base_url", n.BaseURL)
	}
	ids := map[string]bool{}
	for i := range n.Channels {
		c := &n.Channels[i]
		p := fmt.Sprintf("notifications.channels[%d]", i)
		if !model.ValidID(c.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if ids[c.ID] {
			v.add(p+".id", "%q is used twice", c.ID)
		}
		ids[c.ID] = true
		blocks := 0
		for _, b := range []bool{c.Email != nil, c.SMS != nil, c.Webhook != nil, c.SNMPTrap != nil} {
			if b {
				blocks++
			}
		}
		if blocks > 1 {
			v.add(p, "has settings for more than one channel type")
		}
		switch c.Type {
		case ChannelLog:
		case ChannelEmail:
			e := c.Email
			if e == nil {
				v.add(p+".email", "is required for type email")
				continue
			}
			if _, _, err := net.SplitHostPort(e.Server); err != nil {
				v.add(p+".email.server", "%q is not host:port", e.Server)
			}
			switch e.Security {
			case EmailStartTLS, EmailTLS:
			case EmailNone:
				if !isLoopbackHost(e.Server) {
					v.add(p+".email.security", "none is only accepted for a mail server on this host; use starttls or tls")
				}
			default:
				v.add(p+".email.security", "must be starttls, tls or none")
			}
			if _, err := mail.ParseAddress(e.From); err != nil {
				v.add(p+".email.from", "%q is not an e-mail address", e.From)
			}
			if len(e.To) == 0 {
				v.add(p+".email.to", "needs at least one address")
			}
			for j, a := range e.To {
				if _, err := mail.ParseAddress(a); err != nil {
					v.add(fmt.Sprintf("%s.email.to[%d]", p, j), "%q is not an e-mail address", a)
				}
			}
			if (e.Username == "") != (e.PasswordSecret == "") {
				v.add(p+".email", "username and password_secret go together")
			}
		case ChannelSMS:
			s := c.SMS
			if s == nil {
				v.add(p+".sms", "is required for type sms")
				continue
			}
			checkURL(v, p+".sms.url", s.URL)
			if s.Method != "POST" && s.Method != "GET" && s.Method != "PUT" {
				v.add(p+".sms.method", "must be POST, PUT or GET")
			}
			if len(s.To) == 0 {
				v.add(p+".sms.to", "needs at least one number")
			}
			if _, err := template.New("body").Funcs(TemplateFuncs).Parse(s.Body); err != nil {
				v.add(p+".sms.body", "is not a valid template: %v", err)
			}
			if s.MaxLength < 20 {
				v.add(p+".sms.max_length", "must be at least 20")
			}
		case ChannelWebhook:
			if c.Webhook == nil {
				v.add(p+".webhook", "is required for type webhook")
				continue
			}
			checkURL(v, p+".webhook.url", c.Webhook.URL)
		case ChannelSNMPTrap:
			t := c.SNMPTrap
			if t == nil {
				v.add(p+".snmp_trap", "is required for type snmp_trap")
				continue
			}
			if t.Target == "" {
				v.add(p+".snmp_trap.target", "is required: the management system's host:port")
			}
			checkSNMPVersion(v, p+".snmp_trap", t.Version, t.CommunitySecret, t.User)
		case "":
			v.add(p+".type", "is required: log, email, sms, webhook or snmp_trap")
		default:
			v.add(p+".type", "%q is unknown; use log, email, sms, webhook or snmp_trap", c.Type)
		}
	}
	pids := map[string]bool{}
	for i := range n.Policies {
		pl := &n.Policies[i]
		p := fmt.Sprintf("notifications.policies[%d]", i)
		if !model.ValidID(pl.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if pids[pl.ID] {
			v.add(p+".id", "%q is used twice", pl.ID)
		}
		pids[pl.ID] = true
		for j, s := range pl.Match.Severities {
			if s != SeverityWarning && s != SeverityCritical {
				v.add(fmt.Sprintf("%s.match.severities[%d]", p, j), "must be warning or critical")
			}
		}
		checkPatterns(v, p+".match.rules", pl.Match.Rules)
		checkPatterns(v, p+".match.points", pl.Match.Points)
		if pl.Repeat.D() != 0 && pl.Repeat.D() < time.Minute {
			v.add(p+".repeat", "must be 0 (send once) or at least 1m")
		}
		if pl.MaxRepeats < 0 {
			v.add(p+".max_repeats", "must not be negative")
		}
		if len(pl.Escalation) == 0 {
			v.add(p+".escalation", "needs at least one level with channels")
		}
		var last time.Duration
		for j, e := range pl.Escalation {
			ep := fmt.Sprintf("%s.escalation[%d]", p, j)
			if j > 0 && e.After.D() <= last {
				v.add(ep+".after", "must be later than the level before")
			}
			last = e.After.D()
			if len(e.Channels) == 0 {
				v.add(ep+".channels", "needs at least one channel")
			}
			for _, ch := range e.Channels {
				if !ids[ch] {
					v.add(ep+".channels", "%q is not a channel in notifications.channels", ch)
				}
			}
		}
	}
}

// Alarm schedule effects.
const (
	// EffectIgnore keeps matching alarms from raising while the schedule
	// is active.
	EffectIgnore = "ignore"
	// EffectSilence lets them raise and list, but holds back their
	// notifications.
	EffectSilence = "silence"
)

// AlarmSchedule is a time plan during which some alarms are ignored or
// silenced, such as door contacts during office hours or a whole device
// during maintenance.
type AlarmSchedule struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Rules and Points select the alarms, as path.Match patterns. At
	// least one must be given.
	Rules  []string `yaml:"rules"`
	Points []string `yaml:"points"`
	Effect string   `yaml:"effect"`
	// Weekly windows and one-off Dates, in the site's time zone.
	Weekly []WeeklyWindow `yaml:"weekly"`
	Dates  []DateRange    `yaml:"dates"`
}

// WeeklyWindow is a range of the day on some days of the week. A To before
// From runs past midnight.
type WeeklyWindow struct {
	// Days are mon, tue, wed, thu, fri, sat, sun, or weekdays, weekends,
	// daily.
	Days []string `yaml:"days" json:"days,omitempty"`
	From string   `yaml:"from" json:"from,omitempty"` // HH:MM
	To   string   `yaml:"to" json:"to,omitempty"`     // HH:MM, 24:00 for the end of the day
}

// DateRange is a one-off period, in local time: 2026-12-24 or
// 2026-12-24T08:00.
type DateRange struct {
	From string `yaml:"from" json:"from,omitempty"`
	To   string `yaml:"to" json:"to,omitempty"`
}

// Matches reports whether an alarm falls under the schedule.
func (s *AlarmSchedule) Matches(rule string, point model.PointKey) bool {
	return MatchAny(s.Rules, rule) || MatchAny(s.Points, string(point))
}

var dayNames = map[string][]time.Weekday{
	"sun": {time.Sunday}, "mon": {time.Monday}, "tue": {time.Tuesday}, "wed": {time.Wednesday},
	"thu": {time.Thursday}, "fri": {time.Friday}, "sat": {time.Saturday},
	"weekdays": {time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
	"weekends": {time.Saturday, time.Sunday},
	"daily":    {time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday},
}

// ParseDays turns day names into weekdays.
func ParseDays(names []string) ([]time.Weekday, error) {
	var out []time.Weekday
	for _, n := range names {
		d, ok := dayNames[strings.ToLower(n)]
		if !ok {
			return nil, fmt.Errorf("%q is not a day: use mon-sun, weekdays, weekends or daily", n)
		}
		out = append(out, d...)
	}
	return out, nil
}

// ParseClock reads HH:MM into minutes after midnight; 24:00 is accepted.
func ParseClock(s string) (int, error) {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil || len(s) != 5 || h < 0 || h > 24 || m < 0 || m > 59 || (h == 24 && m != 0) {
		return 0, fmt.Errorf("%q is not a time of day such as 08:30", s)
	}
	return h*60 + m, nil
}

// ParseLocalTime reads 2006-01-02 or 2006-01-02T15:04 in loc.
func ParseLocalTime(s string, loc *time.Location) (time.Time, error) {
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a date such as 2026-12-24 or 2026-12-24T08:00", s)
}

func (s *AlarmSchedule) validate(v *validator, p string, loc *time.Location) {
	if !model.ValidID(s.ID) {
		v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
	}
	if len(s.Rules) == 0 && len(s.Points) == 0 {
		v.add(p, "needs rules and/or points to select the alarms")
	}
	checkPatterns(v, p+".rules", s.Rules)
	checkPatterns(v, p+".points", s.Points)
	switch s.Effect {
	case EffectIgnore, EffectSilence:
	default:
		v.add(p+".effect", "must be ignore (the alarms do not raise) or silence (they raise but notify no one)")
	}
	if len(s.Weekly) == 0 && len(s.Dates) == 0 {
		v.add(p, "needs weekly windows and/or dates")
	}
	for i, w := range s.Weekly {
		wp := fmt.Sprintf("%s.weekly[%d]", p, i)
		if _, err := ParseDays(w.Days); err != nil || len(w.Days) == 0 {
			v.add(wp+".days", "needs days: mon-sun, weekdays, weekends or daily")
		}
		from, err1 := ParseClock(w.From)
		to, err2 := ParseClock(w.To)
		if err1 != nil || err2 != nil {
			v.add(wp, "from and to must be times of day such as 08:00 and 19:00")
		} else if from == to {
			v.add(wp, "from and to are the same time")
		}
	}
	for i, d := range s.Dates {
		dp := fmt.Sprintf("%s.dates[%d]", p, i)
		from, err1 := ParseLocalTime(d.From, loc)
		to, err2 := ParseLocalTime(d.To, loc)
		if err1 != nil || err2 != nil {
			v.add(dp, "from and to must be dates such as 2026-12-24 or 2026-12-24T08:00")
		} else if !to.After(from) {
			v.add(dp, "to must be after from")
		}
	}
}
