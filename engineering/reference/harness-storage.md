# Harness storage map

| Harness | Location | Format | Storage model (M13) | Research depth |
|---|---|---|---|---|
| **claude** | `${CLAUDE_CONFIG_DIR:-~/.claude}/projects/<cwd-slug>/<uuid>.jsonl`; subagent sidecars `<uuid>/subagents/agent-<16hex>.jsonl` + `.meta.json`; live registry `~/.claude/sessions/<pid>.json`; `~/.claude/history.jsonl` | JSONL, append-only (open/append/close per flush) | file-tail | Deepest: full entry schema at 2.1.22x + 2.1.240 refresh; Go adapter ×2; fixtures |
| **codex** | `${CODEX_HOME:-~/.codex}/sessions/YYYY/MM/DD/rollout-<ts>-<uuidv7>.jsonl` | JSONL `{timestamp, type, payload}`, `type ∈ session_meta\|turn_context\|response_item\|event_msg\|world_state\|compacted` | file-tail | Deep; Go adapter; fixtures. Trap: every run writes a sibling "guardian" subagent rollout (`thread_source:"subagent"`) — filter or double-count |
| **pi** | `${PI_CODING_AGENT_SESSION_DIR:-~/.pi/agent/sessions}/<cwd-slug>/<ISO-ts>_<uuidv7>.jsonl` | JSONL v3: header line, then tree entries `{type, id, parentId, timestamp}` (8-hex ids, a DAG) | file-tail | Deep; Go adapter; fixtures |
| **opencode** | `~/.local/share/opencode/opencode.db` (+wal/shm); only `XDG_DATA_HOME` relocates it | SQLite (WAL), rows mutate in place; tables `project`, `session`, `message`, `part`, `event` (gapless per-session `seq`) | sqlite-export | Deep; TS reader is the spec; rows-as-JSON fixtures |
| **hermes** | `~/.hermes/state.db` (WAL, schema v25); `~/.hermes/sessions/` is *not* the transcript store | SQLite; `sessions` + `messages` (+FTS5); reader must honor `active`/`compacted` and resolve system prompt via `system_prompts`; watch `session_turn_leases` | sqlite-export | Format verified; **no parser exists anywhere**; store-spec fixtures |
| **cursor-agent** | Dual write: `~/.cursor/chats/<md5(cwd)>/<uuid>/store.db` (+`meta.json`) and `~/.cursor/projects/<flattened-cwd>/agent-transcripts/<uuid>/<uuid>.jsonl` | (a) SQLite `blobs` content-addressed DAG rooted at `latestRootBlobId` (reserved `blobEncryptionKey` field); (b) JSONL, **rewritten whole on resume**, **no tool_result records**, session id only in filename | snapshot | Deep; adapter for the JSONL half; ~30 fixtures |
| **devin** | `~/.local/share/devin/cli/sessions.db` (WAL, global) | SQLite: `sessions` + `message_nodes` (a message forest — walk `parent_node_id` from `main_chain_id`) + `tool_call_state` (serialized ACP); export = ATIF v1.7, one whole JSON document | sqlite-export (or ATIF snapshot) | Deep; adapter for ATIF; DDL + row fixtures. Traps: ATIF has no tool-result steps; a denied tool resolves with zero hook events, store-only |
| **amp** | Server-resident; `~/.local/share/amp/session.json` is a pointer only; `amp threads export` | v14-family whole JSON document, network read | network — **out of clast's scope** | Deep; adapter + reconciler; ~60 fixtures |

Cross-check: deja-vu's table agrees on claude/codex/pi/opencode paths
and adds env-override details for harnesses the archive did not cover.
