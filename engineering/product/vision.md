# clast vision

## Product Vision

clast does one thing: it **captures agent sessions, helps the user curate
them, and resurfaces them** later. Capture, curate and resurface is the
fixed point of the product. Every verb and every stored file serves one of
those three steps.

## Core Concepts

- **Files are the truth.** The journal is plain files. A derived cache is
  allowed, but nothing depends on it (see
  [ADR-0004](../decisions/0004-defer-the-cache.md)).
- **The store started fresh.** clast began with an empty journal of its
  own. It never imported the journal of the bash tool that came before it
  (see [Scope and non-goals](scope.md)).
- **The model is a full reframe.** The design kept no structure from the
  bash tool for its own sake. Only the product intent carried over.

## Related Documents

- [Glossary](glossary.md)
- [Scope and non-goals](scope.md)
