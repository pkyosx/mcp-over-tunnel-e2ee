# MCP 經過 tunnel 的端對端加密

[English](README.md) · 繁體中文

想連到自己電腦上的 MCP server，最省事的方法是 tunnel。但只要 tunnel 在途中解開 HTTPS，每一次工具呼叫它都看得到。這個範例不相信 tunnel：在連線裡面再跑一層標準的 TLS 1.3，tunnel 只看得到密文。

**[閱讀文章](docs/article.zh-TW.md)**，一步一步了解原理。

## 自己跑一次

只需要 [Go](https://go.dev/dl/) 1.26 以上。全部在本機執行，不用先準備 tunnel。

```bash
git clone https://github.com/pkyosx/mcp-over-tunnel-e2ee
cd mcp-over-tunnel-e2ee
go run ./cmd/demo
```

tunnel 解開 HTTPS 之後，拿到的就是一般的 HTTP。所以 demo 直接跑在 HTTP 上：同一次工具呼叫，分別在沒有加密和有加密時各跑一次，並印出中間的 tunnel 看到什麼。接著 tunnel 會試著冒充 server、竄改回答、重播呼叫。執行紀錄在 [`docs/demo-output.txt`](docs/demo-output.txt)。

## 接上 Claude Code

MCP client 就是 Claude Code。你要加上兩個程式：在你自己電腦上的 MCP server，以及和 Claude Code 放在一起、負責加密的 proxy。

在剛才 clone 的資料夾裡安裝這兩個程式。它們會放在 `$(go env GOPATH)/bin`，這個資料夾要在你的 `PATH` 裡：

```bash
go install ./cmd/mcp-e2ee-server ./cmd/mcp-e2ee-proxy
```

啟動 server：

```bash
mcp-e2ee-server
```

它會印出一組 code，以及加入 Claude Code 的指令。讓 server 繼續執行，把指令貼到另一個終端機，再請 Claude 玩猜數字：

```text
Code: K7QXM2VHD4RZT6WNB3JYPC5LGE

Add it to Claude Code:
  claude mcp add my-mcp --env MCP_E2EE_CODE=K7QXM2VHD4RZT6WNB3JYPC5LGE -- mcp-e2ee-proxy http://127.0.0.1:8787
```

其他 MCP client 也能用：設定相同的環境變數，把 `mcp-e2ee-proxy` 當成 stdio server 執行。code 等於密碼，拿到的人就能連線。

| 想要… | 這樣做 |
| --- | --- |
| 保護你自己的 MCP server | 啟動 server 時加上 `-forward http://127.0.0.1:3000/mcp` |
| 從另一台電腦連線 | 那台也要安裝 `mcp-e2ee-proxy`；啟動 server 時加上 `-listen 0.0.0.0:8787`，並把指令裡的位址換成 server 的位址 |
| 經過 tunnel | 把 tunnel 指向 server，並把指令裡的位址換成 tunnel 的位址。tunnel 必須支援 WebSocket |
| 重新啟動後沿用同一組 code | 啟動 server 時，把環境變數 `MCP_E2EE_CODE` 設成那組 code。請用 server 印過的 code，不要自己編 |

如果原本有 tunnel 直接通往你的 MCP server，請把它關掉，否則沒加密的入口還開著。

## 裡面有什麼

| 路徑 | 用途 |
| --- | --- |
| [`channel/`](channel/channel.go) | 加密連線：在 WebSocket 裡跑 TLS 1.3，兩端共用一組 code |
| [`callid/`](callid/callid.go) | 讓重送的工具呼叫只執行一次。demo 和猜數字遊戲有用到，`mcp-e2ee-proxy` 和 `-forward` 沒有 |
| [`game/`](game/game.go) | 猜數字的 MCP server，用官方 Go SDK 寫成 |
| [`proxy/`](proxy/proxy.go) | 和 Claude Code 放在一起的 MCP proxy，把工具呼叫送進加密連線 |
| [`cmd/`](cmd) | server、proxy 和 demo 的執行檔 |
| [`internal/faketunnel/`](internal/faketunnel/faketunnel.go) | 假的 tunnel：站在 HTTP 連線中間偷看內容，也能依指示搗亂 |

用 `go test -race ./...` 執行測試。

## 限制

這是用來學習的範例，不是完成的產品。它藏不住連線時間、流量大小和 IP 位址，保護不了被入侵的電腦，而且只轉送 MCP 的工具。文章裡有完整說明：[它保護不了什麼](docs/article.zh-TW.md#它保護不了什麼)、[正式使用之前](docs/article.zh-TW.md#正式使用之前)。

## 這個做法從哪裡來

[OffiCraft](https://github.com/pkyosx/OffiCraft) 是在你自己電腦上執行的開源 AI 辦公室，它的[加密通道](https://github.com/pkyosx/OffiCraft/blob/main/docs/guide/security.md#encrypted-channel)就是用這個做法。

[MIT 授權](LICENSE)
