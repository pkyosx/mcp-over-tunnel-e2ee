// Package callid makes a retried tool call count once.
//
// TLS stops a third party from replaying a call. It cannot help when the
// connection breaks after the server did the work but before the answer
// arrived: the client's own retry is a perfectly valid second call. Numbering
// each call lets the server recognise it.
//
// This covers resends of one call. If they all fail and the AI decides to call
// the tool again, that is a new call with a new number; a payment still needs a
// key that comes from the business operation itself.
package callid

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MetaKey is where the number travels in a tool call's _meta. It is this
// sample's own convention, not part of MCP.
const MetaKey = "github.com/pkyosx/mcp-over-tunnel-e2ee/call-id"

// New returns a number no other call will have.
func New() string { return rand.Text() }

// remembered bounds memory. A retry that arrives after this many newer calls
// would run again. Results are kept whole, whatever their size.
const remembered = 1024

type entry struct {
	request [sha256.Size]byte
	done    chan struct{}
	result  mcp.Result
	err     error
}

// Middleware runs a numbered tool call once and answers every repeat with the
// first result. Calls without a number are left alone. The memory is lost when
// the process restarts.
//
// A numbered call keeps running when its connection breaks, which is what lets
// the retry collect the answer. The price is that hanging up no longer cancels
// it.
func Middleware() mcp.Middleware {
	var mu sync.Mutex
	seen := map[string]*entry{}
	var order []string

	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			if !ok {
				return next(ctx, method, req)
			}
			id, _ := call.Params.Meta[MetaKey].(string)
			if id == "" {
				return next(ctx, method, req)
			}
			digest := sha256.Sum256(bytes.Join([][]byte{[]byte(call.Params.Name), call.Params.Arguments}, []byte{0}))

			mu.Lock()
			e, repeat := seen[id]
			if !repeat {
				e = &entry{request: digest, done: make(chan struct{})}
				seen[id] = e
				order = append(order, id)
				order = forget(seen, order)
			}
			mu.Unlock()

			if repeat {
				if e.request != digest {
					return nil, fmt.Errorf("call id %q was already used for a different call", id)
				}
				select {
				case <-e.done:
					return e.result, e.err
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			run(e, func() (mcp.Result, error) { return next(context.WithoutCancel(ctx), method, req) })
			return e.result, e.err
		}
	}
}

// run stores the outcome. A panic becomes an error, because it would otherwise
// end the process and take every remembered number with it.
func run(e *entry, call func() (mcp.Result, error)) {
	defer close(e.done)
	defer func() {
		if p := recover(); p != nil {
			e.result, e.err = nil, fmt.Errorf("the tool crashed: %v", p)
		}
	}()
	e.result, e.err = call()
}

// forget drops the oldest finished calls beyond the limit. One that is still
// running stays, or its retry would run it a second time.
func forget(seen map[string]*entry, order []string) []string {
	for i := 0; len(order) > remembered && i < len(order); {
		select {
		case <-seen[order[i]].done:
			delete(seen, order[i])
			order = slices.Delete(order, i, i+1)
		default:
			i++
		}
	}
	return order
}

const retryDelay = 500 * time.Millisecond

// Call numbers a tool call and, if it gets an error instead of an answer, sends
// the same call with the same number again. The SDK reports a broken connection
// and an error from the server alike, so the latter is resent too; that costs
// time but runs nothing twice. Only use it against a server that has Middleware:
// any other server would run the call twice.
func Call(ctx context.Context, s *mcp.ClientSession, name string, args json.RawMessage, attempts int) (*mcp.CallToolResult, error) {
	params := &mcp.CallToolParams{Name: name, Arguments: args, Meta: mcp.Meta{MetaKey: New()}}
	var err error
	for i := range attempts {
		if i > 0 {
			select {
			case <-time.After(time.Duration(i) * retryDelay):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		var res *mcp.CallToolResult
		if res, err = s.CallTool(ctx, params); err == nil {
			return res, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}
