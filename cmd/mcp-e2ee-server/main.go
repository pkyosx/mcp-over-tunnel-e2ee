// Command mcp-e2ee-server puts an MCP server behind the encrypted channel: the
// built-in guessing game, or with -forward an MCP server you already run.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"

	"github.com/pkyosx/mcp-over-tunnel-e2ee/channel"
	"github.com/pkyosx/mcp-over-tunnel-e2ee/game"
)

func main() {
	log.SetFlags(0)
	listen := flag.String("listen", "127.0.0.1:8787", "address to listen on")
	forward := flag.String("forward", "", "URL of an MCP server to protect, such as http://127.0.0.1:3000/mcp (default: the guessing game)")
	flag.Parse()

	code := channel.NewCode()
	if s := os.Getenv("MCP_E2EE_CODE"); s != "" {
		var err error
		if code, err = channel.ParseCode(s); err != nil {
			log.Fatal("MCP_E2EE_CODE: ", err)
		}
	}
	handler := game.New().Handler()
	if *forward != "" {
		target, err := url.Parse(*forward)
		if err != nil || target.Host == "" {
			log.Fatalf("-forward %q is not a URL", *forward)
		}
		handler = &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
			u := *target
			r.Out.URL, r.Out.Host = &u, ""
		}}
	}
	server, err := channel.NewServer(code, handler)
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	address := ln.Addr().(*net.TCPAddr)
	host := address.String()
	if address.IP.IsUnspecified() {
		host = fmt.Sprintf("<this computer's address>:%d", address.Port)
	}
	fmt.Printf(`Code: %s

Add it to Claude Code:
  claude mcp add my-mcp --env MCP_E2EE_CODE=%s -- mcp-e2ee-client http://%s
`, code, code, host)
	log.Fatal(http.Serve(ln, server))
}
