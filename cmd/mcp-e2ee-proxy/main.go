// Command mcp-e2ee-proxy is a local stdio MCP server that passes every tool
// call through the encrypted channel, so any MCP client can use it. The code
// the server printed goes in the environment variable MCP_E2EE_CODE.
package main

import (
	"context"
	"log"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/proxy"
)

func main() {
	log.SetFlags(0) // stdout belongs to MCP; everything for people goes to stderr
	if len(os.Args) != 2 {
		log.Fatal("usage: MCP_E2EE_CODE=<code from the server> mcp-e2ee-proxy http://address")
	}
	code, err := channel.ParseCode(os.Getenv("MCP_E2EE_CODE"))
	if err != nil {
		log.Fatal("MCP_E2EE_CODE: ", err)
	}
	server := &channel.Dialer{URL: os.Args[1], Code: code}
	if err := proxy.Run(context.Background(), server, &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
