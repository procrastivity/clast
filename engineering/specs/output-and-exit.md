# Output and exit codes

- **V34 — the closed table, one sanctioned findings verb.** Exit
  codes are C2.4's five, nothing added. `doctor` is the only
  `<verb>.findings-present` user (C2.5). Every error is
  `clasterr.Error{Code, Message}` through one `Render`. Codes this
  document commits to (the build may add within the prefixes):
  `not-found.session`, `not-found.asset`,
  `validation.ambiguous-locator`, `validation.unknown-harness`,
  `validation.unknown-transcript-format`, `validation.curated`,
  `validation.not-dismissed`, `validation.label-collision`,
  `refusal.unknown-clone`, and the C4.6 install refusals. wip
  spellings are copied verbatim where the concept is ported
  (SOURCES §6).
  *Amendment (2026-09-12, llm-verbs):* verb-scoped prefixes
  (`<verb>.<failure>`, e.g. `brief.llm-request-failed`) are
  sanctioned for failures specific to one verb's own operation,
  following the `doctor.findings-present` shape C2.5 already
  establishes. They map to the plain-failure exit category; the
  five C2.4 exit codes stay closed.
  *Amendment (2026-10-08, source-capture-policy BDS-261):* the
  committed codes gain `capture.source-unavailable` — the
  explicit-request failure (`capture --harness <name>` on absent or
  failed storage), exit 1, the message naming the source and the
  probed root. A sweep that loses a source deliberately carries no
  code: it discloses through stderr diagnostics and the additive
  `unavailable` field (V35) while exiting 0 — owner call, a degraded
  sweep is not a failed run, so the proposed `capture.incomplete`
  exit-1 code is rejected, not added. Capture's fatal journal-write
  and store errors are classified `internal.*` (exit 4, P5) — scoped
  to this verb; other verbs sharing the raw-error gap are untouched
  here.
- **V35 — `--json` everywhere; schemas only where consumed.**
  Every verb honors `--json` (C2.3). `OutputSchema` (C3.7) is
  filled for payloads a skill or flow parses: `sessions`, `show`,
  `whereami`, `asset`, the three shape documents (`plumbing
  wake`/`brief`/`retro` — every flow's step 1), `doctor`, and
  `manifest`. `capture`, `stats`, and the registry queries emit
  stable-shaped JSON with schemas unfilled until a consumer exists
  (C3.7: never speculatively).
  *Amendment (2026-10-08, source-capture-policy BDS-261):* capture's
  payload gains one additive field —
  `"unavailable": [{"source": "<name>", "error": "<diagnostic>"}]` —
  present only when a sweep met source-level failures; a clean sweep
  emits exactly the pre-amendment payload. Additive only, schema
  still unfilled until a consumer exists.
