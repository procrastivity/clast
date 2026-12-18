# The tree is the log

- **M4 — the tree is the log.** There is no manifest. "What has been
  captured" is answered by the `sessions/` tree; every query walks it
  (or the cache derived from it). This deletes the C3.5 name collision,
  the append/dedupe machinery, and the `doctor --fix` rebuild logic in
  one move — there is no central file to corrupt.
  *Alternative:* keep an append-only event log beside the tree for
  cheap "what changed since" queries. Rejected for v1: it reintroduces
  a second source of truth; if incremental queries ever matter, that is
  what the cache is for.
