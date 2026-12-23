# Locators and day grammar

**Date**: 2026-12-17

**Status**: implemented

---

## Overview

Verbs address sessions, projects and days with one shared grammar. Every
resolution follows [refuse over guess](../decisions/0009-refuse-over-guess.md):
an ambiguous or unknown locator is an error that names the candidates or
the input, never a guess. A filter flag is not a locator: see `--project`
below.

---

## Session locator

Every verb that addresses one session takes the full
`<harness>-<native-id>` directory name
([ADR-0006](../decisions/0006-session-identity.md)) or any unique prefix of
it. `claude-8f3a` usually suffices.

| Input | Result |
|---|---|
| An exact directory name | That session. An exact match always wins, even when it is also a prefix of a longer name. |
| A prefix that matches one session | That session. |
| A prefix that matches no session | `not-found.session` |
| A prefix that matches two or more sessions | `validation.ambiguous-locator`, naming every candidate |
| An empty string | `validation.empty-locator` |

---

## Project locator

Project-scoped flags, such as `--project` on `plumbing sessions` and
`plumbing breadcrumbs`, take the slug. The slug is unique by
construction, because it is the directory name under `projects/`. The flag
is a filter: an unknown slug gives an empty result and exit 0.

The `<project>` positional of `brief` and `clones` matches a registered
project by id or by slug. A value that matches none is
`validation.unknown-locator`.

---

## Clone locator

`relink <clone>` takes a clone id or a clone label. No match is
`validation.unknown-locator`. Several matches are
`refusal.ambiguous-locator` (exit 3), naming every candidate. Which clones
can match is in [The project registry](registry.md#label-adopt-and-relink).

---

## Day and duration grammar

Day-valued arguments, such as `<day>` and `--day`, accept:

- `YYYY-MM-DD`
- `today`
- `yesterday`
- `-Nd`: N days before today

Duration flags, such as `--since`, accept `-Nd` or `-Nw`. A week is
exactly 7 days. A verb that also accepts `all` says so in its help.

`today` and `yesterday` resolve through `day_cutoff`, the same as any
timestamp. With a `04:00` cutoff, `today` at 02:30 is the previous
calendar date. Every day-bucket attribution applies the current
`day_cutoff` at read time ([journal store](../architecture/journal-store.md)).

Malformed input is an error that names the input verbatim. The parsers
accept no partial input: `--3d`, `-3.5d` and `-3x` are all refused.
