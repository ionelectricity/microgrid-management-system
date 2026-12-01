// Package ionlan is a client for the LAN REST API of the iON Smart Relay
// (HANbreaker firmware, github.com/semitronica/HanBreaker), Ethernet and
// WiFi variants.
//
// It follows the firmware, not older documents: authentication is the
// 8-digit passcode in the X-API-Key header on every request (no login, no
// session); relays are commanded through /api/relays, whose commands act on
// whole relay groups; the device no longer reports a "deviceMode", so all
// four channels are treated as independent. The device serialises requests,
// so the client sends one at a time over one connection.
//
// The package has no dependencies outside the standard library.
package ionlan

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Options configures a client.
type Options struct {
	// Passcode is the 8-digit passcode of passcode builds. Keep it a
	// string: leading zeros count.
	Passcode string
	// CACertPEM pins the CA that signed the device certificate. The
	// certificate is a *.local wildcard, so the host name is not checked
	// against it; the CA is.
	CACertPEM []byte
	// ClientCert authenticates to mutual-TLS builds.
	ClientCert *tls.Certificate
	// InsecureSkipVerify accepts any certificate. Bench use only.
	InsecureSkipVerify bool
	// Timeout bounds each request. Default 10 s.
	Timeout time.Duration
	// BusyRetries is how often a BUSY answer is retried, with a delay
	// doubling from BusyDelay. Defaults 3 and 250 ms.
	BusyRetries int
	BusyDelay   time.Duration
	// UserAgent defaults to "ionlan-go".
	UserAgent string
	// HTTPClient replaces the transport, for tests.
	HTTPClient *http.Client
}

// Client talks to one relay. It is safe for concurrent use; requests are
// sent one at a time.
type Client struct {
	base *url.URL
	http *http.Client
	opts Options
	mu   sync.Mutex
}

// New returns a client for a relay at rawURL, such as https://192.168.1.20.
func New(rawURL string, o Options) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(rawURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("ionlan: %q is not an http:// or https:// address", rawURL)
	}
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Second
	}
	if o.BusyRetries == 0 {
		o.BusyRetries = 3
	}
	if o.BusyDelay == 0 {
		o.BusyDelay = 250 * time.Millisecond
	}
	if o.UserAgent == "" {
		o.UserAgent = "ionlan-go"
	}
	c := &Client{base: u, opts: o, http: o.HTTPClient}
	if c.http == nil {
		tr, err := transport(o)
		if err != nil {
			return nil, err
		}
		c.http = &http.Client{Transport: tr, Timeout: o.Timeout,
			// The firmware never redirects API calls; a redirect means
			// another kind of device.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return c, nil
}

func transport(o Options) (*http.Transport, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.ClientCert != nil {
		cfg.Certificates = []tls.Certificate{*o.ClientCert}
	}
	switch {
	case o.InsecureSkipVerify:
		cfg.InsecureSkipVerify = true
	case len(o.CACertPEM) > 0:
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(o.CACertPEM) {
			return nil, errors.New("ionlan: the CA file holds no PEM certificate")
		}
		// Verify the chain against the pinned CA but not the host name:
		// the device certificate is a *.local wildcard.
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("ionlan: the device sent no certificate")
			}
			inter := x509.NewCertPool()
			for _, c := range cs.PeerCertificates[1:] {
				inter.AddCert(c)
			}
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: pool, Intermediates: inter})
			if err != nil {
				return fmt.Errorf("ionlan: the device certificate is not signed by the pinned CA: %w", err)
			}
			return nil
		}
	}
	return &http.Transport{
		TLSClientConfig:     cfg,
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 5 * time.Second}).DialContext,
		MaxIdleConns:        1,
		MaxIdleConnsPerHost: 1,
		MaxConnsPerHost:     1,
		IdleConnTimeout:     4 * time.Second, // the device drops idle connections after about 5 s
		TLSHandshakeTimeout: 8 * time.Second,
	}, nil
}

// URL returns the device address.
func (c *Client) URL() string { return c.base.String() }

// Close releases idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// do sends one request and decodes a JSON answer into out (if not nil).
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	delay := c.opts.BusyDelay
	for attempt := 0; ; attempt++ {
		err := c.once(ctx, method, path, raw, out)
		if !errors.Is(err, ErrBusy) || attempt >= c.opts.BusyRetries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
}

