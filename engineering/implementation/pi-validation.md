# Pi source fixtures and validation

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
and none is Pi evidence. The generator and checker were throwaway
scratch scripts; the committed files are the artifact. Hand edits must
keep the README table in step with the bytes (Lines in particular).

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

Ignore check: `git status --porcelain --untracked-files=all
internal/source/pi` lists all 37 files (36 fixtures + README) as `??`,
`git check-ignore -v --no-index` over every one prints nothing (exit 1),
and `git add -n internal/source/pi` lists 37. Directory names beginning
with `--` add normally. Keep file names off the user's global patterns
(`*.com`, `*.sql`, `*.log`, archives, `.DS_Store`): a future fixture
named like a domain or a log would vanish silently, so re-run the
check after adding any.

## Validation recipes

Run from the repo root; step-04 and later steps use these verbatim.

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
pass with the new row (it pins `Presence` on every row).

**Read-only dogfood recipe (after capture lands; step-04 only needs the
discovery/correlation part).** Never point at a real journal and never
launch Pi:

```
J=$(mktemp -d)
go build -o "$J/clast" ./cmd/clast
# discovery + correlation only (step-04): enumerate against the real store
#   via a throwaway test or the plumbing sessions verb once capture exists
CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture --harness pi
CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture --harness pi   # 2nd run: expect 0 captured (fingerprint selectivity)
CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing sessions
# explicit-absent: expect capture.source-unavailable, exit 1. Scope with a
# temp HOME: PI_CODING_AGENT_DIR alone does NOT hide the real store (the
# default ~/.pi/agent/sessions stays a candidate root; see step-12).
HOME=$(mktemp -d) PI_CODING_AGENT_DIR= PI_CODING_AGENT_SESSION_DIR= CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture --harness pi
# bare sweep with the store absent: quiet for pi, exit 0
HOME=$(mktemp -d) CLAUDE_CONFIG_DIR="$J/none" CLAST_JOURNAL_DIR="$J/journal" XDG_CONFIG_HOME="$J/cfg" "$J/clast" plumbing capture
```

Checks: the store under `~/.pi` is byte-unchanged afterwards (compare a
`find ~/.pi/agent/sessions -type f -exec sha256sum {} +` taken before and
after); the journal copy of a retained file equals its source byte for
byte; no stderr diagnostics beyond the ones the fixtures predict for the
live shape (the 31 retained files predict none); a second sweep captures
only files that grew. `capture` and `sessions` spellings follow the
current CLI; confirm with `clast plumbing --help` before scripting.
