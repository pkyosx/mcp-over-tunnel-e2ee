# MCP over a tunnel, end-to-end encrypted

English · [繁體中文](README.zh-TW.md)

A tunnel is the easy way to reach an MCP server on your own computer, but one that decrypts HTTPS along the way can read every tool call. This example doesn't trust the tunnel: it runs standard TLS 1.3 inside the connection, so the tunnel sees only ciphertext.

**[Read the article](docs/article.md)** for how it works, step by step.

## See it for yourself

You need [Go](https://go.dev/dl/) 1.26 or newer. Everything runs locally, so you don't need a tunnel to try it.

```bash
git clone https://github.com/pkyosx/mcp-over-tunnel-e2ee
cd mcp-over-tunnel-e2ee
go run ./cmd/demo
```

Once a tunnel has decrypted HTTPS, it is holding plain HTTP. So the demo runs over HTTP: it makes the same tool call with and without encryption and prints what a tunnel in the middle sees. The tunnel then tries to impersonate the server, change an answer and replay a call. A recorded run is in [`docs/demo-output.txt`](docs/demo-output.txt).

## Connect it to Claude Code

Claude Code is the MCP client. You add two programs: the MCP server on your own computer, and a proxy next to Claude Code that does the encryption.

From the folder you cloned, install both. They go to `$(go env GOPATH)/bin`, which has to be on your `PATH`:

```bash
go install ./cmd/mcp-e2ee-server ./cmd/mcp-e2ee-proxy
```

Start the server:

```bash
mcp-e2ee-server
```

It prints a code and the command that adds it to Claude Code. Leave it running, paste the command into another terminal, and ask Claude to play guess-the-number:

```text
Code: K7QXM2VHD4RZT6WNB3JYPC5LGE

Add it to Claude Code:
  claude mcp add my-mcp --env MCP_E2EE_CODE=K7QXM2VHD4RZT6WNB3JYPC5LGE -- mcp-e2ee-proxy http://127.0.0.1:8787
```

Any other MCP client can run `mcp-e2ee-proxy` as a stdio server with the same environment variable. The code works like a password: whoever has it can connect.

| To… | Do this |
| --- | --- |
| protect your own MCP server | Start the server with `-forward http://127.0.0.1:3000/mcp` |
| connect from another computer | Install `mcp-e2ee-proxy` there too, start the server with `-listen 0.0.0.0:8787`, and use its address in the command |
| go through a tunnel | Point the tunnel at the server, and use the tunnel's address in the command. The tunnel has to support WebSockets |
| keep the same code after a restart | Set `MCP_E2EE_CODE` to it when you start the server. Use a code the server printed, not one you made up |

If a tunnel used to lead straight to your MCP server, close it. Otherwise the unencrypted way in stays open.

## What is in here

| Path | What it does |
| --- | --- |
| [`channel/`](channel/channel.go) | The encrypted connection: TLS 1.3 inside a WebSocket, with one code shared by both ends |
| [`callid/`](callid/callid.go) | Makes a retried tool call run only once. Used by the demo and the game, not by `mcp-e2ee-proxy` or `-forward` |
| [`game/`](game/game.go) | The guess-the-number MCP server, built with the official Go SDK |
| [`proxy/`](proxy/proxy.go) | The MCP proxy that runs next to Claude Code and passes tool calls through the channel |
| [`cmd/`](cmd) | The server, the proxy and the demo |
| [`internal/faketunnel/`](internal/faketunnel/faketunnel.go) | Sits in the middle of an HTTP connection, looks inside and misbehaves on request |

Run the tests with `go test -race ./...`.

## Limits

This is an example to learn from, not a finished product. It doesn't hide connection times, traffic size or IP addresses, it can't protect a compromised computer, and it passes on MCP tools only. The article covers [what it doesn't protect](docs/article.md#what-it-doesnt-protect) and [what to know before you rely on it](docs/article.md#before-you-rely-on-it).

## Where this comes from

[OffiCraft](https://github.com/pkyosx/OffiCraft), an open-source AI office that runs on your own computers, uses this approach in its [encrypted channel](https://github.com/pkyosx/OffiCraft/blob/main/docs/guide/security.md#encrypted-channel).

[MIT license](LICENSE)
