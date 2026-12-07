# PicoClaw & FXZ-Harness Tool Runtime Architecture Audit (Phase 1)

**Date:** 2026-12-07  
**Scope:** `picoclaw` (`f:\Build\Harness-agent\picoclaw`) + `fxz-harness` (`f:\Build\Harness-agent\fxz-harness`) deployed on `homeserver310306` (Intel Pentium P6200 2C/2T 2.13 GHz, 3.5 GiB DDR3, Ubuntu 24.04 LTS, `User=harness`, release `v1.2.1`).  
**Method:** Direct source code inspection across every entry point, agent pipeline phase, MCP client/server transport, tool registry, and personal infrastructure integration, corroborated by live process inspection on `homeserver310306`.

---

## 1. Executive Summary of Evidence-Backed Findings

| # | Severity | Component | Exact Location | Finding |
| :-: | :---: | :--- | :--- | :--- |
| 1 | **P0 Perf** | `fxz-harness` MCP Server | `internal/mcpproto/server.go:93-125` | **Head-of-Line (HoL) Blocking:** `Serve()` executes every `tools/call` synchronously on the `stdin` scanner loop despite already having `writeMu` (`L40,239`). One slow upstream tool (`router_get_quota`, ~2.4–2.8s) blocks all other 78 tools in `fxz-mcp --mode=extended`. |
| 2 | **P0 Perf** | `picoclaw` Agent Pipeline | `pkg/agent/pipeline_execute.go:160`, `agent_init.go:98` | **Dead Parallel Executor:** `executeReadOnlyToolsParallel` requires `al.hooks == nil`, but `NewAgentLoop` unconditionally sets `al.hooks = NewHookManager(...)`. Multi-tool read-only batches **never** execute in parallel in production. |
| 3 | **P0 Perf** | `picoclaw` Discovery Pre-Promote | `pkg/agent/pipeline_setup.go:363-377` | **Broken Prefixes Post-v1.2.0:** `prePromoteTurnTools` still checks legacy 7-server prefixes (`mcp_jira_`, `mcp_lark_`, `mcp_ecosystem_`, `mcp_jarvis_`, `mcp_state_`), which match **0 tools** against the unified `fxz` server (`mcp_fxz_*`), forcing extra `tool_search_tool_bm25` LLM round-trips. |
| 4 | **P0 Security** | `picoclaw` Tool Logging | `pkg/tools/registry.go:328`, `pkg/agent/pipeline_execute.go:235,530,541` | **Plaintext Secret Logging:** Raw tool arguments (`pin`, `otp`, `new_pin`, `api_key`, `password`, `token`) are logged at `INFO` level and emitted in `ToolExecStartPayload` runtime events. |
| 5 | **P0 Security** | `fxz-harness` Gmail & Controls | `internal/mcpjarvis/server.go:278-300`, `vps_commander.go`, `mcpeco/server.go` | **`gmail_send` Safety Bug:** Description says `draft_only=true default`, but Go zero-initializes `DraftOnly bool` to `false` — omitting `draft_only` sends live email immediately. Additionally, `router_manage_connection(delete)` and `vps_manage_unit(start/restart/reload)` lack PIN gates. |
| 6 | **P1 Perf** | `fxz-harness` OAuth / HTTP / Forks | `mcpjarvis/google_workspace.go:31-66`, `mcpeco/youtube.go:160-192`, `mcpeco/ninerouter_manage.go:49-73`, `mcpeco/nodepilot.go:64-126` | **N+1 OAuth & Subprocess Thrashing:** `GoogleWorkspaceClient` and `YouTubeClient` have zero OAuth token caching (`GmailSearch` does up to 16 vault decrypts + 16 OAuth POSTs); `ninerouter_manage` ignores cached `authClient`; `NodePilotClient.Overview` forks 14 subprocesses + per-call `sql.Open`; 7+ sites create throwaway `&http.Client{}`. |
| 7 | **P1 Reliability** | `picoclaw` MCP Manager | `pkg/mcp/manager.go:404,539-564,598-606` | **No CallTool Timeout & Broken Stdio Reconnect:** `CallTool` passes unbounded `turnCtx`; `shouldReconnectCallError` only matches `mcp.ErrSessionMissing` (ignores stdio `EOF`/broken pipe); `connectServer` binds child process lifetime to caller `ctx` (would kill respawned child on `turnCancel()`). |
| 8 | **P1 Perf/Race** | `picoclaw` Tool Registry & Discovery | `pkg/tools/registry.go:486-521`, `pkg/tools/integration/mcp_tool.go:143-252`, `pkg/tools/search_tool.go:309` | **Uncached `ToProviderDefs()` & BM25 Data Race:** `ToProviderDefs()` sorts & reallocates on every LLM iteration (`10–22 µs`, `13–26 KB/op`); `MCPTool.Name()`/`Parameters()` recompute per call; `BM25SearchTool.getOrBuildEngine()` has an unlocked read race on `cachedEngine`/`cacheVersion`. |
| 9 | **P2 Perf** | `picoclaw` Context & `webhook-bridge` | `pkg/agent/context.go:688-743`, `cmd/webhook-bridge/main.go:119` | **Per-Turn Recursive `WalkDir`:** `sourceFilesChangedLocked()` walks all 3 skill roots on every turn; `webhook-bridge` `WriteTimeout: 10s` risks cutting off `/internal/youtube/sync` and `/internal/security/otp-request`. |

