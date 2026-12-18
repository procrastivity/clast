# One binary, and a plumbing namespace for the audience boundary

- **V1 — two axes, two mechanisms.** The surface carries two
  orthogonal distinctions, and each gets its own mechanism:
  - **Audience** — *porcelain* (the public user API: what a human
    types, what bare `--help` shows) vs *plumbing* (the
    deterministic substrate skills and scripts call). Carried by the
    **command tree**: porcelain is top-level, plumbing lives under
    the `plumbing` namespace (V2).
  - **Determinism** — the C3.2 kind annotation (`plumbing` / `llm`),
    machine-visible in `manifest --json`. Carried per verb,
    unchanged.
  The axes cross in both directions: every `llm`-kind verb is
  porcelain, but porcelain also contains deterministic verbs
  (`init`, `breadcrumb`, `doctor`, the install family). No
  `control-plane` verb exists. *Amendment (2026-09-14, owner
  call):* a verb may register in both trees when both audiences
  need it. Three questions decide placement: does a human type it
  unprompted; does a skill or script call it for its own
  operation; and, when both are yes, is the deliverable the same
  for both audiences. Same deliverable → an *alias pair*: one
  implementation, one constructor registered twice, identical
  flags, output, schema, and kind, with a golden test pinning
  sameness. Different deliverable → a *split pair*, the V6/V12
  shape `wake`/`brief`/`retro` already ship: top level is the
  finished form, the plumbing member the deterministic substrate
  it could be built on. One concept per shared name; V3 still
  names the plumbing member; V32 stays untouched — a pair's
  plumbing member keeps it projectable, and top-level-only verbs
  stay unprojected on purpose. Alias pairs raise one open
  manifest question (`alias-of`, a C3 conversation with the
  contract) to settle at build time. This framing supersedes draft 1's V1
  ("deterministic verbs / LLM verbs" as the doc words): *porcelain*
  returns as a design word, and *plumbing* returns as a user-facing
  word in exactly one place — the namespace label, read at the
  moment the user crosses into internals.
- **V2 — one binary, and the `plumbing` namespace is the audience
  boundary.** `clast` is the only binary (D1 stands: no second
  binary, no alias). Bare `clast --help` lists only the porcelain
  set (§2). Everything else is invoked as `clast plumbing <verb>`
  and listed only by `clast plumbing --help` (bare `clast plumbing`
  prints that help, exit 0). Consequences, each load-bearing:
  - **Footguns, both directions.** A human never sees the substrate
    unless they go looking; a skill instructed to use
    `clast plumbing …` can never stumble into an `llm` verb that
    wants an API key.
  - **Shape names reuse across the boundary** (V20): `clast retro`
    is the shape; `clast plumbing retro` is its deterministic
    document. Draft 1's `retro-data`/`collect` naming problem
    dissolves — it only ever existed because the flat surface made
    the good name collide with itself.
  - The pattern is clast-local for now; the contract ratifies it
    later if it proves out (the lineage doc's §6, owner decision
    2026-09-11: clast proves, contract ratifies).
  *Alternative:* two binaries (`clast` + `clast-plumbing`, the bash
  architecture). Rejected: amends D1 and strains C1.2/C3.1/C4.1
  (two stamps, two versions, manifest ownership), for a wall barely
  taller than the namespace. A `clast-plumbing` symlink variant is
  held in reserve, not shipped.
- **V3 — naming inside the namespace: flat; singular acts, plural
  queries.** No noun groups. A **singular** plumbing verb performs
  an action (`capture`, `curate`, `dismiss`, `undismiss`); a
  **plural** one is a read-only query (`sessions`, `projects`,
