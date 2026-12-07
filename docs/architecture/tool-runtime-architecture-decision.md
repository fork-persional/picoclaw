# Tool Runtime Architecture Decision Record (Phase 3)

**Date:** 2026-12-07  
**Status:** Accepted for Incremental Implementation (Phases 4–7)  
**Target Platform:** `picoclaw` + `fxz-harness` on `homeserver310306` (Pentium P6200 2C/2T, 3.5 GiB RAM, `User=harness`, Zero-Trust PIN-by-default).

---

## 1. Problem Statement (Evidence from Phases 1–2)

Our Phase 1 audit and Phase 2 live measurements proved that raw stdio MCP IPC is already fast (**0.064 ms p50 RTT**, **12.55 MiB total PSS** for 84 tools across 2 processes), and PicoClaw's BM25 deferred discovery already hides 79/84 MCP tools from Iteration 1 (~389 eager MCP tokens vs ~6,256 total).

The **actual** measured bottlenecks are:
1. **Execution Serialization:** `fxz-mcp` executes JSON-RPC calls serially (3,861 ms for a 5-tool batch), AND PicoClaw's parallel read-only executor is dead code (`al.hooks == nil` is always false).
2. **Wasted LLM Round-Trips:** `prePromoteTurnTools` still checks pre-v1.2.0 prefixes (`mcp_jira_`, `mcp_ecosystem_`, etc.), matching 0 tools in `mcp_fxz_*`; plus multi-step dependent tool workflows require multiple LLM turns.
3. **Backend Waste Inside Tools:** `np_overview` spawns 14 sequential subprocesses (`840–1,539 ms`), `GoogleWorkspaceClient` & `YouTubeClient` have zero OAuth token caching (N+1 vault decrypt + OAuth storms), `NineRouterClient` ignores its own cached session in management calls, and expensive idempotent reads (`router_get_quota` `2,769 ms`, `sys_get_weather` `922 ms`, `lark_get_study_schedule` `1,869 ms`) lack bounded short-TTL caching.
4. **Hot-Path Allocations & FS Walks:** `ToProviderDefs()` rebuilds/sorts on every iteration (`10–22 µs`, 90–182 allocs), `ContextBuilder` runs recursive `WalkDir` across 3 skill trees on every turn (`2.22 ms`), and `BM25SearchTool` has an unprotected concurrent read race.
5. **Security & Resilience Deficiencies:** Plaintext PIN/OTP/API-key logging in `ToolRegistry` & `pipeline_execute.go`, `gmail_send` sending live mail when `draft_only` is omitted, missing PIN gates on `router_manage_connection(delete)` & `vps_manage_unit` start/restart/reload, missing MCP `CallTool` timeouts, and broken stdio reconnects.

---

## 2. Architectural Options Evaluated

### Option A — Enhanced Existing MCP Architecture Only
- **What it does:** Make `fxz-mcp` concurrent, activate & harden PicoClaw's parallel tool executor, fix `prePromoteTurnTools`, cache `ToProviderDefs` / `MCPTool` / OAuth / read-only responses, batch `systemctl` forks, add MCP timeouts + stdio auto-reconnect, fix all security bugs.
- **Pros:** Minimal code complexity, near-zero RAM overhead (< 0.5 MiB), 100% compatible, directly fixes 85%+ of measured latency and 100% of security bugs.
- **Cons:** Still requires 2+ LLM round-trips when the model needs to chain dependent read/filter steps (e.g., list notes → read specific note, or search Gmail → read message, or run a composite health check with field filtering).

