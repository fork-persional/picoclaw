# PicoClaw & FXZ-Harness Tool Runtime Security Architecture (Phase 5 & 8)

**Date:** 2026-12-07  
**Release:** `v1.3.0` (`picoclaw` + `fxz-harness`)  
**Host:** `homeserver310306` (`User=harness`, `ProtectSystem=strict`, Zero-Trust PIN-by-Default)

---

## 1. Threat Model & Trust Boundaries

The harness operates on a personal Ubuntu 24.04 homeserver (`homeserver310306`) with access to:
- Host telemetry, systemd services, Docker containers, and local project stacks (`NodePilot`, `WaveLink`, `MemoStack`, `9Router`).
- Personal SaaS credentials stored in an AES-256-GCM encrypted Vault (`/opt/harness-agent/secrets/vault.enc`, `0600`) and service env files (`/opt/harness-agent/config/*.env`, `0600`).
- External untrusted text inputs (Discord chat, web pages, Gmail, RSS, Jira, Lark, GitHub PR metadata) that pose **indirect prompt-injection risks**.

### Defense-in-Depth Layers

```mermaid
flowchart TD
    L1["Layer 1: OS & Systemd Isolation (User=harness, ProtectSystem=strict, POSIX ACL, narrow /etc/sudoers.d/harness)"] --> L2["Layer 2: Turn & Channel Guards (turnProfileToolAllowed + cron/heartbeat privileged tool deny)"]
    L2 --> L3["Layer 3: Registry & Orchestrator Guards (visibility allowlist, schema validation, no recursion, sensitive arg redaction)"]
    L3 --> L4["Layer 4: FXZ MCP Zero-Trust Policies (PIN-by-default vps_exec, protectedUnits, protected_channels, IsForbiddenSecretPath, draft_only=true)"]
    L4 --> L5["Layer 5: Encrypted Vault & Audit Trail (AES-256-GCM + flock, PIN lockout, immutable SQLite audit)"]
```

---

## 2. Permission Model by Risk Tier

| Tier | Operation Examples | Enforcement Mechanism | Allowed in `cron`/`heartbeat`? |
| :--- | :--- | :--- | :---: |
| **Tier 0 — Read-Only Safe** | `sys_get_vitals`, `np_overview`, `np_service_logs`, `router_get_quota`, `state_list_*`, `vps_file_read` (non-secret), allowlisted read-only `vps_exec` (`uptime`, `df`, `free`, `ps`, `ss`, `docker ps`) | Automatic; secret paths hard-blocked (`IsForbiddenSecretPath` + `filepath.EvalSymlinks`); output bounded (64 KiB) | Yes (except `vps_exec` always blocked in cron/heartbeat) |
| **Tier 1 — Benign Data Write** | `state_set_fact`, `state_learn_memory`, `memo_create_note`, `gcal_create_event`, `gmail_send` (`draft_only=true` default) | Schema-validated; prompt-injection rules forbid auto-learning from external content; `gmail_send` defaults to draft unless `draft_only=false` is explicitly provided | Restricted by turn profile |
| **Tier 2 — Service / Infrastructure Mutation** | `vps_exec` (non-allowlist scripts/writes/sudo), `vps_manage_unit` (`start`/`stop`/`restart`/`reload`/`enable`/`disable`/`pause`), `vps_control_service`, `vps_control_stack`, `router_manage_connection` (`disable`/`delete`), `vps_file_write` (sensitive paths), `discord_remove_bot`, `discord_manage_channel` (`rename` protected) | **Mandatory 6-digit NodePilot Root PIN** (fresh 5-min session or explicit PIN with lockout after failed attempts + cross-process `flock`) | **NO — Hard-Blocked** in `pipeline_execute.go` AND inside `tool_batch` |
| **Tier 3 — Destructive / Host-Critical** | Stopping `ssh`/`sshd`/`tailscaled`/`docker`/`hscc-*`/`picoclaw`, deleting protected Discord channels (`#chung`, `#lệnh`, `#thong-bao`, `#hỏi-đáp`, etc.), destructive shell patterns (`rm -rf`, `reboot`, `shutdown`) | **Hard-blocked** (protected Discord channels cannot be deleted) or requires **2-step confirmation (`confirm_destructive=true`) + Root PIN** | **NO — Hard-Blocked** |

---

## 3. Specific Security Vulnerabilities Remediated in `v1.3.0`

