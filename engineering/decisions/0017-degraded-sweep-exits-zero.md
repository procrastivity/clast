# A source failure is a disclosure, never a failed sweep

`Run` now returns `([]Captured, []Diagnostic, []SourceFailure, error)`. A
source whose `Discover` cannot enumerate at all is collected as a
`SourceFailure` and the sweep continues — one broken source never denies
another's valid capture (P1 overrode the recommended exit-1
`capture.incomplete`).
