# A session is its harness and native id

- **M11 — a session is `(harness, native id)`.** The harness is a
  first-class dimension of identity, recorded in `session.json` and in
  the directory name (`<harness>-<native-id>`), because native id
  formats are harness-local (claude uuid, codex uuidv7, hermes
  `YYYYMMDD_HHMMSS_<8hex>`, …) and uniqueness across harnesses is
  nobody's promise. Every query key and cache key carries the pair.
  *Alternative:* bare `<native-id>` directories with harness only in
  `session.json`. Rejected: the explicit prefix costs nothing and makes
  the tree self-describing to a human and to doctor.
