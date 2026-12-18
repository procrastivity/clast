# ADR-0012: One binary, and a plumbing namespace for the audience boundary

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

The clast surface carries two orthogonal distinctions, and each needs its
own mechanism:

- **Audience**: *porcelain* is the public user API, what a human types and
  what bare `--help` shows. *Plumbing* is the deterministic substrate that
  skills and scripts call.
- **Determinism**: the toolsmith contract's C3.2 kind annotation (`plumbing`
  or `llm`), machine-visible in `manifest --json`. It is carried per verb.

The axes cross in both directions. Every `llm`-kind verb is porcelain, but
porcelain also holds deterministic verbs (`init`, `breadcrumb`, `doctor`,
`analyze`, the install family). No `control-plane` verb exists.

*Porcelain* is a design word. *Plumbing* is a user-facing word in exactly one
place: the namespace label, which the user reads at the moment they cross
into internals. The evidence behind this framing is in toolsmith
`docs/lineage/porcelain-plumbing.md`.

## Decision

**The command tree carries the audience axis.** Porcelain is top level.
Plumbing lives under the `plumbing` namespace. The kind annotation carries
the determinism axis, per verb, unchanged.

**`clast` is the only binary.** There is no second binary and no alias
binary. Bare `clast --help` lists only the porcelain set (see
[clast CLI](../reference/cli.md)). Every other verb is invoked as
`clast plumbing <verb>` and is listed only by `clast plumbing --help`. Bare
`clast plumbing` prints that help and exits 0.

**Naming inside the namespace is flat: singular verbs act, plural verbs
query.** There are no noun groups. A singular plumbing verb performs an
action (`capture`, `curate`, `dismiss`, `undismiss`). A plural one is a
read-only query (`sessions`, `projects`, `clones`, `breadcrumbs`). `show`,
`whereami`, `stats`, `asset` and the shape documents
([ADR-0014](0014-shape-document-verbs.md)) are outside the rule, but they
are all queries. The shape names (`wake`, `brief`, `retro`) are reserved
inside the namespace for the shape's deterministic document and nothing
else.

### Alternatives considered

- **Two binaries** (`clast` and `clast-plumbing`, the architecture of the
  bash tool). Rejected: it strains the toolsmith contract's C1.2, C3.1 and
  C4.1 (two stamps, two versions, split manifest ownership) for a wall that
  is barely taller than the namespace. A `clast-plumbing` symlink variant is
  held in reserve and is not shipped.

## Consequences

### Positive

- **No footguns in either direction.** A human never sees the substrate
  unless they go looking. A skill that is told to use `clast plumbing …`
  can never reach an `llm` verb that wants an API key.
- **Shape names reuse across the boundary.** `clast retro` is the shape,
  and `clast plumbing retro` is its deterministic document. No invented
  second name is necessary, because the namespace keeps the two names apart.

### Neutral

- The pattern is clast-local. The owner decided on 2026-09-11 that clast
  proves the pattern first and the toolsmith contract ratifies it later.

---

## Notes

- Related to [ADR-0013](0013-shapes-one-flow-two-forms.md): the shapes are
  the split pairs that this namespace makes possible.
- Related to [ADR-0014](0014-shape-document-verbs.md): the plumbing member
  of each shape.
- The projectable set of the claude-code projection is the plumbing
  namespace: see [The claude-code projection](../specs/claude-code-projection.md).

## Amendments

### 2026-09-14 - A verb can register in both trees

When both audiences need a verb, it can register in both trees. Three
questions decide the placement:

1. Does a human type it unprompted?
2. Does a skill or script call it for its own operation?
3. When both are yes, is the deliverable the same for both audiences?

- **Same deliverable: an alias pair.** One implementation and one
  constructor, registered twice, with identical flags, output, schema and
  kind. The manifest records the top-level spelling with
  `"alias-of": "plumbing <verb>"`.
  `TestRegistryAliasPairs_AreDeclarationAndBehaviorIdentical`
  (`internal/cli/e2e_test.go`) pins the sameness. The alias pairs today are
  `whereami`, `projects` and `clones` (`internal/cli/root.go`).
- **Different deliverable: a split pair.** `wake`, `brief` and `retro` have
  this shape. The top-level verb is the finished form. The plumbing member
  is the deterministic substrate that the finished form can be built on.

One concept goes with each shared name, and the naming rule above still
names the plumbing member. The plumbing member of a pair keeps the verb
projectable. Top-level-only verbs stay unprojected on purpose: `label`,
`adopt` and `relink` (human acts behind doctor findings, see
[The project registry](../specs/registry.md)) and `analyze`.
