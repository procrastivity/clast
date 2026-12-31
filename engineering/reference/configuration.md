# clast configuration

**Date**: 2026-12-17

---

## Configuration Files

| File | Purpose | Location |
|---|---|---|
| `config.default.yaml` | The shipped defaults | `<prefix>/share/clast/assets/config.default.yaml`, else the copy embedded in the binary |
| `config.yaml` | The user override | `$XDG_CONFIG_HOME/clast/config.yaml` (`~/.config/clast/config.yaml` when `XDG_CONFIG_HOME` is unset) |

The two files have different names, so they are never mistaken for the
same file (C5.2). clast reads both and merges them: it does not shadow one
with the other.

**Precedence** (highest to lowest):

1. Command-line flags, where a verb has one (for example `--since`)
2. The user `config.yaml`
3. The shipped `config.default.yaml`

The config holds tool config only. A fact that two clones of one project
must agree on belongs in the journal, not here.

### The merge is shallow

The user file merges over the default one top-level key at a time. A user
`capture:` section replaces the whole shipped `capture:` section. So each
nested key also has a default that its reader applies at read time: a
user config that sets only `capture.exclude` keeps
`capture.auto_dismiss_noop: true`, and a user `retro:` section without
`default_day` still gives `yesterday`.

---

## Configuration Schema

### Top-Level Structure

This is the shipped `config.default.yaml`:

```yaml
journal_dir: ""            # empty = $XDG_DATA_HOME/clast/journal (M6)
day_cutoff: "04:00"        # M8
since: "-14d"              # the recent window: default for sessions,
                           #   wake, brief and doctor (V7/V17/V31);
                           #   --since <-Nd|-Nw|all> overrides it per run
capture:
  auto_dismiss_noop: true  # M3
  exclude: []              # implemented source names a bare sweep skips
                           #   (--harness <name> runs one regardless);
                           #   capture.<name>.auto: true opts a network
                           #   source into sweeps (default off)
  # amp:                   # example: uncomment to join the amp
  #   auto: true           #   (network) source to every bare sweep
wake:
  auto_min_chars: 60
retro:
  default_day: yesterday   # bare `retro` ends its window here:
                           #   today, yesterday, or -Nd
  forge: auto              # look up MR, PR and issue refs with gh and glab; off = never
  title_max_chars: 60      # a ref title up to this long is shown as it is
  label_max_chars: 70      # the LLM shortens a longer title to at most this
llm:
  base_url: ""             # OpenAI-compatible endpoint (V12)
  model: ""
  stream: true             # set false for endpoints that break on SSE
  # retries: 2             # extra attempts after a transient failure (timeout, reset, 429, 5xx)
  # first_byte_timeout: 30s  # wait this long for the response headers, then retry
```

---

## Top-level keys

| Option | Type | Default | Description |
|---|---|---|---|
| `journal_dir` | string | `""` | The journal root. Empty means `$XDG_DATA_HOME/clast/journal` (`~/.local/share/clast/journal`). It can be absolute or start with `~/`. See [ADR-0003](../decisions/0003-journal-default-location.md). |
| `day_cutoff` | string `HH:MM` | `"04:00"` | The time at which one work day ends and the next starts. Every day-bucket query applies it at read time ([journal store](../architecture/journal-store.md)). |
| `since` | string | `"-14d"` | The recent window: `-Nd`, `-Nw` or `all`. It is the default of `--since` on `plumbing sessions`, `plumbing wake`, `plumbing brief`, `wake`, `brief` and `doctor`. |

`since` is a top-level key, not a wake key, because the
[push-down rule](../decisions/0013-shapes-one-flow-two-forms.md) makes it
the shared recent-window default for every verb that uses a recent window.

---

## `capture`

How [capture](../specs/capture.md) behaves.

| Option | Type | Default | Description |
|---|---|---|---|
| `auto_dismiss_noop` | bool | `true` | Capture dismisses a session that is not substantive, with reason `auto:no-op` ([curation](../specs/curation.md)). |
| `exclude` | list of source names | `[]` | Implemented sources that a bare sweep skips. |
| `<name>.auto` | bool | `false` | Opt-in that lets a network-transport source join bare sweeps. Only `amp` is a network source. |

- `capture --harness <name>` runs a source even when `capture.exclude`
  names it. The flag authorizes that one invocation.
- An unimplemented name in `capture.exclude` or `capture.<name>.auto` is
  `validation.config`, naming the value and the implemented set.
- `capture.<name>.auto` on a local source does nothing. To skip a local
  source, use `capture.exclude`.
- The shipped file does not list per-source keys, because the reader
  applies the `false` default.

**Example**:

```yaml
capture:
  auto_dismiss_noop: true
  exclude: []
  amp:
    auto: true
```

---

## `wake`

| Option | Type | Default | Description |
|---|---|---|---|
| `auto_min_chars` | int | `60` | In `wake --auto`, a draft with fewer characters is skipped: not written and not dismissed. `plumbing wake --json` carries the merged value as `auto_min_chars`. |

