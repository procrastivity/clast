# Breadcrumbs

- **V19 — `breadcrumbs` lists; the writer is porcelain.**
  `breadcrumbs` lists with `--day <day>` (default today),
  `--project <slug>`, `--global`, reading every
  `YYYY-MM-DD.*.jsonl` (M5). The write verb `breadcrumb` sits top
  level (V27) — a human jotting a note is public API; a skill may
  still call it there.

- **V27 — `breadcrumb <text>` is porcelain.** The one-line jot is
  a human's most frequent deliberate act in clast; it belongs on
  the short list. Project-scoped via cwd resolution; when cwd
  resolves to no registered clone and `--global` is absent, it
  refuses (`refusal.unknown-clone`, naming `--global` and `init` as
  the outs — refuse over guess, M16). `--global` writes
  `slug: null`.
  *Alternative:* keep the whole breadcrumb pair under plumbing.
  Rejected: a porcelain that cannot take a note pushes the human
  into the namespace for daily use, which defeats V2's point.

## `breadcrumbs/YYYY-MM-DD.<machine>.jsonl`

```json
{"at": "2026-09-11T10:22:00-05:00", "slug": "clast", "text": "check migration before deploy"}
{"at": "2026-09-11T14:02:00-05:00", "slug": null, "text": "bump the cache version"}
```

`slug: null` is a global crumb (the old `_global` file naming
disappears). The date in the filename is the local calendar date at
write time; day-bucket attribution happens at read time (M8).
