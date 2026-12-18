# The journal stores a harness's bytes, not its semantics

- **M10 — the journal never stores a harness's semantics, only its
  bytes.** The transcript copy is harness-native; every derived fact
  (counts, substantive, branch, timestamps) is recomputed into
  `session.json` at capture. When a harness changes format, old
  captures remain readable because the facts clast needs were
  extracted while the format was still understood. Fixtures pin each
  understood format version; drift fails the fixtures, the source
  adapts, and the journal's own formats do not move.
