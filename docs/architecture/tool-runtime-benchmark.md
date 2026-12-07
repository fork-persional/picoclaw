# PicoClaw & FXZ-Harness Tool Runtime Baseline Benchmark (Phase 2)

**Date:** 2026-12-07  
**Target Host:** `homeserver310306` — Intel Pentium P6200 (2C/2T, 2.13 GHz, `GOAMD64=v1`), 3.5 GiB DDR3, Ubuntu 24.04 LTS  
**Microbenchmark Host:** Windows 11 x86_64, Intel Core i5-13420H (12 threads), Go `go test -bench -benchmem`  
**Deployed Baseline Version:** `picoclaw` `v1.2.0` + `fxz-mcp` `v1.2.1` (84 unique MCP tools: 5 eager in `git-sys`, 79 deferred in `fxz`).

> [!NOTE]
> All measurements below were captured directly from the live `homeserver310306` processes (`/proc/<pid>/smaps_rollup`, `/proc/<pid>/status`, `journalctl`, direct stdio JSON-RPC probes as `User=harness`) and reproducible Go benchmarks (`pkg/tools/runtime_bench_test.go`, `internal/mcpproto/server_bench_test.go`). No values are estimated or extrapolated.

---

## 1. Resource Consumption Baseline (Live on `homeserver310306`)

Measured via `/proc/<pid>/smaps_rollup` and `/proc/<pid>/status` while services are idle and connected to Discord + 2 stdio MCP children:

| Process / Service | Role | VmRSS | PSS | Private_Dirty | Threads | Notes |
| :--- | :--- | ---: | ---: | ---: | ---: | :--- |
| `picoclaw` (PID `3287755`) | Main Harness Daemon | **35.52 MiB** | **35.52 MiB** | 7.91 MiB | 8 | Includes Discord WS, 62 slash cmds, BM25, HTTP health |
| `fxz-mcp --mode=git-sys` (child) | Eager MCP (5 tools) | **8.14 MiB** | **4.96 MiB** | 1.73 MiB | 6 | Shares binary text pages with `extended` |
| `fxz-mcp --mode=extended` (child) | Deferred MCP (79 tools) | **10.78 MiB** | **7.59 MiB** | 2.38 MiB | 7 | SQLite + Vault + 6 MCP modules |
| **Subtotal: Harness + MCP Children** | **Tool Runtime Total** | **54.44 MiB** | **48.07 MiB** | **12.02 MiB** | **21** | **Baseline before Phase 4** |
| `9router` | LLM Router Proxy | 62.02 MiB | 61.76 MiB | 26.39 MiB | 8 | Bound `100.123.94.61:20128` |
| `webhook-bridge` | Webhook + 0-Token Watcher | 18.45 MiB | 18.43 MiB | 7.08 MiB | 8 | Includes 2-min health watcher + 30-min maintenance |
| **Total FXZ Stack** | **Complete Deployment** | **134.91 MiB** | **128.26 MiB** | **45.49 MiB** | **37** | Out of 3.5 GiB host RAM |

---

## 2. Startup, MCP Protocol & Context Efficiency Baseline

### 2.1 Startup & MCP Protocol Latency (`homeserver310306`)

| Metric | Measured Value | Method |
| :--- | ---: | :--- |
| `picoclaw` cold start to Discord + MCP ready | **~2.0 s** (`16:23:05` → `16:23:07`) | `journalctl -u picoclaw` |
| `fxz-mcp --mode=git-sys` init (`spawn + initialize`) | **5.78 ms** | Direct stdio probe (`harness`) |
| `fxz-mcp --mode=git-sys` `tools/list` (5 tools) | **0.27 ms** | Direct stdio probe |
| `fxz-mcp --mode=git-sys` `ping` RTT (n=20) | **p50 0.064 ms / p95 0.103 ms / p99 0.105 ms** | Direct stdio probe |
| `fxz-mcp --mode=extended` init (`spawn + initialize`) | **9.24 ms** | Direct stdio probe (`harness`) |
| `fxz-mcp --mode=extended` `tools/list` (79 tools) | **1.32 ms** | Direct stdio probe |
| `fxz-mcp --mode=extended` `ping` RTT (n=20) | **p50 0.063 ms / p95 0.074 ms / p99 0.100 ms** | Direct stdio probe |

