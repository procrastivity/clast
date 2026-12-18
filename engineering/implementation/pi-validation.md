# Pi source fixtures and validation

This page holds the fixture layout of the pi source and the commands
that validate it. The contract that the fixtures test is the
[pi source contract](../specs/pi-source.md).

## Fixtures

`internal/source/pi/testdata/` (README.md is the manifest; the table
there gives per-fixture provenance, scrub transformation, and expected
`StartedAt`, `LastActiveAt`, `Lines`, `User`, `Assistant`,
`Substantive`, diagnostics). 36 fixture files in six discovery roots
under `roots/`: `percwd` (16 capturable sessions in four per-cwd
directories), `flat`, `rejected`, `diagnosed`, `duplicate`, `walkshape`.
All text is placeholder, none was copied from a live or prior-art file;
every fixture is labelled `constructed`,
`constructed-from-live-shape`, or `constructed-from-prior-art-shape`,
and none is Pi evidence. No generator is committed: the committed files
are the artifact. A hand edit must keep the README table in step with
the bytes (`Lines` in particular).

Fixture-to-contract map:

| Contract point | Fixture(s) |
|---|---|
| basic counts, tool pairing | `basic` |
| resume appends, LastActiveAt later than StartedAt by days | `resume` |
| fork: own session, shared ids, StartedAt from header | `fork-parent`, `fork-child` |
| fresh fork: LastActiveAt = header time | `fork-fresh` |
| leaf path vs whole file | `branch` |
| torn tail verbatim, silent | `torn-tail` |
| valid unterminated last line counted | `unterminated-valid` |
| bad lines aggregated | `bad-lines` |
| broken chain fallback | `broken-chain` |
| header-only, not substantive | `header-only` |
| error-only vs aborted-with-content | `error-only`, `aborted-partial` |
| Correlate empty | `no-cwd`, `relative-cwd` |
| version gate | `version-2`, `version-4`, `version-missing` |
| id rule | `hostile-dotdot`, `hostile-trailing-dot` |
| header-in-flight, zero byte, no header, junk before header | `header-inflight`, `zero-byte`, `no-header`, `junk-before-header` |
| filename vs header id | `filename-id-mismatch`, `filename-no-underscore` |
| duplicate header id | `dup-original`, `dup-import-copy` (test sets mtimes) |
| flat vs per-cwd walk, depth limit, suffix filter | `flat-a/b`, `percwd`, `walkshape` |

Ignore check: keep fixture file names off common global ignore
patterns (`*.com`, `*.sql`, `*.log`, archives, `.DS_Store`). A fixture
named like a domain or a log would vanish from git silently. After you
add a fixture, run `git check-ignore -v --no-index` over the fixture
files (see the recipes below): it must print nothing. Directory names
that begin with `--` add normally.

## Validation recipes

Run these from the repo root.

```
go test ./internal/source/pi/...           # targeted, fast loop
go test ./...                               # full suite
make check                                  # lint + test (the gate)
CGO_ENABLED=0 go build ./cmd/clast          # static-binary promise
make cross-compile                          # darwin/arm64 + linux/amd64
git status --porcelain --untracked-files=all internal/source/pi
git check-ignore -v --no-index $(git ls-files --others --cached internal/source/pi)   # must print nothing
```

Registry conformance: `go test ./internal/source/registry/...` must
pass (it pins `Presence` on every row).

**Read-only dogfood recipe.** Never point it at a real journal, and
never launch Pi:

```
J=$(mktemp -d)
go build -o "$J/clast" ./cmd/clast
CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture --harness pi
CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture --harness pi   # 2nd run: expect 0 captured (fingerprint selectivity)
CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing sessions
# explicit-absent: expect capture.source-unavailable, exit 1. Scope with a
# temp HOME: PI_CODING_AGENT_DIR alone does NOT hide the real store (the
# default ~/.pi/agent/sessions stays a candidate root).
HOME=$(mktemp -d) PI_CODING_AGENT_DIR= PI_CODING_AGENT_SESSION_DIR= CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture --harness pi
# bare sweep with the store absent: quiet for pi, exit 0
HOME=$(mktemp -d) CLAUDE_CONFIG_DIR="$J/none" CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture
```

Checks: the store under `~/.pi` is byte-unchanged afterwards (compare a
`find ~/.pi/agent/sessions -type f -exec sha256sum {} +` taken before and
after); the journal copy of a retained file equals its source byte for
byte; no stderr diagnostics beyond the ones the fixtures predict for the
live shape (the store qualified on 2026-10-13 predicted none); a second sweep captures
only files that grew. `capture` and `sessions` spellings follow the
current CLI; confirm with `clast plumbing --help` before scripting.
