package channel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/coder/websocket"
)

// exchange makes one request with a TLS client of the test's own choosing.
func exchange(t *testing.T, url string, conf *tls.Config) (tls.ConnectionState, error) {
	t.Helper()
	ws, _, err := websocket.Dial(t.Context(), url+Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn := tls.Client(websocket.NetConn(context.Background(), ws, websocket.MessageBinary), conf)
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"); err != nil {
		return tls.ConnectionState{}, err
	}
	_, err = conn.Read(make([]byte, 1))
	if err == nil {
		io.Copy(io.Discard, conn)
	}
	return conn.ConnectionState(), err
}

func TestTLSPolicy(t *testing.T) {
	code := NewCode()
	s, err := NewServer(code, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hs := httptest.NewServer(s)
	defer hs.Close()

	key, err := code.key(clientRole)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := certificate(key)
	if err != nil {
		t.Fatal(err)
	}
	good := func() *tls.Config {
		return &tls.Config{InsecureSkipVerify: true, ServerName: "x", Certificates: []tls.Certificate{cert},
			ClientSessionCache: tls.NewLRUClientSessionCache(1)}
	}
	conf := good()
	for range 2 {
		state, err := exchange(t, hs.URL, conf)
		if err != nil {
			t.Fatal(err)
		}
		if state.DidResume {
			t.Error("the server resumed a session, which is what 0-RTT replay builds on")
		}
	}
	old := good()
	old.MaxVersion = tls.VersionTLS12
	if _, err := exchange(t, hs.URL, old); err == nil {
		t.Error("a TLS 1.2 client got in")
	}
	anonymous := good()
	anonymous.Certificates = nil
	if _, err := exchange(t, hs.URL, anonymous); err == nil {
		t.Error("a client without a key got in")
	}
}

func TestAnEndDoesNotAcceptItsOwnKey(t *testing.T) {
	code := NewCode()
	mirror, err := tlsConfig(code, clientRole, serverRole)
	if err != nil {
		t.Fatal(err)
	}
	own, err := x509.ParseCertificate(mirror.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := mirror.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{own}}); !errors.Is(err, ErrWrongPeer) {
		t.Fatalf("got %v, want ErrWrongPeer", err)
	}
}
