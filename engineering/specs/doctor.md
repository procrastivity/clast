# Doctor

- **V28 — D6 stands: one `doctor`, top level, report-only in
  v1.** One flat `{code, message}` list (C4.7) covering install
  drift (C4.5–C4.6 for the skills projection and the settings.json
  splice), journal checks (missing or torn `session.json`,
  `entry.md` without `curation.json`, unknown files in a session
  dir, `*.sync-conflict*` patterns per MODEL §5), and
  projects-file checks (a registered clone whose common-dir is gone
  — the finding names the tier-2 relink as the future fix and
  `init` as the present one). Exhaustive, no severity levels;
  advisory codes never fail the run. Exit:
  `doctor.findings-present` (C2.5), findings on stdout. **`--fix`
  does not exist in v1**: M4 deleted its one real job, and no
  remaining finding has a safe mechanical repair.
