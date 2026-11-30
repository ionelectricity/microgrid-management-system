package ocpp

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/lorenzodonini/ocpp-go/ws"
)

// wsServer is ocpp-go's ws.Server on listeners dc-ems opens itself: the
// library's own server listens on every interface, and dc-ems only
// listens on the plant LAN. It also lets a station that reconnects
// replace its stale connection, instead of being refused until that
// times out, and closes a connection whose send queue overflows.
type wsServer struct {
	path string
	// admit decides on a connection before the upgrade: 0 lets it in,
	// otherwise the HTTP status to refuse it with.
	admit func(id string, r *http.Request) int
	log   *slog.Logger

	lns    []net.Listener
	http   *http.Server
	stopCh chan struct{}

	mu       sync.RWMutex
	conns    map[string]*wsConn
	protos   []string
	onMsg    func(ws.Channel, []byte) error
	onNew    func(ws.Channel)
	onGone   func(ws.Channel)
	check    func(string, *http.Request) bool
	timeouts timeouts
	errC     chan error
}

// timeouts of a connection: writes, the server's pings, and the
// silence after which a station counts as gone.
type timeouts struct {
	write, ping, read time.Duration
}

func newWSServer(path string, admit func(string, *http.Request) int, log *slog.Logger) *wsServer {
	return &wsServer{path: path, admit: admit, log: log, conns: map[string]*wsConn{}, stopCh: make(chan struct{}),
		timeouts: timeouts{write: 10 * time.Second, ping: 30 * time.Second, read: 75 * time.Second}}
}

var _ ws.WsServer = (*wsServer)(nil)

// serveOn sets the listeners Start serves on.
func (s *wsServer) serveOn(lns []net.Listener) { s.lns = lns }

// Start serves on the listeners until Stop; port and path are ocpp-go's
// and unused.
func (s *wsServer) Start(int, string) {
	s.mu.Lock()
	s.http = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second,
		ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelDebug)}
	srv := s.http
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, ln := range s.lns {
		wg.Add(1)
		go func(ln net.Listener) {
			defer wg.Done()
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.log.Error("ocpp listener stopped", "addr", ln.Addr().String(), "err", err)
			}
		}(ln)
	}
	wg.Wait()
}

// Stop closes the listeners and every connection.
func (s *wsServer) Stop() {
	s.mu.Lock()
	srv := s.http
	conns := make([]*wsConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	for _, c := range conns {
		c.close(websocket.CloseGoingAway, "central system stopping")
		<-c.done
	}
}

func (s *wsServer) StopConnection(id string, ce websocket.CloseError) error {
	s.mu.RLock()
	c, ok := s.conns[id]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("no connection with id %s", id)
	}
	c.close(ce.Code, ce.Text)
	return nil
}

func (s *wsServer) Errors() <-chan error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.errC == nil {
		s.errC = make(chan error, 1)
	}
	return s.errC
}

func (s *wsServer) SetMessageHandler(h func(ws.Channel, []byte) error) {
	s.mu.Lock()
	s.onMsg = h
	s.mu.Unlock()
}

func (s *wsServer) SetNewClientHandler(h func(ws.Channel)) {
	s.mu.Lock()
	s.onNew = h
	s.mu.Unlock()
}

func (s *wsServer) SetDisconnectedClientHandler(h func(ws.Channel)) {
	s.mu.Lock()
	s.onGone = h
	s.mu.Unlock()
}

func (s *wsServer) SetCheckClientHandler(h func(string, *http.Request) bool) {
	s.mu.Lock()
	s.check = h
	s.mu.Unlock()
}

// SetTimeoutConfig takes ocpp-go's write timeout; the pings are
// dc-ems's.
func (s *wsServer) SetTimeoutConfig(c ws.ServerTimeoutConfig) {
	s.mu.Lock()
	if c.WriteWait > 0 {
		s.timeouts.write = c.WriteWait
	}
	s.mu.Unlock()
}

// Authentication and origins are checked in ServeHTTP.
func (s *wsServer) SetBasicAuthHandler(func(string, string) bool)  {}
func (s *wsServer) SetCheckOriginHandler(func(*http.Request) bool) {}

// Connections is unused by ocpp-go and returns nil: the connections are
// not ocpp-go's.
func (s *wsServer) Connections(string) *ws.WebSocket { return nil }

func (s *wsServer) AddSupportedSubprotocol(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.protos, p) {
		s.protos = append(s.protos, p)
	}
}

func (s *wsServer) Addr() *net.TCPAddr {
	if len(s.lns) == 0 {
		return nil
	}
	a, _ := s.lns[0].Addr().(*net.TCPAddr)
	return a
}

func (s *wsServer) Write(id string, data []byte) error {
	s.mu.RLock()
	c, ok := s.conns[id]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("station %s is not connected", id)
	}
	return c.write(data)
}

