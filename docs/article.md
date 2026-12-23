# Who can read your MCP traffic inside a tunnel?

[繁體中文](article.zh-TW.md)

Say you run an MCP server on your own computer and want an AI elsewhere to use it. A tunnel is the easy way: one command gives you a public address, and you never touch domains, certificates or HTTPS.

But everything you send passes through someone else's service, and a tunnel that decrypts HTTPS along the way can read all of it. So this article starts from one rule: **don't trust the tunnel**, whichever one you use.

The answer is your own layer of encryption inside the tunnel, which works the same over any tunnel that supports WebSockets. Here is how it works, and you can watch the difference on your own computer:

```bash
git clone https://github.com/pkyosx/mcp-over-tunnel-e2ee
cd mcp-over-tunnel-e2ee
go run ./cmd/demo
```

You need [Go](https://go.dev/dl/) 1.26 or newer. Everything runs locally, so you don't need a tunnel to try it.

## Without encryption: the tunnel sees everything

In the example, Claude Code plays guess-the-number:

- **MCP client:** Claude Code itself. Nothing about it changes.
- **MCP proxy:** a small program on the same computer as Claude Code. It does the encryption.
- **MCP server:** the game, on your own computer. `reset_number` picks a new number from 1 to 100, and `guess_number` answers too high, too low or correct. With encryption on, a wrapper around it decrypts and checks who is calling. The game itself doesn't change.

First, leave out the proxy and let the client connect straight through the tunnel. In the demo, a small program stands in for Claude Code.

Once a tunnel has decrypted HTTPS, it is holding plain HTTP. So the demo simply runs over HTTP and puts a fake tunnel in the middle to print what goes by. Here is what it sees when the client guesses 50:

```text
[client → server] POST /mcp HTTP/1.1
    …
    Mcp-Method: tools/call
    Mcp-Name: guess_number
    Mcp-Protocol-Version: 2026-07-28
    …
    {"jsonrpc":"2.0","id":2,"method":"tools/call","params":{…,"name":"guess_number","arguments":{"number":50}}}
[server → client] HTTP/1.1 200 OK
    …
    {"jsonrpc":"2.0","id":2,"result":{…,"structuredContent":{"attempts":1,"result":"too high"},…}}
```

The tool, the arguments and the result are all in plain view. The tunnel doesn't even need to open the body: as of version 2026-07-28, MCP [puts the method and tool name in the HTTP headers](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http).

In a game, that hardly matters. With your own MCP server, it could be your files, your database, or a key that a tool returned.

## The idea: TLS inside the tunnel

HTTPS gets its security from TLS, which rests on a few ideas:

- **Key exchange.** Each end sends a one-time public key, then combines the one it receives with its own one-time private key. Both arrive at the same shared key. Anyone in the middle sees only the two public keys, which aren't enough to work it out.
- **Signature.** Each end proves that its one-time key really came from it, and wasn't swapped on the way.
- **Encryption.** The shared key locks the content. Change one character, and the other end notices.

Together, these shut out anyone in the middle, as long as **each end can tell that a signature really belongs to the other**. Here, the two ends are the proxy and the server. Websites leave that part to certificate authorities. Here, one code does the job.

### A second channel for the code

The tunnel can't be trusted to deliver a public key, because it could swap the key for its own. So something has to reach the other end by a different route:

- **First channel: the tunnel.** It carries everything else, including both public keys.
- **Second channel: you.** The server prints a random code when it starts. You copy it to the proxy yourself, and it never goes through the tunnel.

From the code, each end can work out which long-term public key the other must have. When that key arrives through the tunnel, the end checks it against the code and hangs up if it was swapped. The signature made with it then vouches for the one-time key. That is how a public key can cross a channel you don't trust.

[OffiCraft](#how-officraft-does-it), a project of mine described below, uses the same idea. Its install command carries a one-time code and what the machine needs to recognize the server, so the two can check each other. Once OffiCraft requires its encrypted channel, the password you type to add a browser does this too, without ever being sent.

![Encryption flow](assets/flow.en.svg)

I didn't invent any cryptography. On the outside is a WebSocket, over HTTP or HTTPS. Inside it is standard TLS 1.3 from Go's own library. The proxy passes on each tool name and its arguments, and the server still receives ordinary MCP requests, so your MCP server doesn't need to change either. The core is in [`channel/channel.go`](../channel/channel.go).

## With encryption: the tunnel sees a handshake and ciphertext

Now put the proxy back and make the same guess. First, a WebSocket opens:

```text
[proxy → server] GET /channel HTTP/1.1
    …
    Connection: Upgrade
    …
    Upgrade: websocket
    …
[server → proxy] HTTP/1.1 101 Switching Protocols
```

The tunnel can tell that someone connected to `/channel`, but not that MCP is inside. Next comes the key exchange, which is still readable:

```text
[proxy → server] ClientHello, readable
    random        0e520eea85468616c4d19cc5…
    ciphers       TLS_AES_128_GCM_SHA256, TLS_AES_256_GCM_SHA384, TLS_CHACHA20_POLY1305_SHA256
    version       TLS 1.3
    one-time key  X25519MLKEM768, 1216 bytes: c6838720659bb82501815202…
    one-time key  X25519, 32 bytes: 1399f1e293dac22059aae4f5…
[server → proxy] ServerHello, readable
    random        e60a34241d2f96cc5d383434…
    cipher        TLS_AES_128_GCM_SHA256
    version       TLS 1.3
    one-time key  X25519MLKEM768, 1120 bytes: e1f88ad900dbb6de2f5d8b09…
```

- `random` changes with every connection, so a recorded connection can't be replayed.
- `one-time key` is the one-time public key from the diagram. `X25519MLKEM768`, Go's default, combines the widely used X25519 with ML-KEM, which is designed to withstand quantum computers. The extra `X25519` key is there for servers that don't support the combination.

The tunnel now has both public keys and still can't work out the shared key. Everything after this is ciphertext, except `ChangeCipherSpec`, a fixed message kept for old network equipment:

```text
[server → proxy] ChangeCipherSpec (a leftover for old middleboxes, carries nothing)
[server → proxy] ciphertext, 23 bytes: ad582d75f99d494df1cba0d648bf5ed5…
[server → proxy] ciphertext, 82 bytes: 913916dd85e481a8930add58fb9e6170…
[server → proxy] ciphertext, 206 bytes: 124722b03640330dc3ebe2b7a6ca6005…
[server → proxy] ciphertext, 89 bytes: 37cec54ca7ea25b5d78f409933b71032…
[server → proxy] ciphertext, 53 bytes: c9f8af12af92c7a46a2de372d087e50c…
[proxy → server] ChangeCipherSpec (a leftover for old middleboxes, carries nothing)
[proxy → server] ciphertext, 206 bytes: 361e80c4c2fdcd5818325da719b01276…
[proxy → server] ciphertext, 89 bytes: ad9889a653f2f47fead5969105538ac8…
[proxy → server] ciphertext, 53 bytes: 207c642b95ea065e1c7dd2c9fb242e83…
[proxy → server] ciphertext, 552 bytes: 2c1042a433263f7117d52822b066ad21…
[server → proxy] ciphertext, 495 bytes: 8d1eca7d55da3b81014e9489d8e67d02…
[proxy → server] ciphertext, 542 bytes: bebb8d5bf8c22e073e715bf69d98b70e…
[server → proxy] ciphertext, 1249 bytes: 94befeb9fa0cb9df6520b8c2263d7fc6…
[proxy → server] ciphertext, 614 bytes: 922a7682f37fb7e3097a4b435aee8214…
[server → proxy] ciphertext, 450 bytes: 88815b44a7124e8ec695c251e9b8545e…
```

On each side, everything up to the 53-byte record [is still the handshake](https://www.rfc-editor.org/rfc/rfc8446#section-2), where the two ends agree on a key and check each other: the long-term public key worked out from the code, the signature and a closing message, all encrypted. The MCP traffic comes after that: the proxy connects, asks for the list of tools and passes on the call. The last two records, 614 and 450 bytes, are "guess 50" and "too high".

Finally, the demo searches every byte the tunnel saw:

| Search for | Without encryption | With encryption |
| --- | --- | --- |
| `guess_number` | found | not found |
| `"number":50` | found | not found |
| `too high` | found | not found |
| the code | — | not found |

The full output is in [`demo-output.txt`](demo-output.txt). The random values and keys will be different when you run it.

## What if the tunnel attacks?

Hiding the content isn't enough. The tunnel also shouldn't be able to impersonate anyone or change anything. The demo tries every attack below against the encrypted version:

| The tunnel… | Without encryption | With encryption |
| --- | --- | --- |
| pretends to be the server | Nothing gives it away | It doesn't have the code: the proxy hangs up |
| changes "too high" to "too low" | The client believes it and never finds the number | The check fails: the proxy hangs up |
| sends the same guess again | It counts as a second guess | The check fails: the count doesn't change |
| replays a recorded connection | It counts as a second guess | The handshake fails: nothing runs |
| connects to the server itself | It gets in | It doesn't have the code: the server refuses |

## One problem TLS can't solve

Sometimes a call runs twice without any attack. The server does the work, but the answer gets lost on the way back. The client assumes the call failed and sends it again. To TLS that is a perfectly valid request. MCP even requires it: after a broken response, the client [has to send the call again as a new request with a new request ID](https://modelcontextprotocol.io/specification/2026-07-28/changelog), so MCP's own IDs can't reveal the duplicate.

An extra guess does no harm. An extra payment does. The fix is to **give each call an ID that stays the same when it is resent**. If the server has seen an ID before, it returns the earlier result instead of running the tool again:

```text
Plain retry: one guess, but the game counted 2
Retry with the same call id: the game counted 1 and the client got {"attempts":1,"result":"too high"}
```

This only covers automatic resends by a program. If those fail too and the AI decides to call the tool again, that is a new call with a new ID. For payments, you still need something like an order number to catch duplicates.

Call IDs are this example's own convention, not part of MCP. Only that part of the demo sends them: `mcp-e2ee-proxy` doesn't, and `-forward` doesn't add duplicate protection to your own server. The code is in [`callid/callid.go`](../callid/callid.go).

## Connect it to Claude Code

Claude Code is the client, so all you install is the server and the proxy. Install them from the folder you cloned. They go to `$(go env GOPATH)/bin`, which has to be on your `PATH`:

```bash
go install ./cmd/mcp-e2ee-server ./cmd/mcp-e2ee-proxy
```

Start the server:

```bash
mcp-e2ee-server
```

It prints a code, along with the command that adds it to Claude Code:

```text
Code: K7QXM2VHD4RZT6WNB3JYPC5LGE

Add it to Claude Code:
  claude mcp add my-mcp --env MCP_E2EE_CODE=K7QXM2VHD4RZT6WNB3JYPC5LGE -- mcp-e2ee-proxy http://127.0.0.1:8787
```

Paste that command into another terminal, and ask Claude to play guess-the-number. I did exactly that, and Claude Code played a full game.

**To protect your own MCP server**, tell the server where it is. Your MCP server stays as it is:

```bash
mcp-e2ee-server -forward http://127.0.0.1:3000/mcp
```

**To go through a tunnel**, point it at `mcp-e2ee-server` and replace the address in the command with the tunnel's. Both http and https work. If Claude Code runs on another computer, install `mcp-e2ee-proxy` there too. Then close any tunnel that leads straight to your MCP server, or the unencrypted way in stays open.

**When it won't work:** the client has to be able to run a program. If all it takes is a URL, there is nowhere to add this layer. Claude's custom connectors, for example, [connect from Anthropic's cloud](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp).

## What it doesn't protect

- **When, how much and from where.** The tunnel still sees connection times, traffic size and IP addresses.
- **Availability.** The tunnel can slow down or cut the connection.
- **The computers at each end.** The content is in plain text there, and so is the code.
- **A leaked code.** Whoever has it can connect, or pose as either end. Treat it like a password: don't send it through the same tunnel, and use a path you already trust. Traffic recorded earlier still can't be decrypted with it, because every connection uses one-time keys.
- **The program itself.** Get it from a source you trust.

That last point is hard for web pages. A web page's scripts come through the tunnel every time it loads, so anyone who can change what the tunnel delivers can **replace them as the page loads**, and the encryption with them. Adding the page to your phone's home screen doesn't help, because it is still the same web page. These do:

- Open it over a connection that is only decrypted on your own devices, or directly on the same computer. This works best.
- Use a signed native app, so that the program never comes through the tunnel.
- Have the page's service worker pin the page's version and check signatures on updates. This narrows the gap but doesn't close it, because the worker's own updates still come through the tunnel.

## How OffiCraft does it

This approach comes from [OffiCraft](https://github.com/pkyosx/OffiCraft), the open-source AI office I'm building. A team of Claude Code and Codex agents works on your own computers, and you direct them from your phone or anywhere else. Those connections often go through a tunnel, carrying conversations, tasks and secrets. So OffiCraft has the same protection built in, called the [encrypted channel](https://github.com/pkyosx/OffiCraft/blob/main/docs/guide/security.md#encrypted-channel).

In this example, both ends share one code. OffiCraft gives every machine and browser a key of its own, and takes care of the rest:

- **Joining is automatic.** A new machine joins with a one-line install command, which already contains a one-time code and what the machine needs to recognize the server. A browser joins when you sign in.
- **It can require the encrypted channel.** Browsers and machines then can't connect any other way. On a new installation, this turns on by itself once your browser and machines have joined. After an upgrade, you choose when.
- **Your password stays out of the tunnel.** Once the channel is required, a new browser can join with your password without ever sending it, using [OPAQUE](https://www.rfc-editor.org/rfc/rfc9807). Until then, the tunnel can read a new browser's first sign-in.
- **Removing a machine cuts it off.** Its key stops working at once, and its connections close.

It also shares the limits above. The web page's scripts and the installer for a new machine still come through the tunnel, so either could be replaced on the way. Share links and webhooks aren't covered. The [user guide](https://github.com/pkyosx/OffiCraft/blob/main/docs/guide/security.md#what-the-channel-does-not-protect) has the full list.

## Before you rely on it

I kept this example small enough to read in full. For real use, keep in mind:

- **All proxies share one code.** To shut out one computer, you have to change the code on all of them.
- **The code changes on every restart.** To keep it, start the server with the same `MCP_E2EE_CODE` environment variable. Reuse a code the server printed. One you make up could be guessed.
- **Call IDs** are kept in memory. They are lost on restart, and only the latest 1,024 are remembered.
- **Hanging up may not cancel a call.** The tool can keep running after the connection drops. A call that has a call ID always runs to the end, so that a resend can collect the result.
- **Only tools are passed on**, not resources, prompts or progress updates. The list of tools is read once, at startup.
- **`Authorization` headers aren't supported yet**, so it can't connect to an MCP server that needs a token.
- **There is no connection limit.** Strangers can't get in, but they can use up resources by opening many connections. One that goes quiet is closed after about 20 seconds.

Spotted a mistake? Please [open an issue](https://github.com/pkyosx/mcp-over-tunnel-e2ee/issues).
