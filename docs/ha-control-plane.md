# Multi-Region & High-Availability Control Plane Guide

This document outlines the reference architecture for scaling `anywhered` beyond a single node.

## Current Single-Node Architecture
- State is persisted in SQLite (`proxy.db`, WAL mode, `MaxOpenConns(1)`), injectable via `dao.OpenStore(dsn, models)`.
- Configuration snapshots are loaded from `anywhered.json` and hot-reloaded without downtime via `SIGHUP` (`conf.Current()` / `conf.SetCurrent()`).
- Health probes:
  - `GET /healthz`: liveness check
  - `GET /readyz`: readiness check (verifies DB reachability)

## Scaling to Multi-Server HA
1. **Shared State Store**: Replace SQLite DSN in `dao.OpenStore` with an external HA database (e.g., PostgreSQL with primary/replica failover) using the corresponding GORM dialector.
2. **Configuration Distribution**: Distribute `anywhered.json` (and TLS leaf certs) via a config manager / Kubernetes Secret, then trigger `kill -HUP <pid>` across server instances to atomically reload users, API tokens, Ed25519 keys, and TLS certificates.
3. **DNS & Agent Failover**: Agents re-resolve server DNS on every reconnect attempt (`--server-ip server.example.com`). Point the hostname at an L4 load balancer or GeoDNS targeting healthy `anywhered` instances.
4. **Observability Aggregation**: Scrape `/metrics` from each `anywhered` instance with a `read_only: true` Bearer token or Ed25519 key, and import `deploy/grafana-dashboard.json` + `deploy/prometheus-alerts.yml`.
5. **Distributed Tracing**: Propagate W3C `traceparent` headers using `internal/tracing` when integrating with an OpenTelemetry Collector or upstream API gateway.
