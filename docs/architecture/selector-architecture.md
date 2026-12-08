# Selector architecture

Every entity picker in the application — the shared form field, the lightbox tag editor, the
entity picker's filters, the compare pages, the paste-upload panel, the category editors'
"Preview against" field — is built from one headless selector core plus a thin Alpine rendering
adapter. This document is the reference for adding a
selector, changing one, or integrating another module with one.

Source layout:

| Path | Responsibility |
|------|----------------|
| `src/selector/selectorCore.ts` | Selection, search concurrency, and creation queue. No DOM. |
| `src/selector/types.ts` | The core's state, command, change, and source contracts. |
| `src/selector/httpSelectorSource.ts` | Endpoint construction, status and payload validation. |
| `src/selector/debouncedSelectorSource.ts` | Debounce, as a source decorator. |
| `src/selector/entityFieldProfiles.ts` | The named profiles and the entity endpoint catalog. |
| `src/selector/tagEditorProfile.ts` | Tag field whose selections optimistically persist. |
| `src/selector/selectorRegistry.ts` | Form-scoped integration surface for other modules. |
| `src/components/profiledAutocompleter.js` | Alpine `x-data` factories, one per profile. |
| `src/components/selectorFieldAdapter.js` | The rendering adapter: popover, focus, live region. |
| `templates/partials/form/autocompleter.tpl` | The shared form field markup. |

## Choosing a profile

Pick by what the field *means*, not by which endpoint it happens to hit. A profile owns its
endpoints; call sites never name a URL.

| Profile | Alpine factory | `profile=` in the shared partial | Use for |
|---------|----------------|----------------------------------|---------|
| Single entity | `singleEntitySelector` | `single` | A field that holds at most one existing entity: owner, resource category, note type, merge winner. |
| Multi entity | `multiEntitySelector` | `multi` | A field that holds several existing entities: groups, notes, resources, category filters. |
| Creatable entity | `creatableEntitySelector` | `creatable` | At most one entity, which the user may also create inline. Only `category` and `series` have creation endpoints. |
| Tag field | `tagFieldSelector` | `tag` | Creatable multi-tag input ranked by how often tags are used on the owning entity type (`usage`). |
| Tag editor | `tagEditorSelector` | — | A tag field whose every change immediately persists an association (the lightbox editor). |
| Dynamic | `dynamicEntitySelector` | — | The escape hatch when the endpoint is only known at runtime, such as the entity picker's configured filters. It never offers creation. |

Guidance:

- **Prefer the named entity profiles.** `dynamicEntitySelector` exists for configuration-driven
  filters; reaching for it because an entity is missing from the catalog is a signal to add the
  entity to `entityEndpointCatalog` instead.
- **`usage` versus `tagSuggestions`.** `tagFieldSelector` takes `usage` directly. A *non-creatable*
  tag picker takes `tagSuggestions: { usage }`, which selects the same lean, usage-ranked
  suggestion source without enabling tag creation. Lean suggestions are rejected for any entity
  other than `tag`.
- **`maximum`.** The shared form templates spell "no limit" as `max=0`; the core reads
  `maxSelected: 0` literally as "nothing may be selected". The Alpine factories reconcile the two,
  so templates keep saying `max=0`.
- **`form`.** Supplying `form: { name, minimum }` is what makes a selector part of a submitted
  form: it names the hidden controls, enables the minimum-selection check on submit, clears on
  form reset, and registers the field for other modules to observe. A profile with no `form` is
  not on a form — Escape blurs back to the surrounding surface instead.
- **`parameters`.** Request parameters that depend on other controls are supplied as a callback,
  re-evaluated per request. Neither the core nor the HTTP source reads the document;
  `selectorFormParameters(mapping, scopeEl)` is the helper that lets a template declare a callback
  over sibling controls. Passed the selector's own element (`$el`), it reads only the form that
  element is in: a name that belongs to a selector field in that form (`selectorRegistry.get`)
  contributes the first selected item's ID as a string, or `''` with no selection, so a dependent
  search narrows while a value is picked and widens when it is removed; any other name contributes
  the first matching input's value, and a name that matches nothing is omitted. A `scopeEl` that
  is not inside a form contributes nothing. Without `scopeEl` it keeps the old document-level lookup, where the last control of a name wins, including a
  selector's empty companion control, so such a caller is never narrowed. The relation form uses the
  scoped form (`docs/plans/2026-12-08-relations-ux.md`, Design 3). Array values produce repeated query parameters (for example, two `Categories`
  values); null and undefined values are omitted.

## Mounting a selector from a plugin or custom element

`window.mahSelectors.mountSingle(container, options)` mounts a standalone single-entity
field for consumers that do not own an Alpine scope. It fetches the existing autocompleter
partial and uses the same single-entity profile and rendering adapter as host forms. It
does not submit hidden controls or register with a surrounding form. No entity search runs
until the user interacts, and each query fetches one bounded result page through the profile.

