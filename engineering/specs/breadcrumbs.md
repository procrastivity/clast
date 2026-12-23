# Breadcrumbs

## Overview

A breadcrumb is a one-line in-flight note, project-scoped or global. The
writer, `breadcrumb`, is a top-level verb. The reader, `breadcrumbs`,
lives in the plumbing namespace
([ADR-0012](../decisions/0012-plumbing-namespace.md)).

## Behavior

### `breadcrumb <text>` writes a note

The one-line jot is a human's most frequent deliberate act in clast, so
it belongs on the short list of top-level verbs. A skill may still call
it there.

- It appends one line to today's breadcrumb file for this machine.
- It is project-scoped through the same cwd clone resolution that
  `clast init` uses.
- When the cwd resolves to no registered clone and `--global` is absent,
  it refuses (`refusal.unknown-clone`), naming `--global` and
  `clast init` as the two outs
  ([ADR-0009](../decisions/0009-refuse-over-guess.md)).
- Outside a git repository, without `--global`, it fails with a plain
  error (exit 2) that has no code.
- `--global` writes a global crumb (`slug: null`), whatever the cwd.

*Alternative:* keep the whole breadcrumb pair under plumbing. Rejected: a
porcelain that cannot take a note pushes the human into the namespace
for daily use, which defeats the namespace's point.

### `breadcrumbs` lists notes

`clast plumbing breadcrumbs` lists one day's crumbs across machines:

- `--day <day>` picks the day bucket (default `today`; the day grammar
  is in [Locators](locators.md)). It reads every machine's
  `YYYY-MM-DD.*.jsonl` files for that date and for the next one
  ([ADR-0002](../decisions/0002-one-writer-per-file.md)). A note written
  after midnight and before `day_cutoff` is in the next date's file but
  belongs to this day.
- `--project <slug>` lists only that project's crumbs.
- `--global` lists only global (`slug: null`) crumbs.
- With neither flag, it lists every crumb in the bucket. The two flags do
  not combine (exit 2).
- It skips a line that does not parse, and says nothing about it.

## Data Schema

### `breadcrumbs/YYYY-MM-DD.<machine>.jsonl`

```json
{"at": "2026-09-11T10:22:00-05:00", "slug": "clast", "text": "check migration before deploy"}
{"at": "2026-09-11T14:02:00-05:00", "slug": null, "text": "bump the cache version"}
```

`slug: null` is a global crumb. The date in the file name is the local
calendar date at write time. Day-bucket attribution happens at read time
([The journal store](../architecture/journal-store.md)).
