# CLAUDE.md

## 项目简介

这是一个 Go TCP keepalive 压测工具，用于验证 NAT 后 TCP 长连接的稳定性。

## 构建命令

```bash
go build -o server server.go
go build -o client client.go
make build
make release
```

`make release` 产出 linux/amd64、linux/arm64、windows/amd64 三个 tar.gz。推送 `v*` tag 会触发 `.github/workflows/release.yml`。

## 架构

- `server.go`：回声服务。默认不打印每条连接日志。支持 `-tcp-keepalive` 与 `-verbose`。
- `client.go`：并发连接器。令牌桶限速（启动即满，高速率按 10ms 批量补充）、slot 复用 `time.Timer` 重连、指数退避加抖动、应用层 `PING` 必须原样回声，并设置 TCP keepalive。退出时等待在途 slot。

## 注意事项

- `server.go` 和 `client.go` 都包含 `main`，必须分别编译。
- 运行压测前请先提升 `ulimit -n`，避免文件描述符不足。
- 项目无外部依赖，仅使用 Go 标准库。
