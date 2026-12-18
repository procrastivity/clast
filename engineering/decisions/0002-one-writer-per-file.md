# One writer per file

- **M5 — one writer per file, by construction.** The sync story is not
  "files merge well"; it is "no two machines ever write the same
  file":
  - `session.json` and `transcript.jsonl` are written only by the
    machine the session ran on (the live transcript exists only
    there).
  - `curation.json` and `entry.md` are written by whichever machine
    curates — a different machine than the capturer, possibly, but a
    session is curated in one sitting; concurrent curation of the same
    session on two machines is user error, and the sync tool's
    conflict copy is an acceptable outcome.
  - Breadcrumb files carry the machine name in the filename, so
    appends never collide; readers glob `YYYY-MM-DD.*.jsonl`.
  - `projects/<slug>/project.json` is written at project creation and
    rarely after (slug rename, remote adoption); each machine's clone
    registrations live in its own `clones.<machine>.json` (S6). The
    only remaining conflict window is two machines *creating* the same
    project concurrently — rare, and a conflict copy is mergeable by
    hand.
  Sync remains the user's mechanism (syncthing, git, iCloud); clast
  promises only this write discipline.

The journal is sync-friendly because of M5's single-writer discipline,
not because of merge cleverness. What clast guarantees:

- Every write is atomic (temp file + rename) — a sync tool never sees
  a torn document.
- No file is appended by two machines.
- All truth is plain files — a conflict copy is always inspectable and
  hand-resolvable.
- The cache never lives inside the journal, so syncing the journal
  directory syncs exactly the truth.

What clast does not do: run the sync, detect conflict copies (doctor
may warn on `*.sync-conflict*` patterns — a doctor finding, not a
model obligation), or merge anything automatically.