---

## 2. Harness Architecture Map (`picoclaw`)

### 2.1 Entry Points & Runtime Lifecycle
- **CLI Entry:** `cmd/picoclaw/main.go:100-203` (Cobra CLI: `gateway`, `agent`, `cron`, `mcp`, `model`, `auth`, `skills`, `config`, `status`, `migrate`, `onboard`, `update`, `version`).
- **Gateway Daemon:** `pkg/gateway/gateway.go:120-303` enforces singleton PID (`pid.WritePidFile`), builds `bus.MessageBus` + `agent.NewAgentLoop(cfg, msgBus, provider)`, boots Cron, Heartbeat (disabled on `homeserver310306`), MediaStore cleaner, Discord/channel manager, Health HTTP server (`127.0.0.1:18790`), and runs `agentLoop.Run(ctx)`.
- **Agent Loop (`pkg/agent/agent.go:34-309`):**
  - Initializes hooks (`ensureHooksInitialized`) and MCP servers (`ensureMCPInitialized`) once via `sync.Once`.
  - Dispatches inbound messages per `sessionKey` (atomic claim via `activeTurnStates sync.Map`; concurrent messages on the same session go to the steering queue).
  - Bounds concurrent turns with `workerSem` (`MaxParallelTurns`, default `1`).

### 2.2 ReAct Turn Execution Sequence

```mermaid
flowchart TD
    In["Inbound Discord / CLI / Cron Message"] --> Claim["AgentLoop.Run: claim sessionKey & workerSem"]
    Claim --> Setup["Pipeline.SetupTurn (pipeline_setup.go)"]
    Setup --> Hist["ContextManager.Assemble + scopeInteractiveHistory"]
    Hist --> Prompt["ContextBuilder.BuildMessagesFromPrompt (WalkDir mtime check)"]
    Prompt --> PrePro["prePromoteTurnTools (prefix + local BM25 PrePromote)"]
    PrePro --> Budget["isOverContextBudget -> proactive compact/trim if needed"]
    Budget --> Loop{"ReAct Turn Loop (turn_coord.go)"}
    Loop --> LLM["Pipeline.CallLLM (ToProviderDefs -> FallbackChain -> 9Router)"]
    LLM -- "No ToolCalls" --> Final["Pipeline.Finalize (persist + optional summary)"]
    LLM -- "ToolCalls" --> Exec["Pipeline.ExecuteTools (pipeline_execute.go)"]
    Exec --> Guard["Zero-Trust Cron Guard + TurnProfile + Hook Checks"]
    Guard --> Reg["ToolRegistry.ExecuteWithContext (schema validate + panic recover)"]
    Reg --> Dispatch{"Native vs MCPTool"}
    Dispatch -- "Native" --> Nat["fs / exec / web / message / cron / bm25"]
    Dispatch -- "MCPTool" --> Mgr["mcp.Manager.CallTool -> isolatedIOConn (stdio NDJSON)"]
    Mgr --> Child["fxz-mcp (--mode=git-sys | --mode=extended)"]
    Child --> Spill{"Result > maxInlineTextRunes (16K)?"}
    Spill -- "Yes" --> Art[".artifacts/mcp/*.txt + stub tag"]
    Spill -- "No" --> Inline["Inline tool result -> FilterSensitiveData"]
    Nat --> Tick["ToolRegistry.TickTTL()"]
    Art --> Tick
    Inline --> Tick
    Tick --> Loop
```

