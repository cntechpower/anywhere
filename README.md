# Anywhere

> High-availability TCP/UDP reverse tunnel with mTLS, `yamux` multiplexing, Prometheus observability, Web Console, and AI-friendly CLI (`anywherectl`).
>
> 支持 mTLS 双向认证、`yamux` 多路复用、Prometheus 可观测性、Web 控制台与自动化 CLI（`anywherectl`）的高可用 TCP/UDP 内网穿透平台。

<p align="center">
  <a href="#中文">中文</a> &nbsp;|&nbsp; <a href="#english">English</a> &nbsp;|&nbsp; <a href="./ROADMAP.md">Roadmap</a>
</p>

---

<a id="中文"></a>

## 中文

### 简介

Anywhere 是一个面向生产环境的高性能 TCP/UDP 内网穿透工具（类似 ngrok / frp），提供多可用区高可用、双向 mTLS 安全隧道、Web 可视化控制台以及供脚本和 AI Agent 使用的命令行工具 `anywherectl`。

### 核心特性

- **高性能穿透数据面**
  - 支持 **TCP / UDP** 穿透，默认启用多连接 `yamux` 多路复用（`--mux-conns`，4MiB 流窗口、`CloseWrite` 半关闭）及专用二进制 UDP 流，大幅降低高延迟链路建连开销与抖动。
  - 恢复内核 TCP 自动调优与 4MiB UDP 缓冲区，配合 `sync.Pool` 复用、`sync.Map` O(1) UDP 会话路由与零分配 CIDR 白名单校验。
- **多可用区高可用**
  - 同一可用区（Zone）内可同时运行多个 Agent，单节点故障自动无感切换；Agent 重连时动态重新解析服务端域名。
  - 支持离线 Zone 持久化恢复，`anywhered` 重启后未上线可用区的规则依然可见且可管理。
- **多层次安全基线**
  - Server 与 Agent 之间强制 **双向 mTLS** 校验（校验客户端证书与服务端 SAN）。
  - 控制台支持 **用户名 + 密码（bcrypt）+ TOTP 动态码** 登录，提供 `HttpOnly` + `SameSite=Lax` 签名 Cookie、Origin CSRF 校验。
  - 自动化/API 接入支持静态 **Bearer `api_tokens`** 与 **Ed25519 非对称请求签名（`api_keys`，含 Nonce/Timestamp 防重放）**。
  - 支持端口级 CIDR IP 白名单与白名单拦截审计（默认保留最近 7 天）。
- **可观测性与运维友好**
  - **Prometheus 指标**：`/metrics`（受鉴权保护）导出活跃连接/UDP 会话、`yamux` 会话数、建连耗时直方图、连接池命中、流量字节、UDP 丢包、白名单拦截与心跳 RTT。
  - **结构化日志与诊断**：基于标准库 `log/slog`，支持 `--log-level` 与 `--log-format text|json`；内置免鉴权 `/healthz`、`/readyz` 探针及按需开启的 `--pprof-addr`。
  - **无损热重载**：向 `anywhered` 发送 `SIGHUP` 即可热刷新用户/Token/Ed25519 公钥及服务端 mTLS 证书，不中断现存隧道。
- **现代控制台与 `anywherectl` CLI**
  - 基于 **React 18 + React Router 6 + Ant Design 5** 的暗黑风格控制台，涵盖概览、代理配置、节点状态、TCP/UDP 活跃连接与白名单拦截审计。
  - `anywherectl` 提供完整的 Agent/Zone/Proxy/Connection 管理与 `diagnose` 一键诊断。

### 基础概念

| 概念 | 说明 |
| :--- | :--- |
| **Server 端 (`anywhered`)** | 部署在公网服务器，监听隧道端口与管理控制台，将公网入口流量转发至目标可用区。 |
| **Agent 端 (`anywhere`)** | 部署在内网机器，主动通过 mTLS 连向 Server 维持控制连接与多路复用传输通道。 |
| **可用区 (`Zone`)** | 逻辑网络区域（如 `home`、`asia-shanghai`）。同一 Zone 下可挂多个 Agent 实现高可用。 |

