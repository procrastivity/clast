# ADR-0019: Retro reads ref titles through the forges' own CLIs

**Status**: accepted

**Date**: 2026-12-30

**Decision-Makers**: Beau Simensen (owner)

## Context

A retro page names work by number: `!42`, `#7`. The number alone does not
say what the work was. A session record holds a ref's short form, kind and
URL, but no title, and only when the transcript held the link
([Capture](../specs/capture.md)). A scan of two weeks of
transcripts found a title for 35 of 274 refs. One request to the forge
gave every title it was asked for, in about half a second.

A transcript can also hold a link to any host, because a session can quote
any text.

## Decision

`internal/forge` looks up refs for `clast retro`: the title, the state and
the related issue. It is read-only, and it never speaks HTTP itself:

- `glab api` answers for GitLab, and `gh api graphql` answers for GitHub.
  Each CLI uses the login that it already has.
- A lookup contacts only `github.com` and the hosts of registered
  projects' remotes. Every other host is refused before a CLI runs.
- The related issue is the `#N` that starts the title, else the closing
  reference that the forge reports, else the first closing keyword in the
  description. The branch name is not used, because a session can record
  the wrong branch.
- A failed lookup is one line on stderr. The page still renders, and the
  exit code does not change.
- `retro.forge: off` turns lookups off. `plumbing retro` and
  `retro --json` never look anything up.

We rejected recording the title at capture. A title changes after the
session ends, and capture would need the network
([ADR-0005](0005-store-bytes-not-semantics.md)).

## Consequences

### Positive

- clast holds no forge credential and no auth code, as in
  [ADR-0016](0016-amp-cli-transport.md).
- A ref that the transcript never linked can be linked, because the forge
  confirms that it exists in the session's own project.

### Negative

- The human page depends on state outside the journal: two hosts with
  different logins can render different links, and can put a merge request
  under its issue on one host only.
- A machine with no `gh` or `glab`, or with no login, gets the page
  without the extra facts.

### Neutral

- The answers are cached in `$XDG_CACHE_HOME/clast/forge/`. A merged or
  closed item does not expire. An open item and a not-found answer expire
  after 24 hours. When a lookup fails, the expired copy is used.

---

## Notes

- The lookup rules that a reader of the page sees are in
  [The wake, brief and retro shapes](../specs/shapes.md).

## Amendments
