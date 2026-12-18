# A shape is one flow with two delivery forms

- **V6 — a shape is one flow with two delivery forms.** A shape
  (`wake`, `brief`, `retro`) is a named workflow defined **once**,
  in a flow asset — `assets/flows/<shape>.md`: numbered steps,
  plumbing calls, prompt references, decision points, and a marked
  set of form-specific presentation details that are outside the
  parity promise. The two forms:
  - **Verb form** — the top-level `llm` verb: Go implements the
    flow, citing its steps in comments (C7.4), and talks to the
    endpoint (V12).
  - **Skill form** — the projected skill: thin harness judgment
    prose whose core instruction is *read
    `clast plumbing asset flows/<shape>.md` and follow it*; the
    agent is the LLM and drives the plumbing directly.
  The flow rides the M18 chain, so it is user-overridable and every
  edit applies to both forms immediately, with no re-install. All
  three shapes have both forms — **retro's skill exists by
  construction**, closing the gap the old tool shipped. This
  resolves old intake Q1 (keep both) structurally rather than by
  discipline.
  *Alternative:* render the flow into SKILL.md at install
  (self-contained offline, but overrides apply only on re-install —
  the trade M18 already rejected for prompts). Rejected for the
  same reason it was rejected there.
- **V7 — the push-down rule.** Every deterministic step a shape
  needs must be reachable through plumbing. A shape's verb form may
  hold private *state* (retro's summary cache) but never private
  *logic* the skill form cannot reproduce. Dispositions for every
  porcelain-only item the old-tool audit found (lineage doc §5):
  | Old porcelain-only logic | Disposition |
  |---|---|
  | wake's slug from raw-transcript `ai-title` | Dead. Entries are `entry.md` inside the session directory (M-§3); no slug-bearing filename exists to derive. |
  | wake's 2000-char turn truncation | Plumbing flag: `show --transcript --max-turn-chars <n>` (V18); the flow names the value. |
  | wake's scan window (`-14d` vs skill's `-30d`) | One config key `since` (V31), the default of `sessions --since` — both forms inherit it by not passing the flag. |
  | wake's recorded-time header, retry menu, model timing | Verb-form presentation, marked non-normative in the flow. |
  | skill-only promotion flow | Flow-level, both forms: promoted items are `##` sections in the entry body (MODEL §4 entry.md). |
  | skill-only per-project ordering | Owned by `plumbing wake` (V20) — the working set's order is now a plumbing fact. |
  | brief's grouping, hoisting, 3/8 caps, no-`--limit` rationale | Owned by `plumbing brief` (V20). |
  | brief's empty-state short-circuit | `plumbing brief` emits `empty: true`; the flow says: when empty, report and stop — no LLM call, either form. |
  | retro's `-7d`-style default window | Owned by `plumbing retro` (default day = yesterday); the porcelain no longer overrides the substrate's default. |
  | retro's fingerprinted summary cache | Verb-form private state in `$XDG_CACHE_HOME/clast/` — explicitly outside the parity promise; the skill form summarizes fresh. |
