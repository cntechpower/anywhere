# Anywhere Roadmap

本文档记录 `anywhere` 项目的演进路线、已完成里程碑及后续规划。

---

## 已完成里程碑

### 1. 安全基线与核心稳定性（PR #70）
- 修复 Top-10 统计堆序反转、重启统计清零、UDP 多代理 Session 冲突、单向空闲断连、多租户越权及登录限流绕过等问题。
- 加固 mTLS 校验（Server 校验客户端证书、Agent 校验 Server SAN）、移除 `Dockerfile.agent` 私钥泄漏、补齐握手读超时与 Token 过期清理。

### 2. AI/自动化 CLI 与非对称鉴权（PR #72, PR #73）
- 新增 `pkg/client` Go SDK、`cmd/anywherectl` 命令行工具及 `skills/anywhere-cli/SKILL.md`。
- 支持 `api_tokens`（Bearer Token）与 `api_keys`（Ed25519 非对称请求签名 + Nonce/Timestamp 防重放），新增 `GET /api/v1/whoami` 与 `anywherectl diagnose`。

### 3. 传输性能与隧道多路复用（PR #71, PR #74）
- 引入多连接 `yamux` TCP 多路复用（`--mux-conns`，4MiB 流窗口、`CloseWrite` 半关闭）与专用二进制 UDP 流，消除高频控制面建连开销。
- 恢复内核 TCP 自动调优与 4MiB UDP 缓冲区，配合 `sync.Pool` 复用、`sync.Map` 无锁 UDP 路由与零分配白名单校验，显著提升高延迟链路吞吐。

### 4. 可观测性与运维健壮性（P0 + P1，`feat/observability-maintainability`）
- **Prometheus 监控**：引入 `prometheus/client_golang`，覆盖活跃连接/UDP 会话、建连耗时、`yamux` 会话数、连接池命中、流量字节、UDP 丢包、白名单拦截与心跳 RTT；`/metrics` 纳入鉴权保护。
- **健康探针与诊断**：新增 `/healthz`、`/readyz` 探针，Server/Agent 支持 `--pprof-addr` 按需诊断。
- **状态可见性与表清理**：补齐 Agent `Status`/`MuxSessions`、`RemoteAddr` 重连更新、`ProxyConfigCount`、UDP 活跃会话列表与白名单拦截记录 7 天自动清理。
- **依赖瘦身与 `log/slog`**：彻底移除 `cntechpower/utils` 与已归档的 `opentracing`，迁移至标准库 `log/slog`（支持 `--log-level`、`--log-format json|text`）与 `signal.NotifyContext`，二进制体积缩减约 25%。
- **运维与契约加固**：支持 `--config` / `--data-dir` / `--static-dir`、`SIGHUP` 无损热重载配置与 TLS 证书、离线 Zone 配置恢复与清理、Agent 重连动态 DNS 解析、`ANYWHERE_AGENT_PASSWORD` 环境变量及 Sentinel Error 状态码映射。

### 5. 构建、部署与文档闭环（P2-1）
- `Makefile` `build_linux` 已纳入 `anywherectl` 交叉编译产物。
- `deploy/deploy.sh` 已升级为 `systemd` Unit 托管（新增 `deploy/anywhered.service`）、`/readyz` 就绪探活与失败自动回滚；`deploy/k8s.yaml` 已补充 `anywhered` `/healthz` 与 `/readyz` 探针模板。
- `README.md` 与 `CLAUDE.md` 已同步更新 `anywherectl`、Ed25519 `api_keys`、`yamux` 多路复用、Prometheus 指标、`log/slog` 及 `SIGHUP` 热重载说明。

### 6. 控制台可视化与测试盲区补齐（P2-2）
- Web Console 已新增白名单拦截审计页（`/stats/denys`），并在活跃连接页（`/stats/conns`）区分 `TCP` / `UDP` 协议标签。
- 补齐 `dao/config`、`agent/handler`、`server/api/rpc/handler` 单元测试（修复了 `dao/config.IsExist` 缺失 `.Model` 的问题）与前端 Vitest 测试。