### Option B — Full Cloudflare Code Mode (`@cloudflare/codemode` / JS/TS V8 Sandbox)
- **Reference Study:** Official Cloudflare Code Mode (`developers.cloudflare.com/agents/guides/codemode/`, `github.com/cloudflare/mcp`, `blog.cloudflare.com/code-mode/`) collapses 2,500+ OpenAPI endpoints (1.17M tokens) into `search` + `execute` running LLM-generated TypeScript inside Cloudflare Workers V8 isolates.
- **Pros:** Flat ~1,000-token interface regardless of catalog size; arbitrary loops/conditionals/filtering in a single turn.
- **Cons & Why Rejected for PicoClaw:**
  1. **Wrong Scale Problem:** PicoClaw has **84 MCP tools (~6.2K total, 389 eager)**, not 2,500 endpoints. BM25 deferred discovery already keeps Iter-1 MCP overhead at ~389 tokens.
  2. **Violates ≤ 10 MiB RAM Budget & Hardware Constraint:** Hosting V8/Node/Deno/Workerd on a no-AVX Pentium P6200 (3.5 GiB RAM) adds **40–120+ MiB RSS** (4–12× over budget) and violates `fxz-harness`'s single-Go-binary, no-Node-runtime constraint.
  3. **Security Attack Surface:** Executing arbitrary LLM-generated code on a host controlling a personal VPS increases sandbox-escape and prompt-injection blast radius without measurable benefit over a declarative Go DAG executor.
  4. **Language Mismatch:** Forcing JS/TS into a pure-Go runtime violates Engineering Principle #4, #10, #11, and Section 5E.

### Option C — OpenAPI-Driven Dynamic Execution
- **What it does:** Replace/wrap personal REST APIs (`hscc-api`, `9router`, `WaveLink`, `MemoStack`) with a generic OpenAPI 3.x spec loader + dynamic HTTP dispatcher.
- **Pros:** Standardized endpoint discovery for large external REST APIs with maintained OpenAPI specs.
- **Cons & Why Rejected as Primary Mechanism:**
  1. None of our 4 personal backends currently publish maintained OpenAPI 3.x specs; auth flows are heterogeneous (Argon2id/JWT cookies, AES-GCM Vault OAuth, local SQLite, Cloudflare tunnel log discovery).
  2. Would duplicate already-tested typed Go clients while adding OpenAPI parsing/validation memory overhead and solving **zero** of our Phase 2 measured bottlenecks.
  3. **Future Extensibility:** Preserved cleanly — any future spec-backed REST service can be mounted as a standard MCP server or capability provider without redesigning the core runtime.

### Option D — Hybrid Go-Native Runtime (**SELECTED**)
Combines **Option A** (fixing every measured MCP, discovery, caching, fork, and security bottleneck) with the **highest-value idea from Code Mode** implemented safely in pure Go: a **Declarative Bounded Multi-Op Orchestrator (`tool_batch`)**.

| Capability | Chosen Mechanism | Rationale |
| :--- | :--- | :--- |
| Simple frequent ops (`read_file`, `list_dir`, `git-sys` 5 tools) | **Native Tools + Eager Persistent MCP** | 0.06 ms IPC, ~389 MCP tokens, zero discovery round-trip |
| 79 specialized ecosystem / VPS / security tools | **Deferred Persistent Concurrent MCP (`fxz`) + Fixed Prefix/BM25 Pre-Promotion** | 7.6 MiB PSS, 0 extra LLM turns on known domains, concurrent 8-worker stdio server |
| Multi-step independent & dependent workflows | **Native Go `tool_batch` (Declarative DAG, max 8 ops)** | Collapses N dependent tool calls into 1 LLM turn with parallel fan-out, `{{step_id.path}}` binding, and `fields` projection — **0 JS/V8, < 1 MiB RAM, zero arbitrary code** |
| Repeat expensive reads (`router_get_quota`, weather, study schedule, vitals) | **Bounded In-Memory Read-Only TTL Cache** | Max 64 entries, ~128 KiB cap, lazy eviction (0 background goroutines), cuts 2.77s → < 1 ms |
| Security & Isolation | **Uniform Zero-Trust Enforcement + Log Redaction + Systemd Hardening** | Every op (direct or inside `tool_batch`) passes turn-profile, cron guard, argument validation, secret redaction, and FXZ PIN/path policies |

---

## 3. Trade-Off & Resource Budget Analysis