Options are `entity`, `selected` (raw `{ ID, Name }` values), `parameters` (a callback),
`title` (the accessible label), `onChange` (the core's atomic change record), and an optional
`signal` for cancelling the markup fetch. The `/partials/autocompleter` endpoint reads only an
allow-list of data parameters from the request; callback and raw-JS inputs (`parameters`,
`excludeIds`, `onChange`, `entityId`, `addUrl`, `removeUrl`) exist only for template includes
and are never read from the request. Other single-entity profile options also apply.
Inputs remain JavaScript values rather than interpolated executable Alpine expressions.

The returned promise resolves to a handle with `getRawValues()`, `replaceRawValues(values)`,
`replaceByKeys(keys)`, `setDisabled(boolean)`, and `destroy()`. Both replacement methods are
silent: use them for server-driven refreshes and failed-save rollback. Key replacement keeps
an existing label when available and otherwise shows `#<key>`. Disabling the selector also
closes the popover and makes the whole field inert while a save is pending. Consumers own
persistence and must destroy the handle on removal. The PM owner control passes project and
epic category IDs as filters; authorization and group visibility remain the host API's job.

## The selector-source contract

A source is the only thing that talks to a server:

```ts
interface SelectorSource<TRaw> {
    search(query: string, signal: AbortSignal): Promise<readonly SelectorOption<TRaw>[]>;
    create?(label: string, signal: AbortSignal): Promise<SelectorOption<TRaw>>;
    destroy?(): void;
}
```

- **`search` is cancellable and must honour the signal.** The core aborts the previous search on
  every query transition.
- **A source without `create` is a non-creatable field.** The core offers no create candidate and
  no confirmation flow.
- **`destroy` releases decorator-owned timers and listeners.** The debounce decorator implements
  it; a plain HTTP source does not need to.
- **Options are normalized at the source boundary.** `{ key, label, raw }` — `raw` is the untouched
  server value, which is what form-integration consumers and schema-driven listeners read.

### Search concurrency

On every query transition the core cancels the previous search, advances an internal request
generation, and starts a new one. A response is accepted only when both the generation and the
query still match, so **the latest query always wins even when a source ignores cancellation**.

Debouncing is a decorator, not a core concern: the core receives every keystroke immediately and
stays the single source of truth for the query and the create candidate. Production profiles wrap
their HTTP source in `createDebouncedSelectorSource(..., 200)`; deterministic tests use
`InMemorySelectorSource` with no fake rendering state.

### Creation queue

Every creation entry point — typed-token commit, the virtual create row, and the "Add X?"
confirmation — goes through one queue. No path bypasses it, and no path uses a loading boolean as
a silent mutex. The create candidate only becomes available once the search for the *current*
trimmed query has completed and no available or selected option matches the label exactly; a
create row that appeared before its search completed would race real results.

## The registry contract

`selectorRegistry` is how one module integrates with a selector it does not own, without reading
Alpine state or borrowing the selector's endpoint. It is keyed by **owning form plus field name**,
so two forms on one page can both have a `categories` field without cross-wiring. Form keys are
weak, so a detached form is collectable even if Alpine cleanup did not run.

**Reading and writing a field** — `selectorRegistry.get(form, fieldName)` returns a
`SelectorIntegrationHandle`:

| Method | Meaning |
|--------|---------|
| `getRawValues()` | The current selection as raw server values. |
| `replaceRawValues(values, { silent })` | Replace the whole selection with values the caller already has. |
| `replaceByKeys(keys, { silent })` | Replace by id, preserving any already-hydrated value for a key it still holds and standing in `#<key>` for the rest. |
| `resolveExactLabels(labels, { silent })` | Look each label up through the profile's own endpoint and replace only if *every* label resolves exactly; returns `false` and changes nothing otherwise. |

The MRQL filter bar is the reason `resolveExactLabels` exists: it hydrates a field from names
alone. It reads the endpoint from the profile (`profile.lookup.searchUrl`) rather than being told
one, which is why a profile publishes its search URL even though the adapter never searches.

**Observing a field** — `selectorRegistry.observe(form, fieldName, listener)`, or
`observeSelectorField(element, fieldName, listener)` when the consumer is a DOM node that shares
the form. Both return a cleanup function.

- **Observation does not depend on registration order.** A consumer rendered before its selector
  gets the same result as one rendered after, so no module reasons about Alpine init sequence.
- **Delivery is synchronous and isolated.** A throwing observer is logged and skipped; the rest
  still see the change. Synchronous means the notification runs inside the selector's own state
  publication, *before* Alpine re-renders the field's hidden controls — so an observer that reads
  the DOM (serializing the form, for instance) must wait a tick (`Alpine.nextTick`) or it will see
  the previous selection. Observers that use the values in the payload need no such care.
- **Nothing is delivered on subscribe.** Server-rendered initial state is the template's job;
  observers only see subsequent changes.

This replaced a `multiple-input` CustomEvent that bubbled to the document, where every consumer
re-derived its own scoping by comparing `$event.detail.name`. Current consumers:
`schemaMetaFields` and `schemaSearchFields` (which swap the meta editor or the schema filter to
follow a category-like field), and the resource list's inline tag editor.

## Atomic change semantics

The core publishes **one change per selection transition**, never a sequence of smaller ones. A
change carries `previous`, `current`, `added`, `removed`, and a `reason`
(`select | remove | create | replace | reset`).

- **A maximum-one replacement is one change, not two.** Selecting a second value into a field that
  holds one publishes a single change whose `removed` names the outgoing value and whose `added`
  names the incoming one. This is an intentional correction: the previous implementation notified
  per item, so a consumer could observe an empty intermediate selection that the user never
  chose. Consumers that care about ordering apply `removed` before `added`.
- **Selection is a set.** Duplicate keys collapse, and a selection over the limit keeps the *last*
  values (`slice(-limit)`), which is what makes replacement rather than rejection the behaviour of
  a full maximum-one field.
- **A no-op publishes nothing.** Selecting an already-selected option, removing an absent one, or
  replacing with an equal selection produces no change.
- **`silent` means "the selector did not choose this".** A silent replacement updates the snapshot
  and re-renders, but publishes no change: no `onChange`, no registry notification, no
  announcement. It is the right mode for state the surrounding domain owns — navigating the
  lightbox to another resource, the entity picker clearing its filters on close, an MRQL
  hydration. A user-triggered form reset is deliberately *not* silent, because the user did
  choose it.

### Cancellation is a transition, not a failure

An aborted search is a normal state transition and never renders an error. Only a search that
actually failed sets an error message. The same holds for creation: cancelling the "Add X?"
confirmation is a `cancelled` outcome, not an error, and returns focus to the input.

## Invariants worth knowing before you change this code

- **`addModeForTag: false` is a sentinel, not merely falsy.** The shared field autofocuses on
  `addModeForTag !== false`. It stays `false` until an "Add X?" confirmation has actually been
  shown, and becomes `''` once that flow closes — which is what returns focus to the input after
  Cancel. Downgrading the initial value to `''` makes every selector on the page grab focus and
  leave an open popover.
- **Mouse selection is identity-based; Enter is index-based.** A click names one rendered row and
  must commit *that row*, or the click is silently dropped whenever the user out-types the
  debounce. The stale-search guard belongs on the keyboard path only.
- **Clear the DOM buffer synchronously before an `await`.** Creation re-renders the field, so an
  `$refs` entry captured before an await may be stale afterwards.
- **No caller mutates the selected array.** The core is the single source of truth; the adapter's
  `selectedResults` is a rendering mirror. Anything that needs to change a selection dispatches a
  command or goes through the registry handle.

## Paginated browsing is separate from autocomplete

Every entity profile publishes typed `EntityBrowseMetadata` (entity, cardinality,
limit, live constraints and exclusions). `httpEntityBrowseSource.ts` speaks the
bounded `/v1/entity-picker` and `/resolve` contracts; it never changes the lean
autocomplete source. The ten catalog families all use this path, including
standalone mounts, compare/upload/lightbox fields and the browser's own filters.
A dynamic profile must name its entity explicitly, rather than inferring it from
an arbitrary endpoint. The host's Browse button calls `openEntityBrowser()`.

`pickerSession.ts` owns pending choices, page state, retained child steps and
session/step/request generations. Filter controls address their own step ID so a
child confirmation changes the parent filter, not whichever step is active.
Back cancels only the child; outer cancellation disposes the whole session.
Aborts are an optimization: generations still reject late responses from a
source that ignored its signal.

`entityBrowseIntegration.ts` re-resolves pending IDs under current constraints,
then checks the live origin, exclusions and capacity before **one non-silent
replacement** through the existing profile/core. It never mutates
`selectedResults` or hidden inputs. Multi-select appends/deduplicates against the
latest origin values; single-select explicitly replaces. If any choice became
ineligible, none is appended. A destroyed or disabled origin cannot confirm.
The original field owns ordinary change handling and persistence. For tag
editors, a non-silent replacement must preserve unrelated in-flight tag writes;
only silent hydration onto another owner cancels those writes.

`entityPicker.js` adapts the session to Alpine and the legacy ID callback API.
`entityPickerDialog.js` owns one focus trap across all steps; its render generation
prevents late activation after close. Do not replace it with an unguarded delayed
`x-trap`: rapid cancellation can activate a hidden dialog. Background native
inertness and scroll styles are restored to their previous values on teardown;
focus return remains the adapter's responsibility. Filter steps stay mounted but
hidden/inert, retaining chips and metadata controls while a child is open.

The server intersects independent scoped ID queries for editable filters and
immutable constraints, discards list presentation limits, and hydrates only the
50 visible IDs. Identity collection uses **Pluck, never Scan**, so GORM's scope
callbacks run. Default or custom content is rendered under the request's principal,
plugin access, MRQL budget and cancellation. Custom content is inserted beneath
`x-ignore` while Alpine's DOM observer is suspended; native host-owned checkbox
or radio controls sit outside it. Per-carrier shared/picker CSS is deduplicated
for a page and replaced on navigation, but is deliberately not a CSS sandbox.