### 7. 架构债务清理与前端现代化（P2-3）
- 升级 `google.golang.org/grpc` 至 `v1.67.1`（移除 `grpc.WithInsecure()`），`server/cmd` 改为错误退出码并标注推荐迁移至 `anywherectl`，同步 `anywhere.yml` OpenAPI 契约，消除 `dao.InitE` / `conf.randomSecret` 初始化 `panic`。
- 前端升级至 React 18 + React Router 6 + Ant Design 5（暗黑主题算法）。

### 8. 运维可观测性、安全收口与 P3 架构基础（PR #83–#86）
- 升级 CodeQL Action 至 `v4`，新增 [grafana-dashboard.json](deploy/grafana-dashboard.json)（12 面板）与 [prometheus-alerts.yml](deploy/prometheus-alerts.yml)（11 条告警），补齐 `anywhere_agent_online`、`anywhere_agent_heartbeat_interval_seconds`、`anywhere_proxy_configs_active`、`anywhere_tunnel_connections_total`、`anywhere_auth_attempts_total`、`anywhere_config_reloads_total` 并修复 `/api/*any` 路径坍缩。
- 升级 `react-router-dom` 至 `v7`（生产依赖 `npm audit --omit=dev` **0 漏洞**）；实现 TCP 长连接实时字节打点（`conn.JoinConnWithOptions`）与 Agent 心跳 RTT 回报（`anywhere_agent_heartbeat_rtt_seconds`）。
- 落地可注入 `dao.Store`、`conf.Current()` 原子快照与 `JwtSecretE()`、零重依赖 W3C `traceparent` 追踪包 `internal/tracing`，以及 [docs/ha-control-plane.md](docs/ha-control-plane.md) 高可用控制面参考指南。

### 9. 规则管理、结构化日志与链路追踪（`v2.2.0`，PR #87–#89）
- 新增代理规则备注（`Remark`）与一键启停开关（`Enabled`）：支持 `GET /api/v1/proxy/list` 视图、`POST /api/v1/proxy/toggle`、`POST /api/v1/proxy/remark`、Web 控制台备注编辑/搜索与启用开关。
- `pkg/client` 与 `anywherectl` 补齐 `proxy toggle`、`proxy remark` 子命令、`--remark` 参数以及 `proxy list` 状态/备注列，并同步 [skills/anywhere-cli/SKILL.md](skills/anywhere-cli/SKILL.md)。
- 日志与可维护性收口：在 `internal/log` 新增原生结构化 `Debug`/`Info`/`Warn`/`Error` 方法；将 `internal/tracing`（W3C `traceparent`）接入 Gin HTTP 中间件与结构化访问日志；在 Server / Zone / SIGHUP 关键路径附带结构化字段；将内部 `dao.PersistDB()` 与 `conf.Conf` 引用迁至 `dao.DefaultStore().DB()` 与 `conf.Current()`。

### 10. 端到端 UDP P2P 打洞与网络排查 Skill（PR #90–#92）
- 新增 [skills/anywhere-net-diag/SKILL.md](skills/anywhere-net-diag/SKILL.md) 网络速度与限速分层排查指南。
- 新增零外部依赖 `pkg/p2p` 包：内置 `AWP2` UDP 协议与 Rendezvous 协调器（`--p2p-port` / `--p2p-public-addr`，无需外部 STUN）、并发打洞握手，以及基于 **ChaCha20-Poly1305 AEAD** 的可靠字节流 `SecureStream`（防伪造、支持认证后 IP 漂移）。
- 全栈新增路由级开关 `prefer_p2p`（默认 `false`）：`model` / `dao/config` / `POST /api/v1/proxy/p2p` / `POST /api/v1/proxy/p2p/dial`（签发 token 前强制校验白名单）、Web 控制台「P2P 优先」开关、`anywherectl proxy p2p`、`agent` 自动响应打洞与 `anywherectl connect`（失败自动回退中转）。

### 11. 按规则 Snappy 流压缩与 P2P 实战加固（`v2.4.0`，PR #94–#95）
- 引入零传递依赖 `github.com/golang/snappy`，新增 [conn/compress.go](conn/compress.go)（每次 `Write` 即时 `Flush`、`CloseWrite` 半关闭）与向后兼容的 `StreamTypeTCPCompressed`。
- 全栈新增按规则 `compress` 开关（默认 `false`）：`model` / `dao/config` / `POST /api/v1/proxy/compress` / `pkg/client` / `anywherectl proxy compress`（`--compress`、`COMP` 列）与 Web 控制台「压缩」开关。
- P2P 实战加固：新增 `anywhere_p2p_punch_total{zone, result}` Prometheus 指标；`pkg/p2p.SecureStream` 增加 `60s` 空闲自动回收防止 FD/协程泄漏；补齐 AEAD 认证后 IP 漂移单测。

