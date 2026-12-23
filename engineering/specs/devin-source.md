# The devin source

**Status**: implemented

## Overview

`internal/source/devin` captures Devin CLI sessions from Devin's global
SQLite store. The store is Devin's: this source never creates, migrates or
writes it, and never runs the Devin executable. The capture artifact is a
deterministic rows-as-JSON export of one session, stored as
`transcript.json` with format `devin-export-v1`.

- **Qualified store:** refinery schema 17 under CLI 3000.11.3 (inspected
  read-only on 2026-10-11). Earlier pins were schema 16 / 3000.4.25 and
  3000.6.x.
- **Schema floor:** v16. The required columns include `sessions.hidden`
  (v15) and `sessions.metadata` (v16). The `schema16` fixture is the
  floor.
- **Fixtures:** `internal/source/devin/testdata/`, with a provenance
  manifest.

## The store

The store path and its overrides are in the
[harness storage map](../reference/harness-storage.md). clast reads
`XDG_DATA_HOME`, else `~/.local/share`, and nothing else. This is a named
limit: a store that Devin's own `--config` moved, or the Windows store in
`%APPDATA%\devin\cli\`, is not found. clast has no user-facing path
option. A test path override is a code seam only.

- `sessions.id` is a human slug (`confirmed-soprano`), not a uuid. The
  no-uuid rule of [ADR-0006](../decisions/0006-session-identity.md)
  matters here.
- `working_directory` is the correlation column. `created_at` and
  `last_activity_at` are unix **seconds**. `main_chain_id` is a
  `message_nodes.node_id` of the same session (0 violations in 85 live
  sessions). It is **not** `MAX(node_id)` (3 live counterexamples).
- `message_nodes` is a per-session **forest**. The `node_id` space starts
  at 0 for each session, with `UNIQUE(session_id,node_id)`, and a NULL
  `parent_node_id` is a root. 4–137 roots were seen per session.
  `chat_message` is native JSON. `message_id` is the stable identity;
  `node_id` is only a position. Context-rebuild copies give duplicated
  `(session, message_id)` pairs (13,690 seen), always as siblings: no
  ancestor-descendant pairs and no duplicates on one active chain,
  verified live.
- `tool_call_state(session_id, tool_call_id)` holds serialized ACP
  `ToolCall` and `ToolCallUpdate` records: the verdict evidence
  (`_meta["cognition.ai/rejected"|"canceled"]`, `status`,
  `inferenceToolName`). `tool_call_id` formats vary by era and collide
  across sessions (`exec_0` in 16 live sessions). Session-scoped keys are
  the only safe keys.
- `subagent_heads` (schema 17) tracks the heads of in-flight subagent
  chains. Subagent conversations are separate chains **inside the same
  forest**, linked by `subagent/agent_id` and `subagent/chain_node_id`
  metadata.
- `prompt_history` is input-line history (`is_shell` marks `!` lines).
  `rendered_commits` and `app_state` are UI and global state. Session
  metadata, `cogs_json`, `hidden` and `workspace_dirs` ride verbatim in
  the sessions row.

## One read transaction is the snapshot

The driver is `modernc.org/sqlite` v1.34.5, pure Go, so the static binary
holds and `CGO_ENABLED=0` builds are not affected. The store opens as
`file:<path>?mode=ro`:

- `mode=ro` can never create a missing database, and it reads through the
  WAL. A read transaction sees a consistent snapshot, committed `-wal`
  frames included.
- `immutable=1` is banned on the live store (the WAL moved 133 MB during
  inspection).
- An absent `-shm` with a live `-wal` (a post-crash state) fails to open:
  the store is unreadable. This is a named limit.

Each `Capture` runs `BeginTx(ctx, ReadOnly)` and reads the sessions row,
`message_nodes`, `tool_call_state` and the optional tables inside it. One
snapshot keeps the row, the forest and the tool state consistent with
each other. `busy_timeout` is 2000 ms for the rare reader lock. Every
query takes `ctx`, and handles roll back and close. The export pass
streams through an `io.Pipe`: one row in flight, no whole-document buffer.
The chain analysis runs before it and does load every `chat_message` of
the session at once.

**Schema gate.** The required shape is the v16+ column set: the core
sessions columns, `message_nodes`, `tool_call_state` and `prompt_history`.
A missing required table or column is an **incompatible store**: a
disclosed `SourceFailure` on a sweep (exit 0), and
`capture.source-unavailable` on an explicit `--harness devin` (exit 1).
`subagent_heads` is optional (schema 17 and later); when it is absent, the
export has an empty section. A per-session anomaly (a vanished row, a
malformed `chat_message`, a broken chain) is an item `Diagnostic`, never a
source failure.

## The artifact is the whole forest, the conversation is one chain

`devin-export-v1` is one deterministic JSON document:

1. a header `{format, store_schema_version, session_id}`
2. `session`: the full row
3. `message_nodes`, ordered by `node_id`
4. `tool_call_state`, ordered by `tool_call_id`
5. `prompt_history`, ordered by `timestamp`, `content`, `is_shell`
6. `subagent_heads`, ordered by `agent_id`

Columns stay verbatim. TEXT stays a JSON string, so native JSON text
(`chat_message`, `metadata`, `cogs_json`, the ACP payloads) is
byte-preserved, and malformed content can never fail the export. INTEGER
stays a number, and NULL stays null. Two columns are left out on purpose,
because they only record insertion order: `message_nodes.row_id` and
`prompt_history.id`. The document adds no capture time and no store path
of its own; the times and the `working_directory` in it are the store's
own columns. So the same store content gives a byte-identical export under
any insertion order.

The active chain is derived, never scanned: walk `main_chain_id` →
`parent_node_id` to the NULL root, then reverse it for display.

- A missing parent keeps the walked prefix and flags `Incomplete`. A
  repeated `node_id` breaks the walk with the same flag.
- Readers pair `assistant.tool_calls[]` with `role:"tool"` nodes by
  `tool_call_id`. `tool_call_update_json.status` is the authoritative
  verdict. `inferenceToolName` names a result that has no call. `rawInput`
  is parsed but not used.
- A `tool_call_state` update row that no on-chain tool node consumed still
  counts. When its call is on the chain, it fills that call's result.
  Otherwise the structured reader emits an orphan result,
  `tool-result:<id>`. So an update row from an abandoned branch does show
  in `analyze`. It never shows in `show --transcript`, which renders no
  tool results.
- `user` counts only messages with `is_user_input` truthy: auto-"continue"
  and compaction payloads are not human turns. `assistant` counts every
  on-chain assistant message, `cache_keepalive` included. `Substantive`
  means at least one assistant message.

## Freshness is the fingerprint, recomputed

`Transcript.Lines` is the exported `message_nodes` count.
`Transcript.SHA256` covers exactly the evidence whose change makes the
committed artifact a wrong description of the session:

- `sessions.main_chain_id`: which chain **is** the conversation. A head
  move over identical rows (a rewind, a branch switch, a legitimate
  shortening) is a different conversation.
- `sessions.working_directory`: the correlation evidence that the
  artifact pins.
- every `message_nodes` row and every `tool_call_state` row of the
  session, marshaled exactly as the export emits them.

Excluded on purpose: the title, `hidden`, `cogs_json`, the model,
`agent_mode`, `sessions.metadata`, the activity timestamps,
`prompt_history` and `subagent_heads`. Bookkeeping churn must never mark
a curated transcript stale. The same tag-prefixed projection is hashed at
capture over the streamed export and recomputed at recapture. So the
verdict is the artifact's own evidence, reproducible offline from
`transcript.json` alone.

`Unchanged` implements the optional seam. It is required here, because a
`dbPath#id` address can never use the file-tail default. Inside one
read-only transaction:

1. a missing session row → changed
2. a `message_nodes` count ≠ `prior.Transcript.Lines` → changed (a cheap
   early-out that the hash implies)
3. a recomputed sha256 = `prior.Transcript.SHA256` → unchanged
4. anything else → changed

No timestamp, count, mtime or node-id shortcut is claimed: each can prove
that a change happened, and none can prove that one did not.

`Supersedes` is **not** implemented. The one-transaction snapshot cannot
produce a torn export, a legitimate chain shortening must succeed
(rewinds are real), and every known failure mode lands upstream as an
error or a diagnostic.

Hidden sessions are enumerated and captured: `hidden` is UI filtering in
`devin list`, not deletion. A session removed with `/rm-session` during a
sweep is an item diagnostic, and the committed journal record stands: no
path deletes local history. Orphan `transcripts/<id>.json` ATIF files are
ignored, because evidence showed they can be stale or sessionless. The
database is the only capture source.

## Tests

- The fixtures (`internal/source/devin/testdata/stores/*.sql`, one
  statement per line) replay into temporary databases: `basic`,
  `edge-cases` (shared ids, hidden, empty, interrupted),
  `branched-shortened`, `schema16` (the floor) and `incompatible`. The
  concurrent-WAL and mutation scenarios build on them in temporary
  databases.
- Ordinary tests never touch sibling repositories or personal stores.
  The fixture tree is self-contained
  ([ADR-0007](../decisions/0007-port-and-diverge.md)), and it holds no
  personal session data.

## Limits

- Subagent conversations are chains inside the session forest, and they
  land in the export (the `subagent_heads` section and the forest rows).
  The structured reader does not walk them per subagent yet:
  `ListSubagents` returns nothing by design. The evidence is kept;
  per-subagent rendering is a documented gap.
- `prompt_history` and `subagent_heads` ride the artifact but are outside
  the fingerprint, so a change to them alone never stales a transcript.
  If a later consumer needs prompt-history freshness, the projection is
  the seam to extend.
- A post-crash store with a live `-wal` but no `-shm` fails to open
  read-only. It is a disclosed source failure, not data loss.
- The artifact and `session.json` are not one commit. The crash window
  (the artifact landed, the record is missing) converges on the next
  sweep through the missing-`session.json` diagnostic of `journal.Walk`,
  never silently.
- `Unchanged` pays one full conversation read for each offered session.
  A no-op sweep over 85 live sessions measured about 3.6s. Correctness
  won over an activity-time shortcut. If scale needs it, a cache of
  positive proof can be added without weakening the verdict. SQLite's
  `PRAGMA data_version` does not work at session scope, so it would need
  per-table change tracking.
