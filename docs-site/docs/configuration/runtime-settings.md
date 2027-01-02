---
sidebar_position: 5
---

# Runtime Settings

Most configuration flags bind once at startup. A curated subset can be
overridden at runtime via the `/admin/settings` page, the `mr admin settings`
CLI, or the `/v1/admin/settings` HTTP API -- no restart required.

## How precedence works

1. Boot flag / env var supplies the initial value.
2. If the `runtime_settings` table has a row for the key, that override wins.
3. When an override differs from the boot value (flag, env var, or built-in
   default), one WARN line is logged at startup. Secret settings report status
   without printing either value.

The settings page calls the boot value the startup default, and writes sizes
in 1024-based units, so 1 GiB appears as 1 GB.

Reset via the UI (Reset button), CLI (`mr admin settings reset <key>`), or API
(`DELETE /v1/admin/settings/<key>`) removes the override and returns to the
boot value.

## Runtime-editable settings

| Key | Type | Bounds | Boot flag | Takes effect |
| --- | --- | --- | --- | --- |
| `max_upload_size` | int64 (bytes) | 1 KiB–1 TiB; 0 = unlimited | `-max-upload-size` | next upload request |
| `upload_concurrency` | int | 1–16 | (runtime only) | next page render |
| `upload_widget_file_threshold` | int | 1–10000 | (runtime only) | next page render |
| `upload_widget_size_threshold` | int64 (bytes) | 1 MiB–1 TiB | (runtime only) | next page render |
| `max_import_size` | int64 (bytes) | 1 MiB–1 TiB | `-max-import-size` | next import parse |
| `mrql_default_limit` | int | 1–100000 | `-mrql-default-limit` | next MRQL query |
| `mrql_page_query_budget` | int | 0–100000; 0 disables | `-mrql-page-query-budget` | next page render |
| `mrql_query_timeout` | duration | 100ms–5m | `-mrql-query-timeout` | next MRQL query |
| `export_retention` | duration | 1m–30d | `-export-retention` | next sweep + UI disclosure |
| `remote_connect_timeout` | duration | 1s–10m | `-remote-connect-timeout` | next remote download |
| `remote_idle_timeout` | duration | 1s–1h | `-remote-idle-timeout` | next remote download |
| `remote_overall_timeout` | duration | 10s–24h | `-remote-overall-timeout` | next remote download |
| `remote_user_agent` | string | at most 8192 bytes, no control characters; empty = browser-like default | `-remote-user-agent` | next remote download |
| `download_failed_retention` | duration | 1h–365d | `-download-failed-retention` | next history sweep |
| `download_history_retention` | duration | 1h–365d | `-download-history-retention` | next history sweep |
| `download_cockpit_limit` | int | 1–200 | `-download-cockpit-limit` | next page load (Jobs drawer finished rows) |
| `share_public_url` | string (http/https URL) | absolute http/https URL; empty = relative `/s/<token>` only | `-share-public-url` | next share link render |
| `docs_site_base_url` | string (http/https URL) | absolute; non-empty host | `-docs-site-base-url` | next page render |
| `docs_links_disabled` | int | 0–1; 1 hides links | `-docs-links-disabled` | next page render |
| `note_apps_browser_approval` | int | 0–1; 1 refuses every approval except a browser session; needs sign-in | `-note-apps-browser-approval` | next note app approval |
| `hash_similarity_threshold` | int | 0–11 (v2 pairs stored up to distance 11) | `-hash-similarity-threshold` | next hash comparison |
| `hash_ahash_threshold` | uint64 | 0–64; 0 disables | `-hash-ahash-threshold` | next hash comparison |
| `hash_backfill_paused` | int | 0–1; 1 pauses the v2 backfill | (runtime only) | next backfill cycle |
| `job_replay_retention` | duration | 1h–365d | (runtime only) | next Job replay sweep |
| `job_history_retention` | duration | 1h–365d | `-job-history-retention` | next Job history sweep |
| `job_attention_retention` | duration | 1h–365d | `-job-attention-retention` | next Job history sweep |
| `job_pin_limit` | int | 1–10000 | `-job-pin-limit` | next pin |

## AI providers, models and credentials

