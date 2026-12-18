# The journal store

| # | Decision |
|---|---|
| S6 | Registry home is split: shared `projects/<slug>/project.json` + per-machine `clones.<machine>.json` in the synced journal. |

```
$XDG_DATA_HOME/clast/journal/          # default ~/.local/share/clast/journal
├── journal.json                       # store marker: {"schema_version": 1, "created_at": …}
├── sessions/
│   └── YYYY-MM-DD/                    # shard: local calendar date of session start (M8)
│       └── <harness>-<native-id>/     # e.g. claude-8f3a…; identity is the pair (M11)
│           ├── session.json           # capture-owned facts (M5, M6)
│           ├── transcript.jsonl       # capture-owned copy, harness-native (M13)
│           ├── curation.json          # curation-owned state; ABSENT means `captured`
│           └── entry.md               # the curated entry; present iff curated
├── projects/
│   └── <slug>/
│       ├── project.json               # shared: id, slug, remote (S6, M15)
│       └── clones.<machine>.json      # per-machine: clones + labels (S6, M5)
└── breadcrumbs/
    └── YYYY-MM-DD.<machine>.jsonl     # one appender per file (M5)
```

The derived cache, when it exists, lives in `$XDG_CACHE_HOME/clast/`
(§6) — outside the journal, so a synced journal never carries cache.

All JSON documents are single objects written whole via
temp-file-and-rename (atomic); all carry `"schema_version": 1`. JSONL
is reserved for genuinely line-appended data (breadcrumbs) and for
transcript copies whose harness writes JSONL (M13; the copy is always
harness-native, whatever that is).

- **M8 — directory and file dates are sharding, not semantics.** The
  `sessions/YYYY-MM-DD/` shard is the local calendar date of the
  session's start, chosen once at capture and never recomputed. Every
  day-bucket query derives from `started_at` (or a crumb's `at`) plus
  the *current* `day_cutoff` config. Changing `day_cutoff` never
  requires rewriting the tree, and no directory name is load-bearing.
