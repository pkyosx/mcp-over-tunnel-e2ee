// Package game is a number-guessing MCP server. It knows nothing about tunnels
// or encryption, and that is the point: neither does yours have to.
package game

import (
	"context"
	"math/rand/v2"
	"net/http"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/callid"
)

type Game struct {
	pick func() int

	mu       sync.Mutex
	secret   int
	attempts int
}

// New starts a game with a random number from 1 to 100.
func New() *Game { return NewWithPicker(Pick) }

// Pick returns a random number from 1 to 100.
func Pick() int { return rand.IntN(100) + 1 }

// NewWithPicker lets the demo and the tests know the answer.
func NewWithPicker(pick func() int) *Game { return &Game{pick: pick, secret: pick()} }

type ResetOutput struct {
	Message string `json:"message"`
}

type GuessInput struct {
	Number int `json:"number" jsonschema:"your guess, from 1 to 100"`
}

type GuessOutput struct {
	Result   string `json:"result" jsonschema:"too high, too low or correct"`
	Attempts int    `json:"attempts" jsonschema:"guesses made since the last reset"`
}

func (g *Game) reset(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ResetOutput, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.secret, g.attempts = g.pick(), 0
	return nil, ResetOutput{Message: "I am thinking of a new number from 1 to 100."}, nil
}

func (g *Game) guess(_ context.Context, _ *mcp.CallToolRequest, in GuessInput) (*mcp.CallToolResult, GuessOutput, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.attempts++
	out := GuessOutput{Result: "correct", Attempts: g.attempts}
	if in.Number > g.secret {
		out.Result = "too high"
	} else if in.Number < g.secret {
		out.Result = "too low"
	}
	return nil, out, nil
}

// Attempts is how many guesses the game has counted since the last reset.
func (g *Game) Attempts() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.attempts
}

// Handler is an ordinary MCP Streamable HTTP endpoint.
func (g *Game) Handler() http.Handler {
	s := mcp.NewServer(&mcp.Implementation{Name: "guess-the-number", Version: "1.0.0"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "reset_number", Description: "Think of a new number from 1 to 100 and start counting guesses from zero. Does not reveal the number."}, g.reset)
	mcp.AddTool(s, &mcp.Tool{Name: "guess_number", Description: "Guess the number. Answers too high, too low or correct, and how many guesses were made."}, g.guess)
	s.AddReceivingMiddleware(callid.Middleware())
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}
