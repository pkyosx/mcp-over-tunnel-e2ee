// Command demo runs the server, the proxy and a tunnel between them on this
// computer, and shows what the tunnel gets to see with and without the inner
// encryption. A small MCP client stands in for Claude Code.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/callid"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/game"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/internal/faketunnel"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/proxy"
)

// The demo fixes the number so that every run reads the same.
const secret = 37

var needles = []string{"guess_number", `"number":50`, "too high"}

func main() {
	// The servers inside would log each refusal the demo provokes.
	log.SetOutput(io.Discard)
	out := flag.String("out", "demo-output", "directory for the raw bytes the tunnel saw")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "demo failed:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, scene := range []func(context.Context, string) error{
		plain, encrypted, impersonate, tamper, replay, stranger, lostAnswer,
	} {
		if err := scene(ctx, out); err != nil {
			return err
		}
	}
	fmt.Printf("\nThe raw bytes are in %s. Search them yourself:\n  grep -a -c guess_number %s\n",
		out, filepath.Join(out, "*.raw"))
	return nil
}

func title(s string) { fmt.Printf("\n━━ %s\n", s) }

// stage is a game server and a fake tunnel in front of it.
type stage struct {
	game   *game.Game
	tunnel *faketunnel.Tunnel
	code   channel.Code
	stop   func()
}

func newStage(encrypt bool) (*stage, error) {
	s := &stage{game: game.NewWithPicker(func() int { return secret }), code: channel.NewCode()}
	handler := s.game.Handler()
	stopChannel := func() {}
	if encrypt {
		ch, err := channel.NewServer(s.code, handler)
		if err != nil {
			return nil, err
		}
		handler, stopChannel = ch, func() { ch.Close() }
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	origin := &http.Server{Handler: handler}
	go origin.Serve(ln)
	if s.tunnel, err = faketunnel.Start("http://" + ln.Addr().String()); err != nil {
		return nil, err
	}
	s.stop = func() { s.tunnel.Close(); origin.Close(); stopChannel() }
	return s, nil
}

// connect starts the stand-in for Claude Code.
func connect(ctx context.Context, t mcp.Transport) (*mcp.ClientSession, error) {
	return mcp.NewClient(&mcp.Implementation{Name: "demo-client", Version: "1.0.0"}, nil).Connect(ctx, t, nil)
}

func overHTTP(endpoint string, hc *http.Client) mcp.Transport {
	return &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: hc, DisableStandaloneSSE: true, MaxRetries: -1}
}

func (s *stage) dialer() *channel.Dialer { return &channel.Dialer{URL: s.tunnel.URL, Code: s.code} }

func (s *stage) connectPlain(ctx context.Context) (*mcp.ClientSession, error) {
	return connect(ctx, overHTTP(s.tunnel.URL+"/mcp", http.DefaultClient))
}

// connectProxy runs the proxy and connects to it the way Claude Code does,
// except that both are in this process instead of talking over stdio.
func (s *stage) connectProxy(ctx context.Context) (*mcp.ClientSession, error) {
	near, far := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancelCause(ctx)
	go func() { cancel(proxy.Run(ctx, s.dialer(), far)) }()
	c, err := connect(ctx, near)
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	return c, err
}

func guess50(ctx context.Context, c *mcp.ClientSession) (string, error) {
	res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "guess_number", Arguments: json.RawMessage(`{"number":50}`)})
	return answer(res, err)
}

func answer(res *mcp.CallToolResult, err error) (string, error) {
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res.StructuredContent)
	return string(b), err
}

