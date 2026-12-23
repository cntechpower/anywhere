---
name: anywhere-net-diag
description: Systematic network speed and latency troubleshooting workflow for Anywhere TCP/UDP tunnels. Use when traffic through `anywhere` feels slow or laggy, throughput drops asymmetrically (upload vs download), VNC/SSH/RDP sessions stutter, or you need to distinguish between `anywhere` overhead, local TUN/proxy routing, OS TCP settings, server load, and ISP/cloud port-based QoS throttling.
---

# Anywhere Network Speed Diagnostics (`anywhere-net-diag`)

A layered, evidence-based workflow to pinpoint why traffic through `anywhere` is slow—without guessing, and without leaving temporary test rules behind.

## Safety Rules
- Always restrict temporary benchmark proxy rules to `white_list_enable=true` with `white_list_ips=127.0.0.1/32`.
- Always delete temporary proxy rules in a `finally` / `trap` block immediately after the test.
- Never print passwords, `otp_code`, API tokens, or private keys.
- Run read-only checks first before changing any client or server configuration.

---

## Step 1: Check Server Health, Logs, and Prometheus Metrics

Verify `anywhered` itself is not CPU-bound, memory-starved, dropping heartbeats, or flapping:

```bash
ssh <server> '
  uptime
  free -h
  journalctl -u anywhered --since "1 hour ago" --no-pager \
    | grep -E "level=WARN|level=ERROR|closed|rebuilt|accepted control|accepted mux" \
    | tail -n 30
'
```

Fetch key Prometheus metrics from the authenticated loopback endpoint (`http://127.0.0.1:1114/metrics`):
- `anywhere_agent_heartbeat_interval_seconds` — should average ~`1.0s` (higher = stalled/jittery control plane).
- `anywhere_agent_heartbeat_rtt_seconds` — true bidirectional RTT between server and agent.
- `anywhere_agent_mux_sessions` — expected count of active `yamux` sessions per agent (default `2`).
- `anywhere_tunnel_setup_duration_seconds` — `yamux` stream open latency (normally `< 1ms`).
- `anywhere_tunnel_bytes_total` — real-time traffic volume per rule/direction.

Check client agent CPU/memory and raw ping:
```bash
ps -axo pid,pcpu,pmem,rss,comm | grep '[a]nywhere'
ping -c 10 -i 0.2 <server-ip>
```

---

## Step 2: Inspect Kernel TCP State (`ss -tin`)

Inspect live TCP sockets on the server for port `1111` (agent mux), forwarded ports, and port `22` (SSH):

```bash
ssh <server> 'ss -tinH "( sport = :1111 or dport = :1111 or sport = :22 )"'
```

Key signals to watch:
- **`delivery_rate` / `cwnd`**: healthy link grows `cwnd` and approaches line rate.
- **`rcvmss` & `bytes_received / data_segs_in`**: unusually small values (e.g., `rcvmss: 500`, avg `< 800 B/seg`) indicate fragmentation, small writes, or path/shaping anomalies.
- **`retrans` / `dsack_dups`**: packet loss or reordering capping cubic congestion control.
- **`Send-Q` / `unacked`**: sender-side queueing on the downstream leg (e.g., SSH viewer).
- **`app_limited` & low `busy` ms**: server is idle waiting for the peer to send data (bottleneck is upstream of the server).

Also check server-side traffic shaping and firewall rules:
```bash
ssh <server> 'tc qdisc show; echo "---"; iptables -L -n -v | head -n 40'
```

---

## Step 3: Measure Direct Baseline (SSH `:22`)

Always disable SSH compression and test **both** zeros and **incompressible random bytes** (`/dev/urandom`) so compression cannot skew results:

```bash
python3 - <<'PY'
import subprocess, time

SIZE_MB = 20
def bench(name, cmd):
    t0 = time.monotonic()
    p = subprocess.run(cmd, shell=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    dt = time.monotonic() - t0
    if p.returncode != 0:
        print(f"{name}: FAILED ({p.stderr.decode(errors='ignore').strip()})")
        return
    mbps = (SIZE_MB * 1024 * 1024 * 8) / dt / 1e6
    print(f"{name}: {SIZE_MB} MB in {dt:.2f}s -> {mbps:.2f} Mbps")

bench("Direct SSH Upload   (/dev/zero)",    "dd if=/dev/zero bs=1048576 count=20 2>/dev/null | ssh -o Compression=no <server> 'cat > /dev/null'")
bench("Direct SSH Upload   (/dev/urandom)", "dd if=/dev/urandom bs=1048576 count=20 2>/dev/null | ssh -o Compression=no <server> 'cat > /dev/null'")
bench("Direct SSH Download (/dev/zero)",    "ssh -o Compression=no <server> 'dd if=/dev/zero bs=1048576 count=20 2>/dev/null' > /dev/null")
PY
```