---

## `retro`

| Option | Type | Default | Description |
|---|---|---|---|
| `default_day` | string | `yesterday` | The `<day>` that `retro` and `plumbing retro` use when no positional is given: `today`, `yesterday` or `-Nd`. |
| `forge` | string | `auto` | `auto` lets `retro` look up MR, PR and issue refs with `glab` and `gh`. `off` makes no lookup ([ADR-0019](../decisions/0019-retro-reads-forge-titles.md)). |
| `title_max_chars` | integer | `60` | A title of this many characters or fewer stands on the page as it is, without its draft mark, ticket number and tags. `0` shortens every title. |
| `label_max_chars` | integer | `70` | The longest label that `retro` accepts from the LLM for a longer title. The least value is `30`. |

- A `YYYY-MM-DD` date is refused, because a fixed date in a config file
  is stale the day after it is written. `-Nw` is refused, because
  `<day>` has no week form.
- yaml.v3 reads an unquoted date as a time, not a string. The reader
  refuses it and names the date that was written.
- A positional `<day>` always wins. The key is read only when no
  positional is given, so a bad value does not fail a run that names a
  day.
- `retro` reports a bad value as `validation.config` (exit 1).
  `plumbing retro` returns it as a plain error (exit 2).
- Only `auto` and `off` are accepted for `forge`. `retro` reports any
  other value as `validation.config` (exit 1). `plumbing retro` does not
  read the key, because it never looks refs up.
- The title of an MR or PR that stands under its issue always goes to the
  LLM, whatever its length, so that it does not repeat the issue's title.
- `retro` reports a bad `title_max_chars` or `label_max_chars` as
  `validation.config` (exit 1).
- `--since` and `--days` widen the window back from `<day>`. To see the
  last two weeks up to and including today, set `default_day: today` and
  run `clast retro --days 14 --rollup`.
- `clast analyze` does not read this key. Its default window is today
  with `--since -6d`.

---

## `llm`

The OpenAI-compatible endpoint that the `llm` verbs call
([ADR-0015](../decisions/0015-one-openai-compatible-endpoint.md)).

| Option | Type | Default | Description |
|---|---|---|---|
| `base_url` | string | `""` | The endpoint base URL. Required by a run that calls the LLM. |
| `model` | string | `""` | The model name. Required by a run that calls the LLM. |
| `stream` | bool | `true` | Send `"stream": true` and read SSE. Set `false` for an endpoint that breaks on SSE. |
| `retries` | int ≥ 0 | `2` | Extra attempts after a transient failure (timeout, reset, 429, 5xx). |
| `first_byte_timeout` | duration string > 0 | `30s` | How long to wait for the response headers before a retry. |

When `base_url` or `model` is empty, a verb that needs the LLM fails with
`validation.llm-not-configured`. When `CLAST_LLM_API_KEY` is not set, it
fails with `validation.llm-api-key-missing`. A run that needs no LLM call
(for example a retro window with no entry-bearing session) needs no `llm`
config.

---

## Environment

| Variable | Description | Default |
|---|---|---|
| `CLAST_LLM_API_KEY` | The API key for the `llm` endpoint. The one secret; it is never a config key. | none |
| `XDG_CONFIG_HOME` | Parent of the user override folder `clast/`. | `~/.config` |
| `XDG_DATA_HOME` | Parent of the default journal `clast/journal`. | `~/.local/share` |
| `XDG_CACHE_HOME` | Parent of the cache folder `clast/` (for example the retro summary cache and the forge lookup cache). | `~/.cache` |
| `TERM` | The value `dumb` turns the [progress line](../specs/progress-line.md) off. | - |
| `COLUMNS` | The width of the progress line. | `80` |
| `CLAST_JOURNAL_DIR` | Test seam only (C2.6). When set, it overrides `journal_dir` and the XDG default. | unset |
| `CLAST_CLAUDE_SKILLS_DIR` | Test seam only (C2.6). Overrides `~/.claude/skills`. | unset |
| `CLAST_CLAUDE_SETTINGS_PATH` | Test seam only (C2.6). Overrides `~/.claude/settings.json`. | unset |

Production code never depends on a test seam for anything other than
redirecting a path in tests. Sources read their harness's own variables;
[session sources](../architecture/sources.md) and the
[harness storage map](harness-storage.md) name them.

---

## Validation Rules

- Unknown config keys are ignored silently.
- A malformed value inside a known key is `validation.config` (exit 1)
  in the verbs that classify config errors, such as `capture`, `wake`,
  `brief` and `retro`. An unknown source name counts as a malformed
  value. Other verbs, such as `plumbing retro`, return a config error as
  a plain error (exit 2).
- Each reader checks the type of its key and names the key when the type
  is wrong. It never falls back to the default silently.

---

## See Also

- [clast CLI](cli.md)
- [Capture](../specs/capture.md)
- [ADR-0011: assets resolve live](../decisions/0011-assets-resolve-live.md)
