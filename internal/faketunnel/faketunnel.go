// Package faketunnel is someone in the middle of a plain HTTP connection. It
// sees what a tunnel sees once it has decrypted the HTTPS around a request, and
// can misbehave on request.
package faketunnel

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type Direction int

const (
	ToServer Direction = iota
	ToClient
)

func (d Direction) String() string {
	if d == ToServer {
		return "client → server"
	}
	return "server → client"
}

// Event is one thing the tunnel saw.
type Event struct {
	Direction Direction
	// HTTP is the head of a request or response, empty for a channel record.
	HTTP string
	// Data is the body, or one whole TLS record of the channel.
	Data []byte
}

// Tunnel is a running fake tunnel.
type Tunnel struct {
	URL    string
	origin *url.URL
	srv    *http.Server

	mu          sync.Mutex
	events      []Event
	rewriteBody func(Direction, []byte) []byte
	onRecord    func(Direction, []byte) [][]byte
	current     *relay
}

// relay is one channel connection passing through.
type relay struct {
	toServer io.Writer
	ended    chan struct{} // closed once the origin has hung up
}

// Start listens on a free local port and forwards to origin.
func Start(origin string) (*Tunnel, error) {
	target, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	t := &Tunnel{URL: "http://" + ln.Addr().String(), origin: target}
	proxy := &httputil.ReverseProxy{
		Rewrite:        func(r *httputil.ProxyRequest) { r.SetURL(target) },
		ModifyResponse: t.seeResponse,
		ErrorLog:       log.New(io.Discard, "", 0),
	}
	t.srv = &http.Server{
		ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				t.relayChannel(w, r)
				return
			}
			if err := t.seeRequest(r); err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			proxy.ServeHTTP(w, r)
		}),
	}
	go t.srv.Serve(ln)
	return t, nil
}

func (t *Tunnel) Close() error { return t.srv.Close() }

// RewriteBody changes plain HTTP bodies as they pass; nil stops doing so.
func (t *Tunnel) RewriteBody(f func(Direction, []byte) []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rewriteBody = f
}

// OnRecord decides what to forward in place of each channel record; nil
// forwards everything unchanged.
func (t *Tunnel) OnRecord(f func(Direction, []byte) [][]byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onRecord = f
}

// Events is everything seen since the last Forget.
func (t *Tunnel) Events() []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Event(nil), t.events...)
}

func (t *Tunnel) Forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = nil
}

// Seen is the raw bytes behind Events, to search in.
func (t *Tunnel) Seen() []byte {
	var b bytes.Buffer
	for _, e := range t.Events() {
		b.WriteString(e.HTTP)
		b.Write(e.Data)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func (t *Tunnel) see(e Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append(t.events, e)
}

func (t *Tunnel) body(d Direction, r io.ReadCloser) ([]byte, []byte, error) {
	if r == nil {
		return nil, nil, nil
	}
	seen, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return nil, nil, err
	}
	t.mu.Lock()
	rewrite := t.rewriteBody
	t.mu.Unlock()
	if rewrite == nil {
		return seen, seen, nil
	}
	return seen, rewrite(d, seen), nil
}

func (t *Tunnel) seeRequest(r *http.Request) error {
	seen, forward, err := t.body(ToServer, r.Body)
	if err != nil {
		return err
	}
	t.see(Event{ToServer, requestHead(r), seen})
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(forward)), int64(len(forward))
	return nil
}

func (t *Tunnel) seeResponse(r *http.Response) error {
	seen, forward, err := t.body(ToClient, r.Body)
	if err != nil {
		return err
	}
	t.see(Event{ToClient, responseHead(r.Status, r.Header), seen})
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(forward)), int64(len(forward))
	r.Header.Set("Content-Length", fmt.Sprint(len(forward)))
	return nil
}

func requestHead(r *http.Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", r.Method, r.URL.RequestURI())
	r.Header.Write(&b)
	b.WriteString("\r\n")
	return b.String()
}

func responseHead(status string, h http.Header) string {
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP/1.1 %s\r\n", status)
	h.Write(&b)
	b.WriteString("\r\n")
	return b.String()
}