func plain(ctx context.Context, out string) error {
	title("1. Without inner encryption: what the tunnel sees")
	s, err := newStage(false)
	if err != nil {
		return err
	}
	defer s.stop()
	c, err := s.connectPlain(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	s.tunnel.Forget() // show only the guess
	got, err := guess50(ctx, c)
	if err != nil {
		return err
	}
	show(s.tunnel.Events(), "client")
	fmt.Println("\nThe client got:", got)
	return search(s.tunnel, filepath.Join(out, "plain.raw"), true)
}

func encrypted(ctx context.Context, out string) error {
	title("2. The same guess with inner encryption: what the tunnel sees")
	s, err := newStage(true)
	if err != nil {
		return err
	}
	defer s.stop()
	fmt.Println("\nSecond channel, which the tunnel never sees: you copy this code from the server to the proxy:", s.code)
	c, err := s.connectProxy(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	got, err := guess50(ctx, c)
	if err != nil {
		return err
	}
	show(s.tunnel.Events(), "proxy")
	fmt.Println("\nThe client got:", got)
	return search(s.tunnel, filepath.Join(out, "encrypted.raw"), false, string(s.code))
}

// show prints what passed, naming whoever is at the near end of the tunnel.
func show(events []faketunnel.Event, near string) {
	for _, e := range events {
		fmt.Printf("\n[%s] ", strings.Replace(e.Direction.String(), "client", near, 1))
		if e.HTTP == "" {
			fmt.Print(faketunnel.Describe(e.Data))
			continue
		}
		fmt.Print(strings.TrimRight(strings.ReplaceAll(e.HTTP, "\r\n", "\n    "), "\n "))
		if len(e.Data) > 0 {
			fmt.Printf("\n\n    %s", bytes.TrimSpace(e.Data))
		}
	}
	fmt.Println()
}

// search looks for the call in everything the tunnel saw, and fails the demo
// if the outcome is not the one this scene is about.
func search(t *faketunnel.Tunnel, file string, want bool, more ...string) error {
	seen := t.Seen()
	if err := os.WriteFile(file, seen, 0o644); err != nil {
		return err
	}
	// JSON inside a JSON string is escaped; undo that so one needle fits all.
	seen = bytes.ReplaceAll(seen, []byte(`\"`), []byte(`"`))
	fmt.Println("\nSearching everything the tunnel saw:")
	for _, n := range append(needles, more...) {
		found := bytes.Contains(seen, []byte(n))
		word := "not found"
		if found {
			word = "FOUND"
		}
		fmt.Printf("  %-26s %s\n", n, word)
		if found != want {
			return fmt.Errorf("%q: found=%v, expected %v", n, found, want)
		}
	}
	return nil
}

func impersonate(ctx context.Context, _ string) error {
	title("3. The tunnel pretends to be the server")
	// It does not have the code, so it can only make one up.
	impostor, err := channel.NewServer(channel.NewCode(), http.NotFoundHandler())
	if err != nil {
		return err
	}
	defer impostor.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: impostor}
	go srv.Serve(ln)
	defer srv.Close()

	d := &channel.Dialer{URL: "http://" + ln.Addr().String(), Code: channel.NewCode()}
	_, far := mcp.NewInMemoryTransports()
	if err = proxy.Run(ctx, d, far); !errors.Is(err, channel.ErrWrongPeer) {
		return fmt.Errorf("the proxy accepted an impostor (err=%v)", err)
	}
	fmt.Println("REFUSED by the proxy:", channel.ErrWrongPeer)
	return nil
}

func tamper(ctx context.Context, _ string) error {
	title("4. The tunnel changes the answer")
	p, err := newStage(false)
	if err != nil {
		return err
	}
	defer p.stop()
	c, err := p.connectPlain(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	p.tunnel.RewriteBody(func(d faketunnel.Direction, b []byte) []byte {
		return bytes.ReplaceAll(b, []byte("too high"), []byte("too low"))
	})
	got, err := guess50(ctx, c)
	if err != nil {
		return err
	}
	if !strings.Contains(got, "too low") {
		return fmt.Errorf("the plain answer was not changed: %s", got)
	}
	fmt.Printf("Without encryption: the number is %d, the client guessed 50 and was told %s\n", secret, got)

	e, err := newStage(true)
	if err != nil {
		return err
	}
	defer e.stop()
	ec, err := e.connectProxy(ctx)
	if err != nil {
		return err
	}
	defer ec.Close()
	e.tunnel.OnRecord(func(d faketunnel.Direction, rec []byte) [][]byte {
		if d == faketunnel.ToClient {
			rec[len(rec)-1] ^= 1
		}
		return [][]byte{rec}
	})
	if got, err := guess50(ctx, ec); err == nil {
		return fmt.Errorf("a changed answer was accepted: %s", got)
	} else {
		fmt.Println("With encryption, one bit changed: REFUSED by the proxy:", rootCause(err))
	}
	return nil
}

func replay(ctx context.Context, _ string) error {
	title("5. The tunnel sends the same guess again")
	p, err := newStage(false)
	if err != nil {
		return err
	}
	defer p.stop()
	c, err := p.connectPlain(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	p.tunnel.Forget()
	if _, err := guess50(ctx, c); err != nil {
		return err
	}
	if err := p.tunnel.ResendLastRequest(); err != nil {
		return err
	}
	if n := p.game.Attempts(); n != 2 {
		return fmt.Errorf("the plain replay counted %d guesses, expected 2", n)
	}
	fmt.Println("Without encryption: the client guessed once, the game counted", p.game.Attempts())

	e, err := newStage(true)
	if err != nil {
		return err
	}
	defer e.stop()
	ec, err := e.connectProxy(ctx)
	if err != nil {
		return err
	}
	defer ec.Close()
	if _, err := guess50(ctx, ec); err != nil {
		return err
	}
	if err := e.tunnel.ReplayLastRecord(ctx); err != nil {
		return err
	}
	if n := e.game.Attempts(); n != 1 {
		return fmt.Errorf("the encrypted replay counted %d guesses, expected 1", n)
	}
	fmt.Println("With encryption, same ciphertext sent again: the server hung up, the game counted", e.game.Attempts())

	if err := e.tunnel.ReplayRecording(ctx); err != nil {
		return err
	}
	if n := e.game.Attempts(); n != 1 {
		return fmt.Errorf("replaying the recording counted %d guesses, expected 1", n)
	}
	fmt.Println("With encryption, whole recording played to a new connection: still", e.game.Attempts())
	return nil
}

func stranger(ctx context.Context, _ string) error {
	title("6. The tunnel connects to the server itself")
	s, err := newStage(true)
	if err != nil {
		return err
	}
	defer s.stop()
	if err = s.tunnel.ConnectWithoutCode(ctx); err == nil {
		return errors.New("the server let in someone without the code")
	}
	fmt.Println("REFUSED by the server:", rootCause(err))
	return nil
}

func lostAnswer(ctx context.Context, _ string) error {
	title("7. The answer gets lost and the call is sent again")
	for _, numbered := range []bool{false, true} {
		s, err := newStage(true)
		if err != nil {
			return err
		}
		defer s.stop()
		// The proxy does not number its calls, so this scene does without it.
		c, err := connect(ctx, overHTTP("http://localhost/mcp", s.dialer().HTTPClient()))
		if err != nil {
			return err
		}
		defer c.Close()
		var lost atomic.Bool
		s.tunnel.OnRecord(func(d faketunnel.Direction, rec []byte) [][]byte {
			if d == faketunnel.ToClient && lost.CompareAndSwap(false, true) {
				return nil // cut the connection instead of delivering the answer
			}
			return [][]byte{rec}
		})
		if numbered {
			res, err := callid.Call(ctx, c, "guess_number", json.RawMessage(`{"number":50}`), 2)
			got, err := answer(res, err)
			if err != nil {
				return err
			}
			fmt.Println("Retry with the same call id: the game counted", s.game.Attempts(), "and the client got", got)
		} else {
			if _, err := guess50(ctx, c); err == nil {
				return errors.New("the first answer was not lost")
			}
			if _, err := guess50(ctx, c); err != nil {
				return err
			}
			fmt.Println("Plain retry: one guess, but the game counted", s.game.Attempts())
		}
		if want := map[bool]int{false: 2, true: 1}[numbered]; s.game.Attempts() != want {
			return fmt.Errorf("numbered=%v counted %d, expected %d", numbered, s.game.Attempts(), want)
		}
	}
	return nil
}

func rootCause(err error) string {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err.Error()
		}
		err = next
	}
}
