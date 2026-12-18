# `window-overrides` — decisions this Matter made

This file records the calls that building the Matter `window-overrides`
forced. The Matter came from a backlog entry (2026-12-17). The owner
wanted a runtime say over two default windows that SURFACE fixed:

- V8 fixes retro's default day at yesterday. So a bare `clast retro
  --rollup` can never include today.
- V9/V10 give `clast wake`, `clast brief` and `clast doctor` no
  `--since`. So the owner had to set `since: -360d` in the config file to
  curate old sessions with `clast wake --auto`.

This Matter reverses both decisions in part. ADR-0014 and the shapes spec
record the change:
[engineering/decisions/0014-shape-document-verbs.md](../../engineering/decisions/0014-shape-document-verbs.md)
and [engineering/specs/shapes.md](../../engineering/specs/shapes.md).

## `retro.default_day` moves retro's default day

`clast retro` and `clast plumbing retro` take their default `<day>` from
the config key `retro.default_day`. The shipped value is `yesterday`, so
nothing changes until the owner sets the key.

- Accepted values: `today`, `yesterday`, `-Nd`.
- A `YYYY-MM-DD` date is refused, although `<day>` accepts one. A fixed
  date in a config file goes stale the day after it is written.
- `-Nw` is refused. `<day>` has no week form.
- yaml.v3 reads an unquoted date as a `time.Time`, not a string. The
  reader refuses it as the date that was written, not as a type error.
- A positional `<day>` always wins. The key is read only when no
  positional is given, so a bad value does not fail a run that names a
  day.
- `retro` reports a bad value as `validation.config` (exit 1).
  `plumbing retro` returns it as a plain error (exit 2), as it does for
  every config error today.
- The config merge is shallow (one top-level key at a time). A user
  `retro:` section without `default_day` replaces the shipped section,
  and the reader still gives `yesterday`.

`--since` and `--days` still widen the window back from `<day>`. To see
the last two weeks up to and including today, set `default_day: today`
and run `clast retro --days 14 --rollup`.

`clast analyze` keeps its own default (today, `--since -6d`). It does not
read the key. The divergence that `docs/analyze-verb/decisions.md`
records still holds for the shipped values.

## `--since` on `wake`, `brief` and `doctor`

The three verbs take `--since <-Nd|-Nw|all>`, the same grammar as
`plumbing wake`, `plumbing brief` and `sessions`. When the flag is not
given, the `since` config key (V31) sets the window, as before.

- `wake --since` sets the working set. Both `--auto` and interactive runs
  use it. The breadcrumbs that a draft reads stay at `yesterday`.
- `brief --since` limits only the recent curated entries. Today's
  breadcrumbs and sessions have no window. Its help text uses the
  `plumbing brief` wording for this reason, not the `plumbing wake`
  wording.
- `doctor --since` sets the window of only the unregistered-cwd check.
  No other doctor check reads a window.

A bad `--since` value is a plain error, so it exits 2 (usage), the same
as `plumbing wake --since bad`. A bad `since` config value keeps
`validation.config` in `wake` and `brief`. Doctor checks the flag after
its harness and registry checks, but before it writes any output.