func (t *Tunnel) relayChannel(w http.ResponseWriter, r *http.Request) {
	t.see(Event{Direction: ToServer, HTTP: requestHead(r)})
	origin, resp, err := websocket.Dial(r.Context(), t.origin.JoinPath(r.URL.Path).String(), nil)
	if err != nil {
		http.Error(w, "origin refused", http.StatusBadGateway)
		return
	}
	defer origin.CloseNow()
	visitor, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer visitor.CloseNow()
	t.see(Event{Direction: ToClient, HTTP: responseHead(resp.Status, resp.Header)})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := websocket.NetConn(ctx, visitor, websocket.MessageBinary)
	b := websocket.NetConn(ctx, origin, websocket.MessageBinary)
	rel := &relay{toServer: b, ended: make(chan struct{})}
	t.mu.Lock()
	t.current = rel
	t.mu.Unlock()
	done := make(chan struct{}, 2)
	go func() { t.pump(ToServer, a, b); done <- struct{}{} }()
	go func() { t.pump(ToClient, b, a); close(rel.ended); done <- struct{}{} }()
	<-done
	// Let an alert that explains the hang-up reach the other side.
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
	}
}

func (t *Tunnel) pump(d Direction, from io.Reader, to io.WriteCloser) {
	defer to.Close()
	for {
		rec, err := ReadRecord(from)
		if err != nil {
			return
		}
		t.see(Event{Direction: d, Data: rec})
		t.mu.Lock()
		hook := t.onRecord
		t.mu.Unlock()
		out := [][]byte{rec}
		if hook != nil {
			out = hook(d, bytes.Clone(rec))
			if out == nil {
				return
			}
		}
		for _, o := range out {
			if _, err := to.Write(o); err != nil {
				return
			}
		}
	}
}

// ReadRecord reads one TLS record, header included.
func ReadRecord(r io.Reader) ([]byte, error) {
	head := make([]byte, 5)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, err
	}
	rec := make([]byte, 5+int(binary.BigEndian.Uint16(head[3:])))
	copy(rec, head)
	_, err := io.ReadFull(r, rec[5:])
	return rec, err
}

// ResendLastRequest sends the last plain HTTP request to the origin again.
func (t *Tunnel) ResendLastRequest() error {
	events := t.Events()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Direction != ToServer || events[i].HTTP == "" {
			continue
		}
		raw := strings.Replace(events[i].HTTP, "\r\n", "\r\nHost: "+t.origin.Host+"\r\n", 1) + string(events[i].Data)
		conn, err := net.Dial("tcp", t.origin.Host)
		if err != nil {
			return err
		}
		defer conn.Close()
		if _, err := io.WriteString(conn, raw); err != nil {
			return err
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			msg, _ := io.ReadAll(resp.Body)
			return fmt.Errorf("the origin answered %s: %s to %q", resp.Status, msg, raw)
		}
		return nil
	}
	return errors.New("no request to resend")
}

// ReplayLastRecord sends the client's last record to the origin a second time
// on the same connection, and returns once the origin has hung up.
func (t *Tunnel) ReplayLastRecord(ctx context.Context) error {
	t.mu.Lock()
	rel := t.current
	t.mu.Unlock()
	events := t.Events()
	for i := len(events) - 1; rel != nil && i >= 0; i-- {
		if events[i].Direction != ToServer || events[i].HTTP != "" {
			continue
		}
		if _, err := rel.toServer.Write(events[i].Data); err != nil {
			return err
		}
		select {
		case <-rel.ended:
			return nil
		case <-ctx.Done():
			return errors.New("the origin did not hang up")
		}
	}
	return errors.New("no record to replay")
}

// ReplayRecording plays every record the client ever sent to the origin on a
// new connection, and returns once the origin has hung up.
func (t *Tunnel) ReplayRecording(ctx context.Context) error {
	ws, _, err := websocket.Dial(ctx, t.origin.JoinPath("/channel").String(), nil)
	if err != nil {
		return err
	}
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	defer conn.Close()
	go func() {
		for _, e := range t.Events() {
			if e.Direction == ToServer && e.HTTP == "" {
				if _, err := conn.Write(e.Data); err != nil {
					return
				}
			}
		}
	}()
	io.Copy(io.Discard, conn)
	return ctx.Err()
}

// ConnectWithoutCode connects to the origin with a key of the tunnel's own and
// without caring who answers, and returns the origin's reaction to a request.
func (t *Tunnel) ConnectWithoutCode(ctx context.Context) error {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return err
	}
	ws, _, err := websocket.Dial(ctx, t.origin.JoinPath("/channel").String(), nil)
	if err != nil {
		return err
	}
	conn := tls.Client(websocket.NetConn(ctx, ws, websocket.MessageBinary), &tls.Config{
		InsecureSkipVerify: true,
		Certificates:       []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	})
	defer conn.Close()
	if _, err := io.WriteString(conn, "POST /mcp HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\n\r\n"); err != nil {
		return err
	}
	_, err = conn.Read(make([]byte, 1))
	return err
}
