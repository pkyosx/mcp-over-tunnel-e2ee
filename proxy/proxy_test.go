package proxy_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/game"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/proxy"
)

func TestToolCallsPassThrough(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	code := channel.NewCode()
	srv, err := channel.NewServer(code, game.NewWithPicker(func() int { return 37 }).Handler())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	origin := httptest.NewServer(srv)
	defer origin.Close()

	near, far := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- proxy.Run(ctx, &channel.Dialer{URL: origin.URL, Code: code}, far) }()
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, near, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tool, err := range c.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	if got := strings.Join(names, " "); got != "guess_number reset_number" {
		t.Errorf("tools: %s", got)
	}
	res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "guess_number", Arguments: json.RawMessage(`{"number":50}`)})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(res.StructuredContent); string(b) != `{"attempts":1,"result":"too high"}` {
		t.Errorf("answer: %s", b)
	}
	c.Close()
	if err := <-done; err != nil {
		t.Errorf("the proxy ended with %v", err)
	}
}

func TestWrongCodeIsAnError(t *testing.T) {
	srv, err := channel.NewServer(channel.NewCode(), game.New().Handler())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	origin := httptest.NewServer(srv)
	defer origin.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, far := mcp.NewInMemoryTransports()
	err = proxy.Run(ctx, &channel.Dialer{URL: origin.URL, Code: channel.NewCode()}, far)
	if !errors.Is(err, channel.ErrWrongPeer) {
		t.Fatalf("got %v, want ErrWrongPeer", err)
	}
}
