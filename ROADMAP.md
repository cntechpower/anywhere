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

---

## 下一步计划（P2：工程化与长期演进）

### 优先级 1：构建脚本、部署与文档闭环（建议下一步优先推进）
1. **本地容器 E2E 回归（不接入 GitHub Actions）**：发版前在本地运行 `make docker_test`（Apple Silicon 主机使用 `GO_PLATFORM=linux/arm64 make docker_test`）完成端到端验证。
2. **`Makefile` 与文档同步**：
   - 将 `anywherectl` 纳入 `Makefile` `build_linux` 交叉编译产物。
   - 更新 `README.md` 与 `CLAUDE.md`，补充 `anywherectl`、Ed25519 `api_keys`、`yamux` 多路复用、Prometheus 指标与 `SIGHUP` 热重载说明。
3. **生产部署模板升级**：将 `deploy/deploy.sh` 从 `pkill + nohup` 升级为 `systemd` Unit 托管 + `/readyz` 健康校验；为 `deploy/k8s.yaml` 补齐 `livenessProbe` / `readinessProbe` 模板。

### 优先级 2：控制台可视化与测试盲区补齐
1. **前端审计与 UDP 可视化**：在 Web Console 接入 `GET /api/v1/whitelist/denys`（白名单拦截记录展示）以及活跃 UDP 会话标识。
2. **补齐后端与前端单测**：为 `dao/config`、`agent/handler`、`server/api/rpc/handler` 补充单元测试，扩展前端关键交互测试。

### 优先级 3：架构债务清理与前端现代化
1. **管理面收敛与依赖升级**：逐步将残缺的 `server/cmd` 本地 gRPC 子命令收敛至 `anywherectl`，升级 `google.golang.org/grpc`（当前为 `v1.34.0`），并同步 `anywhere.yml` OpenAPI 契约（纳入 `/api/v1/whoami` 等新增端点）。
2. **去除全局单例**：将 `dao.PersistDB()` 与 `conf.Conf` 改为显式依赖注入（消除包级初始化 `panic`）。
3. **前端技术栈升级**：规划将 `front-end` 从 React 17 + React Router v5 + Ant Design v4 升级至 React 18 + Ant Design v5。

---

## 远期规划（P3：可选扩展）
- **OpenTelemetry 链路追踪**：如后续需要跨 Server/Agent 分布式追踪，可在 `yamux` 握手头透传 OTLP `traceparent`。
- **多地域 / 高可用控制面**：支持多 Server 共享外部状态存储或配置同步机制。