### 控制台截图

![概览](./docs/home.png)

![添加配置](./docs/add_proxy_config.png)

![配置列表](./docs/proxy_list.png)

![节点列表](./docs/agent_list.png)

![连接列表](./docs/conn_list.png)

### 从源码构建

依赖要求：Go `1.22+`、Node.js `20+`、OpenSSL `1.1.1+`（仅修改 `.proto` 时需要 `protoc`）。

```bash
make build        # 构建 bin/anywhered、bin/anywhere 与 bin/anywherectl
make newkey       # 生成 CA / server / client / http 证书（SAN 默认包含 anywhere.local, localhost, 127.0.0.1）
make ui           # 前端依赖安装与 Vite 构建，产物输出到 ./static
make test         # 单元测试
make race         # 竞态检测（go test -race ./...）
make docker_test  # 本地容器端到端回归（Apple Silicon 主机请使用 GO_PLATFORM=linux/arm64 make docker_test）
```

> 生产环境请勿使用仓库示例证书，务必通过 `make newkey CERT_CN=your.host CERT_SAN=DNS:your.host,IP:10.0.0.1` 重新生成专属证书。

### 快速部署与使用

#### 1. 启动 Server (`anywhered`)

```bash
mkdir -p /usr/local/anywhere
tar -xvf anywhere-server.tar.gz -C /usr/local/anywhere
cd /usr/local/anywhere

# 初始化配置：首次会打印一次性随机管理员密码与 OTP 密钥，请立即保存
./bin/anywhered config reset

# 推荐使用 systemd 托管（参考 deploy/anywhered.service），或显式指定路径与日志格式启动：
./bin/anywhered start \
  --config /usr/local/anywhere/anywhered.json \
  --data-dir /usr/local/anywhere \
  --static-dir /usr/local/anywhere/static \
  --log-format json
```

- 发送 `kill -HUP <pid>` 可无损热重载 `anywhered.json` 中的用户/Token/公钥以及服务端 mTLS 证书。

#### 2. 启动 Agent (`anywhere`)

将 Server 生成的 `credential/client.crt`、`credential/client.key` 与 `credential/ca.crt` 分发至 Agent 机器（**切勿分发 `ca.key`**）：

```bash
# 推荐使用环境变量 ANYWHERE_AGENT_PASSWORD 传递密码，避免在进程命令行中暴露
export ANYWHERE_AGENT_PASSWORD="$PASSWORD"
./bin/anywhere \
  -i "$HOSTNAME" \
  -s "$SERVER_ADDR" \
  -u "$USER_NAME" \
  -z "$ZONE_NAME" \
  --tls-server-name anywhere.local
```

#### 3. 使用 `anywherectl` 管理与诊断

```bash
# 方式 A：Ed25519 非对称请求签名（推荐，私钥本地保存，不传输长期凭据）
./bin/anywherectl auth keygen
./bin/anywherectl auth login --server https://127.0.0.1:1114 --key-id <key-id> --private-key ~/.anywhere/key.pem

# 方式 B：静态 Bearer Token
./bin/anywherectl auth login --server https://127.0.0.1:1114 --token <token>

# 诊断与资源管理
./bin/anywherectl diagnose
./bin/anywherectl agent list
./bin/anywherectl proxy list
```

#### 4. 访问 Web 控制台

