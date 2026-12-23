# MCP 經過 tunnel 時，誰看得到內容？

[English](article.md)

在自己的電腦上架 MCP server，想讓外面的 AI 連進來用，最省事的方法是 tunnel：一行指令就有公開網址，不用處理網域、憑證和 HTTPS。

但你傳的內容，全都會經過別人的服務。只要 tunnel 在途中解開 HTTPS，就什麼都看得到。所以這篇文章的前提只有一個：**不相信 tunnel**，不管用的是哪一種。

做法是在 tunnel 裡面，再加一層自己的加密。只要 tunnel 支援 WebSocket，效果都一樣。下面說明原理，你也可以在自己的電腦上看到加密前後的差別：

```bash
git clone https://github.com/pkyosx/mcp-over-tunnel-e2ee
cd mcp-over-tunnel-e2ee
go run ./cmd/demo
```

只需要 [Go](https://go.dev/dl/) 1.26 以上。全部在本機執行，不用先準備 tunnel。

## 沒有加密：tunnel 什麼都看得到

範例是讓 Claude Code 玩猜數字：

- **MCP client**：就是 Claude Code 自己，不用改。
- **MCP proxy**：一個小程式，和 Claude Code 在同一台電腦，負責加密。
- **MCP server**：猜數字遊戲，在你自己的電腦上。`reset_number` 重新選一個 1 到 100 的數字，`guess_number` 回答太大、太小或猜中。加密時，外面會多包一層，負責解密和確認對方身分，遊戲本身不用改。

先不用 proxy，讓 client 直接經過 tunnel 連線。demo 裡用一個小程式代替 Claude Code。

tunnel 解開 HTTPS 之後，拿到的就是一般的 HTTP。所以 demo 直接跑在 HTTP 上，中間放一個假的 tunnel，把經過的內容印出來。client 猜 50 時，假 tunnel 看到的是：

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

工具、參數、結果，一覽無遺。tunnel 甚至不用打開內文，因為從 2026-07-28 版開始，MCP 會[把方法和工具名稱寫在 HTTP 標頭](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http)。

猜數字被看到無所謂。換成你自己的 MCP，被看到的可能是檔案、資料庫內容，或工具回傳的金鑰。

## 原理：在 tunnel 裡面再跑一次 TLS

HTTPS 的安全來自 TLS，而 TLS 靠的是這幾個概念：

- **Key exchange（交換鑰匙）**：兩端各送出一把一次性公鑰，再用自己的一次性私鑰，就能算出同一把密鑰。中間的人只看到兩把公鑰，算不出密鑰。
- **Signature（簽章）**：兩端各自證明，一次性公鑰真的是自己送的，沒有在途中被掉包。
- **Encryption（加密）**：用密鑰把內容鎖起來，只要改一個字，對方就會發現。

合起來，就能把中間的人擋在外面，前提是**兩端能確認簽章真的屬於對方**。這裡的兩端，就是 proxy 和 server。一般網站把這件事交給憑證機構，這裡只靠一組 code。

### 用第二條通道傳 code

不能放心讓 tunnel 傳公鑰，因為它可以換成自己的公鑰。所以要有一樣東西，走另一條路交給對方：

- **第一條通道是 tunnel**：其他內容都走這裡，包括雙方的公鑰。
- **第二條通道是你自己**：server 啟動時會印出一組隨機的 code，由你複製到 proxy，不經過 tunnel。

有了 code，兩端就能算出對方該有哪一把長期公鑰。這把公鑰從 tunnel 送到時，拿 code 一比對，被掉包就斷線。再用它驗證簽章，就能確認一次性公鑰也沒被換掉。這樣一來，公鑰就算經過不可信的通道，也能安全送達。

我正在開發的 [OffiCraft](#officraft-怎麼做) 也用同樣的概念（後面會介紹）。安裝指令裡有一次性代碼，以及辨認 server 所需的資訊，讓機器和 server 能互相確認。要求只走加密通道之後，加入新瀏覽器時輸入的密碼也有同樣的作用，而且密碼不會傳出去。

![加密流程圖](assets/flow.zh.svg)

我沒有自己發明加密方法。外層是 WebSocket，走 HTTP 或 HTTPS 都可以；裡面是標準的 TLS 1.3，用 Go 內建的函式庫。proxy 會把工具名稱和參數照樣轉給 server，server 收到的仍是一般的 MCP 請求，所以你的 MCP server 不用改。核心程式在 [`channel/channel.go`](../channel/channel.go)。

## 加密之後：tunnel 只看得到交握和密文

現在加上 proxy，同樣再猜一次 50。首先，建立 WebSocket 連線：

```text
[proxy → server] GET /channel HTTP/1.1
    …
    Connection: Upgrade
    …
    Upgrade: websocket
    …
[server → proxy] HTTP/1.1 101 Switching Protocols
```

tunnel 知道有人連到 `/channel`，但看不出裡面是 MCP。接著是交換鑰匙，這一段還是明文：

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

- `random` 每次連線都不同，所以錄下來的連線無法重播。
- `one-time key` 就是流程圖裡的一次性公鑰。`X25519MLKEM768` 是 Go 的預設值，結合了常用的 X25519，以及為了抵抗量子電腦而設計的 ML-KEM。另外那把 `X25519`，是給不支援這種組合的 server 用的。

tunnel 拿到了兩把公鑰，還是算不出密鑰。之後全部都是密文，只有 `ChangeCipherSpec` 例外，它是為了相容舊網路設備而保留的固定訊息：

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

兩端各自到 53 bytes 那一筆為止，[都還在交握](https://www.rfc-editor.org/rfc/rfc8446#section-2)，也就是協商密鑰、確認彼此身分的階段。這些是用 code 算出的長期公鑰、簽章和結束訊息，而且都已經加密。之後才是 MCP 的內容：proxy 連上 server、取得工具清單，再轉送呼叫。最後兩筆 614 和 450 bytes，就是「猜 50」和「太大」。

最後，demo 會搜尋 tunnel 看到的每一個 byte：

| 搜尋 | 沒有加密 | 有加密 |
| --- | --- | --- |
| `guess_number` | 找得到 | 找不到 |
| `"number":50` | 找得到 | 找不到 |
| `too high` | 找得到 | 找不到 |
| code | — | 找不到 |

完整輸出在 [`demo-output.txt`](demo-output.txt)。你自己執行時，亂數和公鑰會不一樣。

## 如果 tunnel 主動攻擊？

光是看不到內容還不夠，也不能讓它冒充別人或竄改內容。下面每一種攻擊，demo 都會對加密的版本試一次：

| tunnel 的動作 | 沒有加密 | 有加密 |
| --- | --- | --- |
| 冒充 server | 看不出異狀 | 沒有 code，proxy 斷線 |
| 把「太大」改成「太小」 | client 信以為真，永遠猜不中 | 驗證失敗，proxy 斷線 |
| 把同一次猜測再送一次 | 多算一次 | 驗證失敗，次數不變 |
| 重播錄下來的連線 | 多算一次 | 交握失敗，什麼都沒執行 |
| 自己連上 server | 直接進得去 | 沒有 code，server 拒絕 |

## TLS 解決不了的問題

有時候沒有人攻擊，同一次呼叫也會執行兩次：server 做完了，回答卻在途中遺失，client 以為失敗，就再送一次。對 TLS 來說，這是完全合法的請求。MCP 規格也這樣要求：回應中斷後，client 要[當成新的請求重新送出，並換新的請求 ID](https://modelcontextprotocol.io/specification/2026-07-28/changelog)，所以從 MCP 自己的 ID 看不出重複。

多猜一次無妨，多付一次款就糟了。解法是**給每次呼叫一個編號，重送時沿用同一個**。server 看到處理過的編號，就直接回傳上次的結果，不再執行一次：

```text
Plain retry: one guess, but the game counted 2
Retry with the same call id: the game counted 1 and the client got {"attempts":1,"result":"too high"}
```

這只能處理程式的自動重送。如果重送也失敗，AI 決定再呼叫一次，那就是新的呼叫，會有新的編號。付款這類操作，還是要靠訂單號碼之類的資料來防止重複。

呼叫編號是這個範例自己的做法，不是 MCP 的標準。只有 demo 的這一段會送出編號；`mcp-e2ee-proxy` 不會，`-forward` 也不會替你的 server 防止重複。程式在 [`callid/callid.go`](../callid/callid.go)。

## 接上 Claude Code

client 就是 Claude Code，所以只要安裝 server 和 proxy。在剛才 clone 的資料夾裡安裝，程式會放在 `$(go env GOPATH)/bin`，這個資料夾要在你的 `PATH` 裡：

```bash
go install ./cmd/mcp-e2ee-server ./cmd/mcp-e2ee-proxy
```

啟動 server：

```bash
mcp-e2ee-server
```

它會印出一組 code，以及加入 Claude Code 的指令：

```text
Code: K7QXM2VHD4RZT6WNB3JYPC5LGE

Add it to Claude Code:
  claude mcp add my-mcp --env MCP_E2EE_CODE=K7QXM2VHD4RZT6WNB3JYPC5LGE -- mcp-e2ee-proxy http://127.0.0.1:8787
```

把那行指令貼到另一個終端機執行，再請 Claude 玩猜數字。我就是這樣做的，Claude Code 順利玩完了一局。

**要保護你自己的 MCP server**，告訴它位址就好，原本的程式不用改：

```bash
mcp-e2ee-server -forward http://127.0.0.1:3000/mcp
```

**要經過 tunnel**，把 tunnel 指向 `mcp-e2ee-server`，再把指令裡的網址換成 tunnel 的網址，http 或 https 都可以。如果 Claude Code 在另一台電腦上，那台也要安裝 `mcp-e2ee-proxy`。接著關掉直接通往 MCP server 的 tunnel，否則沒加密的入口還開著。

**不適用的情況**：client 必須能執行程式。只能填網址的 client，沒有地方加這一層。例如 Claude 的 custom connector，就是[從 Anthropic 的雲端連過來](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp)。

## 它保護不了什麼

- **連線的時間、大小和來源**：tunnel 還是看得到你何時連線、傳了多少，以及 IP 位址。
- **連線不中斷**：tunnel 可以拖慢或切斷連線。
- **兩端的電腦**：內容在那裡是明文，code 也在那裡。
- **外洩的 code**：拿到 code 的人可以連線，也可以冒充任何一端。請把它當成密碼：不要經過同一條 tunnel 傳送，改用你已經信任的管道。不過，之前錄下的流量仍然解不開，因為每次連線都用一次性的金鑰。
- **程式本身**：請從可信的來源取得。

最後一點對網頁特別棘手。網頁的程式每次載入都會經過 tunnel，能更改 tunnel 內容的人，就能**在載入時換掉程式**，加密也就失去作用。把網頁加到手機主畫面也沒用，因為它還是同一個網頁。有幫助的做法是：

- 透過只在自己裝置上解密的連線開啟，或直接在同一台電腦上開啟。這最有效。
- 使用有簽章的原生 app，讓程式不經過 tunnel。
- 讓網頁的 service worker 鎖定版本，並檢查更新的簽章。這能縮小風險，但無法完全消除，因為 service worker 自己的更新仍會經過 tunnel。

## OffiCraft 怎麼做

這個做法來自我正在開發的開源 AI 辦公室 [OffiCraft](https://github.com/pkyosx/OffiCraft)。一群 Claude Code 和 Codex 成員在你自己的電腦上工作，你可以用手機或其他電腦指揮他們。這些連線常常經過 tunnel，裡面有對話、任務和各種機密資料，所以 OffiCraft 內建了同樣的保護，叫做[加密通道](https://github.com/pkyosx/OffiCraft/blob/main/docs/guide/security.md#encrypted-channel)。

在這個範例裡，兩端共用一組 code。OffiCraft 則讓每台機器和每個瀏覽器都有自己的金鑰，其他事也幫你處理好：

- **自動加入**：新機器執行一行安裝指令就能加入，指令裡已經有一次性代碼，以及辨認 server 所需的資訊。瀏覽器則在登入時加入。
- **可以要求只走加密通道**：瀏覽器和機器都不能用其他方式連線。全新安裝時，瀏覽器和機器都加入後會自動開啟。從舊版升級時，由你決定何時開啟。
- **密碼不經過 tunnel**：要求只走加密通道之後，新瀏覽器可以用密碼加入，而且透過 [OPAQUE](https://www.rfc-editor.org/rfc/rfc9807)，密碼不會傳出去。在那之前，tunnel 看得到新瀏覽器的第一次登入。
- **移除機器就立刻斷線**：它的金鑰馬上失效，連線也會關閉。

前面說的限制，OffiCraft 也有。網頁程式和新機器的安裝程式仍會經過 tunnel，都可能在途中被換掉；分享連結和 webhook 則不在保護範圍內。完整清單在[使用者文件](https://github.com/pkyosx/OffiCraft/blob/main/docs/guide/security.md#what-the-channel-does-not-protect)。

## 正式使用之前

我刻意把範例寫得很小，讓你可以整份讀完。要正式使用，請留意：

- **所有 proxy 共用一組 code**：想擋掉其中一台電腦，就得幫全部的 proxy 換 code。
- **每次重新啟動都會換 code**：想沿用同一組，啟動 server 時設定相同的環境變數 `MCP_E2EE_CODE`。請沿用 server 印過的 code，自己編的可能被猜中。
- **呼叫編號**：只存在記憶體裡，重新啟動就會消失，而且只記得最近 1,024 筆。
- **斷線不等於取消**：斷線後，工具可能還會繼續執行。有編號的呼叫一定會做完，這樣重送時才拿得到結果。
- **只轉送工具**：不包含 resources、prompts 和進度更新，工具清單也只在啟動時讀取一次。
- **還不支援 `Authorization` 標頭**：所以無法連到需要 token 的 MCP server。
- **沒有連線數上限**：陌生人進不來，但可以大量開連線來占用資源。沒有動靜的連線，大約 20 秒後會關閉。

發現錯誤的話，歡迎[開 issue](https://github.com/pkyosx/mcp-over-tunnel-e2ee/issues) 告訴我。
