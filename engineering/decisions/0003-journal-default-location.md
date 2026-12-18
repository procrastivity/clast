# The journal has its own default location

- **M6 — a new default location, and the old journal is never
  touched.** `~/.claude/journal` belongs to the bash tool until cutover
  removes that tool; the Go tool defaults to
  `$XDG_DATA_HOME/clast/journal` and treats `journal_dir` as config for
  users who want a synced path (`~/Sync/clast/journal`). Two tools,
  two stores, zero mixed-writer risk during the transition — this is
  what makes the fresh start (S1) safe.
  *Alternative:* keep `~/.claude/journal` and rely on the schema marker
  to keep the tools apart. Rejected: the old tool predates the marker
  and would scan the new tree as garbage.
