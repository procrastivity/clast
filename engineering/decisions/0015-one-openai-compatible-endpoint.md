# One OpenAI-compatible endpoint

- **V12 — provider surface: one OpenAI-compatible endpoint.** The
  verb forms speak `POST /chat/completions` against `llm.base_url`
  with `llm.model`, authenticated by `CLAST_LLM_API_KEY` (D8) — the
  bash tool's proven posture, kept. No provider abstraction, no
  `llm.provider` key until a second provider exists.
  *Alternative:* drive `claude -p` as the engine. Rejected: it
  makes the verb forms depend on one harness's CLI and login state,
  which is exactly what the verb form exists to avoid. An
  Anthropic-native provider can arrive later as an additive config
  key.
