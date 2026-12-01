package notification

import (
	"fmt"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
)

// Message is what a channel delivers.
type Message struct {
	Event  string
	Alarm  *alarm.Alarm // nil for a test message
	Actor  string
	Site   config.Site
	Time   time.Time
	Link   string
	Policy string
	Level  int
	// Subject is a one-line summary, Text a short form for SMS, Body the
	// full text.
	Subject, Text, Body string
	// Attachments go with an e-mail; other channels send the text only.
	Attachments []Attachment
}

// Attachment is a file sent with an e-mail.
type Attachment struct {
	// Name is the file name, in ASCII.
	Name string
	Type string
	Data []byte
}

var eventWords = map[string]string{
	EventRaise: "alarm", EventRepeat: "still active", EventEscalate: "escalated", EventDeescalate: "eased",
	EventAck: "acknowledged", EventClear: "cleared", EventTest: "test message",
}

func severityWord(s alarm.Severity) string {
	if s == alarm.Critical {
		return "CRITICAL"
	}
	return "WARNING"
}

// compose fills the texts of a message.
func compose(m *Message, loc *time.Location) {
	site := m.Site.Name
	if site == "" {
		site = m.Site.ID
	}
	stamp := func(t time.Time) string { return t.In(loc).Format("2006-01-02 15:04:05 MST") }
	if m.Alarm == nil {
		m.Subject = fmt.Sprintf("[%s] test message from dc-ems", site)
		m.Text = fmt.Sprintf("[%s] dc-ems test message, %s", site, m.Time.In(loc).Format("15:04"))
		m.Body = fmt.Sprintf("This is a test message from dc-ems at %s, sent %s by %s to check this channel.\n\nNo action is needed.\n",
			site, stamp(m.Time), m.Actor)
		return
	}
	a := m.Alarm
	word := eventWords[m.Event]
	m.Subject = fmt.Sprintf("[%s] %s %s: %s", site, severityWord(a.Severity), word, a.Name)
	short := "WARN"
	if a.Severity == alarm.Critical {
		short = "CRIT"
	}
	m.Text = fmt.Sprintf("[%s] %s %s: %s, %s", site, short, word, a.Message, m.Time.In(loc).Format("02/01 15:04"))
	if m.Event == EventAck && m.Actor != "" {
		m.Text = fmt.Sprintf("[%s] %s acknowledged by %s: %s", site, short, m.Actor, a.Name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", a.Message)
	fmt.Fprintf(&b, "Severity:  %s\n", strings.ToLower(severityWord(a.Severity)))
	fmt.Fprintf(&b, "Raised:    %s\n", stamp(a.RaisedAt))
	if a.ClearedAt != nil {
		fmt.Fprintf(&b, "Cleared:   %s\n", stamp(*a.ClearedAt))
	}
	if a.AckedAt != nil {
		fmt.Fprintf(&b, "Acknowledged: %s by %s", stamp(*a.AckedAt), a.AckedBy)
		if a.AckComment != "" {
			fmt.Fprintf(&b, " (%s)", a.AckComment)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "Point:     %s\n", a.Point)
	if a.Value != nil {
		fmt.Fprintf(&b, "Value:     %s\n", a.Value.Text())
	}
	if a.Limit != nil {
		fmt.Fprintf(&b, "Limit:     %g\n", *a.Limit)
	}
	fmt.Fprintf(&b, "Alarm:     %s (rule %s)\n", a.Key, a.RuleID)
	if m.Link != "" {
		fmt.Fprintf(&b, "\nOpen the alarm list: %s\n", m.Link)
	}
	if m.Event == EventRepeat || m.Event == EventEscalate {
		b.WriteString("\nThis alarm is not acknowledged yet. Acknowledge it in the dashboard to stop these messages.\n")
	}
	fmt.Fprintf(&b, "\n-- \ndc-ems at %s (%s), policy %s, level %d\n", site, m.Site.ID, m.Policy, m.Level+1)
	m.Body = b.String()
}