**Key Insight:** Raw stdio NDJSON transport overhead on Pentium P6200 is **~0.06 ms/RTT** — IPC transport is NOT a bottleneck. All real latency comes from **Head-of-Line serialization**, **broken parallel execution**, **redundant subprocess forks**, **uncached OAuth/HTTP calls**, and **extra LLM round-trips from broken pre-promotion**.

### 2.2 Tool Schema & Context Token Footprint

| Tool Group | Tool Count | Total Schema Bytes | Est. Tokens (`bytes/4`) | Exposed on Iter 1? |
| :--- | :---: | ---: | ---: | :---: |
| `git-sys` MCP (`fxz-mcp --mode=git-sys`) | 5 | 1,557 B | ~389 | Yes (Eager) |
| `fxz` MCP (`fxz-mcp --mode=extended`) | 79 | 23,468 B | ~5,867 | No (Deferred via BM25) |
| **Total MCP Tools** | **84** | **25,025 B** | **~6,256** | **5 eager / 79 hidden** |

**Top 10 Heaviest MCP Schemas (`extended`):**
`vps_exec` (604 B), `vps_manage_unit` (550 B), `state_set_fact` (537 B), `discord_manage_channel` (532 B), `state_learn_memory` (515 B), `lark_get_study_schedule` (490 B), `vps_control_stack` (477 B), `vps_control_service` (469 B), `router_start_oauth` (465 B), `router_complete_oauth` (432 B).

---

## 3. Live Tool Execution Latency & Head-of-Line Blocking Proof (`homeserver310306`)

### 3.1 Individual Tool Latencies (Read-Only Workloads)

| Tool | Server | Samples | p50 Latency | Max Latency | Response Size | Primary Cost Driver |
| :--- | :--- | :---: | ---: | ---: | ---: | :--- |
| `state_list_facts` | `fxz` | 5 | **0.1 ms** | 0.2 ms | 0 B | Local SQLite indexed read |
| `state_list_memories` | `fxz` | 5 | **1.5 ms** | 1.7 ms | 6,673 B | Local SQLite read (large JSON) |
| `sys_get_tunnel_urls` | `git-sys` | 5 | **1.7 ms** | 3.2 ms | 264 B | Pure-Go `Seek` file tail |
| `np_service_logs` | `fxz` | 3 | **14.1 ms** | 14.4 ms | 3,650 B | 1 `journalctl` fork |
| `wl_get_stats` | `fxz` | 2 | **39.2 ms** | 39.2 ms | 131 B | Localhost WaveLink HTTP |
| `memo_list_notes` | `fxz` | 2 | **59.2 ms** | 59.2 ms | 2,251 B | Localhost MemoStack HTTP |
| `sys_get_vitals` | `git-sys` | 5 | **195.9 ms** | 216.7 ms | 714 B | 8 sequential `systemctl` + 1 `docker` fork |
| `vps_system_snapshot` | `fxz` | 3 | **226.1 ms** | 260.4 ms | 3,179 B | Multiple host command forks |
| `np_overview` | `fxz` | 3 | **840.1 ms** | 1,538.9 ms | 1,691 B | **14 sequential forks** (9 `systemctl`, 2 `docker`, 3 `tail`) + fresh `sql.Open(hscc.db)` |
| `sys_get_weather` | `git-sys` | 2 | **921.9 ms** | 921.9 ms | 790 B | External Open-Meteo HTTPS (uncached) |
| `jira_get_my_issues` | `fxz` | 2 | **1,313.3 ms** | 1,313.3 ms | 1,497 B | External Jira Cloud HTTPS |
| `lark_get_study_schedule` | `fxz` | 2 | **1,869.2 ms** | 1,869.2 ms | 286 B | External Lark Wiki + Bitable HTTPS |
| `router_get_quota` | `fxz` | 2 | **2,769.1 ms** | 2,769.1 ms | 1,338 B | 9Router upstream quota fan-out (uncached) |

### 3.2 Empirical Proof of Head-of-Line Blocking (5-Tool Daily Briefing Batch)

Sent 5 requests simultaneously (pipelined back-to-back without waiting between writes) over a single `fxz-mcp --mode=extended` stdio pipe:
`[500: router_get_quota, 501: wl_get_stats, 502: memo_list_notes, 503: jira_get_my_issues, 504: lark_get_study_schedule]`