| Criterion | Option A (MCP+ Only) | Option B (CF Code Mode / V8) | Option C (OpenAPI) | **Option D (Selected Hybrid Go)** |
| :--- | :---: | :---: | :---: | :---: |
| Incremental RAM | ~0.5 MiB | 40–120+ MiB (**FAIL**) | 3–8 MiB | **~1–2 MiB (PASS ≤ 10 MiB)** |
| Fixes HoL Blocking (3.86s → ~2.4s / <1s) | Yes | Partial | No | **Yes** |
| Fixes Multi-Step Round-Trips | No | Yes | Partial | **Yes (via `tool_batch`)** |
| Arbitrary Code Exec Risk | None | High (needs VM/V8 isolate) | None | **None (declarative allowlist only)** |
| New External Dependencies | 0 | Node/V8/WASM/CF | OpenAPI parser | **0 (pure Go stdlib)** |
| Backward Compatibility | 100% | Breaking | Partial | **100%** |

---

## 4. Security Boundaries & Non-Bypass Invariants

1. **`tool_batch` is NOT a universal shell/code runner:**
   - Every step's `tool` name MUST exist and be currently visible/unlocked in `ToolRegistry` (respecting allowlists and deferred visibility).
   - `tool_batch` is explicitly banned from invoking itself (no recursion) and capped at `maxSteps = 8`, `maxConcurrency = 4`, per-step timeout `30s`, total batch timeout `60s`.
   - Every inner step is checked against `turnProfileToolAllowed`, `isAutonomousBackgroundTurn` + `isPrivilegedToolDeniedInBackground`, `validateToolArgs`, and sensitive-data filtering on output — identical to direct tool execution.
   - Mutating / PIN-gated tools execute **strictly sequentially** in topological order (never concurrently with each other) and still enforce full FXZ Vault PIN + destructive confirmation rules.
2. **Sensitive Argument Redaction:** A dedicated redactor scrubs keys matching `pin|otp|password|passwd|secret|token|api_key|apikey|authorization|cookie|private_key` before any `logger.*` call, `ToolExecStartPayload` event, or tool feedback preview.
3. **FXZ Guardrail Tightening:**
   - `gmail_send`: pointer `*bool` defaulting to `true` (`draft_only = true` unless caller explicitly passes `false`).
   - `vps_manage_unit`: require fresh Root PIN for `start`, `restart`, `reload`, `stop`, `disable`, `enable`, `pause` (only `status`/`logs` remain read-only without PIN).
   - `router_manage_connection`: require fresh Root PIN for `delete` (and `disable`) actions.

---

## 5. Incremental Implementation Sequence (Phases 4–7)

1. **Increment 1 (`fxz-harness` Transport & Server Speed):** Concurrent bounded worker pool in `internal/mcpproto/server.go` + shared low-mem HTTP transport + OAuth token caches (`GoogleWorkspace`, `YouTube`) + `NineRouter` authClient reuse + batched `systemctl` & pure-Go tunnel tail & pooled `hscc.db` in `nodepilot.go` & `gitsys` + bounded read-only TTL cache + `webhook-bridge` `WriteTimeout: 45s`.
2. **Increment 2 (`fxz-harness` Security Fixes):** Fix `gmail_send` default `draft_only=true`, require PIN on `vps_manage_unit` mutations and `router_manage_connection` delete/disable.
3. **Increment 3 (`picoclaw` Core Runtime & Security):** Fix dead parallel executor (`HasToolHooks()`), expand `isParallelSafeReadOnlyTool`, fix stale `prePromoteTurnTools` prefixes (`mcp_fxz_*` + server-agnostic suffixes), cache `ToProviderDefs()` + `MCPTool.Name()`/`Parameters()`, fix `BM25SearchTool` atomic race, throttle `ContextBuilder` `WalkDir` stat checks (2s cooldown), add per-call MCP timeout (45s) & safe stdio auto-reconnect with manager base context, redact sensitive args across all tool logs/events/feedback.
4. **Increment 4 (`picoclaw` Declarative `tool_batch`):** Implement bounded Go DAG multi-op executor with parallel independent fan-out, dependent `{{id.path}}` references, `fields` projection, explicit truncation metadata, and full security-guard parity.
5. **Increment 5 (Verification, Profiling & Live Deployment):** Full unit + security + race tests (`go test -race`), before/after Go microbenchmarks + live `homeserver310306` benchmark & PSS/RSS check, write `tool-runtime-security.md` & `tool-runtime-migration.md`, deploy `v1.3.0`, and verify live.
