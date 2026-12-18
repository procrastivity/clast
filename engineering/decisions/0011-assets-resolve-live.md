# Assets resolve live through a verb

clast's tunable text (draft/brief/retro prompt templates, entry
skeletons, judgment prose) ships as assets, never as string
constants.

- **M18 — the three-link chain, served live through a verb.** Assets
  resolve per contract C5.1/C5.2: user override
  (`$XDG_CONFIG_HOME/clast/<relative path>`) → shipped default
  (`<prefix>/share/clast/assets/…`) → embedded fallback
  (`//go:embed`), shadow **by name** — an override replaces the whole
  file, never merges. What clast adds on top of the contract: a
  plumbing verb serves the *resolved* content (name and `--json`
  shape are SURFACE.md's call), and every consumer — the LLM verbs
  and the projected skills alike — reads prompts through that
  resolution, so **an override takes effect immediately, with no
  re-install**. The verb also names which link answered, so "why is
  my prompt different" is one command. Assets are inputs, never
  state (C5.3): nothing clast writes at runtime lands in the asset
  chain, and generated artifacts are never parsed back.
  *Alternative:* inline prompts into the projected SKILL.md at
  install (old intake Q2 recommendation). Rejected: overrides would
  only apply on re-install, and the projection would carry a second
  copy of text the binary already resolves.
