# Custom OpenAI-compatible AI provider

## Goal

Let MRQL and template generation use a self-hosted or third-party server that
speaks the OpenAI Chat Completions API (llama.cpp `llama-server`, vLLM, LM
Studio, Ollama's `/v1`, LiteLLM), chosen at runtime like the four built-in
providers. The motivating case is a llama.cpp server on the tailnet
(`http://100.70.71.55:8080/v1`).

The 2026-10-25 runtime-providers plan kept custom endpoints out of scope. This
plan adds exactly one, as a fifth provider, without changing the four fixed ones.

## Behavior

- New provider ID `custom`, labelled "OpenAI-compatible (custom endpoint)".
  It joins `aiProviders`, so it gets the same per-feature and per-kind
  `ai_<feature>_custom_*` model, token and timeout settings as the others, and
  `ai_mrql_provider` / `ai_template_provider` accept it.
- New runtime setting `ai_custom_base_url`: the API base, such as
  `http://host:8080/v1`. Empty by default (not configured). Validation: `http`
  or `https`, non-empty host, no user info, no query, no fragment (the base is
  shown in the Disclosure and logs, so credentials must not ride in it). Saving
  makes no request.
- The endpoint is the base with trailing slashes trimmed, plus
  `/chat/completions`, for classic mode, harness mode and MRQL alike.
- `ai_custom_api_key` is optional. With no key, requests carry no
  `Authorization` header and the Disclosure says `none`; with a key, they carry
  `Bearer <key>` like the others.
- Configured means: base URL and model set (a key is not required).
- Wire format: plain Chat Completions. Classic sends `response_format:
  json_object` and `max_tokens`; harness sends `tools` / `tool_choice: auto` and
  `max_tokens`. No DeepSeek, OpenRouter or OpenAI-specific fields. Reasoning is
  `provider_default`. History is not rewritable (the model behind the endpoint
  is unknown). Tool support is assumed, like the other non-OpenRouter providers.
- Defaults match the other non-DeepSeek providers (8192 tokens, 60s per call,
  bundle 16384 / 120s). Slow local models need a longer timeout, which the
  existing per-feature timeout setting already provides; the docs say so.
- Redirect refusal, the 4 MiB cap, sanitized errors, the Privacy-mode outbound
  guard and the provider slots apply unchanged.
- Feature reset does not touch `ai_custom_base_url`; like a credential it is a
  provider setting with its own Reset in the UI.

### Security notes

The setting is admin-only (system settings). An admin can already point the
server at arbitrary hosts through other settings and plugins, and provider
errors are sanitized to the HTTP status, so the endpoint cannot be used to read
internal responses back. `http` is allowed on purpose (LAN / tailnet servers);
the docs warn that template data then crosses the network unencrypted unless the
network itself is.

## Steps

- [x] Tests first (Go): URL validator; `configured()` for custom with and without
      key/URL; classic draft, MRQL and harness requests go to
      `<base>/chat/completions` without `Authorization` when no key, and with
      Bearer when keyed; no provider-specific fields; Disclosure endpoint and
      authorization text; profiles view reports configured.
- [x] Implement in `application_context` (`ai_generation.go`,
      `ai_provider_client.go`, `ai_conversation_provider.go`,
      `ai_conversation_chat.go` comment).
- [x] UI: provider option, base-URL form with Save/Reset, "Ready" hint wording;
      `aiSettings.test.ts` and `e2e/tests/ai-settings.spec.ts`.
- [x] Docs: `docs/architecture/ai-generation.md`,
      `docs-site/docs/configuration/runtime-settings.md`,
      `docs-site/docs/features/custom-templates.md` where providers are listed.
- [x] Verify: Go suites, JS unit tests, the AI settings E2E and a11y specs, then a
      real MRQL and template generation against the llama.cpp server.

## Review

- Built as planned. One addition: the MRQL, classic and harness generators each
  refused to run without `APIKey`, beside the runtime's own `configured()`
  check, so `MRQLGenerationConfig` and `TemplateGenerationConfig` gained
  `KeyOptional`, set only for `custom`.
- The custom endpoint is applied with `pointProviderAt` after the provider is
  built, so the four fixed providers' constructors, and the ~60 test call sites
  that use them, are unchanged. A provider that is never pointed has an empty
  endpoint and fails as an unknown provider.
- Verified: `go test --tags 'json1 fts5'` over `application_context`, `server`
  and `internal` (same 17 packages pass on master and the branch), all 2883
  vitest tests, the AI settings E2E and admin-settings a11y specs, and the CSS
  scan. Postgres suites and the CLI E2E were not run; nothing here touches SQL or
  the CLI.
- Live check against llama.cpp (Qwen4-35B-A3B, `--jinja`, no key) on the
  tailnet: MRQL drafted a valid query in 8s; a harness CustomSidebar run took 3
  Turns (submit, preview, submit), about 50K budget tokens and 4.5 minutes, and
  ended `done` with a valid draft. Each Turn took roughly 90s, so the default
  60s call timeout and 5m run deadline are too short for that server; the run
  used 10m and 15m. The docs and the endpoint form say to raise them.
