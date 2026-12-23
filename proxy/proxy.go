// Package proxy stands next to an MCP client such as Claude Code and passes
// every tool call through the encrypted channel to the real server. To the
// client it looks like an ordinary local MCP server.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
)

// Run serves one client over local until it hangs up.
func Run(ctx context.Context, server *channel.Dialer, local mcp.Transport) error {
	remote, err := mcp.NewClient(&mcp.Implementation{Name: "e2ee-proxy", Version: "1.0.0"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{
			// Never looked up: HTTPClient only dials the channel.
			Endpoint:             "http://localhost/mcp",
			HTTPClient:           server.HTTPClient(),
			DisableStandaloneSSE: true,
		}, nil)
	if err != nil {
		return fmt.Errorf("connect to the server: %w", err)
	}
	defer remote.Close()

	s := mcp.NewServer(&mcp.Implementation{Name: "e2ee-proxy", Version: "1.0.0"}, nil)
	for tool, err := range remote.Tools(ctx, nil) {
		if err != nil {
			return fmt.Errorf("list the server's tools: %w", err)
		}
		s.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return remote.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
		})
	}
	if err := s.Run(ctx, local); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
