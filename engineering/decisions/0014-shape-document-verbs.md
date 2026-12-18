# Every shape has a same-named plumbing document verb

- **V8 — every shape has a same-named plumbing document verb.**
  `clast plumbing <shape>` emits the shape's deterministic core —
  the document its flow starts from:
  - `plumbing wake` — the working set: sessions in state `captured`
    plus stale curated ones (M7), within the `since` window, ordered
    project-grouped then chronological (the order the old skill
    wanted and the old porcelain lacked).
    *Amendment (2026-09-12, llm-verbs):* the `--json` payload also
    carries the merged `wake.auto_min_chars` value. The wake flow's
    auto section reads its threshold from that field, because the
    skill form has no other route to merged config (`plumbing asset
    config.default.yaml` serves only the shipped default) and V7
    requires the threshold comparison to be reachable through
    plumbing. Chosen over a general config-reading verb: one known
    consumer, no new surface (V25's no-speculative-surface posture).
  - `plumbing brief [<project>]` — the gathered material: recent
    curated entries grouped by workspace (label, falling back to
    branch), current workspace hoisted first, capped 3 per group / 8
    total, plus today's breadcrumbs and today's sessions;
    `empty: true` when all three are empty.
  - `plumbing retro [<day>]` — the day→project document: per
    project, the day's sessions with state and titles, entries, and
    breadcrumbs (default day: yesterday; `--since <dur>` widens to a
    window).
  Human output is a readable markdown document; `--json` is the
  structure. Step 1 of every flow asset is
  `clast plumbing <shape> --json`. This is where D7's *substance*
  lands: the llm/deterministic split survives, and the namespace
  gives both halves the same name.
  *Alternative:* only retro gets a document verb; wake and brief
  compose from `sessions`/`show` in the flow. Rejected: brief's
  grouping-and-caps was precisely the deterministic logic that
  drifted out of the old skill, and wake's ordering divergence was
  the same failure smaller — assembly logic goes below the line.