The **AI generation** section at `/admin/settings` configures DeepSeek,
OpenRouter, OpenAI, Anthropic and a custom OpenAI-compatible endpoint. Save one
credential per provider, then select
the provider and model separately for **MRQL generation**, **Template
generation**, [**Requests from plugins**](#requests-from-plugins) and the
[**Assistant**](#assistant). Changes
apply to the next generation operation without a restart, even if the server
started without a key, and survive a restart. Configuration
is shared by the deployment and requires an administrator; generation keeps its
existing feature permissions.

Enter the provider's model ID directly. OpenRouter IDs include their namespace
(for example, `openai/<model>`). Saving does not contact the provider or verify
model access. Each provider keeps its own saved models, so switching providers
cannot accidentally inherit another provider's model. A provider needs both a
key and a default model; otherwise generation returns "not configured".

### Requests from plugins

Plugins with the `agent` permission can prepare requests that a person reviews
and sends. This is **off until you choose a provider** under **Requests from
plugins**, also on a server that has keys for the other two features, and no
model is implied for any provider.

- **What this model can read** says whether the model takes pictures and PDFs.
  It is saved for each provider. Models differ: a provider refuses a request
  with something its model does not read.
- **Also let people send to** puts further providers on offer. Without a tick
  only the chosen provider gets anything, whatever keys and models are saved.
  There is a box for each other provider that has a key (the custom one: a base
  URL) and a saved model for plugins. The line "Plugins can send to: …" above
  the boxes says what the server does now.
- **Also over plain HTTP** is off by default. Browsers protect the review window
  only over `https` and on localhost, so without the switch plugins cannot ask an
  AI over plain `http`. With it, a plugin written to do so could send without
  anybody pressing Send. Turn it on only if you trust every plugin that has the
  permission. When you open the settings page over plain `http`, it says there
  that plugins cannot ask from that address.

### Assistant

The assistant is a chat with a model about the items people add to a chat. It
is **off until you choose a provider** under **Assistant**, also on a server
that has keys for the other features, and no model is implied for any provider.
While it is off the chat is hidden. What it does is in
[The Assistant](../features/assistant.md).

- **What this model can read** and **Also let people send to** work as they do
  for plugins, with their own ticks and models. The line "Chats can go to: …"
  says what the server does now.
- **Tag names** says which tags the assistant knows by name. It always sees the
  tags on the items that were added to a chat. The names of other tags can give
  things away, so it does not see them unless you let it: tick **Let the
  assistant see the names of all tags**, or leave that off and pick single tags
  under **Tags it may always see and suggest**. A tag on that list that has been
  deleted since is shown as deleted until you take it out.

### Custom OpenAI-compatible endpoint

The **OpenAI-compatible (custom endpoint)** provider sends Chat Completions
requests to a server you run or choose, such as llama.cpp (`llama-server`),
vLLM, LM Studio or Ollama. Save its **Base URL**, the API base such as
`http://host:8080/v1`; requests go to that URL followed by `/chat/completions`.
The URL must use `http` or `https` and may not contain user info, a query or a
fragment. It needs a base URL and a model, and a key only if the server asks
for one. Harness mode needs a model and server that support tool calling (for
llama.cpp, start `llama-server` with `--jinja`).

Local models are often slower than hosted ones. Raise the call timeout under
**Advanced limits** (up to `10m`) and, for template harness runs, the **Run
deadline** (up to `15m`). Over plain `http`, template data crosses the network
unencrypted unless the network itself is (a VPN such as Tailscale, or
localhost).

Credential fields are write-only and stay empty after loading or saving.
**Replace** stores a new key; leaving the field untouched preserves it.
**Clear** saves an empty override, disabling the key even when an environment
fallback exists. **Reset** removes the override and restores that fallback.
The status reports whether a key is configured, whether a boot key exists and
whether an override is present. Keys and key fragments are never returned.

Stored credential overrides are plaintext in the database and its backups,
readable by database administrators and the server. The settings API/UI, CLI,
audit records and SQL/application diagnostics redact them. Environment fallbacks
are `DEEPSEEK_API_KEY`, `OPENROUTER_API_KEY`, `OPENAI_API_KEY` and
`ANTHROPIC_API_KEY`.

These keys also work with the existing settings API and CLI. Replace
`<provider>` with `deepseek`, `openrouter`, `openai`, `anthropic` or `custom`, `<feature>`
with `mrql`, `template`, `plugin` or `assistant`, and `<kind>` with `slot`, `pair`, `plan`,
`bundle` or `metaschema`:

| Key | Value |
| --- | --- |
| `ai_<provider>_api_key` | Secret string, at most 8192 bytes, no whitespace/control characters; empty clears |
| `ai_custom_base_url` | API base URL of the custom provider (`http`/`https`, no user info, query or fragment); empty leaves it unconfigured |
| `ai_mrql_provider`, `ai_template_provider` | One of the five provider IDs; default `deepseek` |
| `ai_plugin_provider` | `off` (default) or one of the five provider IDs |
| `ai_plugin_also_offer` | Further provider IDs on offer to plugins, separated by commas; default empty |
| `ai_plugin_<provider>_input` | What the model reads: `text`, `images` or `images_pdf`; default `images_pdf`, for `deepseek` and `custom` `images` |
| `ai_plugin_allow_plain_http` | `1` lets plugins ask an AI over plain HTTP; default `0` |
| `ai_assistant_provider` | `off` (default) or one of the five provider IDs |
| `ai_assistant_also_offer` | Further provider IDs on offer for a chat, separated by commas; default empty |
| `ai_assistant_<provider>_input` | What the model reads, with the same values and defaults as for plugins |
| `ai_assistant_all_tags` | `1` lets the assistant see the names of all tags; default `0` |
| `ai_assistant_tags` | IDs of the tags it may always see and suggest, separated by commas; default empty |
| `ai_<feature>_<provider>_model` | Model ID, at most 256 bytes, no whitespace/control characters |
| `ai_<feature>_<provider>_max_tokens` | 1–65536 output/completion tokens; `0` inherits |
| `ai_<feature>_<provider>_timeout` | Positive Go duration up to `10m`; `0s` inherits |
| `ai_template_<provider>_<kind>_model` | Optional kind-specific model; empty inherits the template default |
| `ai_template_<provider>_<kind>_max_tokens` | Optional kind-specific token cap; `0` inherits |
| `ai_template_<provider>_<kind>_timeout` | Optional kind-specific timeout; `0s` inherits |
| `ai_template_privacy_mode` | `per-run` (default) or `always` |
| `ai_template_generation_mode` | `harness` (default) or `classic` |
| `ai_template_max_turns` | Integer 1–20; default `10` |
| `ai_template_run_deadline` | Go duration 30s–15m; default `5m` |
| `ai_template_run_token_budget` | Integer 100000–2000000; default `400000` |

The last four keys control [Generation runs](../features/custom-templates.md#generation-runs).
`harness` mode lets the model read your data with Tools over several Turns
before it submits a draft; `classic` keeps the single-call draft with repair and
whole-template fan-out. `ai_template_max_turns` caps the Turns of one run,
`ai_template_run_deadline` is its wall-clock limit, and
`ai_template_run_token_budget` is its token budget, in which cached prompt tokens
count a quarter. A request reads the four values once, so a change applies to the
next request and never alters a run in progress. The **Reset** button of Template
generation resets all four with the other `ai_template_*` keys; resetting a
single key through the API or CLI resets only that key. The key and bounds are
defined in `application_context/ai_generation.go` (`addAIHarnessSettingSpecs`).

`ai_template_privacy_mode` controls [Privacy mode](../features/custom-templates.md#privacy-mode),
which replaces Entity values with Placeholders before template generation sends
anything to the provider. With `per-run` the Disclosure offers it as a checkbox
that is ticked for every new run. With `always` the checkbox is ticked and
disabled, and the server refuses any template generation request, dry run
included, that turns it off. It applies in both generation modes and does not
affect MRQL generation.

The advanced controls show the effective inherited profiles. An explicit kind
setting wins over a feature/provider setting, which wins over shipped defaults
or DeepSeek boot configuration. OpenRouter, OpenAI and Anthropic default to
8192 tokens and 60s per MRQL/template call, with 16384 tokens and 120s for a
single-call bundle. Their whole-template planning/fan-out deadline is 120s.
For plugins and the assistant every provider, DeepSeek included, defaults to
8192 tokens and 120s.
Reasoning uses the model's defaults and counts against the completion budget.
DeepSeek keeps its existing models, thinking, budgets and timeout defaults;
see [Template generation](./advanced.md#template-generation).

Each operation keeps one settings snapshot through its calls and repairs.
Changes do not alter a running generation. A template provider, model or public
option change after the disclosure dialog requires reviewing again before Send.
Rotating a key alone does not change the public disclosure hash. The same eight
template provider slots and existing rate limits apply across configuration
changes.

**Reset** for a generation feature atomically removes its provider selection and
all its provider-specific model/budget/timeout overrides, restoring boot defaults.
For plugins it also takes back the further providers and the plain-HTTP switch,
for the assistant the further providers and the tag settings.
It preserves the credentials. A single-key CLI/API reset only resets that key.

`PUT /v1/admin/settings` saves an atomic batch of string values and resets:

```json
{
  "values": {
    "ai_mrql_provider": "openai",
    "ai_mrql_openai_model": "<your-model-id>"
  },
  "reset": [],
  "reason": "Use the selected OpenAI model for MRQL"
}
```

Omitted keys are preserved. The response is the full sanitized settings list.
Invalid entries or database failures save nothing. A key cannot appear in both
`values` and `reset`. `GET /v1/admin/settings/ai-profiles` returns the selected
providers and effective non-secret call profiles. Settings are cached per server
process; a write does not automatically refresh another running process.

## Metadata index build status

Indexed keys are configured in each **resource category**, **group category**, or
**note type** editor, alongside its metadata schema. See
[indexed metadata keys](../features/meta-schemas.md#indexed-metadata-keys).

The **Metadata index builds** section on this page shows background build status
and errors. `GET /v1/admin/settings/metadata-index-status` exposes the same status
for administrators. Saved category changes are normally picked up within five
seconds. Failed builds retry after a minute; each reconciliation has a 30-minute
budget. PostgreSQL concurrent builds interrupted by shutdown are repaired on
retry or restart.

## Bulk resource uploads

`max_upload_size` bounds one **request** body. That distinction matters on the
create-resource page, which has two ways of submitting:

- **Native post** - the browser sends every selected file in one multipart body,
  so `max_upload_size` caps the batch as a whole.
- **Client-side widget** - above `upload_widget_file_threshold` files *or*
  `upload_widget_size_threshold` bytes, the page sends one request per file,
  `upload_concurrency` at a time, with a progress bar and per-file errors. Each
  file is then capped individually, and the widget refuses an oversized file in
  the browser rather than spending the transfer to be rejected.

All three are read when the create-resource page renders and embedded in the
form, so a change applies to the next page load rather than to an upload already
in flight.

Set `upload_widget_file_threshold` to `1` to put every multi-file selection
through the widget. SQLite has exactly one writer, so `upload_concurrency` above
about 3 buys little there; Postgres tolerates more.

## Finding a setting

The `/admin/settings` page groups settings by task: uploads and imports,
downloads from URLs, jobs, cleanup and retention, queries, similar images,
links and sharing, AI generation, metadata index builds, and settings that
require a restart. A section nav beside the list jumps to each group.

The **Find a setting** box matches a setting's label, summary, description,
key, startup flag and environment variable. Every word of two or more characters
must match. Enter moves
to the first result and Escape clears the search. When a word matches only the
technical text, that row's **More detail** opens. **Only changed from default**
lists only the settings with an override. Each row has a link target,
`#row-<key>`, such as `/admin/settings#row-max_upload_size`.

Each row shows a one-line summary, the current value next to the startup
default, the allowed range, and, under **More detail**, the full description,
the key, the startup flag and when a change takes effect. Size fields accept
`2GB` or `512 MB`; duration fields accept Go durations such as `30s` or `5m`,
plus `7d` for days.

## Audit trail

Every change writes a row to `log_entries` with `entity_type=runtime_setting`,
the key as `entity_name`, old→new values in `message`, and the request IP in
`ip_address`. Secret entries record redacted values. Visible at `/logs` (filter entity type `runtime_setting`), or via
`GET /v1/logs`.

## CLI reference

See [`mr admin settings`](../cli/admin/settings/index.md).

{/* SCREENSHOT: /admin/settings -- regenerate via retake-screenshots skill */}