在信任自签发 CA 证书后，浏览器访问 `https://$SERVER_IP:1114`（参考 [Windows 导入证书](https://cnzhx.net/blog/self-signed-certificate-as-trusted-root-ca-in-windows/) / [macOS 导入证书](https://support.apple.com/zh-cn/guide/keychain-access/kyca2431/mac)）。

### 安全与运维说明

- **密码与会话**：`user_config.users[]` 建议使用 bcrypt 哈希 `user_password_hash`；`ui_config.jwt_secret` 建议显式配置 32 字节以上随机字符串，否则重启后会话失效；`ui_config.skip_login` 仅限本地调试。
- **监控与探针**：`/healthz`（存活）与 `/readyz`（含 SQLite `Ping` 检查）默认免鉴权，便于接入 Kubernetes / 负载均衡探针；`/metrics` 受鉴权保护，可通过带 `read_only: true` 的 Bearer Token 或 Ed25519 Key 抓取。
- **连接生命周期与白名单**：`proxy_conn_idle_timeout_seconds` 默认 `0`（不超时，适合 SSH 长连接）；开启端口白名单后不再隐式放行内网网段，须在 `white_cidr_list` 显式配置。
- **数据目录**：运行时自动生成启用 WAL 模式的 `proxy.db`，可通过 `--data-dir` 或 `ANYWHERE_DB_DSN` 指定位置。
- **旧版本升级提示**：Server 与 Agent 需同步升级（数据面校验 Token 与双向/二进制 UDP 协议已变更），并重新生成含 SAN 的证书及检查白名单配置。

---

<a id="english"></a>

## English

### Overview

Anywhere is a production-ready, high-availability TCP/UDP reverse tunnel (similar to ngrok / frp). It provides multi-zone high availability, mutual TLS (mTLS) transport, a modern dark-themed Web Console, Prometheus observability, and an automation/AI-friendly CLI (`anywherectl`).

### Key Features

- **High-Performance Tunnel Data Plane**
  - Supports **TCP and UDP** forwarding with multi-connection `yamux` multiplexing by default (`--mux-conns`, 4MiB stream windows, `CloseWrite` half-close) and a dedicated binary UDP stream to minimize handshake latency and jitter over WAN links.
  - Preserves OS TCP auto-tuning with 4MiB UDP socket buffers, `sync.Pool` relay buffers, `sync.Map` O(1) UDP session routing, and zero-allocation CIDR whitelist checks.
- **Multi-Zone High Availability**
  - Run multiple Agents in the same Zone for automatic failover; Agents dynamically re-resolve server DNS on every reconnect.
  - Persisted zones are restored automatically on `anywhered` startup so proxy rules for offline zones remain visible and manageable.
- **Defense-in-Depth Security**
  - **Mutual TLS** between Server and Agent (Server verifies client certs; Agent verifies Server cert and SAN).
  - Web Console enforces **username + password (bcrypt) + optional TOTP**, signed `HttpOnly` / `SameSite=Lax` cookies, and Origin CSRF checks.
  - Automation/CLI authentication supports static **Bearer `api_tokens`** and **Ed25519 asymmetric request signing (`api_keys`, with nonce/timestamp replay protection)**.
  - Per-port CIDR IP whitelisting with 7-day retained deny audit logs.
- **Observability & Operations**
  - **Prometheus Metrics**: Authenticated `/metrics` exposes active TCP/UDP connections, `yamux` sessions, tunnel setup latency histograms, pool hits/misses, transferred bytes, UDP drops, whitelist rejects, and heartbeat RTT.
  - **Structured Logging & Diagnostics**: Powered by Go stdlib `log/slog` (`--log-level`, `--log-format text|json`), with unauthenticated `/healthz` & `/readyz` probes and opt-in `--pprof-addr`.
  - **Zero-Downtime Reload**: Send `SIGHUP` to `anywhered` to hot-reload users, API tokens, Ed25519 keys, and server mTLS certificates without dropping active tunnels.
- **Modern Web Console & `anywherectl` CLI**
  - Built with **React 18 + React Router 6 + Ant Design 5**, featuring overview dashboards, proxy management, agent health, live TCP/UDP session views, and whitelist deny audit logs.
  - `anywherectl` provides full CLI management and `diagnose` checks for operators and AI agents.

### Architecture Concepts

| Component | Role |
| :--- | :--- |
| **Server (`anywhered`)** | Runs on a public host, accepts tunnel/console connections, and forwards public traffic to target Zones. |
| **Agent (`anywhere`)** | Runs inside private networks and maintains mTLS control and multiplexed transport connections to the Server. |
| **Zone** | Logical network boundary (e.g., `home`, `asia-shanghai`) that can host multiple Agents for high availability. |

### Building from Source

Prerequisites: Go `1.22+`, Node.js `20+`, OpenSSL `1.1.1+` (`protoc` only if editing `.proto` files).

```bash
make build        # Build bin/anywhered, bin/anywhere, and bin/anywherectl
make newkey       # Generate CA / server / client / http certificates (SAN: anywhere.local, localhost, 127.0.0.1)
make ui           # Install frontend deps and build Vite bundle into ./static
make test         # Run unit tests
make race         # Run race detector (go test -race ./...)
make docker_test  # Run local container E2E suite (use GO_PLATFORM=linux/arm64 make docker_test on Apple Silicon)
```

> Never reuse repository sample certificates in production. Generate dedicated certs via `make newkey CERT_CN=your.host CERT_SAN=DNS:your.host,IP:10.0.0.1`.

### Quick Start

#### 1. Start the Server (`anywhered`)

```bash
mkdir -p /usr/local/anywhere
tar -xvf anywhere-server.tar.gz -C /usr/local/anywhere
cd /usr/local/anywhere

# Generate initial config (prints random admin password and OTP secret once — save them)
./bin/anywhered config reset

# Recommended: manage with systemd (see deploy/anywhered.service), or start directly:
./bin/anywhered start \
  --config /usr/local/anywhere/anywhered.json \
  --data-dir /usr/local/anywhere \
  --static-dir /usr/local/anywhere/static \
  --log-format json
```

- Send `kill -HUP <pid>` to hot-reload users, API tokens, Ed25519 keys, and server mTLS certificates without restarting listeners.

#### 2. Start an Agent (`anywhere`)

Copy `credential/client.crt`, `credential/client.key`, and `credential/ca.crt` to the Agent host (**never distribute `ca.key`**):

```bash
# Pass the password via ANYWHERE_AGENT_PASSWORD to avoid exposing it in process arguments
export ANYWHERE_AGENT_PASSWORD="$PASSWORD"
./bin/anywhere \
  -i "$HOSTNAME" \
  -s "$SERVER_ADDR" \
  -u "$USER_NAME" \
  -z "$ZONE_NAME" \
  --tls-server-name anywhere.local
```

#### 3. Manage & Diagnose with `anywherectl`

```bash
# Option A: Ed25519 asymmetric request signing (recommended; private key stays local)
./bin/anywherectl auth keygen
./bin/anywherectl auth login --server https://127.0.0.1:1114 --key-id <key-id> --private-key ~/.anywhere/key.pem

# Option B: Static Bearer Token
./bin/anywherectl auth login --server https://127.0.0.1:1114 --token <token>

# Diagnostics and resource management
./bin/anywherectl diagnose
./bin/anywherectl agent list
./bin/anywherectl proxy list
```

#### 4. Access the Web Console

Trust the self-signed CA certificate on your workstation and open `https://$SERVER_IP:1114`.

### Security & Operations Notes

- **Credentials & Sessions**: Use bcrypt hashes (`user_password_hash`) in `user_config.users[]`; set a persistent 32+ byte `ui_config.jwt_secret` in production; keep `ui_config.skip_login` disabled on exposed servers.
- **Probes & Metrics**: `/healthz` and `/readyz` (includes SQLite ping) are unauthenticated for Kubernetes/LB probes; `/metrics` requires authentication (use a `read_only: true` Bearer token or Ed25519 key for Prometheus scraping).
- **Idle Timeouts & Whitelists**: `proxy_conn_idle_timeout_seconds` defaults to `0` (disabled, suited for long-lived SSH sessions). Enabling a port whitelist does **not** implicitly allow RFC1918/loopback ranges — list all allowed CIDRs explicitly in `white_cidr_list`.
- **State Storage**: `proxy.db` is created automatically at runtime with SQLite WAL mode (`--data-dir` or `ANYWHERE_DB_DSN`).
- **Upgrading from Legacy Versions**: Upgrade Server and Agents together (data-plane tokens and bidirectional/binary UDP framing changed), regenerate SAN-equipped certificates, and review whitelist CIDRs.
