---
name: anywhere-cli
description: Manage and diagnose Anywhere TCP/UDP tunnels using the `anywherectl` CLI. Use when creating, updating, listing, or deleting port-forwarding rules, checking connected agents/zones, inspecting active connections, reviewing whitelist deny logs, or diagnosing why a forwarded port is unreachable.
---

# Anywhere CLI (`anywherectl`)

`anywherectl` is the management CLI for the Anywhere TCP/UDP tunneling server (`anywhered`). When stdout is not a TTY (such as inside AI agent shell tools), it **automatically outputs structured JSON** to stdout and JSON errors to stderr with semantic exit codes.

## Authentication & Configuration

### Recommended: Ed25519 Signed Requests (Safe over Plain HTTP and HTTPS)

Private keys stay local and never cross the wire; every request is signed with timestamp + nonce + body SHA-256 to prevent sniffing, tampering, and replay:

```bash
# 1. Generate a keypair locally (saves 0600 private key and prints server config snippet)
anywherectl auth keygen --id ai-agent --user admin --read-only

# 2. Add the printed entry under user_config.api_keys in anywhered.json and hot-reload with `kill -HUP <pid>` (or restart anywhered):
# "api_keys": [
#   {
#     "id": "ai-agent",
#     "public_key": "ed25519:<base64>",
#     "user_name": "admin",
#     "read_only": true
#   }
# ]

# 3. Verify and save connection settings (or use env vars ANYWHERE_SERVER, ANYWHERE_KEY_ID, ANYWHERE_PRIVATE_KEY_FILE)
anywherectl auth login --server http://your-server:1114 --key-id ai-agent --private-key ~/.config/anywhere/ai-agent.key
anywherectl auth whoami
```

### Alternative: Static Bearer Token (HTTPS Only)

```bash
export ANYWHERE_SERVER="https://your-server:1114"
export ANYWHERE_TOKEN="your-static-api-token"
# Optional for self-signed server certificates:
export ANYWHERE_CA_CERT="/path/to/ca.crt"
```

Or persist once into `~/.config/anywhere/config.json` (mode `0600`):

```bash
anywherectl auth login --server https://your-server:1114 --api-token <token>
anywherectl auth whoami
```

Server-side static API tokens are configured under `user_config.api_tokens` in `anywhered.json`:

```json
"api_tokens": [
  {
    "name": "ai-readonly",
    "token": "replace-with-strong-random-token",
    "user_name": "admin",
    "read_only": true
  }
]
```

## Core Commands

Always pass `-o json` explicitly if unsure about TTY detection.

### Inspect State (Read-Only)
```bash
anywherectl summary                                  # Global counts + Top 10 traffic/rejects
anywherectl zone list                                # Available zones and online agent counts
anywherectl agent list [--zone <z>] [--unhealthy]    # Connected agents + 30s heartbeat health
anywherectl proxy list [--zone <z>] [--port <p>] [--protocol tcp|udp]
anywherectl conn list [--zone <z>]                   # Active proxied connections
anywherectl whitelist denys [--limit 20]             # Recent IPs rejected by whitelists
```

### Diagnose a Port (Start Here When a Tunnel Fails)
```bash
anywherectl diagnose --port 8080
```
Returns a single JSON report containing:
- Matching proxy rules on that port
- Online agents in the target zone and whether their heartbeats are healthy (`< 30s`)
- Whether the whitelist is enabled with an empty CIDR list (blocking all traffic)
- Recent whitelist deny records targeting that proxy

### Mutate State (Requires Read-Write Token)
Preview destructive or state-changing actions with `--dry-run` first when appropriate:

```bash
# Create a TCP or UDP proxy (auto-infers --user from auth whoami)
anywherectl proxy add --zone asia-shanghai --port 8080 --target 127.0.0.1:80 --remark "web app"
anywherectl proxy add --zone asia-shanghai --port 15900 --target 127.0.0.1:5900 --listen-ip 127.0.0.1 --whitelist "127.0.0.1/32" --rate-limit 4096
anywherectl proxy add --zone home --port 51820 --target 10.0.0.2:51820 --protocol udp --allow-my-ip
anywherectl proxy add --zone home --port 2222 --target 10.0.0.5:22 --whitelist "203.0.113.10/32" --if-not-exists

# Update whitelist (and optional remark) on an existing proxy
anywherectl proxy update --zone home --port 2222 --target 10.0.0.5:22 --whitelist-enable=true --whitelist "203.0.113.10/32" --allow-my-ip --remark "office ssh"

# Enable or pause a proxy rule by ID or remote port
anywherectl proxy toggle 12 --enabled=false
anywherectl proxy toggle --port 8080 --enabled=true

# Set or clear the remark for a proxy rule
anywherectl proxy remark 12 --remark "home VNC"
anywherectl proxy remark --port 8080 --remark ""

# Toggle per-rule Snappy stream compression (default false; helpful on VNC/text/constrained links)
anywherectl proxy compress 12 --enabled=true
anywherectl proxy compress --port 8080 --enabled=false

# Set or clear per-rule TCP throughput cap in KiB/s (0 = unlimited)
anywherectl proxy ratelimit 12 --kbps 1024
anywherectl proxy ratelimit --port 8080 --kbps 0

# Rebind listen_ip live, probe backend TCP reachability, or grant temporary whitelist TTL
anywherectl proxy listen-ip 12 --ip 127.0.0.1
anywherectl proxy probe 12
anywherectl proxy allow-temp 12 --ttl 60 [--ip 203.0.113.10]

# Backup / migrate rules idempotently and inspect operation audit logs
anywherectl proxy export --file proxies.json
anywherectl proxy import --file proxies.json --dry-run
anywherectl audit list --limit 50

# Toggle P2P hole-punching preference (default false; falls back to relay when blocked)
anywherectl proxy p2p 12 --enabled=true
anywherectl proxy p2p --port 8080 --enabled=false

# Connect locally via encrypted P2P hole punching (falls back to relay automatically)
# Requires:
#   - server started with --p2p-port <udp-port> --p2p-public-addr <server-ip>:<udp-port>
#   - proxy rule has prefer_p2p=true and caller IP passes the rule's whitelist before a token is issued
#   - read-write Ed25519 key / token / cookie (POST /api/v1/proxy/p2p/dial)
anywherectl connect --port 15900 --listen 127.0.0.1:5900 [--fallback=true|false] [--timeout 5s]

# Delete a proxy by ID or by remote port
anywherectl proxy delete 12
anywherectl proxy delete --port 8080

# Terminate an active connection
anywherectl conn kill 42
```

## Exit Codes

| Code | Meaning |
|------|---------|
| `0`  | Success |
| `1`  | Generic / server error |
| `2`  | Invalid arguments or usage (`400`) |
| `3`  | Authentication failed or forbidden / read-only token (`401` / `403`) |
| `4`  | Resource not found (`404`) |
| `5`  | Conflict, e.g. port already in use or duplicate config (`409`) |

## Agent Guidelines

1. **Verify zones first**: Before running `proxy add`, run `anywherectl zone list` to confirm the exact `zone_name` and that at least one agent is connected.
2. **Diagnose in one call**: When the user asks why a forwarded port is unreachable, run `anywherectl diagnose --port <port>` first instead of making 4 separate calls.
3. **Never guess whitelists**: Remember that enabling a whitelist does **not** implicitly allow private subnets (`10/8`, `192.168/16`, `127.0.0.1`). Use `--allow-my-ip` or ask the user for explicit CIDRs.
4. **Confirm destructive operations**: Before running `proxy delete` or `conn kill` on production tunnels, check the target with `proxy list` / `conn list` (or `--dry-run`) and confirm with the user if the target is ambiguous.
