# The amp CLI is the whole transport

`internal/source/amp` never speaks HTTP itself. Discovery runs
`amp threads search` (windowed, `-n 100 --json`) plus one
`threads list --include-archived --limit 500` corroboration pass; capture
runs `threads export <id>` and stores the bytes verbatim. The CLI's own
auth is used ambiently — `AMP_API_KEY` or whatever stored credential the
harness already has — and clast injects nothing into the environment.
