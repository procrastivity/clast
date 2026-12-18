# ADR-0007: Port and diverge from prior art

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

clast needs session readers for many harnesses and a project registry.
The owner already has prior art for both: session readers (duo's
provider and correlator split, and the transcript-tail adapters) and
wip's registry model. A survey of public libraries (2026-09-11) found no
importable library for on-disk session reading.

These are the public projects that the survey looked at, as of
2026-09-11:

| Project | What it is | Why clast cannot import it |
|---|---|---|
| [kenn-io/agentsview](https://github.com/kenn-io/agentsview) | Local Go binary with a Svelte UI. It syncs sessions from 40+ agents into SQLite/FTS5, with token and cost analytics. MIT. | Its parsers live in `internal/parser/` (a provider pattern: `<agent>.go` and `<agent>_provider.go` per agent, `testdata/` fixtures, a capabilities system). It has no public package. Its normalized model is visible only through its REST API. |
| [vshulcz/deja-vu](https://github.com/vshulcz/deja-vu) | Local Go binary, MIT. It parses about 25 harness stores **in place** into `model.Session{Harness, ID, Project, Path, Started, Updated, Messages}`, with semantic roles (`user`, `assistant`, `tool-output`, `files`, `command`, `edit`). | Its parsers are in `internal/sources` (a uniform `Load<H>()` / `Parse<H>File` / `...FromOffset` shape), also internal-only. Its docs hold a full [per-agent storage table](https://vshulcz.github.io/deja-vu/guide/where-sessions-are-stored.html), a useful cross-check for the [harness storage map](../reference/harness-storage.md). |
| claude-agent-sdk-go and similar | Driver SDKs. They *run* Claude Code as a subprocess. | They do not read on-disk history. |
| claude-code-analytics (Python/Rust), simonw/claude-code-transcripts, claude-devtools (TS) | Claude-only transcript tools. | Wrong language, and Claude-only. |
| wesm/archived-agent-session-viewer | The original viewer. | Archived, and replaced by agentsview. |
| agentview/agentview (no "s") | A CMS-like backend for conversational agents. | Not related to on-disk session reading. |

Both MIT codebases can legally be forked. Neither is worth a vendored
copy: their parsers are coupled to their own data models, and the
owner's own prior art is closer to what clast needs. They stay as prior
art to consult: agentsview for the breadth of agent coverage, and
deja-vu for its storage table and its append-only offset-parsing
pattern.

## Decision

clast ports and diverges from the owner's own prior art (duo, its
transcript-tail adapters, and wip). clast reads that code and copies
its shape and code in. It never links against it, and it uses no shared
module. clast ports the shape of duo's provider and correlator split and
of the transcript-tail adapters, then diverges.

## Consequences

### Positive

- clast owns its data model. No foreign model constrains it.

### Negative

- Copies drift apart from their origin, and a fix in one copy does not
  reach the others.

---

## Notes

- Rejected: vendor the `internal/` parsers of agentsview or deja-vu (both
  MIT). That couples clast to a foreign data model, for less than the
  owner's own adapters already give (C1.5).
- Related to [ADR-0008](0008-identity-key-and-name.md), which ports wip's
  registry model.

## Amendments

### 2026-12-17 - Remote keys and git discovery come from a shared module

Five tools carried copies of wip's remote-key and git-discovery code, and
the copies drifted apart. clast now imports the shared module
`github.com/procrastivity/remotekey` (v0.0.1) for remote keys
(`remotekey.Normalize`, `Rekey`, `CompareAdoption`) and git discovery
(`remotekey/gitrepo`). The module replaced clast's own copies
(`registry.NormalizeRemote` and its git discovery). The rule "no shared
module" no longer holds for this code. Session readers still port and
diverge. See [remotekey usage](../implementation/remotekey-usage.md).
