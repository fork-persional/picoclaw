# PicoClaw & FXZ-Harness Tool Runtime Migration & Operations Guide (Phase 8)

**Date:** 2026-12-07  
**Release:** `v1.3.0` (`picoclaw` + `fxz-mcp` + `webhook-bridge`)

---

## 1. What Changed vs. What Remained Unchanged

### Changed in `v1.3.0`
1. **Concurrent `fxz-mcp` Stdio Server (`fxz-harness/internal/mcpproto/server.go`):** Dispatches `tools/call` across a bounded 8-worker pool with `writeMu` synchronization and bounded short-TTL read-only caching (max 64 entries, 32 KiB max entry, auto-invalidated on any mutating tool).
2. **Activated Parallel Read-Only Execution (`picoclaw/pkg/agent/hooks.go`, `pipeline_execute.go`, `pipeline_execute_parallel.go`):** Replaced dead `al.hooks == nil` guard with `!al.hooks.HasToolHooks()` and expanded `isParallelSafeReadOnlyTool` to cover all safe read-only MCP tools.
3. **Fixed Discovery Pre-Promotion (`picoclaw/pkg/agent/pipeline_setup.go`):** Updated `prePromoteTurnTools` from legacy 7-server prefixes (`mcp_jira_`, `mcp_ecosystem_`) to server-agnostic substrings matching both unified `mcp_fxz_*` and standalone servers.
4. **Hot-Path Caching & Race Fix (`picoclaw/pkg/tools/registry.go`, `search_tool.go`, `integration/mcp_tool.go`):** Added `defsGen`-keyed cache on `ToProviderDefs()`, precomputed `MCPTool.Name()`/`Description()`/`Parameters()`, and fixed `BM25SearchTool` cache read race via `atomic.Pointer`.
5. **Resilient MCP Manager (`picoclaw/pkg/mcp/manager.go`):** Added 45s default `CallTool` timeout, stdio `EOF`/broken-pipe auto-reconnect, and long-lived `baseCtx` so respawned stdio children survive turn completion.
6. **Declarative Native Go `tool_batch` (`picoclaw/pkg/tools/batch.go`, `pkg/agent/agent_init.go`):** Added bounded 1–8 op DAG orchestrator with parallel read-only waves, `{{step_id.path}}` substitution, `fields` projection, and explicit truncation metadata.
7. **Backend Efficiency (`fxz-harness`):** Shared low-memory HTTP transport (`httputil.SharedLowMemTransport`), OAuth token caches (`GoogleWorkspace`, `YouTube`), parallel `GmailSearch` metadata fetch, `NineRouterClient` session reuse in `ninerouter_manage.go`, batched `systemctl is-active` (1 fork instead of 8–9), pure-Go tunnel tail reader, pooled read-only `hscc.db`, and `webhook-bridge` `WriteTimeout: 45s`.
8. **Security Hardening:** Recursive `RedactSensitiveArgs` on all PicoClaw tool logs/events/feedback, `gmail_send` safe `draft_only=true` default, Root PIN enforcement on `vps_manage_unit` mutations and `router_manage_connection(delete/disable)`, and removal of unused Lark Calendar (`lark_get_schedule`).

### Unchanged (100% Backward Compatible)
- `picoclaw-config.json` format and MCP server configuration schema.
- All 84 active MCP tool names and JSON-RPC 2.0 `2024-11-05` protocol compatibility (Lark Calendar intentionally removed per user request in favor of Google Calendar).
- Existing systemd units (`picoclaw`, `9router`, `webhook-bridge`, `hscc-api`), `User=harness` ACLs, `/etc/sudoers.d/harness`, and SQLite schema.

---

## 2. How to Extend the Runtime