1. **Plaintext Secret Logging Eliminated (`picoclaw/pkg/tools/redact.go`, `registry.go`, `pipeline_execute.go`):**
   - Previously, `ToolRegistry.ExecuteWithContext` logged raw `"args": args` at `INFO` level and `pipeline_execute.go` logged `Tool call: %s(%s)` + emitted raw `ToolExecStartPayload` + tool feedback previews — exposing `pin`, `otp`, `new_pin`, `api_key`, `token`, `password`, and `secret` into `journalctl`.
   - Fixed via recursive `tools.RedactSensitiveArgs()` applied uniformly before every logger call, runtime event payload, and Discord tool feedback preview.
2. **`gmail_send` Unsafe Default Fixed (`fxz-harness/internal/mcpjarvis/server.go`):**
   - Changed `DraftOnly bool` → `DraftOnly *bool` defaulting to `true` when omitted, preventing accidental live email transmission.
3. **`vps_manage_unit` PIN Enforcement Completed (`fxz-harness/internal/mcpjarvis/vps_commander.go`):**
   - Previously `start`, `restart`, and `reload` bypassed `checkRootPINGuard`. Now ALL mutating unit actions require Root PIN; only `status`, `logs`, and `inspect` remain PIN-free.
4. **`router_manage_connection` PIN Gate Added (`fxz-harness/internal/mcpeco/server.go`):**
   - `delete` and `disable` now require Root PIN / active Root session before mutating 9Router provider connections.
5. **Non-Bypassable `tool_batch` Sandbox (`picoclaw/pkg/tools/batch.go`, `pkg/agent/agent_init.go`):**
   - Declarative JSON DAG only — **zero arbitrary code/script/shell evaluation**.
   - Recursive `tool_batch` calls rejected; dependency cycles rejected; max 8 steps, max 4 parallel workers, 30s per-step timeout, 60s total timeout.
   - Every inner operation must be registered & currently unlocked in `ToolRegistry` (hidden tools cannot be invoked without discovery/promotion).
   - Every inner operation passes the exact same `BatchPolicyChecker` (`turnProfileToolAllowed` + `isAutonomousBackgroundTurn && isPrivilegedToolDeniedInBackground`), schema validation, argument redaction, and FXZ MCP PIN/secret-path guards.
   - Mutating tools inside `tool_batch` always execute **serially**, never concurrently.

---

## 4. Credential Security & OS Isolation Summary

- **Zero Credentials in Model Context:** All OAuth tokens, refresh tokens, JWTs, API keys, and Vault master keys live exclusively inside `/opt/harness-agent/secrets/` (`0600`, `harness:harness`) and `/opt/harness-agent/config/` (`0600`, `harness:harness`). `cleanExecEnv()` strips all `*TOKEN*/*SECRET*/*PASSWORD*/*KEY*` variables before spawning `vps_exec` subprocesses.
- **OS Sandboxing (Low-Resource Compatible):**
  - Dedicated unprivileged user `harness` (`uid=999`, group `systemd-journal` only — zero `docker`/`sudo ALL`/`lxd`/`adm`).
  - Systemd directives: `ProtectSystem=strict`, `PrivateTmp=true`, `NoNewPrivileges=true` (on `9router` and `webhook-bridge`), `MemoryHigh` caps, `RestrictAddressFamilies`, narrow `/etc/sudoers.d/harness` allowlist for specific `systemctl` and `docker` commands only.
  - Heavyweight sandboxes (V8 isolates, Firecracker, extra containers) were explicitly evaluated and rejected because Pentium P6200 has 3.5 GiB RAM and no AVX; OS-level systemd isolation + pure-Go declarative execution achieves strong least-privilege at **0 MiB** sandbox overhead.

---

## 5. Security Verification Checklist

Verified by automated tests (`pkg/tools/batch_test.go`, `internal/mcpjarvis/jarvis_test.go`, `internal/mcpproto/server_test.go`) and live smoke tests as `User=harness`:
- [x] `TestBatchTool_SecurityBoundaries`: blocks recursive `tool_batch`, cycles, >8 operations, policy-denied privileged tools, and hidden unpromoted tools.
- [x] `TestRedactSensitiveArgs`: redacts top-level and nested `pin`, `otp_code`, `api_key`, `new_pin` without mutating original arguments.
- [x] `vps_file_read` blocks `master.key`, `vault.enc`, `.env`, `.ssh/*`, `/proc/*/environ` (including via symlinks).
- [x] `vps_exec` blocks secret-referencing commands (`blocked_secret_policy`) and requires PIN for non-allowlisted commands (`blocked_requires_pin`).
- [x] `gmail_send` defaults to `draft_only=true`; `vps_manage_unit` and `router_manage_connection(delete/disable)` enforce Root PIN.
