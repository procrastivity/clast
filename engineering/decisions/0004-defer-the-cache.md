# Defer the cache, and keep every query fact in JSON

| # | Decision |
|---|---|
| S2 | Files as truth; a derived cache is allowed (deferred per M9). |

- **M9 — the cache is deferred, with a constraint.** v1 answers every
  query by walking `sessions/` and parsing the small JSON documents;
  for the realistic corpus (thousands of sessions) a Go tree walk is
  interactive-fast, and transcripts are only opened by verbs that show
  turns. The constraint carried (per S2): nothing in the truth layer
  may assume it is the only reader — every fact a query needs must be
  in `session.json`/`curation.json`, never derived by re-reading the
  transcript, so a later SQLite index (modernc, per C1.1) at
  `$XDG_CACHE_HOME/clast/index.db` can be built from the JSON documents
  alone and thrown away at will.
  *Alternative:* ship the index in v1. Rejected until a walk is
  measurably slow; a cache that ships before its truth layer settles
  calcifies the schema.