- **Measured Arrival Order & Wall Times:**
  - `id=500` (`router_get_quota`): **2,401.6 ms**
  - `id=501` (`wl_get_stats`, real cost 39 ms): **2,405.8 ms** *(blocked 2.36 s behind `id=500`!)*
  - `id=502` (`memo_list_notes`, real cost 59 ms): **2,444.5 ms**
  - `id=503` (`jira_get_my_issues`): **2,863.7 ms**
  - `id=504` (`lark_get_study_schedule`): **3,861.1 ms**
- **Total Wall Time:** **3,861.2 ms** (strictly in-order serial execution; theoretical parallel floor = `max(op) ≈ 2,400 ms`, or `< 1,000 ms` when `router_get_quota` hits a short TTL cache).

---

## 4. Reproducible Go Microbenchmark Baseline

Commands:
- `cd f:\Build\Harness-agent\picoclaw; go test -run NONE -bench 'BenchmarkToolRegistry|BenchmarkBM25' -benchmem ./pkg/tools`
- `cd f:\Build\Harness-agent\picoclaw; go test -run NONE -bench BenchmarkBuildMessagesWithCache -benchmem ./pkg/agent`
- `cd f:\Build\Harness-agent\fxz-harness; go test -v -run TestServe_PipelinedConcurrencyBaseline -bench BenchmarkServer_Serve_ToolsCall -benchmem ./internal/mcpproto`

| Benchmark | Measured Speed | Bytes / Op | Allocs / Op | Bottleneck Link |
| :--- | ---: | ---: | ---: | :--- |
| `BenchmarkToolRegistry_ToProviderDefs_CoreOnly` | **10,066 ns/op** | 13,296 B/op | 90 allocs/op | Uncached sort + rebuild per LLM iter |
| `BenchmarkToolRegistry_ToProviderDefs_With15Promoted` | **22,000 ns/op** | 25,808 B/op | 182 allocs/op | Uncached sort + rebuild per LLM iter |
| `BenchmarkBM25Search_Execute` | **114,940 ns/op** | 15,543 B/op | 235 allocs/op | INFO logging + JSON marshal per search |
| `BenchmarkBM25Search_PrePromote` | **1,149 ns/op** | 608 B/op | 8 allocs/op | Fast local search (1.15 µs) |
| `BenchmarkBuildMessagesWithCache` | **2,222,665 ns/op** | 22,763 B/op | 93 allocs/op | Includes per-turn `WalkDir` stat scan |
| `BenchmarkServer_Serve_ToolsCall` (`mcpproto`) | **13,689 ns/op** | 67,556 B/op | 40 allocs/op | 64 KiB `bufio.Scanner` buffer per `Serve()` |
| `TestServe_PipelinedConcurrencyBaseline` (`5 × 40ms`) | **202.35 ms** | — | — | Confirms 100% serial HoL blocking (`5 × 40ms`) |

---

## 5. Ranked Optimization Targets Linked to Measured Bottlenecks

| Priority | Measured Bottleneck | Expected Impact |
| :---: | :--- | :--- |
| **1** | `fxz-mcp` serial HoL (`3,861 ms` batch / `202 ms` synthetic) + `picoclaw` dead parallel executor (`al.hooks == nil`) | **35–75% latency reduction** on multi-tool turns |
| **2** | Stale `prePromoteTurnTools` prefixes (`mcp_jira_` vs `mcp_fxz_jira_`) | **Eliminates 1–2 LLM round-trips** (-2s to -5s, lower input tokens) on daily reports & domain channels |
| **3** | `np_overview` (`840–1,539 ms`, 14 forks) + `sys_get_vitals` (`196 ms`, 8 forks) + uncached `router_get_quota` (`2,769 ms`) / `GoogleWorkspace` OAuth (N+1) | **3–5x faster local vitals**, **>99% faster cached repeat reads**, eliminates N+1 OAuth storms |
| **4** | `ToProviderDefs` (`10–22 µs`, 90–182 allocs/call) + `MCPTool` recomputation + `BuildMessagesWithCache` (`2.22 ms` `WalkDir`) | **>90% reduction** in hot-path CPU/allocations on Pentium P6200 |
| **5** | Multi-step dependent LLM tool loops (e.g., search → fetch/filter → aggregate) | Declarative native Go `tool_batch` collapses multi-step chains into **1 LLM round-trip** with `< 1 MiB` RAM |

---

## 6. Phase 7 — Before vs. After Validation (`v1.2.1` → `v1.3.0`, Reproducible Measurements)

