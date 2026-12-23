package game_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/callid"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/game"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/internal/faketunnel"
)

// play connects an MCP client to a game whose number is 37, through the
// channel and a fake tunnel.
func play(t *testing.T) (*game.Game, *faketunnel.Tunnel, *mcp.ClientSession) {
	t.Helper()
	g := game.NewWithPicker(func() int { return 37 })
	code := channel.NewCode()
	srv, err := channel.NewServer(code, g.Handler())
	if err != nil {
		t.Fatal(err)
	}
	origin := httptest.NewServer(srv)
	tunnel, err := faketunnel.Start(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	d := &channel.Dialer{URL: tunnel.URL, Code: code}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{Endpoint: "http://localhost/mcp", HTTPClient: d.HTTPClient(), DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); tunnel.Close(); srv.Close(); origin.Close() })
	return g, tunnel, s
}

func text(res *mcp.CallToolResult, err error) string {
	if err != nil {
		return "error: " + err.Error()
	}
	b, _ := json.Marshal(res.StructuredContent)
	return string(b)
}

func call(ctx context.Context, s *mcp.ClientSession, name, args string) string {
	return text(s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(args)}))
}

func TestGame(t *testing.T) {
	_, _, s := play(t)
	for _, step := range []struct{ tool, args, want string }{
		{"guess_number", `{"number":50}`, `{"attempts":1,"result":"too high"}`},
		{"guess_number", `{"number":20}`, `{"attempts":2,"result":"too low"}`},
		{"guess_number", `{"number":37}`, `{"attempts":3,"result":"correct"}`},
		{"reset_number", `{}`, `{"message":"I am thinking of a new number from 1 to 100."}`},
		{"guess_number", `{"number":50}`, `{"attempts":1,"result":"too high"}`},
	} {
		if got := call(t.Context(), s, step.tool, step.args); got != step.want {
			t.Errorf("%s %s: got %s, want %s", step.tool, step.args, got, step.want)
		}
	}
}

func TestRandomNumberIsInRange(t *testing.T) {
	seen := map[int]bool{}
	for range 5000 {
		n := game.Pick()
		if n < 1 || n > 100 {
			t.Fatalf("picked %d", n)
		}
		seen[n] = true
	}
	if !seen[1] || !seen[100] {
		t.Error("1 or 100 never came up")
	}
}

func loseNextAnswer(tunnel *faketunnel.Tunnel) *atomic.Bool {
	var lost atomic.Bool
	tunnel.OnRecord(func(d faketunnel.Direction, rec []byte) [][]byte {
		if d == faketunnel.ToClient && lost.CompareAndSwap(false, true) {
			return nil
		}
		return [][]byte{rec}
	})
	return &lost
}

func TestLostAnswerIsCountedOnce(t *testing.T) {
	g, tunnel, s := play(t)
	lost := loseNextAnswer(tunnel)
	got := text(callid.Call(t.Context(), s, "guess_number", json.RawMessage(`{"number":50}`), 2))
	if !lost.Load() {
		t.Fatal("no answer was lost, so this test proves nothing")
	}
	if want := `{"attempts":1,"result":"too high"}`; got != want || g.Attempts() != 1 {
		t.Fatalf("got %s and %d attempts, want %s and 1", got, g.Attempts(), want)
	}
}

func TestDifferentCallsAreAllCounted(t *testing.T) {
	g, _, s := play(t)
	for range 2 {
		text(callid.Call(t.Context(), s, "guess_number", json.RawMessage(`{"number":50}`), 2))
	}
	if g.Attempts() != 2 {
		t.Fatalf("counted %d attempts, want 2", g.Attempts())
	}
}

func TestCallIDCannotBeReusedForAnotherCall(t *testing.T) {
	g, _, s := play(t)
	send := func(args string) string {
		return text(s.CallTool(t.Context(), &mcp.CallToolParams{
			Name: "guess_number", Arguments: json.RawMessage(args), Meta: mcp.Meta{callid.MetaKey: "same"}}))
	}
	send(`{"number":50}`)
	if got := send(`{"number":20}`); !strings.Contains(got, "already used") {
		t.Fatalf("got %s", got)
	}
	if g.Attempts() != 1 {
		t.Fatalf("counted %d attempts, want 1", g.Attempts())
	}
}