func (c *Client) once(ctx context.Context, method, path string, raw []byte, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var rd io.Reader
	if raw != nil {
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.opts.UserAgent)
	if raw != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.opts.Passcode != "" {
		req.Header.Set("X-API-Key", c.opts.Passcode)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	return parseAnswer(resp.StatusCode, data, path, out)
}

// parseAnswer turns a status and body into a decoded value or an error,
// following the firmware's error formats.
func parseAnswer(status int, body []byte, path string, out any) error {
	if status == http.StatusOK || status == http.StatusAccepted {
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(body, out); err != nil {
			return &DecodeError{What: fmt.Sprintf("%s: not valid JSON (%v)", path, err)}
		}
		return nil
	}
	if status == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	// Two error shapes exist: {"error":{"code","message"}} from most
	// handlers and {"error":"reason"} from the relay handlers.
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	var code, message string
	if json.Unmarshal(body, &envelope) == nil && len(envelope.Error) > 0 {
		var obj struct{ Code, Message string }
		if json.Unmarshal(envelope.Error, &obj) == nil {
			code, message = obj.Code, obj.Message
		} else {
			_ = json.Unmarshal(envelope.Error, &message)
		}
	}
	switch {
	case code == "BUSY":
		return ErrBusy
	case code == "NO_DATA":
		return ErrNoData
	case status == http.StatusConflict:
		return &ConflictError{Reason: message}
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		return fmt.Errorf("%s: %w", path, ErrUnsupported)
	case status >= 300 && status < 400:
		return &DeviceError{Status: status, Path: path, Message: "redirected: this does not look like an iON Smart Relay"}
	}
	return &DeviceError{Status: status, Code: code, Message: message, Path: path}
}

// DeviceInfo reads GET /api/deviceInfo.
func (c *Client) DeviceInfo(ctx context.Context) (DeviceInfo, error) {
	var d DeviceInfo
	err := c.do(ctx, http.MethodGet, "/api/deviceInfo", nil, &d)
	return d, err
}

// Time reads GET /api/time.
func (c *Client) Time(ctx context.Context) (DeviceTime, error) {
	var t DeviceTime
	err := c.do(ctx, http.MethodGet, "/api/time", nil, &t)
	return t, err
}

// SNTPConfig is the answer of GET /api/sntp/config: up to three servers and
// the POSIX time zone.
type SNTPConfig struct {
	Servers []string `json:"servers"`
	TZ      string   `json:"tz"`
}

// SNTPConfig reads the relay's SNTP settings.
func (c *Client) SNTPConfig(ctx context.Context) (SNTPConfig, error) {
	var s SNTPConfig
	err := c.do(ctx, http.MethodGet, "/api/sntp/config", nil, &s)
	return s, err
}

// SetSNTP sets the relay's SNTP servers (one to three; the first is
// required) and, if tz is not empty, its POSIX time zone, such as
// WET0WEST,M3.5.0/1,M10.5.0. The relay stores them and resynchronizes.
func (c *Client) SetSNTP(ctx context.Context, servers []string, tz string) error {
	if len(servers) == 0 && tz == "" {
		return errors.New("ionlan: give at least one server or a time zone")
	}
	if len(servers) > 3 {
		return errors.New("ionlan: the relay takes at most three SNTP servers")
	}
	body := map[string]string{}
	for i, s := range servers {
		body[fmt.Sprintf("server%d", i+1)] = s
	}
	if tz != "" {
		body["tz"] = tz
	}
	var out struct {
		Saved bool `json:"saved"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/sntp/config", body, &out); err != nil {
		return err
	}
	if !out.Saved {
		return &DecodeError{What: "/api/sntp/config did not answer saved"}
	}
	return nil
}

// SyncClock asks the relay to synchronize its clock now (POST
// /api/syncClock). The firmware answers "Clock sync started", or that a
// synchronization is already running.
func (c *Client) SyncClock(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.String()+"/api/syncClock", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.opts.UserAgent)
	if c.opts.Passcode != "" {
		req.Header.Set("X-API-Key", c.opts.Passcode)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return parseAnswer(resp.StatusCode, data, "/api/syncClock", nil)
	}
	if msg := strings.TrimSpace(string(data)); !strings.Contains(msg, "started") {
		return &ConflictError{Reason: msg}
	}
	return nil
}

// ReadPage reads one page of POST /api/readInfo into out.
func (c *Client) ReadPage(ctx context.Context, page string, out any) error {
	return c.do(ctx, http.MethodPost, "/api/readInfo", map[string]string{"page": page}, out)
}

// Measurements reads the live data of the four channels.
func (c *Client) Measurements(ctx context.Context) (Measurements, error) {
	var raw json.RawMessage
	if err := c.ReadPage(ctx, "pageMData", &raw); err != nil {
		return Measurements{}, err
	}
	return DecodeMeasurements(raw)
}

// Harmonics reads the spectra of the four channels.
func (c *Client) Harmonics(ctx context.Context) (Harmonics, error) {
	var raw json.RawMessage
	if err := c.ReadPage(ctx, "pageFFTData", &raw); err != nil {
		return Harmonics{}, err
	}
	return DecodeHarmonics(raw)
}

// Relays reads GET /api/relays.
func (c *Client) Relays(ctx context.Context) (RelayState, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/relays", nil, &raw); err != nil {
		return RelayState{}, err
	}
	return DecodeRelayState(raw)
}

// SetRelays commands channels on (true) or off (false). A command moves
// the channel's whole group; the device refuses opposite commands within
// one group with a ConflictError. The device confirms within about 10 s;
// watch Relays for Reported to follow.
func (c *Client) SetRelays(ctx context.Context, want map[int]bool) (RelayState, error) {
	if len(want) == 0 {
		return RelayState{}, errors.New("ionlan: no channels to command")
	}
	body := map[string]bool{}
	for ch, on := range want {
		if ch < 1 || ch > Channels {
			return RelayState{}, fmt.Errorf("ionlan: channel %d does not exist", ch)
		}
		body[fmt.Sprintf("channel_%d", ch)] = on
	}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodPost, "/api/relays", body, &raw); err != nil {
		return RelayState{}, err
	}
	return DecodeRelayState(raw)
}

// RelayGroups reads the channel-to-group map: result[channel] = group.
func (c *Client) RelayGroups(ctx context.Context) (map[int]int, error) {
	var raw map[string]string
	if err := c.do(ctx, http.MethodGet, "/api/relays/groups", nil, &raw); err != nil {
		return nil, err
	}
	out := map[int]int{}
	for k, v := range raw {
		var ch, g int
		if _, err := fmt.Sscanf(k, "channel_%d", &ch); err != nil {
			continue
		}
		if _, err := fmt.Sscanf(v, "group_%d", &g); err != nil {
			return nil, &DecodeError{What: fmt.Sprintf("relay group %q of %s", v, k)}
		}
		out[ch] = g
	}
	return out, nil
}

// RelayModes reads the mode of every group that has a channel.
func (c *Client) RelayModes(ctx context.Context) (map[int]GroupMode, error) {
	var raw map[string]struct {
		Reported string  `json:"reported"`
		Desired  *string `json:"desired"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/relays/modes", nil, &raw); err != nil {
		return nil, err
	}
	return groupModes(raw), nil
}

// SetRelayModes changes group modes (PATCH: other groups stay). Modes are
// managed, unlock, schedule and manual_override; a locked group (fault or
// manual) accepts only unlock.
func (c *Client) SetRelayModes(ctx context.Context, modes map[int]string) (map[int]GroupMode, error) {
	body := map[string]string{}
	for g, m := range modes {
		if !CommandableModes[m] {
			return nil, fmt.Errorf("ionlan: %q is not a mode that can be commanded", m)
		}
		body[fmt.Sprintf("group_%d", g)] = m
	}
	var raw map[string]struct {
		Reported string  `json:"reported"`
		Desired  *string `json:"desired"`
	}
	if err := c.do(ctx, http.MethodPatch, "/api/relays/modes", body, &raw); err != nil {
		return nil, err
	}
	return groupModes(raw), nil
}

func groupModes(raw map[string]struct {
	Reported string  `json:"reported"`
	Desired  *string `json:"desired"`
}) map[int]GroupMode {
	out := map[int]GroupMode{}
	for k, v := range raw {
		var g int
		if _, err := fmt.Sscanf(k, "group_%d", &g); err != nil {
			continue
		}
		m := GroupMode{Reported: v.Reported}
		if v.Desired != nil {
			m.Desired = *v.Desired
		}
		out[g] = m
	}
	return out
}
