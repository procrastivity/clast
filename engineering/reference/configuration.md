# clast configuration

- **V31 — `config.default.yaml` carries five knobs; env carries
  one secret.**

  ```yaml
  journal_dir: ""            # empty = $XDG_DATA_HOME/clast/journal (M6)
  day_cutoff: "04:00"        # M8
  since: "-14d"              # the recent window: sessions default,
                             #   wake working set (V7/V17)
  capture:
    auto_dismiss_noop: true  # M3
  wake:
    auto_min_chars: 60
  llm:
    base_url: ""             # OpenAI-compatible endpoint (V12)
    model: ""
  ```

  User `config.yaml` merges key-by-key over it (C5.2). Env surface:
  `CLAST_LLM_API_KEY` only (D8); `CLAST_JOURNAL_DIR` exists solely
  as a C2.6 test seam, commented as such. The old `projects_dir`
  key is gone — projects live inside the journal (S6). The old
  `wake.since` is renamed to the top-level `since` because V7 made
  it the shared recent-window default, not a wake knob; the old
  `wake.autodismiss_noop` is rehomed to `capture.auto_dismiss_noop`
  (M3 moved the behavior; the key follows it).
  *Amendment (2026-10-08, source-capture-policy BDS-261 — owner call
  P3):* the `capture` section gains two knobs:

  ```yaml
  capture:
    auto_dismiss_noop: true  # M3
    exclude: []              # implemented source names bare sweeps skip
    amp:
      auto: false            # opt-in: sweep the amp (network) source
  ```

  `capture.exclude` is a list of implemented source names; an
  unimplemented entry is `validation.config` naming the value and the
  implemented set. `capture.<name>.auto` is the per-source opt-in
  that admits a network-transport source into automatic sweeps —
  default off, keyed by source name (only `amp` is network so far;
  the shipped file needn't list per-source keys since the default is
  enforced at read). Setting it for a local source is a harmless
  no-op — local exclusion is `capture.exclude`'s job. Both keys
  follow the per-key read-time-default pattern the top-level merge
  requires, so a user config carrying only `capture.exclude` must not
  lose the `auto_dismiss_noop` default. Unknown config keys stay
  silently ignored (P6); malformed values inside known keys are
  `validation.config` (exit 1) — unknown names count as malformed
  values here, per V30.
