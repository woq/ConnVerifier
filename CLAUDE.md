# CLAUDE.md

## 项目简介

这是一个 Go TCP keepalive 压测工具，用于验证 NAT 后 TCP 长连接的稳定性。

## 构建命令

```bash
go build server.go
go build client.go
```

## 架构

- `server.go`：回声服务，用于接收连接并回写数据。
- `client.go`：并发连接器，使用 token bucket 限流、slot 重连、指数退避和 atomic 统计。

## 注意事项

- `server.go` 和 `client.go` 都包含 `main`，必须分别编译。
- 运行压测前请先提升 `ulimit -n`，避免文件描述符不足。
- 项目无外部依赖，仅使用 Go 标准库。