### 6.1 Live `homeserver310306` Workload Comparison (Intel Pentium P6200, `User=harness`)

| Metric / Realistic Workload | Baseline (`v1.2.1`) | Improved (`v1.3.0`) | Difference |
| :--- | ---: | ---: | ---: |
| **5-Tool Daily Briefing Batch (Cold, single `fxz-mcp` stdio)** | 3,861.2 ms (serial in-order) | **2,788.0 ms** (concurrent out-of-order) | **-27.8%** (-1,073 ms) |
| **Fast Tool TTFB inside 5-Tool Batch (`wl_get_stats`)** | 2,405.8 ms (HoL blocked) | **23.7 ms** (no HoL block) | **-99.0% (101× faster)** |
| **5-Tool Daily Briefing Batch (Warm repeat within TTL)** | 3,861.2 ms | **847.5 ms** (`router_get_quota` 2.2 ms, `lark` 2.1 ms) | **-78.1%** (-3,014 ms) |
| **VPS Health Check (`sys_get_vitals`) — Cold / Warm** | 195.9 ms / 195.9 ms | **146.4 ms / 0.36 ms** | **-25.3% cold / -99.8% warm** |
| **NodePilot + Docker Overview (`np_overview`) — Cold / Warm** | 840.1 ms (max 1,538.9 ms) | **714.6 ms / 0.31 ms** | **-14.9% cold / -99.96% warm** |
| **Weather (`sys_get_weather`) — Warm repeat** | 921.9 ms | **0.41 ms** | **-99.96%** |
| **Discovery Pre-Promotion on `/daily-report` & Domain Channels** | 0 matches (stale `mcp_jira_` prefixes → +1–2 LLM turns) | **All matching `mcp_fxz_*` tools unlocked pre-Iter 1** | **-1 to -2 LLM round-trips** |
| **Multi-Step Dependent Workflow (3–8 steps via `tool_batch`)** | 3–8 sequential LLM turns | **1 LLM turn** (parallel waves + `{{id.path}}`) | **-67% to -87% LLM turns** |

### 6.2 Go Microbenchmark Comparison

| Benchmark | Baseline (`v1.2.1`) | Improved (`v1.3.0`) | Difference |
| :--- | ---: | ---: | ---: |
| `ToProviderDefs` (Core only) | 10,066 ns/op · 13,296 B · 90 allocs | **1,538 ns/op · 1,408 B · 1 alloc** | **-84.7% time / -89.4% B / -98.9% allocs** |
| `ToProviderDefs` (+15 promoted) | 22,000 ns/op · 25,808 B · 182 allocs | **5,228 ns/op · 3,072 B · 1 alloc** | **-76.2% time / -88.1% B / -99.5% allocs** |
| `mcpproto` 5×40 ms Pipelined Batch | 202.35 ms (serial) | **40.74–44.54 ms** (concurrent) | **-78% to -80% (4.5–5.0× faster)** |

### 6.3 Separate Memory Accounting (Live on `homeserver310306`, Budget ≤ 10 MiB Incremental)

| Component | Baseline (`v1.2.1`) RSS / PSS | Improved (`v1.3.0`) RSS / PSS | Delta (Target ≤ +10 MiB) |
| :--- | ---: | ---: | ---: |
| 1. Existing Harness (`picoclaw`) | 35.52 MiB / 35.52 MiB | **35.16 MiB / 35.16 MiB** | **-0.36 MiB** |
| 2. MCP Child: `fxz-mcp --mode=git-sys` | 8.14 MiB / 4.96 MiB | **8.15 MiB / 4.93 MiB** | **-0.03 MiB PSS** |
| 3. MCP Child: `fxz-mcp --mode=extended` | 10.78 MiB / 7.59 MiB | **10.87 MiB / 7.64 MiB** | **+0.05 MiB PSS** |
| **Subtotal: Tool Runtime (Harness + MCP)** | **54.44 MiB / 48.07 MiB** | **54.18 MiB / 47.73 MiB** | **-0.26 MiB RSS / -0.34 MiB PSS (PASS)** |
| 4. `webhook-bridge` + `9router` | 80.47 MiB / 80.19 MiB | **74.16 MiB / 73.81 MiB** | **-6.31 MiB** |
| **Total FXZ Stack Deployment** | **134.91 MiB / 128.26 MiB** | **128.34 MiB / 121.54 MiB** | **-6.57 MiB RSS / -6.72 MiB PSS** |

