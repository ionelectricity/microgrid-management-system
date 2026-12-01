package notification

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"strings"
	"text/template"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
)

// Sender delivers a message over one channel. It returns the recipients it
// addressed, for the log.
type Sender interface {
	Send(ctx context.Context, m *Message) (recipients string, err error)
}

// NewSender builds the sender of a channel. Channels of type snmp_trap are
// built by the snmp package and passed in by the caller.
func NewSender(ch *config.Channel, cfg *config.Config, log *slog.Logger) (Sender, error) {
	switch ch.Type {
	case config.ChannelLog:
		return &logSender{log: log}, nil
	case config.ChannelEmail:
		e := ch.Email
		s := &emailSender{cfg: e, password: cfg.Secret(e.PasswordSecret)}
		if e.CAFile != "" {
			pool, err := loadPool(cfg.Resolve(e.CAFile))
			if err != nil {
				return nil, err
			}
			s.roots = pool
		}
		return s, nil
	case config.ChannelSMS:
		s := ch.SMS
		body, err := template.New("body").Funcs(templateFuncs).Parse(s.Body)
		if err != nil {
			return nil, err
		}
		u, err := template.New("url").Funcs(templateFuncs).Parse(s.URL)
		if err != nil {
			return nil, err
		}
		hc, err := httpClient(cfg, s.CAFile)
		if err != nil {
			return nil, err
		}
		return &smsSender{cfg: s, body: body, url: u, http: hc, headers: headers(cfg, s.Headers, s.HeaderSecrets)}, nil
	case config.ChannelWebhook:
		w := ch.Webhook
		hc, err := httpClient(cfg, w.CAFile)
		if err != nil {
			return nil, err
		}
		return &webhookSender{url: w.URL, http: hc, key: []byte(cfg.Secret(w.SigningSecret)), headers: headers(cfg, w.Headers, w.HeaderSecrets)}, nil
	}
	return nil, fmt.Errorf("channel %s: type %s needs its own sender", ch.ID, ch.Type)
}

var templateFuncs = template.FuncMap{
	"json": func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	},
	"query": url.QueryEscape,
}

func headers(cfg *config.Config, plain, secret map[string]string) http.Header {
	h := http.Header{}
	for k, v := range plain {
		h.Set(k, v)
	}
	for k, s := range secret {
		h.Set(k, cfg.Secret(s))
	}
	return h
}

func loadPool(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no PEM certificate", path)
	}
	return pool, nil
}

func httpClient(cfg *config.Config, caFile string) (*http.Client, error) {
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pool, err := loadPool(cfg.Resolve(caFile))
		if err != nil {
			return nil, err
		}
		tc.RootCAs = pool
	}
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tc, Proxy: nil, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
		// A redirect from a gateway is unexpected; follow none.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// --- log

type logSender struct{ log *slog.Logger }

func (s *logSender) Send(_ context.Context, m *Message) (string, error) {
	s.log.Info("notification", "subject", m.Subject)
	return "log", nil
}

// --- e-mail

type emailSender struct {
	cfg      *config.EmailChannel
	password string
	roots    *x509.CertPool
}

func (s *emailSender) Send(ctx context.Context, m *Message) (string, error) {
	host, _, err := net.SplitHostPort(s.cfg.Server)
	if err != nil {
		return "", err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Second)
	}
	tc := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: s.roots}
	d := &net.Dialer{Deadline: deadline}
	var conn net.Conn
	if s.cfg.Security == config.EmailTLS {
		conn, err = tls.DialWithDialer(d, "tcp", s.cfg.Server, tc)
	} else {
		conn, err = d.DialContext(ctx, "tcp", s.cfg.Server)
	}
	if err != nil {
		return "", err
	}
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return "", err
	}
	defer c.Close()
	if err := c.Hello(localName()); err != nil {
		return "", err
	}
	if s.cfg.Security == config.EmailStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return "", errors.New("the mail server does not offer STARTTLS; nothing was sent in the clear")
		}
		if err := c.StartTLS(tc); err != nil {
			return "", err
		}
	}
	if s.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.cfg.Username, s.password, host)); err != nil {
			return "", err
		}
	}
	from, err := mail.ParseAddress(s.cfg.From)
	if err != nil {
		return "", err
	}
	if err := c.Mail(from.Address); err != nil {
		return "", err
	}
	var to []string
	for _, a := range s.cfg.To {
		addr, err := mail.ParseAddress(a)
		if err != nil {
			return "", err
		}
		if err := c.Rcpt(addr.Address); err != nil {
			return strings.Join(to, ", "), fmt.Errorf("recipient %s: %w", addr.Address, err)
		}
		to = append(to, addr.Address)
	}
	w, err := c.Data()
	if err != nil {
		return "", err
	}
	if _, err := w.Write(buildMail(from, s.cfg.To, m)); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return strings.Join(to, ", "), c.Quit()
}

