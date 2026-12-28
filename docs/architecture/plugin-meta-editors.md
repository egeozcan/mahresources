# Plugin-Defined Pattern-Matched Metadata Editors

Plugins with the `render` capability can register custom metadata editors via `mah.meta_editor(config)` during `init()`. Matching editors activate automatically on Resource, Note, and Group create/edit forms — both in schema-driven forms (`<schema-form-mode>`) and free-form metadata (`freeFields`) — as well as in the Schema Editor's Preview Form (`editor-mode="preview"`).

## Capability, Lifecycle & Authorization Invariants

- **Capability:** `mah.meta_editor` is gated under `CapRender` alongside `mah.shortcode`, `mah.block_type`, and `mah.display_type`. Registration runs inside an inline `FuncLit` in `registerMahModule`, checks `pm.stateMayRegisterLocked(L)` before touching `pm.metaEditors`, stamps `me.State = mainState(L)`, filters by `me.State != state` on `unregisterPluginLocked`, and clears `pm.metaEditors` in `Close`. Pinned by `internal/arch/plugin_capability_gate_test.go`, `plugin_system/capability_grants_test.go`, and `plugin_system/model_preview_test.go`.
- **Catalogue (`GET /v1/plugin/metaEditors`):** Singular `/v1/plugin/` prefix (runs zero Lua). Filtered per plugin through `auth.PluginAccessFor(r.Context(), ctx.PluginAllowsScopedPrincipals)` via the narrow `PluginMetaEditorsContext` interface so confined accounts never discover or request closed plugins. Asset URLs (`scripts`, `styles`) are withheld from the catalogue and returned only after an authorized render.
- **Render (`POST /v1/plugins/{pluginName}/meta-editor/render`):** Registered before the `/v1/plugins/` catch-all. Covered by `withAuthorization`'s `pluginCodePathName` fail-closed confinement, `isPluginRenderPost` (`capRead`) without exemption in `isReadViaPost` (so CSRF stays mandatory), `pluginBodyLimit` (`413` on `*http.MaxBytesError`), 5-second Lua timeout behind `lockVMForRequest`, and excluded from MCP in `server/mcpserver/safety.go`. Server-derived `can_write`/`read_only` come from `shortcodeCanWrite(reqCtx)`.

## Matching, Layout & Client Host Model

- **Matcher (`src/schema-editor/meta-editor-registry.ts`):** Evaluates explicit `x-editor` (`"raw"`/`"none"`/`"default"` opt-out, `"plugin:<name>:<type>"` forced selection), then automatic `match` rules (`paths` linear-time segment globs, portable `path_regex`, `entity_types`, `category_ids`, `schema_types`, `schema_formats`, `object_keys`, `value_types`), ranked by `priority` desc → specificity desc → `type` asc.
- **Asset loader (`src/utils/pluginEditorAssets.ts`):** Validates `.js` and `.css` URLs against the owning plugin's `/plugins/<pluginName>/public/` prefix (same origin, no traversal, no query/hash), matching Lua registration validation.
- **Host (`src/schema-editor/plugin-meta-editor-host.ts`):**
  - Renders in Light DOM with an unconditional persistent `_mountContainer` (toggled via `?hidden` during loading) so Lit re-renders never destroy live plugin widgets or focus.
  - Emits non-bubbling `editor-value-change`, `editor-ui-change`, `editor-fallback`, and `editor-mounted` events to avoid colliding with whole-`Meta` `value-change` events.
  - Suppresses self-echoes using deep equality (`sameValue`) and forwards external value, sibling-meta, `required`, and `concrete` changes with explicit `changed` flags.
  - Caps serialized `meta` in render POST payloads at 128 KiB to avoid HTTP 413 on large entities while handing full in-memory `meta` to JS controllers.
  - Coordinates free-form submit validation via a single `WeakMap<HTMLFormElement, ...>` listener (captured on connect as `_boundForm` and cleaned up on disconnect) that calls `ev.preventDefault(); ev.stopPropagation()` to halt `resourceUpload.js`.
  - Degrades cleanly to the built-in editor with a `role="status"` notice on HTTP error, timeout, asset error, or `mount()` exception.
- **Accessibility:** Composite plugin fields use `<span id="...-label">` + `role="group" aria-labelledby` / `aria-label` + non-dangling `aria-describedby` (including object-type descriptions), `role="alert"` errors, focus restoration on Default/Custom toggle, square corners on thick card accent borders (`border-l-4 rounded-l-none rounded-r-md`), and forced-colors-safe focus outlines (`internal/arch/forced_colors_focus_test.go`).

## Pinning Tests

- `plugin_system/meta_editors_test.go`, `plugin_system/meta_editors_xss_test.go`
- `server/api_tests/plugin_meta_editor_access_test.go`, `server/api_tests/plugin_scope_confinement_test.go`, `server/plugin_render_capability_test.go`
- `internal/arch/plugin_capability_gate_test.go`, `internal/arch/forced_colors_focus_test.go`
- `src/schema-editor/meta-editor-registry.test.ts`, `src/schema-editor/plugin-meta-editor-host.test.ts`
- `e2e/tests/plugins/plugin-meta-editors-auto.spec.ts`