// ServeHTTP admits a station and upgrades its connection.
func (s *wsServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutPrefix(r.URL.Path, s.path)
	if !ok || id == "" || strings.Contains(id, "/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Header.Get("Origin") != "" {
		// Stations send no Origin; a browser page must not connect.
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if code := s.admit(id, r); code != 0 {
		if code == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Basic realm="OCPP", charset="UTF-8"`)
		}
		http.Error(w, http.StatusText(code), code)
		return
	}
	s.mu.RLock()
	check, protos, t := s.check, s.protos, s.timeouts
	s.mu.RUnlock()
	if check != nil && !check(id, r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	proto := ""
	for _, p := range websocket.Subprotocols(r) {
		if slices.Contains(protos, p) {
			proto = p
			break
		}
	}
	if proto == "" {
		s.log.Warn("ocpp station refused: no supported subprotocol", "station", id, "offered", websocket.Subprotocols(r))
		http.Error(w, "the Sec-WebSocket-Protocol must offer ocpp1.6", http.StatusBadRequest)
		return
	}
	up := websocket.Upgrader{Subprotocols: []string{proto}, HandshakeTimeout: 10 * time.Second,
		CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(256 << 10)
	c := &wsConn{id: id, conn: conn, tls: r.TLS, send: make(chan []byte, 64), stop: make(chan struct{}),
		done: make(chan struct{}), t: t}
	c.connected.Store(true)

	s.mu.Lock()
	old := s.conns[id]
	s.mu.Unlock()
	if old != nil {
		// The station reconnected while its old connection looks open:
		// end that one first, so that its disconnection is handled
		// before the new connection exists.
		old.close(websocket.ClosePolicyViolation, "replaced by a new connection")
		select {
		case <-old.done:
		case <-time.After(5 * time.Second):
		}
	}
	s.mu.Lock()
	s.conns[id] = c
	onNew := s.onNew
	s.mu.Unlock()
	s.log.Info("ocpp station connected", "station", id, "remote", conn.RemoteAddr().String(), "tls", r.TLS != nil)
	go c.writer()
	if onNew != nil {
		onNew(c)
	}
	go s.reader(c)
}

func (s *wsServer) reader(c *wsConn) {
	defer func() {
		c.close(websocket.CloseNormalClosure, "")
		s.mu.Lock()
		if s.conns[c.id] == c {
			delete(s.conns, c.id)
		}
		onGone := s.onGone
		s.mu.Unlock()
		if onGone != nil {
			onGone(c)
		}
		s.log.Info("ocpp station disconnected", "station", c.id)
		close(c.done)
	}()
	extend := func() { _ = c.conn.SetReadDeadline(time.Now().Add(c.t.read)) }
	extend()
	c.conn.SetPongHandler(func(string) error { extend(); return nil })
	c.conn.SetPingHandler(func(m string) error {
		extend()
		err := c.conn.WriteControl(websocket.PongMessage, []byte(m), time.Now().Add(c.t.write))
		if errors.Is(err, websocket.ErrCloseSent) {
			return nil
		}
		return err
	})
	for {
		typ, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		extend()
		if typ != websocket.TextMessage {
			continue
		}
		s.mu.RLock()
		h := s.onMsg
		s.mu.RUnlock()
		if h != nil {
			if err := h(c, data); err != nil {
				s.log.Debug("ocpp message not handled", "station", c.id, "err", err)
			}
		}
	}
}

// wsConn is one station's connection: a ws.Channel.
type wsConn struct {
	id        string
	conn      *websocket.Conn
	tls       *tls.ConnectionState
	t         timeouts
	send      chan []byte
	stop      chan struct{}
	done      chan struct{} // closed once the disconnection is handled
	connected atomic.Bool
	once      sync.Once
}

var _ ws.Channel = (*wsConn)(nil)

func (c *wsConn) ID() string                               { return c.id }
func (c *wsConn) RemoteAddr() net.Addr                     { return c.conn.RemoteAddr() }
func (c *wsConn) TLSConnectionState() *tls.ConnectionState { return c.tls }


func (c *wsConn) write(data []byte) error {
	if !c.connected.Load() {
		return fmt.Errorf("station %s is not connected", c.id)
	}
	select {
	case c.send <- data:
		return nil
	case <-c.stop:
		return fmt.Errorf("station %s is not connected", c.id)
	default:
		c.close(websocket.CloseTryAgainLater, "send queue full")
		return fmt.Errorf("station %s does not read its messages; disconnected", c.id)
	}
}

func (c *wsConn) writer() {
	ping := time.NewTicker(c.t.ping)
	defer ping.Stop()
	for {
		select {
		case m := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(c.t.write))
			if err := c.conn.WriteMessage(websocket.TextMessage, m); err != nil {
				c.close(websocket.CloseAbnormalClosure, "")
				return
			}
		case <-ping.C:
			if err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(c.t.write)); err != nil {
				c.close(websocket.CloseAbnormalClosure, "")
				return
			}
		case <-c.stop:
			return
		}
	}
}

// close ends the connection once; the reader then handles the
// disconnection.
func (c *wsConn) close(code int, text string) {
	c.once.Do(func() {
		c.connected.Store(false)
		close(c.stop)
		if code != websocket.CloseAbnormalClosure {
			_ = c.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, text), time.Now().Add(time.Second))
		}
		_ = c.conn.Close()
	})
}
