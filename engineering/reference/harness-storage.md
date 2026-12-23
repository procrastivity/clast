# Harness storage map

This table records research from 2026-09-11. For an implemented source,
the source package is authoritative; the row names it.

| Harness | Location | Format | Storage model | Status |
|---|---|---|---|---|
| **claude** | `${CLAUDE_CONFIG_DIR:-~/.claude}/projects/<cwd-slug>/<uuid>.jsonl`; subagent sidecars `<uuid>/subagents/agent-<16hex>.jsonl` + `.meta.json`; live registry `~/.claude/sessions/<pid>.json`; `~/.claude/history.jsonl` | JSONL, append-only (open/append/close per flush) | file-tail | Implemented: `internal/source/claude` |
| **codex** | `${CODEX_HOME:-~/.codex}/sessions/YYYY/MM/DD/rollout-<ts>-<uuidv7>.jsonl` | JSONL `{timestamp, type, payload}`, `type ∈ session_meta\|turn_context\|response_item\|event_msg\|world_state\|compacted` | file-tail | Research. Trap: every run writes a sibling "guardian" subagent rollout (`thread_source:"subagent"`) — filter it or double-count |
| **pi** | `${PI_CODING_AGENT_SESSION_DIR:-~/.pi/agent/sessions}/<cwd-slug>/<ISO-ts>_<uuidv7>.jsonl` | JSONL v3: header line, then tree entries `{type, id, parentId, timestamp}` (8-hex ids, a DAG) | file-tail | Implemented: `internal/source/pi`. It also reads `PI_CODING_AGENT_DIR` and `sessionDir` in the global `settings.json`, always scans the default root too, and reads files directly under a root. The rules are in [Discovery](../specs/pi-source.md#discovery) |
| **opencode** | `~/.local/share/opencode/opencode.db` (+wal/shm); only `XDG_DATA_HOME` relocates it | SQLite (WAL), rows mutate in place; tables `project`, `session`, `message`, `part`, `event` (gapless per-session `seq`) | sqlite-export | Research. The TypeScript `OpenCodeHub` reader is the spec |
| **hermes** | `~/.hermes/state.db` (WAL, schema v25); `~/.hermes/sessions/` is *not* the transcript store | SQLite; `sessions` + `messages` (+FTS5); a reader must honor `active`/`compacted` and resolve the system prompt via `system_prompts`; watch `session_turn_leases` | sqlite-export | Research. Format verified; no parser exists anywhere |
| **cursor-agent** | Dual write: `~/.cursor/chats/<md5(cwd)>/<uuid>/store.db` (+`meta.json`) and `~/.cursor/projects/<flattened-cwd>/agent-transcripts/<uuid>/<uuid>.jsonl` | (a) SQLite `blobs` content-addressed DAG rooted at `latestRootBlobId` (reserved `blobEncryptionKey` field); (b) JSONL, **rewritten whole on resume**, **no tool_result records**, session id only in the file name | snapshot | Research |
| **devin** | `${XDG_DATA_HOME:-~/.local/share}/devin/cli/sessions.db` (WAL, global) | SQLite: `sessions` + `message_nodes` (a message forest — walk `parent_node_id` from `main_chain_id`) + `tool_call_state` (serialized ACP); export = ATIF v1.7, one whole JSON document | sqlite-export | Implemented: `internal/source/devin`, which finds the store at this path only ([limits](../specs/devin-source.md#the-store)). Traps: ATIF has no tool-result steps; a denied tool resolves with zero hook events, store-only |
| **amp** | Server-resident; `~/.local/share/amp/session.json` is a pointer only; `amp threads export` | v14-family whole JSON document, network read | network | Implemented: `internal/source/amp` |

The storage models are defined in [Session sources](../architecture/sources.md).