### 2.3 Tool Registration, Discovery & Context Management
- **`ToolRegistry` (`pkg/tools/registry.go:17-621`):**
  - Core tools (`IsCore=true`) are always visible in alphabetical order.
  - Deferred MCP tools (`IsCore=false`) stay hidden (`TTL=0`) until promoted via `PromoteTools` / `PromoteByPrefixes` / `tool_search_tool_bm25`, receiving a monotonic `PromotedSeq` so newly promoted tools append after core tools to preserve LLM prompt-cache prefixes.
  - **Gap:** `ToProviderDefs()` (`L486-521`) has no result cache — it sorts `core` and `promoted`, invokes `ToolToSchema` / `Parameters()`, and allocates fresh slices on every call (3–5 times per turn).
  - **Concurrency Gap:** `TTL` lives on the shared `AgentInstance.Tools` registry rather than per-turn state (safe when `MaxParallelTurns=1`, racy if `>1`).
- **`BM25SearchTool` (`pkg/tools/search_tool.go:85-337`):**
  - Caches the BM25 index keyed by `registry.Version()`.
  - **Data Race:** `getOrBuildEngine()` (`L309`) checks `t.cachedEngine != nil && t.cacheVersion == t.registry.Version()` without lock or atomics.
- **`ContextBuilder` (`pkg/agent/context.go:570-743`):**
  - Caches static system prompt with `CacheControl{Type: "ephemeral"}`, but `sourceFilesChangedLocked()` executes a full recursive `filepath.WalkDir` over all 3 skill roots on every turn.
- **Model Provider Transport (`pkg/providers/common/common.go:39-65`):**
  - Shares Go `http.DefaultTransport` (120s timeout, `MaxIdleConnsPerHost: 2`), with pre-created `CandidateProviders` cached on `AgentInstance`.

---

## 3. MCP Ecosystem Audit (`picoclaw/pkg/mcp` + `fxz-harness`)

### 3.1 Live Deployed MCP Servers (`homeserver310306`)

| Server Key | Binary & Mode | Transport | Lifecycle | Deferred? | Tools | Init Time | `tools/list` | Schema Size | Est. Tokens | Child RSS / PSS |
| :--- | :--- | :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| `git-sys` | `fxz-mcp --mode=git-sys` | `stdio` (`isolatedCommandTransport`) | Eager persistent | No (Eager) | 5 | 5.78 ms | 0.27 ms | 1,557 B | ~389 | 8.1 MiB / 4.96 MiB |
| `fxz` | `fxz-mcp --mode=extended` | `stdio` (`isolatedCommandTransport`) | Eager persistent | Yes (BM25) | 79 | 9.24 ms | 1.32 ms | 23,468 B | ~5,867 | 10.8 MiB / 7.59 MiB |
| **Total** | **1 shared binary (2 procs)** | **2 stdio pipes** | **Persistent** | **5 eager / 79 hidden** | **84** | **~10 ms parallel** | **1.59 ms** | **25,025 B** | **~6,256** | **18.9 MiB RSS / 12.55 MiB PSS** |

### 3.2 Protocol & Transport Lifecycle Details
- **Client side (`picoclaw/pkg/mcp/manager.go` + `isolated_command_transport.go`):**
  - Supports `stdio`, `http`/`streamable-http`, `sse`.
  - Connects to all enabled servers concurrently on startup; calls `tools/list` **once** at connect time (never re-polled).
  - `isolatedIOConn` is **already full-duplex multiplexed** (background decoder goroutine + `writeMu` writer; `go-sdk/mcp` correlates responses by JSON-RPC `id`).
  - `Manager.CallTool` releases `m.mu.RLock()` before calling `conn.Session.CallTool(ctx, params)`, so client-side RPC dispatch is non-blocking.
  - **Defects:** No per-call timeout; `shouldReconnectCallError` ignores stdio `EOF`/broken pipe; `connectServer` ties child process lifetime to caller `ctx`.
- **Server side (`fxz-harness/internal/mcpproto/server.go`):**
  - Implements MCP `2024-11-05` NDJSON stdio server (`2 MiB` max line), auto-adds `"additionalProperties": true` to schemas without it.
  - **Critical Defect (`L93-125`):** `Serve()` calls `s.handleRequest(ctx, req)` synchronously inside `for scanner.Scan()`. All concurrent requests arriving over the multiplexed `fxz` pipe queue behind the head-of-line request.

---

## 4. Custom Tools & Personal Infrastructure Inventory (`fxz-harness`)

### 4.1 Module Breakdown (84 MCP Tools)

