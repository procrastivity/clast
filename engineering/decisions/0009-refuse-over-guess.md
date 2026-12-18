# The label ladder, and refuse over guess

- **M16 — the label ladder, and refuse over guess.** Default label =
  clone dir basename; on collision within the project: parent dir
  name, then `basename-parent`, then **refusal** — never an
  auto-suffixed `-2`. The suggestion is a pure function of path + the
  taken set, so registration order never changes the outcome. The
  same posture governs resolution everywhere: an ambiguous locator is
  an error naming the candidates, never a guess.
