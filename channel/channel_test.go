package channel_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/internal/faketunnel"
)

type world struct {
	code   channel.Code
	tunnel *faketunnel.Tunnel
	calls  atomic.Int32
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{code: channel.NewCode()}
	srv, err := channel.NewServer(w.code,
		http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			w.calls.Add(1)
			io.WriteString(rw, "too high")
		}))
	if err != nil {
		t.Fatal(err)
	}
	origin := httptest.NewServer(srv)
	tunnel, err := faketunnel.Start(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	w.tunnel = tunnel
	t.Cleanup(func() { tunnel.Close(); srv.Close(); origin.Close() })
	return w
}

func (w *world) client() *http.Client {
	return (&channel.Dialer{URL: w.tunnel.URL, Code: w.code}).HTTPClient()
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func post(c *http.Client) (string, error) {
	resp, err := c.Post("http://localhost/mcp", "text/plain", strings.NewReader("guess_number"))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestTunnelSeesOnlyCiphertext(t *testing.T) {
	w := newWorld(t)
	got, err := post(w.client())
	if err != nil || got != "too high" {
		t.Fatalf("got %q, %v", got, err)
	}
	seen := w.tunnel.Seen()
	if !bytes.Contains(seen, []byte("GET /channel")) {
		t.Fatal("the tunnel saw nothing at all, so this test proves nothing")
	}
	for _, secret := range []string{"guess_number", "too high", "/mcp", string(w.code)} {
		if bytes.Contains(seen, []byte(secret)) {
			t.Errorf("the tunnel saw %q", secret)
		}
	}
}

func TestOneConnectionServesManyRequests(t *testing.T) {
	w := newWorld(t)
	c := w.client()
	for range 3 {
		if _, err := post(c); err != nil {
			t.Fatal(err)
		}
	}
	if n := bytes.Count(w.tunnel.Seen(), []byte("GET /channel")); n != 1 {
		t.Fatalf("3 requests opened %d connections, want 1", n)
	}
}

func TestImpostorServerIsRefused(t *testing.T) {
	impostor, err := channel.NewServer(channel.NewCode(), http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer impostor.Close()
	hs := httptest.NewServer(impostor)
	defer hs.Close()

	d := &channel.Dialer{URL: hs.URL, Code: channel.NewCode()}
	if _, err := d.Dial(testContext(t)); !errors.Is(err, channel.ErrWrongPeer) {
		t.Fatalf("got %v, want ErrWrongPeer", err)
	}
}

func TestClientWithoutTheCodeIsRefused(t *testing.T) {
	w := newWorld(t)
	err := w.tunnel.ConnectWithoutCode(testContext(t))
	if err == nil || !strings.Contains(err.Error(), "bad certificate") {
		t.Fatalf("got %v, want the server's refusal", err)
	}
	if n := w.calls.Load(); n != 0 {
		t.Fatalf("the handler ran %d times", n)
	}
}

func TestChangedAnswerIsRefused(t *testing.T) {
	w := newWorld(t)
	c := w.client()
	if _, err := post(c); err != nil {
		t.Fatal(err)
	}
	w.tunnel.OnRecord(func(d faketunnel.Direction, rec []byte) [][]byte {
		if d == faketunnel.ToClient {
			rec[len(rec)-1] ^= 1
		}
		return [][]byte{rec}
	})
	got, err := post(c)
	if err == nil || !strings.Contains(err.Error(), "bad record MAC") {
		t.Fatalf("got %q, %v; want a bad record MAC", got, err)
	}
}

func TestReplayedRecordRunsNothing(t *testing.T) {
	w := newWorld(t)
	if _, err := post(w.client()); err != nil {
		t.Fatal(err)
	}
	if err := w.tunnel.ReplayLastRecord(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if n := w.calls.Load(); n != 1 {
		t.Fatalf("the handler ran %d times, want 1", n)
	}
}

func TestReplayedRecordingRunsNothing(t *testing.T) {
	w := newWorld(t)
	if _, err := post(w.client()); err != nil {
		t.Fatal(err)
	}
	if err := w.tunnel.ReplayRecording(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if n := w.calls.Load(); n != 1 {
		t.Fatalf("the handler ran %d times, want 1", n)
	}
}

func TestPlainRequestsAreNotServed(t *testing.T) {
	w := newWorld(t)
	resp, err := http.Post(w.tunnel.URL+"/mcp", "text/plain", strings.NewReader("guess_number"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || w.calls.Load() != 0 {
		t.Fatalf("status %d, handler ran %d times", resp.StatusCode, w.calls.Load())
	}
}

func TestParseCode(t *testing.T) {
	want := channel.NewCode()
	if got, err := channel.ParseCode(" " + string(want) + "\n"); err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "correct horse battery staple", string(want[:20]), string(want) + "A", strings.ToLower(string(want))} {
		if _, err := channel.ParseCode(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