| Module | Tools | Read | Write | Sensitive / Auth | External / Local Dependencies | Recommended Boundary |
| :--- | :---: | :---: | :---: | :---: | :--- | :--- |
| `gitsys` | 5 | 5 | 0 | 0 | GitHub/GitLab HTTPS, Open-Meteo, `/proc`, `systemctl`, `docker`, tunnel logs | Keep eager MCP (`git-sys`); batch `systemctl` forks + short TTL cache |
| `jira` | 3 | 3 | 0 | 0 | Jira Cloud REST v3 | Keep deferred MCP (`fxz`); reuse `LowMemClient` |
| `lark` | 3 | 3 | 0 | 0 | Lark Open API (Tasks v2, Wiki/Bitable; Calendar removed in v1.2.1) | Keep deferred MCP (`fxz`); short TTL cache for study schedule |
| `mcpstate` | 18 | 6 | 10 | 2 | Local SQLite (`webhook-bridge.db`) + `MEMORY.md` sync | Keep deferred MCP (`fxz`); WAL contention safe |
| `mcpeco` | 25 | 14 | 6 | 5 | MemoStack API, YouTube Data API, WaveLink API, 9Router HTTP, NodePilot `hscc.db` + `systemctl`/`docker` | Keep deferred MCP (`fxz`); fix OAuth/cookie reuse, pool `hscc.db`, batch `systemctl`, add PIN gate on `router_manage_connection(delete)` |
| `mcpjarvis` | 19 | 12 | 3 | 4 | Local VPS (`vps_exec`, `vps_file_*`, `vps_manage_unit`), Gmail, Google Calendar, GitHub, DDG/Jina Web, RSS | Keep deferred MCP (`fxz`); fix `gmail_send` `draft_only` default, cache Google OAuth token, enforce PIN on `vps_manage_unit` start/restart/reload |
| `mcpsec` | 11 | 3 | 1 | 7 | Encrypted Vault (AES-256-GCM + flock), Gmail OTP mailer, Discord Bot API | Keep deferred MCP (`fxz`); redact sensitive args in PicoClaw logs |

### 4.2 Redundant / Duplicate Capabilities Identified
1. **System Vitals (3 tools):** `sys_get_vitals`, `np_overview`, `vps_system_snapshot` — keep for backward compatibility, but unify underlying subprocess execution (single `systemctl is-active svc1 svc2 ...` call + pure-Go tunnel tail reader) so none forks 8–14 sequential child processes.
2. **Systemd/Docker Control (2 tools):** `vps_control_service` (strict allowlist + PIN) vs `vps_manage_unit` (broader unit regex, missing PIN on `start`/`restart`/`reload`) — align guardrails so `vps_manage_unit` enforces PIN on all mutating actions.
3. **Web Search/Fetch (2 sets):** PicoClaw native `web_search`/`web_fetch` vs `mcp_fxz_web_search`/`mcp_fxz_web_fetch` — preserve compatibility while avoiding unnecessary eager exposure (FXZ copies are already deferred).
4. **GitHub Clients (2 clients):** `gitsys.GitClient` (pooled, `gh` fallback) vs `mcpjarvis.GitHubExtClient` (raw `&http.Client`) — standardize on shared low-memory `http.Transport`.

---

## 5. Summary of Bottlenecks Ranked by Impact

1. **Serial HoL Blocking in `fxz-mcp` + Dead Parallel Executor in `picoclaw`** → Forces multi-tool queries (e.g., `/daily-report` calling 5–7 tools) to pay the **sum** of all tool latencies (`3.86s–6.05s`) instead of `max(...)`.
2. **Broken `prePromoteTurnTools` Prefixes (`mcp_jira_` vs `mcp_fxz_jira_`)** → Adds 1–2 extra LLM round-trips (`+2s–5s` & extra input tokens) whenever the model must call `tool_search_tool_bm25` to rediscover unified `fxz` tools.
3. **Uncached OAuth + Per-Call Clients + Repeated `systemctl` Forks** → Turns `gmail_search` into up to 16 sequential OAuth round-trips, `np_overview` into 14 process forks, and `router_get_quota` repeat reads into `2.77s` stalls.
4. **Security & Reliability Gaps** → Plaintext PIN/OTP logging in `picoclaw`, `gmail_send` sending live mail when `draft_only` omitted, missing PIN on `router_manage_connection(delete)` & `vps_manage_unit` restart/start, missing MCP `CallTool` timeout, and non-reconnecting crashed stdio servers.
5. **Per-Iteration Allocations & FS Walks** → Uncached `ToProviderDefs()`, `MCPTool` recomputation, `BM25SearchTool` race, and per-turn recursive `WalkDir` over skill roots.
