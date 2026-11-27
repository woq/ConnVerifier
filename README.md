# ConnVerifier

ConnVerifier is a Go TCP keepalive stress tool used to verify whether long-lived TCP sessions remain stable after passing through NAT.

Each connection is probed in two layers:

- **TCP keepalive.** After dial or accept, the socket enables `SO_KEEPALIVE` with a configurable period (`-tcp-keepalive`, default `15s`). Set it to `0` to disable.
- **Application heartbeat.** The client writes `PING` on an interval and requires the server to echo those exact four bytes. Any other payload is a protocol error and the slot reconnects.

## Components

- `server.go` — Echo server. It accepts TCP connections and writes every received byte back. Per-connection logs are off unless `-verbose` is set.
- `client.go` — Concurrent connector. It keeps a fixed number of slots, paces new dials with a token bucket, heartbeats each session, and reconnects with exponential backoff plus about ±20% jitter.

## Build

`server.go` and `client.go` both declare `main`, so they are compiled as separate files.

```bash
go build -o server server.go
go build -o client client.go
```

Or use the Makefile. `make build` writes `bin/server` and `bin/client`. `make release` cross-compiles static binaries and writes:

- `dist/connverifier-linux-amd64.tar.gz`
- `dist/connverifier-linux-arm64.tar.gz`
- `dist/connverifier-windows-amd64.tar.gz` (`server.exe`, `client.exe`)

Go 1.21 or newer. No third-party modules.

## Usage

1. Raise the open-file limit, then start the server:

   ```bash
   ulimit -n 1048576
   ./server -addr :9000
   ```

2. Start the client:

   ```bash
   ./client \
     -addr <server-ip>:9000 \
     -clients 10000 \
     -start-rate 500 \
     -heartbeat 30s \
     -tcp-keepalive 15s \
     -dial-timeout 5s \
     -io-timeout 5s \
     -min-backoff 500ms \
     -max-backoff 1m
   ```

On Windows the binaries are `server.exe` and `client.exe`. There is no `ulimit`; raise the per-process handle limit if the target connection count is large.

## Server Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-addr` | `:9000` | TCP listen address |
| `-tcp-keepalive` | `15s` | TCP keepalive period; `0` disables it |
| `-verbose` | `false` | Log every connection open, close, and read error |

## Client Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-addr` | `127.0.0.1:9000` | Target server address |
| `-clients` | `1000` | Target number of concurrent connections |
| `-start-rate` | `100` | Max new dials per second. The bucket starts full. Rates above 100/s refill in 10ms batches |
| `-heartbeat` | `30s` | Application `PING` interval |
| `-tcp-keepalive` | `15s` | TCP keepalive period; `0` disables it |
| `-dial-timeout` | `5s` | TCP dial timeout |
| `-io-timeout` | `5s` | Deadline for one heartbeat write and read |
| `-min-backoff` | `500ms` | Initial reconnect backoff |
| `-max-backoff` | `1m` | Maximum reconnect backoff |

A slot that stays up for at least one heartbeat interval resets its backoff to `-min-backoff`. A dial failure or an early drop doubles the delay, capped by `-max-backoff`. Jitter is applied to every scheduled delay.

## Metrics

The client prints one stats line per second. Counters are copied once before the line is formatted.

```text
stats target=1000 active=998 connected=1000 drops=12 heartbeats=42 ack=42 dials=3 reconnects=12
```

| Field | Description |
|-------|-------------|
| `target` | Configured target connection count |
| `active` | Connections currently inside the heartbeat loop |
| `connected` | Successful dials since startup |
| `drops` | Sessions that left the heartbeat loop and were scheduled to reconnect |
| `heartbeats` | `PING` writes |
| `ack` | Echoes that matched `PING` |
| `dials` | Dial failures |
| `reconnects` | Reconnects scheduled after a dropout |

## Graceful Shutdown

- The server handles `SIGINT`/`SIGTERM` by closing the listener, waiting for active connection goroutines, then printing `server stopped`.
- The client handles the same signals, prints `shutting down...`, and waits until in-flight slots finish. It does not sleep for a fixed delay.

## Release CI

`.github/workflows/release.yml` runs on a `v*` tag push and on manual `workflow_dispatch`. On `ubuntu-latest` it cross-compiles, with `CGO_ENABLED=0`:

| Archive | Binaries |
|---------|----------|
| `connverifier-linux-amd64.tar.gz` | `server`, `client` |
| `connverifier-linux-arm64.tar.gz` | `server`, `client` |
| `connverifier-windows-amd64.tar.gz` | `server.exe`, `client.exe` |

A tag push also publishes those archives to the GitHub Release. Build artifacts are uploaded for manual runs as well.

```bash
git tag v0.2.0
git push origin v0.2.0
```

## Notes

- Raise `ulimit -n` before a large client run.
- The module uses only the Go standard library.
- `go build ./...` does not work while both programs live in the repository root. Build each file, or use `make`.

---

# ConnVerifier / 连接稳定性验证工具

ConnVerifier 是一个 Go 版 TCP Keepalive 压测工具，用于验证经过 NAT 之后的 TCP 长连接是否能够稳定维持。

