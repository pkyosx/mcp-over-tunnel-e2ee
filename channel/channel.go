package channel

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Path is the only HTTP path a tunnel sees when the channel is in use.
const Path = "/channel"

const (
	handshakeTimeout = 15 * time.Second
	// Tunnels drop WebSockets that stay silent, which would cut a slow tool
	// call short.
	pingInterval = 20 * time.Second
)

// ErrWrongPeer means the other end does not have our code.
var ErrWrongPeer = errors.New("the other end does not have the same code")

// tlsConfig is the whole security policy, shared by both ends.
func tlsConfig(code Code, own, peer string) (*tls.Config, error) {
	ownKey, err := code.key(own)
	if err != nil {
		return nil, err
	}
	peerKey, err := code.key(peer)
	if err != nil {
		return nil, err
	}
	cert, err := certificate(ownKey)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		// These two switch off the certificate-authority checks. They are only
		// safe together with VerifyConnection below: remove that and anyone can
		// be the peer.
		InsecureSkipVerify: true,
		ClientAuth:         tls.RequireAnyClientCert,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return ErrWrongPeer
			}
			got, ok := cs.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
			if !ok || !got.Equal(peerKey.Public()) {
				return ErrWrongPeer
			}
			return nil
		},
		// Resumption is what makes replayable 0-RTT data possible in TLS 1.3.
		SessionTicketsDisabled: true,
	}, nil
}

// Server accepts channel connections and serves the HTTP requests inside them.
type Server struct {
	ln    *connListener
	inner *http.Server
}

// NewServer serves handler to clients that have the code, and to nobody else.
func NewServer(code Code, handler http.Handler) (*Server, error) {
	conf, err := tlsConfig(code, serverRole, clientRole)
	if err != nil {
		return nil, err
	}
	s := &Server{
		ln: &connListener{conns: make(chan net.Conn), done: make(chan struct{})},
		inner: &http.Server{
			Handler: handler,
			// Also bounds the TLS handshake.
			ReadHeaderTimeout: handshakeTimeout,
			IdleTimeout:       2 * time.Minute,
		},
	}
	go s.inner.Serve(tls.NewListener(s.ln, conf))
	return s, nil
}

// ServeHTTP is the outer side, the one the tunnel talks to. Everything that is
// not the channel is refused, so no plaintext way in is left open.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != Path {
		http.NotFound(w, r)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has already answered
	}
	conn := reusable(ws)
	select {
	case s.ln.conns <- conn:
	case <-s.ln.done:
		conn.Close()
	}
}

// Close ends every channel connection.
func (s *Server) Close() error { return s.inner.Close() }

// reusable makes a WebSocket survive more than one HTTP request. After each
// request net/http interrupts its own pending read with a deadline in the past;
// a WebSocket hit by a deadline while reading is closed for good, so without
// the pipe every tool call would need a new connection and a new handshake.
func reusable(ws *websocket.Conn) net.Conn {
	// Not the request's context: the connection outlives that handler.
	raw := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	ours, theirs := net.Pipe()
	go func() {
		io.Copy(theirs, raw)
		theirs.Close()
	}()
	go func() {
		io.Copy(raw, theirs)
		// Not raw.Close(), which hangs up at once: the last thing written may be
		// the alert that tells a client its key was refused.
		ws.Close(websocket.StatusNormalClosure, "")
	}()
	return ours
}

// connListener hands WebSockets to an http.Server as if they were TCP
// connections it had accepted.
type connListener struct {
	conns chan net.Conn
	once  sync.Once
	done  chan struct{}
}

func (l *connListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *connListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *connListener) Addr() net.Addr { return addr{} }

type addr struct{}

func (addr) Network() string { return "channel" }
func (addr) String() string  { return "channel" }

// Dialer opens channel connections to one server.
type Dialer struct {
	// URL is where the server can be reached: its own address, or that of the
	// tunnel in front of it. http and https both work.
	URL  string
	Code Code
}

// Dial connects to the server and finishes the inner handshake. A server
// that does not accept our key refuses only after that, on the first read.
func (d *Dialer) Dial(ctx context.Context) (net.Conn, error) {
	u, err := url.Parse(d.URL)
	if err != nil {
		return nil, err
	}
	conf, err := tlsConfig(d.Code, clientRole, serverRole)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, u.JoinPath(Path).String(), nil)
	if err != nil {
		return nil, fmt.Errorf("reach the server: %w", err)
	}
	life, end := context.WithCancel(context.Background())
	conn := tls.Client(&endingConn{Conn: websocket.NetConn(life, ws, websocket.MessageBinary), end: end}, conf)
	if err := conn.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("inner handshake: %w", err)
	}
	go keepAlive(life, ws)
	return conn, nil
}

// HTTPClient sends every request through the channel, whatever host its URL
// names. An unmodified MCP client works on top of it.
func (d *Dialer) HTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return d.Dial(ctx) },
		IdleConnTimeout: time.Minute,
	}}
}

type endingConn struct {
	net.Conn
	end context.CancelFunc
}

func (c *endingConn) Close() error {
	err := c.Conn.Close()
	c.end()
	return err
}

func keepAlive(ctx context.Context, ws *websocket.Conn) {
	t := time.NewTicker(pingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, pingInterval)
			err := ws.Ping(pctx)
			cancel()
			if err != nil {
				ws.CloseNow()
				return
			}
		}
	}
}
