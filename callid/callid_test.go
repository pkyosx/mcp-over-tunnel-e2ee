package callid

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func numbered(id string) mcp.Request {
	return &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: "pay", Arguments: json.RawMessage(`{}`), Meta: mcp.Meta{MetaKey: id}}}
}

func TestRepeatDuringTheFirstCallWaitsForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		runs := 0
		h := Middleware()(func(context.Context, string, mcp.Request) (mcp.Result, error) {
			runs++
			<-release
			return &mcp.CallToolResult{}, nil
		})
		results := make(chan mcp.Result, 2)
		call := func() { r, _ := h(t.Context(), "tools/call", numbered("a")); results <- r }
		go call()
		synctest.Wait()
		go call()
		synctest.Wait()
		if len(results) != 0 {
			t.Fatal("the repeat was answered before the first call finished")
		}
		close(release)
		if a, b := <-results, <-results; a != b || a == nil {
			t.Errorf("the two answers differ: %v, %v", a, b)
		}
		if runs != 1 {
			t.Errorf("the tool ran %d times, want 1", runs)
		}
	})
}

func TestHangingUpDoesNotCancelANumberedCall(t *testing.T) {
	ctx, hangUp := context.WithCancel(t.Context())
	h := Middleware()(func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
		hangUp()
		return &mcp.CallToolResult{}, ctx.Err()
	})
	if _, err := h(ctx, "tools/call", numbered("a")); err != nil {
		t.Fatal(err)
	}
}

func TestCrashIsReportedToEveryRepeat(t *testing.T) {
	h := Middleware()(func(context.Context, string, mcp.Request) (mcp.Result, error) { panic("boom") })
	for range 2 {
		if _, err := h(t.Context(), "tools/call", numbered("a")); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("got %v", err)
		}
	}
}

func TestARunningCallIsNeverForgotten(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	runs := map[string]int{}
	h := Middleware()(func(_ context.Context, _ string, req mcp.Request) (mcp.Result, error) {
		id := req.(*mcp.CallToolRequest).Params.Meta[MetaKey].(string)
		runs[id]++
		if id == "slow" {
			close(started)
			<-release
		}
		return &mcp.CallToolResult{}, nil
	})
	done := make(chan struct{})
	go func() { h(t.Context(), "tools/call", numbered("slow")); close(done) }()
	<-started
	for i := range remembered + 10 {
		h(t.Context(), "tools/call", numbered(fmt.Sprint(i)))
	}
	close(release)
	<-done
	h(t.Context(), "tools/call", numbered("slow"))
	h(t.Context(), "tools/call", numbered("0"))
	if runs["slow"] != 1 {
		t.Errorf("the slow call ran %d times, want 1", runs["slow"])
	}
	if runs["0"] != 2 {
		t.Errorf("the oldest finished call ran %d times, want 2 because it was forgotten", runs["0"])
	}
}