---

## Step 4: Measure `anywhere` Tunnel Throughput (Apples-to-Apples)

Use an in-memory TCP source/sink on the agent host (no disk I/O), exposed via a **temporary** `127.0.0.1/32`-whitelisted proxy rule, and delete the rule inside `finally`:

- **Tunnel Upload** (`agent → server`): server connects to `127.0.0.1:<tmp-port>` and reads 20 MB.
- **Tunnel Download** (`server → agent`): server connects to `127.0.0.1:<tmp-port>` and writes 20 MB.

If `Tunnel Upload` is dramatically slower than `Tunnel Download` (or much slower than `Direct SSH Upload`), continue to Step 5.

---

## Step 5: Isolate Port, TUN/Proxy, Host, and ISP Throttling

Run these four quick eliminations to pinpoint the exact layer:

1. **Test raw TCP upload bypassing `anywhere`** on multiple ports (`443`, `80`, and a high port like `19995`):
   - Start a temporary Python sink on `<server>` binding `0.0.0.0:<port>`.
   - Send 10 MB directly from the client host and measure Mbps.
2. **Check client routing for TUN/VPN proxy interfaces**:
   - macOS: `route -n get <server-ip>` (watch for `utun*` / `198.18.0.0`).
   - Re-test raw TCP upload explicitly bound to the physical NIC IP (`source_address=("<lan-ip>", 0)`).
3. **Cross-check from a second host on the same LAN** (e.g., Windows vs macOS):
   - Same slow speed on both hosts rules out single-OS bugs and local TUN software.
4. **Compare SSH `:22` vs raw TCP on non-`:22` ports**:
   - Check `tc qdisc` and `iptables` on `<server>` are empty.

---

## Interpretation Matrix

| Observed Signature | Most Likely Root Cause | Action |
|---|---|---|
| Direct SSH upload & download both slow | Raw ISP or cloud instance bandwidth cap | Upgrade bandwidth or reduce app bitrate (e.g. VNC quality) |
| Direct SSH fast, raw TCP `:443`/`:80`/high ports all fast, only `anywhere` `:1111` slow | Bottleneck inside `anywhere` (`yamux`/TLS/buffer/CPU) | Profile with `--pprof-addr 127.0.0.1:6060` on server/agent |
| Direct SSH `:22` fast (`50+ Mbps`), **raw TCP on `:80`/`:443`/high ports AND `anywhere` `:1111` all slow (~`5–8 Mbps`)**, downlink fast (`90+ Mbps`) | ISP / router / cloud network-layer **port-based uplink QoS** favoring `:22` | Use the SSH tunnel workaround below |
| Only one host slow; second LAN host fast | Single-host OS TCP settings, Wi-Fi, or local TUN/VPN | Compare `route`, NIC, and `sysctl` between hosts |
| `anywhere` fast in both directions, downstream viewer leg shows high `Send-Q` / `retrans` | Viewer's network or VNC/RDP bitrate too high | Lower remote desktop quality / enable adaptive encoding |

---

## Workaround: Tunnel `anywhere` Over SSH `:22` (When Only `:22` Is Unthrottled)

When non-`:22` uplink ports are throttled while SSH `:22` runs at full speed, wrap the agent's connection in a persistent local port forward—no changes to `anywhered` or firewall rules required:

```text
agent (-s 127.0.0.1 -p 1111 --tls-server-name anywhere.local)
  → local ssh -N -L 127.0.0.1:1111:127.0.0.1:1111 <server>   (port 22, full speed)
  → server sshd → 127.0.0.1:1111 (anywhered)
```

Keepalive command (use `launchd` on macOS, `systemd` on Linux, or Task Scheduler on Windows):
```bash
ssh -N \
  -o BatchMode=yes \
  -o ExitOnForwardFailure=yes \
  -o ServerAliveInterval=15 \
  -o ServerAliveCountMax=3 \
  -o Compression=no \
  -L 127.0.0.1:1111:127.0.0.1:1111 \
  <server>
```

Notes:
- **Encryption**: traffic becomes double-encrypted (mTLS inside SSH). Keep `--tls-server-name anywhere.local` unchanged so certificate validation remains intact.
- **Redundancy**: if you have a second LAN agent (e.g., a backup machine in a separate zone), leave it connecting directly to `<server-ip>:1111` so the SSH tunnel is not a single point of failure.
- **Verify**: re-run Step 4 after switching the agent to `127.0.0.1` and confirm server logs show `remote_addr=127.0.0.1:<port>` with the expected throughput jump.