### 12. 监听地址隔离、限速、证书监控与 RTT 路由（`v2.5.0`，PR #96–#98）
- **单规则 `listen_ip`**：支持可选监听地址绑定（默认 `0.0.0.0`，SSH 专用隧道可收至 `127.0.0.1`），覆盖 `model` / `zone` / `server` / `anywherectl proxy add --listen-ip` 与 Web 控制台。
- **单规则令牌桶限速**：新增零依赖 [conn/ratelimit.go](conn/ratelimit.go)，修正为 KiB/s（1024 B/s）单位，全栈补齐 `POST /api/v1/proxy/ratelimit`、`anywherectl proxy ratelimit`（`--rate-limit`、`LIMIT` 列）与 Web 控制台编辑/新增入口（`0` = 不限速）。
- **TLS 证书过期指标**：新增 [tls/expiry.go](tls/expiry.go)，暴露 `anywhere_tls_cert_expiry_seconds{cert}` 并在启动与 `SIGHUP` 热重载时刷新。
- **按心跳 RTT 优先路由 Agent**：Zone 记录 Agent `LastRTT()`，优先选择健康且正 RTT 最低的节点（无有效 RTT 时回退随机）。
- **Agent 健康探针与扫描器降噪**：Agent 新增可选 `--health-addr`（`GET /healthz`）；`server/server/server.go` 扩充 `isHandshakeNoiseErr`，将公网 TLS 扫描器探测（`first record`、`unsupported versions`、`no cipher suite` 等）统一降级为 `DEBUG`。

### 13. 可观测性增强、操作审计、拨测与 HTTP 七层代理（`v2.6.0`，PR #99）
- **操作审计与临时白名单 TTL**：新增 `model.AuditLog`、`dao/audit`、`/api/v1/audit/list`、`anywherectl audit list` 及 Web `/stats/audit`（保留 30 天）；新增 `model.TempWhitelistEntry`、`POST /api/v1/proxy/whitelist/temp`（30s 周期回收过期 CIDR）与 `anywherectl proxy allow-temp --ttl`。
- **在线热改 `listen_ip` 与后端拨测**：新增 `POST /api/v1/proxy/listenip`（失败自动回滚）、`POST /api/v1/proxy/probe`（经健康 Agent 拨测 `local_addr` 连通性与延迟）并接入 `anywherectl diagnose` 与控制台操作列。
- **节点 RTT/Mux 与 CLI 体验**：`GET /api/v1/agent/list` 与控制台节点页新增 `lastRttMs`、`muxSessions`；新增 `anywherectl proxy export` / `import`、一键复制连接命令及限速徽标；修复 `pkg/p2p/stream.go` 栈缓冲消除 CodeQL 溢出告警。
- **可选 HTTP 七层 Host 反向代理**：新增 `--http-proxy-addr`，按规则备注 `host:<domain>` 路由 HTTP 请求至对应 Zone 隧道。

### 14. 多可用区单进程 Agent、静态白名单与扩展基础（`v2.7.0`，PR #100）
- **单进程多可用区 Agent**：`agent` 支持逗号分隔 `-z zone1,zone2`，共享信号生命周期并发服务多个 Zone。
- **登录页静态资源免鉴权**：`isAuthExempt` 放行 `/logo192.png`、`/logo512.png`，消除未登录访问控制台时的 `401` WARN 噪声。
- **零依赖可扩展基础**：`dao/db.go` 新增 `RegisterDialector` / `OpenStoreWithDriver`（`ANYWHERE_DB_DRIVER` 默认 `sqlite`）；`internal/tracing` 新增零外部依赖 `OTLPExporter`（标准库 OTLP/HTTP JSON `/v1/traces`）。

---

## 状态
- P0–P3 基础能力及 `v2.2.0`–`v2.7.0` 均已落地并合入 `master`。后续可按规模按需注册外部数据库 Dialector（如 PostgreSQL）并接入 OTLP Collector。
