# Locators and day grammar

  `clones`, `breadcrumbs`). `show`, `whereami`, `stats`, `asset`,
  and the shape documents (V20) sit outside the rule but are all
  queries. Shape names (`wake`, `brief`, `retro`) are reserved
  inside the namespace for the shape's deterministic document and
  nothing else.
- **V4 — the session locator is the directory name,
  prefix-matched, refuse-over-guess.** Every verb that addresses
  one session takes the full `<harness>-<native-id>` directory name
  (M11) or any unique prefix (`claude-8f3a` typically suffices).
  Zero matches → `not-found.session`. Two or more →
  `validation.ambiguous-locator` naming the candidates — never a
  guess (M16 posture; code copied verbatim from wip, SOURCES §6).
- **V5 — the project locator is the slug; days share one
  grammar.** Project-scoped flags take the slug (unique by
  construction — it is the directory name under `projects/`).
  Day-valued arguments accept `YYYY-MM-DD`, `today`, `yesterday`,
  or `-Nd`; duration flags accept `-Nd`/`-Nw`. Day-bucket
  attribution always applies `day_cutoff` at read time (M8).