### 2.1 Add a New Capability to `fxz-mcp`
1. Implement the client/handler in `fxz-harness/internal/<module>/` using `httputil.NewLowMemClient(...)` so it shares the pooled transport.
2. Register the tool via `srv.Register(mcpproto.Tool{...})` with concise descriptions and minimal JSON schema.
3. If the tool is an expensive idempotent read-only query, opt in to short-TTL caching in `cmd/fxz-mcp/main.go` via `srv.SetReadCacheTTL("<tool_name>", ttl)`.
4. If the tool performs mutations, gate it with `checkRootPINGuard` (or `np.authorize`) and ensure its name contains a mutating keyword (`write`, `delete`, `control`, `manage`, `set_`, `create`, `update`, `send`, etc.) so both `isBatchReadOnlySafe` and `isLikelyMutatingToolName` classify it strictly as sequential + cache-invalidating.

### 2.2 Connect an External MCP Server
Add a standard entry under `tools.mcp.servers` in `/opt/harness-agent/config/picoclaw-config.json`:
- Set `"deferred": true` for specialized/infrequent servers so their schemas stay hidden until discovered via `tool_search_tool_bm25`.
- Supports `stdio` (`command`, `args`, `env`, `env_file`), `http` (`url`, `headers`), and `sse` (`url`, `headers`).

### 2.3 Expose an Existing REST API
- **For low-count personal APIs (<20 endpoints):** Wrap with a typed Go client using `httputil.NewLowMemClient` inside `fxz-harness` (best RAM & auth ergonomics).
- **For large spec-backed external REST APIs:** Mount an MCP server with `"deferred": true` and concise tool descriptions, or expose compact filtered search/get tools so the LLM can compose them via `tool_batch`.

### 2.4 Configure Permissions
- **OS Level:** `/etc/sudoers.d/harness` (narrow command allowlist) + POSIX ACLs for read-only logs/DBs.
- **Turn / Channel Level:** `FXZ_DISCORD_POLICY_FILE` (`/opt/harness-agent/config/discord-policy.json`) defines `protected_channels`; `pkg/agent/pipeline_execute.go` enforces `isPrivilegedToolDeniedInBackground` for both direct calls and `tool_batch`.
- **Root PIN & OTP:** Managed via `/sec-verify-pin`, `/sec-change-pin`, `/sec-reset-pin`, and Vault (`internal/vault/`).

---

## 3. Troubleshooting

| Symptom | Check Command | Resolution |
| :--- | :--- | :--- |
| MCP tool timeout (`context deadline exceeded`) | `journalctl -u picoclaw -n 40 \| grep mcp` | Default `CallTool` timeout is 45s; verify upstream service (`9router`, `WaveLink`, `MemoStack`, internet DNS). |
| Stale read-only data right after manual CLI change | Call any mutating tool or wait TTL (5–180s) | `fxz-mcp` caches `router_get_quota` (45s), `sys_get_weather` (180s), `lark_get_study_schedule` (120s), `np_overview` (10s), `sys_get_vitals` (5s). |
| Crashed `fxz-mcp` child process | `ps -ef \| grep fxz-mcp` | `mcp.Manager` auto-reconnects on the next `CallTool` using `baseCtx`; check `journalctl -u picoclaw` for stderr cause. |
| `tool_batch` rejects a step | Inspect step `error` field in JSON output | Verify the inner tool is unlocked (call `tool_search_tool_bm25` first if deferred), not recursive, and permitted in current turn profile. |

---

## 4. Rollback Procedure (`v1.3.0` → `v1.2.0`)

Because releases are deployed atomically via `/opt/harness-agent/current` symlink:

```bash
# Instant rollback on homeserver310306 (< 5 seconds):
sudo ln -sfn /opt/harness-agent/releases/v1.2.0 /opt/harness-agent/current
echo "v1.2.0" | sudo tee /opt/harness-agent/VERSION >/dev/null
sudo chown harness:harness /opt/harness-agent/VERSION
sudo systemctl restart webhook-bridge picoclaw
sudo systemctl is-active webhook-bridge picoclaw 9router hscc-api
```

No database schema migrations or config-format breaking changes were introduced in `v1.3.0`, so rollback is 100% lossless.