func localName() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "dc-ems"
}

func buildMail(from *mail.Address, to []string, m *Message) []byte {
	var b bytes.Buffer
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	write := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	write("From", from.String())
	write("To", strings.Join(to, ", "))
	write("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	write("Date", m.Time.Format(time.RFC1123Z))
	write("Message-ID", "<"+hex.EncodeToString(id)+"@"+localName()+">")
	write("MIME-Version", "1.0")
	write("Auto-Submitted", "auto-generated")
	text := func(w io.Writer) {
		qp := quotedprintable.NewWriter(w)
		_, _ = qp.Write([]byte(strings.ReplaceAll(m.Body, "\n", "\r\n")))
		_ = qp.Close()
	}
	if len(m.Attachments) == 0 {
		write("Content-Type", "text/plain; charset=utf-8")
		write("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		text(&b)
		return b.Bytes()
	}
	var parts bytes.Buffer
	mw := multipart.NewWriter(&parts)
	write("Content-Type", `multipart/mixed; boundary="`+mw.Boundary()+`"`)
	b.WriteString("\r\n")
	pw, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/plain; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
	text(pw)
	for _, a := range m.Attachments {
		name := mime.QEncoding.Encode("utf-8", a.Name)
		pw, _ := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {a.Type + `; name="` + name + `"`},
			"Content-Disposition":       {`attachment; filename="` + name + `"`},
			"Content-Transfer-Encoding": {"base64"},
		})
		enc := base64.StdEncoding.EncodeToString(a.Data)
		for len(enc) > 76 {
			_, _ = io.WriteString(pw, enc[:76]+"\r\n")
			enc = enc[76:]
		}
		_, _ = io.WriteString(pw, enc+"\r\n")
	}
	_ = mw.Close()
	b.Write(parts.Bytes())
	return b.Bytes()
}

// --- SMS over an HTTP gateway

type smsSender struct {
	cfg     *config.SMSChannel
	body    *template.Template
	url     *template.Template
	http    *http.Client
	headers http.Header
}

func (s *smsSender) Send(ctx context.Context, m *Message) (string, error) {
	text := m.Text
	if r := []rune(text); len(r) > s.cfg.MaxLength {
		text = string(r[:s.cfg.MaxLength-1]) + "…"
	}
	var sent []string
	for _, to := range s.cfg.To {
		data := map[string]string{"To": to, "Text": text}
		var body, u bytes.Buffer
		if err := s.url.Execute(&u, data); err != nil {
			return strings.Join(sent, ", "), err
		}
		var rd io.Reader
		if s.cfg.Method != http.MethodGet {
			if err := s.body.Execute(&body, data); err != nil {
				return strings.Join(sent, ", "), err
			}
			rd = &body
		}
		req, err := http.NewRequestWithContext(ctx, s.cfg.Method, u.String(), rd)
		if err != nil {
			return strings.Join(sent, ", "), err
		}
		for k, v := range s.headers {
			req.Header[k] = v
		}
		if rd != nil {
			req.Header.Set("Content-Type", s.cfg.ContentType)
		}
		if err := do(s.http, req); err != nil {
			return strings.Join(sent, ", "), fmt.Errorf("%s: %w", to, err)
		}
		sent = append(sent, to)
	}
	return strings.Join(sent, ", "), nil
}

func do(c *http.Client, req *http.Request) error {
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the gateway answered %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

// --- webhook

type webhookSender struct {
	url     string
	http    *http.Client
	key     []byte
	headers http.Header
}

// WebhookBody is the JSON a webhook receives.
type WebhookBody struct {
	Site    config.Site `json:"site"`
	Event   string      `json:"event"`
	Time    time.Time   `json:"time"`
	Subject string      `json:"subject"`
	Text    string      `json:"text"`
	Link    string      `json:"link,omitempty"`
	Policy  string      `json:"policy,omitempty"`
	Level   int         `json:"level"`
	Alarm   any         `json:"alarm,omitempty"`
	Actor   string      `json:"actor,omitempty"`
}

func (s *webhookSender) Send(ctx context.Context, m *Message) (string, error) {
	wb := WebhookBody{Site: m.Site, Event: m.Event, Time: m.Time.UTC(), Subject: m.Subject, Text: m.Body, Link: m.Link,
		Policy: m.Policy, Level: m.Level + 1, Actor: m.Actor}
	if m.Alarm != nil {
		wb.Alarm = m.Alarm
	}
	raw, err := json.Marshal(wb)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	for k, v := range s.headers {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "dc-ems")
	if len(s.key) > 0 {
		mac := hmac.New(sha256.New, s.key)
		mac.Write(raw)
		req.Header.Set("X-DCEMS-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	u, _ := url.Parse(s.url)
	return u.Host, do(s.http, req)
}
