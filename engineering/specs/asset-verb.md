# The asset verb

- **V25 — `asset <path>` prints resolved content; provenance rides
  `--json`.** The positional is the asset-relative path
  (`prompts/wake-draft-user.md`, `flows/retro.md`). Human mode: the
  resolved bytes on stdout, nothing else — flows and scripts
  consume it directly. With `-v`, one stderr line names the chain
  link. `--json`:

  ```json
  {"path": "flows/retro.md", "link": "override|shipped|embedded",
   "resolved_from": "/home/dev/.config/clast/flows/retro.md",
   "sha256": "…", "content": "…"}
  ```

  (`resolved_from` is `"embedded"` for the fallback link.) Unknown
  path → `not-found.asset`. No listing mode: `manifest --json`
  already enumerates assets with checksums (C3.1/C3.3). Schema
  filled (skills consume it).