每条连接有两层探测：

- **TCP keepalive。** 拨号或 accept 成功后打开 `SO_KEEPALIVE`，周期由 `-tcp-keepalive` 控制，默认 `15s`。设为 `0` 则关闭。
- **应用层心跳。** 客户端按间隔发送 `PING`，服务端必须原样回写这 4 个字节。内容不一致视为协议错误，该 slot 会重连。

## 组成部分

- `server.go` — 回声服务。接受 TCP 连接后把收到的字节写回。默认不打印每条连接的日志，需要时加 `-verbose`。
- `client.go` — 并发连接器。固定数量的 slot、令牌桶限制新建连接速率、对每个会话发心跳，掉线后指数退避，并叠加约 ±20% 抖动。

## 构建

`server.go` 和 `client.go` 都有 `main`，必须按文件分别编译。

```bash
go build -o server server.go
go build -o client client.go
```

也可以用 Makefile。`make build` 生成 `bin/server` 和 `bin/client`。`make release` 交叉编译静态二进制并生成：

- `dist/connverifier-linux-amd64.tar.gz`
- `dist/connverifier-linux-arm64.tar.gz`
- `dist/connverifier-windows-amd64.tar.gz`（内含 `server.exe`、`client.exe`）

需要 Go 1.21 或更高版本。没有第三方依赖。

## 使用方式

1. 提高文件描述符上限，再启动服务端：

   ```bash
   ulimit -n 1048576
   ./server -addr :9000
   ```

2. 启动客户端：

   ```bash
   ./client \
     -addr <server-ip>:9000 \
     -clients 10000 \
     -start-rate 500 \
     -heartbeat 30s \
     -tcp-keepalive 15s \
     -dial-timeout 5s \
     -io-timeout 5s \
     -min-backoff 500ms \
     -max-backoff 1m
   ```

Windows 上的文件名是 `server.exe` 和 `client.exe`。没有 `ulimit`；连接数很大时需要提高进程句柄上限。

## 服务端参数

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `-addr` | `:9000` | TCP 监听地址 |
| `-tcp-keepalive` | `15s` | TCP keepalive 周期，`0` 表示关闭 |
| `-verbose` | `false` | 打印每条连接的建立、关闭和读错误 |

## 客户端参数

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `-addr` | `127.0.0.1:9000` | 目标服务器地址 |
| `-clients` | `1000` | 目标并发连接数 |
| `-start-rate` | `100` | 每秒最大新建连接数。桶启动时是满的；高于 100 次/秒时每 10ms 批量补充 |
| `-heartbeat` | `30s` | 应用层 `PING` 间隔 |
| `-tcp-keepalive` | `15s` | TCP keepalive 周期，`0` 表示关闭 |
| `-dial-timeout` | `5s` | TCP 拨号超时 |
| `-io-timeout` | `5s` | 单次心跳写和读的截止时间 |
| `-min-backoff` | `500ms` | 初始重连退避 |
| `-max-backoff` | `1m` | 最大重连退避 |

一条连接至少活过一个心跳间隔后，退避会回到 `-min-backoff`。拨号失败或过早掉线时，延迟翻倍，不超过 `-max-backoff`。每次调度都会加抖动。

## 指标说明

客户端每秒输出一行。打印前会先把各计数复制出来，再格式化。

```text
stats target=1000 active=998 connected=1000 drops=12 heartbeats=42 ack=42 dials=3 reconnects=12
```

| 字段 | 说明 |
|------|------|
| `target` | 配置的目标连接数 |
| `active` | 当前正在心跳循环里的连接数 |
| `connected` | 启动以来成功拨号次数 |
| `drops` | 离开心跳循环并安排重连的次数 |
| `heartbeats` | 写出的 `PING` 次数 |
| `ack` | 回声与 `PING` 一致的次数 |
| `dials` | 拨号失败次数 |
| `reconnects` | 掉线后安排的重连次数 |

## 优雅关闭

- 服务端收到 `SIGINT`/`SIGTERM` 后关闭监听器，等待连接 goroutine 退出，然后打印 `server stopped`。
- 客户端收到同样的信号后打印 `shutting down...`，并等到在途 slot 结束。不再固定等待若干秒。

## Release CI

`.github/workflows/release.yml` 在推送 `v*` tag 时运行，也可以在 Actions 里手动触发。运行环境是 `ubuntu-latest`，`CGO_ENABLED=0` 交叉编译：

| 压缩包 | 二进制 |
|--------|--------|
| `connverifier-linux-amd64.tar.gz` | `server`、`client` |
| `connverifier-linux-arm64.tar.gz` | `server`、`client` |
| `connverifier-windows-amd64.tar.gz` | `server.exe`、`client.exe` |

推送 tag 时，这些压缩包会挂到对应的 GitHub Release。手动运行也会上传构建产物。

```bash
git tag v0.2.0
git push origin v0.2.0
```

## 注意事项

- 大规模压测前先提高 `ulimit -n`。
- 只使用 Go 标准库。
- 两个程序都在仓库根目录时，不能用 `go build ./...`。请按文件编译，或使用 `make`。
