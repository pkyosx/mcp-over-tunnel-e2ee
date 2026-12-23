// Command mcp-e2ee-client is a local stdio MCP server that passes every tool
// call through the encrypted channel, so any MCP host can use it. The code the
// server printed goes in the environment variable MCP_E2EE_CODE.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
)

func main() {
	log.SetFlags(0) // stdout belongs to MCP; everything for people goes to stderr
	if len(os.Args) != 2 {
		log.Fatal("usage: MCP_E2EE_CODE=<code from the server> mcp-e2ee-client http://address")
	}
	code, err := channel.ParseCode(os.Getenv("MCP_E2EE_CODE"))
	if err != nil {
		log.Fatal("MCP_E2EE_CODE: ", err)
	}
	if err := proxy(os.Args[1], code); err != nil {
		log.Fatal(err)
	}
}

func proxy(address string, code channel.Code) error {
	ctx := context.Background()
	dialer := &channel.Dialer{URL: address, Code: code}
	remote, err := mcp.NewClient(&mcp.Implementation{Name: "e2ee-proxy", Version: "1.0.0"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{
			// Never looked up: HTTPClient only dials the channel.
			Endpoint:             "http://localhost/mcp",
			HTTPClient:           dialer.HTTPClient(),
			DisableStandaloneSSE: true,
		}, nil)
	if err != nil {
		return fmt.Errorf("connect to the server: %w", err)
	}
	defer remote.Close()

	local := mcp.NewServer(&mcp.Implementation{Name: "e2ee-proxy", Version: "1.0.0"}, nil)
	for tool, err := range remote.Tools(ctx, nil) {
		if err != nil {
			return fmt.Errorf("list the server's tools: %w", err)
		}
		local.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return remote.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
		})
	}
	if err := local.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
