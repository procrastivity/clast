# The journal store

## Overview

The journal is the whole durable store. It is a tree of plain files. The
default root is `$XDG_DATA_HOME/clast/journal`, which falls back to
`~/.local/share/clast/journal`. The `journal_dir` config key moves it
([ADR-0003](../decisions/0003-journal-default-location.md),
[configuration](../reference/configuration.md)).

## Layout

```
$XDG_DATA_HOME/clast/journal/          # default ~/.local/share/clast/journal
├── journal.json                       # store marker: {"schema_version": 1, "created_at": …}
├── sessions/
│   └── YYYY-MM-DD/                    # shard: local calendar date of session start
│       └── <harness>-<native-id>/     # e.g. claude-8f3a…; identity is the pair
│           ├── session.json           # capture-owned facts
│           ├── transcript.jsonl       # capture-owned copy, harness-native
│           ├── subagents/             # capture-owned subagent sidecars, when the harness has them
│           ├── curation.json          # curation-owned state; ABSENT means `captured`
│           └── entry.md               # the curated entry; present iff curated
├── projects/
│   └── <slug>/
│       ├── project.json               # shared: id, slug, remote
│       └── clones.<machine>.json      # per-machine: clones + labels
└── breadcrumbs/
    └── YYYY-MM-DD.<machine>.jsonl     # one appender per file
```

Two kinds of temporary names can also appear. Readers ignore both:

- `.capture-*` at the journal root: the staging folder of a capture in
  progress. A crash can leave one behind.
- `.tmp-*` beside a document: the temp file of an atomic write.

- A session directory is named `<harness>-<native-id>`
  ([ADR-0006](../decisions/0006-session-identity.md)).
- The transcript copy is harness-native
  ([Session sources](sources.md)). Its name is `transcript.jsonl` unless
  `session.json` records another name in `transcript.artifact`. The amp
  and devin sources store `transcript.json`
  ([Capture](../specs/capture.md)).
- `subagents/` holds the harness's subagent transcripts
  (`agent-<id>.jsonl`) and their `agent-<id>.meta.json` siblings, copied
  verbatim at capture. Only the claude source writes them today.
- The record formats are in [Capture](../specs/capture.md)
  (`session.json`), [Curation](../specs/curation.md) (`curation.json`,
  `entry.md`), [The project registry](../specs/registry.md)
  (`project.json`, `clones.<machine>.json`) and
  [Breadcrumbs](../specs/breadcrumbs.md).

## The registry home is split

The projects file lives inside the synced journal, split in two:

- `projects/<slug>/project.json` is shared by every machine.
- `clones.<machine>.json` holds one machine's clones and labels. Only that
  machine writes it ([ADR-0002](../decisions/0002-one-writer-per-file.md)).

## Record writes

All JSON documents are single objects written whole via
temp-file-and-rename (atomic). All carry `"schema_version": 1`. JSONL
is reserved for genuinely line-appended data (breadcrumbs) and for
transcript copies whose harness writes JSONL (the copy is always
harness-native, whatever that is).

## Dates are sharding, not semantics

The `sessions/YYYY-MM-DD/` shard is the local calendar date of the
session's start, chosen once at capture and never recomputed. Every
day-bucket query derives from `started_at` (or a crumb's `at`) plus
the *current* `day_cutoff` config. Changing `day_cutoff` never
requires rewriting the tree, and no query reads the date from a directory
name.

The names must still keep their shape. A reader skips, with a diagnostic:

- a shard that is not `YYYY-MM-DD`
- a session directory whose name does not match the harness and id in its
  `session.json`
- a project directory whose name does not match the slug in its
  `project.json`

## The cache lives outside the journal

Derived caches live in `$XDG_CACHE_HOME/clast/`, outside the journal, so
a synced journal never carries cache. Today that folder holds retro's
summary cache (`retro/`) and the amp source's scan checkpoint (`amp/`).
No query index exists ([ADR-0004](../decisions/0004-defer-the-cache.md)).
