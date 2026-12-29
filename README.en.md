# Anywhere

> High-availability TCP/UDP reverse tunnel with mTLS, `yamux` multiplexing, Prometheus observability, Web Console, and AI-friendly CLI (`anywherectl`).

<p align="center">
  <a href="./README.md">简体中文</a> &nbsp;|&nbsp; <strong>English</strong> &nbsp;|&nbsp; <a href="./ROADMAP.md">Roadmap</a>
</p>

---

## Overview

Anywhere is a production-ready, high-availability TCP/UDP reverse tunnel (similar to ngrok / frp). It provides multi-zone high availability, mutual TLS (mTLS) transport, a modern dark-themed Web Console, Prometheus observability, and an automation/AI-friendly CLI (`anywherectl`).

## Key Features

- **High-Performance Tunnel Data Plane**
  - Supports **TCP and UDP** forwarding with multi-connection `yamux` multiplexing by default (`--mux-conns`, 4MiB stream windows, `CloseWrite` half-close) and a dedicated binary UDP stream to minimize handshake latency and jitter over WAN links.
  - Preserves OS TCP auto-tuning with 4MiB UDP socket buffers, `sync.Pool` relay buffers, `sync.Map` O(1) UDP session routing, and zero-allocation CIDR whitelist checks.
  - Supports opt-in **UDP P2P hole punching** with a built-in zero-dependency Rendezvous coordinator (`--p2p-port` / `--p2p-public-addr`), one-time tokens, and **ChaCha20-Poly1305 AEAD**-encrypted reliable streams (`pkg/p2p`, anti-spoofing with seamless IP migration). Controlled per rule via `prefer_p2p` (defaults to `false`) with automatic relay fallback.
  - Supports opt-in per-rule **Snappy stream compression** (`compress`, defaults to `false`, backward-compatible `StreamTypeTCPCompressed` mux frame) with immediate flush per write for low-latency SSH/VNC over constrained links.
  - Supports per-rule **bind address isolation** (`listen_ip`, defaults to `0.0.0.0`; bind to `127.0.0.1` for SSH-only tunnels) and **token-bucket rate limiting** (`bandwidth_limit_kbps`, in KiB/s, `0` = unlimited).
- **Multi-Zone High Availability**
  - Run multiple Agents in the same Zone with **lowest heartbeat RTT routing** and automatic failover; Agents dynamically re-resolve server DNS on every reconnect.
  - Persisted zones are restored automatically on `anywhered` startup so proxy rules for offline zones remain visible and manageable.
- **Defense-in-Depth Security**
  - **Mutual TLS** between Server and Agent (Server verifies client certs; Agent verifies Server cert and SAN).
  - Web Console enforces **username + password (bcrypt) + optional TOTP**, signed `HttpOnly` / `SameSite=Lax` cookies, and Origin CSRF checks.
  - Automation/CLI authentication supports static **Bearer `api_tokens`** and **Ed25519 asymmetric request signing (`api_keys`, with nonce/timestamp replay protection)**.
  - Per-port CIDR IP whitelisting with 7-day retained deny audit logs.
- **Observability & Operations**
  - **Prometheus Metrics**: Authenticated `/metrics` exposes active TCP/UDP connections, `yamux` sessions, tunnel setup latency histograms, pool hits/misses, transferred bytes, UDP drops, whitelist rejects, heartbeat RTT, and TLS cert expiry (`anywhere_tls_cert_expiry_seconds`).
  - **Structured Logging & Diagnostics**: Powered by Go stdlib `log/slog` (`--log-level`, `--log-format text|json`), with unauthenticated `/healthz` & `/readyz` probes (agents support opt-in `--health-addr` for `/healthz`) and opt-in `--pprof-addr`.
  - **Zero-Downtime Reload**: Send `SIGHUP` to `anywhered` to hot-reload users, API tokens, Ed25519 keys, and server mTLS certificates without dropping active tunnels.
- **Modern Web Console & `anywherectl` CLI**
  - Built with **React 18 + React Router 6 + Ant Design 5**, featuring overview dashboards, proxy management, agent health, live TCP/UDP session views, and whitelist deny audit logs.
  - `anywherectl` provides full CLI management and `diagnose` checks for operators and AI agents.

## Architecture Concepts

| Component | Role |
| :--- | :--- |
| **Server (`anywhered`)** | Runs on a public host, accepts tunnel/console connections, and forwards public traffic to target Zones. |
| **Agent (`anywhere`)** | Runs inside private networks and maintains mTLS control and multiplexed transport connections to the Server. |
| **Zone** | Logical network boundary (e.g., `home`, `asia-shanghai`) that can host multiple Agents for high availability. |

## Screenshots

![Overview](./docs/home.png)

![Add Proxy Config](./docs/add_proxy_config.png)

![Proxy List](./docs/proxy_list.png)

![Agent List](./docs/agent_list.png)

![Connection List](./docs/conn_list.png)

## Building from Source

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

## Quick Start

### 1. Start the Server (`anywhered`)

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

### 2. Start an Agent (`anywhere`)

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

### 3. Manage & Diagnose with `anywherectl`

```bash
# Option A: Ed25519 asymmetric request signing (recommended; private key stays local)
./bin/anywherectl auth keygen
./bin/anywherectl auth login --server https://127.0.0.1:1114 --key-id <key-id> --private-key ~/.anywhere/key.pem

# Option B: Static Bearer Token
./bin/anywherectl auth login --server https://127.0.0.1:1114 --token <token>

# Diagnostics and resource management
./bin/anywherectl diagnose
./bin/anywherectl agent list

# Optional: enable per-rule P2P hole punching and connect directly (falls back to relay automatically)
# Requires server started with --p2p-port 1112 --p2p-public-addr <server-ip>:1112
./bin/anywherectl proxy p2p --port 15900 --enabled=true
./bin/anywherectl proxy compress --port 15900 --enabled=true
./bin/anywherectl connect --port 15900 --listen 127.0.0.1:5900
./bin/anywherectl proxy list
```

### 4. Access the Web Console

Trust the self-signed CA certificate on your workstation and open `https://$SERVER_IP:1114`.

## Security & Operations Notes

- **Credentials & Sessions**: Use bcrypt hashes (`user_password_hash`) in `user_config.users[]`; set a persistent 32+ byte `ui_config.jwt_secret` in production; keep `ui_config.skip_login` disabled on exposed servers.
- **Probes & Metrics**: `/healthz` and `/readyz` (includes SQLite ping) are unauthenticated for Kubernetes/LB probes; `/metrics` requires authentication (use a `read_only: true` Bearer token or Ed25519 key for Prometheus scraping).
- **Idle Timeouts & Whitelists**: `proxy_conn_idle_timeout_seconds` defaults to `0` (disabled, suited for long-lived SSH sessions). Enabling a port whitelist does **not** implicitly allow RFC1918/loopback ranges — list all allowed CIDRs explicitly in `white_cidr_list`.
- **State Storage**: `proxy.db` is created automatically at runtime with SQLite WAL mode (`--data-dir` or `ANYWHERE_DB_DSN`).
- **Upgrading from Legacy Versions**: Upgrade Server and Agents together (data-plane tokens and bidirectional/binary UDP framing changed), regenerate SAN-equipped certificates, and review whitelist CIDRs.
