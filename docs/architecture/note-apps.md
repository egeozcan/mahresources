# Note apps

A note app is a note block of type `app`: an HTML fragment that runs in a sandboxed frame and reaches data only through named, typed **grants** that a person approved. Visitors use it through the note's share link. This file records the trust model, the invariants and the tests that pin them. User-facing behaviour is in `docs-site/docs/features/note-apps.md`. The plan with the full reasoning is `docs/plans/2026-12-14-note-apps.md`, and its "Review" section lists where the code differs from it. Where this file and the plan disagree, this file and the code win.

## Where the code lives

| Area | Files |
|------|-------|
| Block type (shape, exact keys, content hash) | `models/block_types/app.go` |
| Tables | `models/note_app_model.go` (`note_app_grants`, `note_app_published`, `note_app_controls`, `note_app_health`, `note_app_checks`, `app_entries`), `EnsureNoteAppIndexes` |
| Grant config, validator, narrowing, summaries | `application_context/note_app_config.go`, `note_app_validate*.go`, `note_app_narrowing.go`, `note_app_summary.go` |
| Dispatcher (one bridge call) | `application_context/note_app_dispatch.go`, `note_app_ops.go`, `note_app_view.go`, `note_app_values.go`, `note_app_draft.go`, `note_app_limiter.go` |
| The principal helper and visitor cookie | `application_context/note_app_context.go` (`appPrincipalFor`, `appActor`) |
| Store helpers (the only writers of the tables) | `application_context/note_app_store.go` |
| Owner operations | `application_context/note_app_owner.go`, `note_app_owner_ops.go` |
| Share-side resolver and `SharedNoteExposure` | `application_context/note_app_share.go` |
| Lint and syntax check (leaf package) | `noteapplint/` |
| Share routes, frame, shim | `server/share_note_app.go`, `server/note_app_frame.go`, `.css`, `note_app_frame_shim.js`, `server/share_server.go` |
| Owner routes | `server/note_app_owner_routes.go`, `server/routes_openapi.go`, `server/authz_policy.go`, `server/route_body_limit.go` |
| Host bridge | `public/noteAppHost.js` (hand-written, not in the Vite bundle). The note page's preview frames and the share page's app frames (`sharedApp.tpl`) carry `data-src`, not `src` (the share page's frame never starts without JavaScript, and its `<noscript>` line says so; `a frame that navigates itself after a late host attach` and the no-JavaScript spec in `note-apps-visitor.spec.ts` pin both): `attach` starts a frame after its load listener is wired, so a frame cannot navigate itself away before the host is counting its loads. `attach` returns `detach()`, which removes the page-level listeners and the toast's scroll padding when a preview section is unmounted or mounted again. |
| Note page UI | `src/components/blocks/blockApp.js`, `templates/partials/blockApp.tpl` |
| Share page | `templates/partials/blocks/sharedApp.tpl`, `templates/shared/` |
| MCP | `server/mcpserver/app_tools.go`, `appguide.md`, `appguide.go`, `appexamples/`, `confirm_hooks.go`, `safety.go`, `tools.go` |
| Human-confirmed flag | `auth/context.go` (`WithHumanConfirmation`, `HumanConfirmed`) |

## Trust model

Three parties:

- **The author** (a person or an agent) writes the code and proposes grants. The author is trusted with nothing: saving never exposes data.
- **The approver** is a person who reviewed the code and grants and clicked Approve in a browser session, or answered an MCP form-elicitation confirmation. The approver is trusted with the exposure.
- **The visitor** holds the share link. The visitor is anonymous and untrusted.

Four guarantees the design delivers (the plan calls them G1 to G4):

1. **Visitors get only what is granted.** A visitor reaches only enabled grants that are approved for the published code, through the bridge, inside each grant's fields, permissions and limits. This holds with sign-in on or off.
2. **Visitors never get more than the approver.** With sign-in on, a visitor acts as the account that shared the note, and a grant serves only while that account is also its approver. With sign-in off, the actor is the implicit administrator.
3. **A person approves every widening.** Two paths can approve: a cookie browser session (CSRF applies), and an MCP dispatch whose form-elicitation confirmation succeeded. Nothing an agent does can widen exposure without one of them. Sharing is a widening too: with sign-in on, `ShareNote` over the share route and `RotateNoteShare` go through the same gate (`requireHumanToShare`) whenever they would turn on an enabled grant, because an approval made with `share: false` is otherwise finished by whoever shares the note.
4. **Narrowing never needs approval.** Narrowing, pausing, disabling and removing take effect at once.

### What each approval path proves

- A **cookie session** proves a browser the user is signed in to made the request.
- An **MCP confirmation** proves the client completed the elicitation round trip, not that a person read it. A client that auto-accepts, or a program that holds the user's token and answers the elicitation over raw HTTP, can approve. This is the trust every destructive MCP operation already places in the client. `-note-apps-browser-approval` (strict mode) removes this path for approvals: `requireHumanApproval` and `requireHumanToShare` (`note_app_owner.go`, both on `humanGateOpen`) then admit only a cookie session, and the MCP server refuses `enableNoteAppGrants` and `resumeNoteApp`, and `shareNote` and `rotateNoteShare` when `gateBinds` says the note holds a grant they would turn on, before any elicitation (`Options.BrowserApprovalOnly`, `server/mcpserver/tools.go`), answering with the absolute approve link. Turning strict mode off is guarded the same way: `GuardNoteAppsStrictMode` refuses a set to anything but `1`, and a reset, unless the caller is a cookie session (`TestNoteAppOwner_StrictModeCanOnlyBeLoosenedFromABrowserSession`), so a bearer token can tighten it and never loosen it.
- A **bearer token on REST** is refused when sign-in is on.
- With **sign-in off** there are no identities. A script that calls the REST API is indistinguishable from the owner, so the enable route is open. The gate still holds for MCP agents and for the UI. This is a documented boundary, and the note page says so. Strict mode needs sign-in: `main.go` refuses to start with the flag set and sign-in off, and `NoteAppsBrowserApproval()` is false whenever sign-in is off.
- A program that drives the owner's own logged-in browser acts as the owner in either path. No approval UI can tell it apart.

### What the approval does and does not cover

- Approval covers the **code** (pinned by a content hash), the **grant configs** (pinned by `id` and `version`) and the **sharer**.
- A query grant is a **live query**. Approval covers the query and its scope, not the rows. Anyone who can add a matching entity inside the scope group adds a visitor-visible row with no new approval.
- Approved code is trusted with whatever visitors type, including write-only fields. A sandboxed frame can still navigate itself, and CSP has no `navigate-to`, so a malicious app could carry that input out. What the code can read is bounded by the grants, and the code is pinned.
- Entries are ordinary notes. Another shared surface over the same group (a table or references block, an `[mrql]` shortcode on another shared note) can show them, private fields included.
- Plugins see visitor input: entries are created through `CreateOrUpdateNote`, so `before_note_*` and `after_note_*` hooks run. Plugins cannot touch the app tables.

## Invariants

Each invariant names what enforces it.

### 1. Visitor rights are chosen in exactly one place

Every visitor and preview call gets its principal from `appPrincipalFor` (`note_app_context.go`), which returns an `appActor`. Every dispatcher operation is a method on `appActor` and reaches the database only through `actor.ctx`. `ShareReaderFor` is never used for apps: it returns the context unchanged for a share with no recorded sharer, which would run an app with the implicit administrator's rights. `appPrincipalFor` refuses such a share (`unavailable`), and also a deleted or disabled sharer. A guest-role sharer can read but not write.

- `internal/arch/note_app_actor_test.go`: `TestNoteAppActorBuiltOnlyByAppPrincipalFor` (no other function contains an `appActor{...}` literal), `TestNoteAppDispatchReachesTheDatabaseOnlyThroughTheActor` (in `note_app_dispatch.go` only the entry point `DispatchNoteAppCall` may take or receive a `*MahresourcesContext`, touch a `.db` field or build a context), `TestNoteAppFilesNeverCallShareReaderFor`, and `TestNoteAppActorRulesFixtures` (positive and negative fixtures for the three rules).
- Behaviour: `TestNoteAppDispatch_AuthPrincipal`, `TestNoteAppDispatch_ScopedSharer`, `TestVisitorMatrix_SignInOn`.

### 2. Only the store writes the grant tables

Only `note_app_store.go` and `note_app_context.go` may name `NoteAppGrant`, `NoteAppPublished`, `AppEntry`, `NoteAppHealth`, `NoteAppCheck` or `NoteAppControl` in a write (`Create`, `Save`, `Update*`, `Delete`, `Exec`, `Clauses`) or in raw `INSERT`, `UPDATE`, `DELETE` SQL. No copy path, present or future, can carry grants: group export and import, note duplication and Note Type templates carry block content only, so an imported or copied app has zero grants.

- `internal/arch/note_app_grants_writer_test.go`: `TestNoteAppTablesWrittenOnlyByTheStore`, `TestNoteAppWriterRuleFixtures`.
- `TestNoteApp_ExportDuplicateAndImportNeverCarryGrants` (`application_context/note_app_export_test.go`).
- A replace import deletes blocks with one statement, so it releases app rows through a hook the groupio facade sets (`groupio/apply_import.go`, `application_context/groupio_facade.go`).

### 3. Plugins cannot reach the app tables

`mah.db` offers typed entity functions and an MRQL executor, no raw SQL. Nothing in `plugin_system/*.go` or `application_context/plugin_db_adapter*.go` may name a note-app model or table or run `Raw`, `Exec` or `Table`.

- `internal/arch/note_app_plugin_isolation_test.go`: `TestPluginsCannotReachTheNoteAppTables`.
- `TestNoteAppPlugins_HooksSeeVisitorInputAndThePanelNamesThem`.

### 4. Saved SQL never sees the app tables

The six tables are classified unreadable in `models/saved_sql_tables.go`, so the read-only saved-SQL role cannot read grants, published code, visitor cookie hashes or opaque entry ids.

- `models/saved_sql_driver_test.go`, `server/api_tests/saved_sql_hardening_test.go`, `saved_sql_role_pg_test.go`.

### 5. The human-confirmed flag has one setter

`auth.WithHumanConfirmation` is called only in `server/mcpserver`, in the confirmed branch of `runOp`, on a derived request used for that one dispatch and only for operations in the `humanGated` set (`enableNoteAppGrants`, `resumeNoteApp`, `shareNote`, `rotateNoteShare`). The shared request is never mutated. An MCP dispatch is itself a bearer request, so each gated handler (`humanGateOpen`) admits a cookie session first, and only then, outside strict mode, a request that carries `HumanConfirmed`. The two share operations are gated only for a note that holds an enabled grant (`FirstEnabledNoteAppGrantBlock`): `RequireHumanToShareNote` binds when the note is not yet shared, `RotateNoteShare` when the caller is not the sharer and approved an enabled grant, and `gateBinds` (`confirm_hooks.go`) mirrors both so strict mode refuses exactly those calls. No HTTP input can set a Go context value.

- `internal/arch/human_confirmation_setter_test.go`: `TestOnlyMCPServerSetsHumanConfirmation`.
- `server/api_tests/mcp_human_confirmed_test.go`: `TestMCP_HumanConfirmedSurvivesTheChain` runs with sign-in on and a real bearer token behind the real middleware chain (`server.BuildRequestChain`). A confirmed gated call sees `true`. A confirmed call outside the set, a declined or cancelled one, a client that cannot elicit, and direct REST calls carrying confirmation-looking headers do not.
- `TestNoteAppShareGate_REST`, `TestNoteAppShareGate_RotateTakeover`, `TestNoteAppShareGate_MCP` (`note_apps_share_gate_test.go`).
- `TestNoteAppOwner_HumanGate`, `TestNoteAppOwner_MCPConfirmedEnableAndStrictMode`, `TestNoteAppOwner_StrictModeRefusesTheMCPPathAndSettingIsUnavailableWithoutSignIn`.

### 6. A person's "yes" enables exactly what the message described

The confirmation message is built by the server (`confirm_hooks.go`, keyed by operation ID, so a named tool and `call_operation` show the same text) from the stored rows the arguments pin. It is not itself sealed. The sealed challenge binds `blockId`, `contentHash`, every grant `{id, version}`, `share` and `acknowledgeCheck`. The enable transaction takes a write lock on the block row, re-reads the draft, compares its hash, and enables each grant with a conditional write (`ApproveNoteAppGrantRows`: `id` and `version` pinned, exactly one row or `ErrNoteAppGrantStale`). Any mismatch is 409 `stale` and nothing changes. A hook that finds the state moved fails the call before any elicitation is sent.

- `TestMCPNoteAppConfirm_*` (`server/api_tests/mcp_note_app_confirm_test.go`, with a Postgres variant): message order and content, `StaleStateFailsBeforeAnyElicitation`, `AnswerIsBoundToTheArguments`, `DeclineAndCancelChangeNothing`, `RefusalShowsTheSameText`, the 20-grant message fitting the first 5 KiB and the 8 KiB cap, `EveryGrantKeepsItsGroupAndFieldsOrTheCallIsRefused` (a 4 KiB MRQL on the first of 20 query grants), `QueryGrantsShowTheirWholeMRQLOrAreRefused` (one 4 KiB query is shown whole, three are refused before anyone is asked), and `TestAssembleEnableMessageAlwaysShowsEveryGrantsMinimalDetail` (refuse rather than drop a grant).
- `TestApproveArgumentsPassTheGuardsAndBindTheHash`, `TestNestedGrantConfigReachesTheHandlerUnchanged` (`server/mcpserver/app_tools_catalog_test.go`).
- `TestNoteAppOwner_ConditionalApproveWrite`, `TestNoteAppOwner_ApproveShareRollsBack`.

### 7. Visitors run only published code

The block's `content` is the draft. `note_app_published` holds the copy a person approved. The frame route serves the published copy, or a fixed script-free page when nothing is published. A grant serves only while `approved_content_hash` equals the published hash, so publishing new code re-pins only the grants named in that approval. The share page's own HTML never contains fragment HTML, only an iframe that points at the frame route. The draft preview runs unreviewed code against a sample-data dispatcher that never reads or writes entities, and the iframe is `inert` until the owner clicks Interact with draft.

- `TestShareApp_FrameServesPublishedNotDraftAndFixedPageUntilPublished`, `TestMCPNoteApps_StaleApprovalRecoversAndEditsKeepVisitorsOnOldCode`, `TestNoteAppDispatch_DraftMode`, `TestVisitorMatrix_*` (the "approved for old code" grant state).

The draft save is a compare-and-set too: `UpdateNoteAppContent` writes to the block row first (the lock approve and the grant save take), re-reads the draft, compares `baseHash` and writes in that one transaction, so two saves that read the same draft cannot both apply (`TestNoteAppOwner_ContentBaseHashIsAtomic`, with a Postgres variant). MCP `update_app` takes the same optional `baseHash` (`TestMCPNoteApps_UpdateAppRefusesAStaleBaseHash`).

**Lock order.** Every write that locks more than one note app row takes them in one order: the note row (`LockNoteRow`), then the block row, then the grant rows. Each path takes the subset it needs, in that order. Approve takes all three. Unshare takes the note row and then the grants (it never writes the block). Saving content takes the block row and then the grants. Saving grants (`PutNoteAppGrants`, not a dry run) and disabling grants by name take the note row, the block row and then the grants: a narrowing save keeps an enabled grant enabled by writing the old state back after the replace, and on Postgres a disable or an unshare that committed between its read and that write was undone by it. The write back is also conditional on the version the save itself wrote (`SetNoteAppGrantStateAtVersion`), so a change that still gets in leaves its state alone (`TestNoteAppOwnerPG_NarrowingSaveCannotUndoADisable`, which holds a save at `put-grants:before-write` while a disable runs, and `TestNoteAppOwnerPG_GrantStateWriteBackIsConditionalOnItsVersion`). `DeleteNoteAppRowsForBlock` takes the note row and the block row itself before it touches a grant, so a block delete, a note delete (`deleteNoteInTransaction`, which also takes the note row before it deletes the note's own entry row) and a replace import all follow it. Before this a delete took the grants first and deadlocked with an approval on Postgres (`TestNoteAppOwnerPG_DeletesLockNoteThenBlockThenGrants`, which holds an approval at `approve:locked` and proves the delete has locked no grant). SQLite cannot tell the orders apart, because it serializes writers at BEGIN.

**Creating an app runs no plugin hook while its transaction is open.** `CreateNoteApp` writes the note, the block, the dedicated groups and the grants in one transaction. Its before-hooks (`before_note_create`, `before_group_create` for each `"groupId": "new"` grant) run first, outside it, through the first halves of `CreateOrUpdateNote` and `CreateGroup` (`prepareNoteWrite`, `prepareGroupCreate`); the transaction runs the second halves (`writeNote`, `writeGroup`), and the after-hooks it raises wait for the commit (`deferredPluginHooks`) and are dropped on a rollback. A hook therefore never waits on a lock its own caller holds (the group tree lock a note's placement takes, #226; the SQLite writer lock), and keeps every capability it has on other paths. The transaction takes the group tree lock in shared mode first, re-derives the caller's scope under it (`rescopeTx`), re-checks an existing note and validates the grants again, so neither a stale binding nor a before-hook's deletion can make it commit a dangling reference (`TestNoteAppCreatePG_NoHookRunsWhileTheTransactionIsOpen`, `TestNoteAppCreateHooksCanMoveGroups` and its `_Postgres` twin, `TestNoteAppCreateRefusesRowsAHookRemoved`, `TestNoteAppCreateOnANoteMovedOutOfScope`, `TestNoteAppOwner_CreateHoldsAfterHooksUntilTheCommit`).

The one write that reaches past the block it holds is `noteAppDemoteConflictingQueries`: saving or approving a collection grant demotes enabled query grants in other blocks and notes. It takes no lock on those blocks. The order is: the caller's own locks as above, then the foreign grant rows in ascending grant id (the scan is `ORDER BY g.id`), so two saves in different blocks that reach the same pair of foreign grants take them in the same order. Each write is `UPDATE ... WHERE id = ? AND version = ?` (`DemoteNoteAppGrantToPending`); a grant whose version moved since it was judged is read again and judged again, so a concurrent save is never overwritten from a stale read and the demote never lands on the version that save wrote (`TestNoteAppPrivate_DemoteIsConditionalOnTheVersionItJudged`, also on Postgres).

### 8. Approvals are pinned to the sharer

With sign-in on, a grant serves only while `ShareCreatedByUserId` equals the grant's `approved_by_user_id`. Rotating as another account, and approving with `share: true` over another account's share, change the sharer; in the same transaction every enabled grant on the note that the new sharer did not approve goes back to `pending` (`ResetNoteAppGrantsNotApprovedBy`, the same reset unsharing does, version bump included, so an approval prepared before the takeover is stale and the person approving reads the versions again). Without it a later change back to the old sharer would bring the old approvals back without anybody approving. Rotating as the current sharer changes no approval. An approval made with sign-in off stores `NULL` as approver (`noteAppActingUser`), so after sign-in is turned on it never matches a sharer and fails closed. Approving with `share: true` over another account's share re-stamps the sharer in the same transaction as the approval. The Approve dialog sends it for you, and the REST route does only when asked.

- `TestNoteAppEdge_RotateByAnotherAccountNeedsANewApproval`, `TestNoteAppEdge_RotateAwayAndBackDoesNotReviveOldApprovals`, `TestNoteAppEdge_ApproveTakeoverWithdrawsTheOldSharersApprovals`, `TestNoteAppOwner_SharedByAnotherIsAProblemUntilApprovedAgain`, `TestNoteAppOwner_ApproveWithShareTakesTheShareOver`, `TestNoteAppEdge_ShareNoteOnASharedNoteKeepsTheSharer`, `e2e/tests/auth/note-apps-approve.spec.ts`.

### 9. Unsharing resets approvals, transactionally

`UnshareNote` clears the share fields and moves every enabled grant of the note's app blocks to `pending` in one `WithTransaction`. `BulkUnshareNotes` and `/admin/shares` go through it. Configs, published code and entries are kept.

Deleting a shared note's last app block fails closed the same way. `SharedNoteExposure` shows the whole note when no app block is left, so `DeleteBlock` counts the note's remaining app blocks after removing the block (the note row is already locked by `DeleteNoteAppRowsForBlock`) and, when none is left on a shared note, calls the same `unshareNoteInTx` that `UnshareNote` uses, inside the delete's transaction. The note page's delete prompt and the MCP `deleteBlock` confirmation say "This note is shared. Deleting its last app also stops sharing the note." Tests: `runNoteAppDeletingTheLastAppUnshares` and `runNoteAppDeletingTheLastAppIsOneTransaction` (SQLite and Postgres), `TestMCPNoteAppConfirm_DeletingTheLastAppBlockOfASharedNote`, and the editor E2E.

- `TestNoteAppOwner_UnshareIsOneTransaction` (injects a failure between the two writes), `TestNoteAppOwner_UnshareResetsEnabledGrants`.

### 10. App notes share only their apps

A note with at least one app block renders its name and app blocks and nothing else: no description, other block, attached file, Note Type template or plugin shortcode output. `SharedNoteExposure(note)` decides, the share renderer renders by it, and each rendered item carries `data-share-item`. The Note Type's header (`CustomShareHeader`, else `CustomHeader`) and `CustomShareFooter` are items of their own, chosen by `NoteType.ShareHeader` and `ShareFooter`. Every pre-existing `/s/{token}/...` route calls `s.appOnly(note)` first and answers 404 for such a note.

- `TestShareApp_EveryLegacyTokenRoute404sForAnAppNote` walks the share router with `mux.Router.Walk`, so a new share route that forgets the guard fails it.
- `TestShareApp_PageMarksEqualSharedNoteExposure`, `TestShareApp_EveryBlockTypeOnTheSharePageIsInTheExposure`, `TestShareApp_NoBlockTypeLeaksIntoAnAppNote`, `TestShareApp_ExposureCoversTypeTemplateHeader`.

### 11. Narrowing is one function, checked against its own list

`ClassifyAppGrantChange` and `isNarrowing` compare **effective** configs (defaults materialized, sets in canonical order), never raw JSON. The list in the header comment of `note_app_narrowing.go` is the single source. Anything outside it is widening and sets the grant to `pending`. A label-only change is neutral (version up, state kept).

- `application_context/note_app_narrowing_test.go`: a table test for every line of the list both ways, `TestIsNarrowing_DefaultsAreEffectiveValues`, `TestIsNarrowing_PropertyMutationsMatchTheList` (random single-field mutations: any mutation outside the list must classify as widening), `TestIsNarrowing_MutationCatalogCoversEveryRuleOfTheList`.

### 12. The summary shows everything that exposes

`SummarizeAppGrant` renders the plain-language summary server-side, from the saved or dry-run config, for the panel, the REST responses and the MCP confirmation. It escapes, keeps each line single and prints the MRQL verbatim.

- `TestSummarizeAppGrant_PropertyEveryExposureValueAppears` (every permission, field name, `private` and `required` flag, limit, scope, group, note type and tag name, the full MRQL, params and the rows-reachable figure).

### 13. Grant configs and visitor calls use exact keys

Owner bodies, grant objects, call bodies and field payloads are decoded with `decodeExactObject`: no case or Unicode folding, unknown and repeated keys refused. A visitor key that matches a declared field only after folding is unknown.

- `TestAppGrantKeyTable_ValidatorAcceptsExactlyTheseKeys`, `TestVisitorAttacks_Write`, `TestNestedGrantConfigReachesTheHandlerUnchanged`.
- Drift: `server/mcpserver/app_guide_test.go` checks that `app_guide`, the tool descriptions and `AppGrantKeyTable` name the same keys, and that every `mah.*` method in the shim is documented.

### 14. Private fields never reach a visitor

A `private` field is writable but never returned: not by `list`, nor in the answer to `create` or `update` (`appEntryView` skips them). `info` does list a private field, by name and with `private: true`, because the app needs to know the input exists; it never carries a value. A private field cannot be `searchable` (so it never reaches the generated description, which query grants can project). A save that makes a searchable field private, removes it, or removes `searchable` from it rewrites the generated description of every existing entry of that grant (all sources, batches of 500, up to the 10,000-entry cap) in the same transaction (`noteAppRegenerateEntryDescriptions`), whether the grant stays enabled or goes pending; a description left with no searchable field is cleared. A query grant that projects `meta.<k>`, or sorts by it with a static `ORDER BY` (the ranking would reveal the values), is refused when `k` is private in a collection grant it could reach, at save, when a collection grant makes a field private (the conflicting query grant goes pending), and at call time (`TestNoteAppDispatch_PrivateFieldAfterMove`: a group moved into a query's scope after both were approved).

At call time a query that references a private key anywhere in its filter (`appQueryWhereMetaKeys`: every comparison, `IN` and `IS` on `meta.<key>`, whatever the operator, whether the value is a `$param` or a fixed literal, under `AND`, `OR` or `NOT`), or sorts by one with a fixed `ORDER BY`, is refused as unavailable before it runs, because the rows that match a probed value (or their order) show it even with the key dropped from every row. Saving (`checkQueriesAgainstPrivateFields`) and approving (`noteAppQueryPrivateProblem`, through `appQueryPrivateConflicts`) apply the same key set (`TestNoteAppPrivate_FixedWhereCannotProbeAPrivateKey`, `TestNoteAppPrivate_SaveAndApproveRefuseAFixedWhereOnAPrivateKey`). The check reads only grants and entries (`noteAppScopedEntryPrivateKeys`: keys private in a grant, in any state, that has an entry whose note is inside the query's scope), never the rows the query matched, so a probe answers the same whether or not anything matched. Approving a query grant re-runs the save-time conflict check and refuses with 422 `private_field` when the query now reads a private key (a collection approved or moved since the save). The marker that says which keys of an entry note are private is its grant's config, so removing the collection grant (or turning it into a query grant) would drop it. The same holds when a save keeps the collection grant but stops declaring a private field. `PutNoteAppGrants` therefore refuses such a save with 409 `private_entries` while entries hold values for the lost private keys, and with `stripPrivateFields: true` removes those keys from the entry notes first (`StripNoteAppEntryMetaKeys`), in the save's transaction. The strip is irreversible, so over MCP `effectiveSafety` makes a real `putNoteAppGrants` with `stripPrivateFields` destructive (a dry run is not), and its confirmation hook runs the same save as a dry run to say how many entries lose which keys (`strips` in the response). A field that stays declared is not stripped: making it public is a widening, so the grant goes back to pending and the owner re-approves it. Deleting the app block, deleting the note that holds it and a replace import all reach `DeleteNoteAppRowsForBlock`, which strips the private keys of every collection grant's live entries (with the scope filter lifted, since the entry group may be outside the deleter's subtree) before it deletes the grants. That path is not refused, because the delete is the owner's intent; `GET /v1/note/app` reports `privateEntryCount` (entries in groups the caller can see) so the UI prompt (`deletePrompt`) and the MCP `deleteBlock` confirmation can say how many entries lose private fields. A private key also stays hidden for any note that has an `app_entries` row under that collection grant, wherever the note now sits (`noteAppEntryPrivateKeys`), not only for notes whose group is inside the query's scope. Saving or approving a collection grant takes enabled query grants in other blocks and notes that project or probe a now private key back to pending (`noteAppDemoteConflictingQueries`), and the panel shows "This query now projects a private field" for them.

- `TestValidateAppGrants_QueryCannotProjectAPrivateFieldOfACollection`, `TestVisitorAttacks_Read`, `TestNoteAppPrivate_QueryParamCannotProbeAPrivateKey`, `TestNoteAppPrivate_PrivateKeyFollowsTheEntry`, `TestNoteAppPrivate_SaveDemotesQueriesElsewhere`, `TestNoteAppPrivate_RemovingACollectionGrantProtectsItsPrivateKeys`, `TestNoteAppPrivate_RemovingAPrivateFieldProtectsItsEntries`, `TestNoteAppPrivate_DeletingTheAppStripsPrivateEntryKeys`, `TestMCPNoteAppConfirm_DeletingAnAppNamesThePrivateEntryFields`, `TestNoteAppPrivate_FieldChangesThatKeepTheMarkerNeedNoFlag`, `TestNoteAppOwner_RemovingAGrantWithPrivateEntriesNeedsTheFlag`, `TestNoteAppPrivate_ProbeAndOrderAreUniformAfterAMove`, `TestNoteAppPrivate_ApproveRefusesAQueryOnAPrivateKey`, `TestNoteAppPrivate_NarrowingRegeneratesEntryDescriptions` (each also on Postgres).

### 15. A query grant reads inside one group, as a read-only guest

A query runs under a derived principal, `{Role: guest, ScopeGroupID: scopeGroupId}`, on `WithMRQLPrincipal`, so the existing confinement (the scope CTE and `TranslateOptions.VisibleRootID` for every join) applies in both auth modes and the query path cannot write. `scope: "everything"` runs as the sharer's own principal and is allowed only while the sharer is unconfined, both at save and on every call. Visitor `$param` values are bound as values with strings forced through `AppForceStringParam`, so `"5"` stays a string. A `$param` may only be compared against a projected field, `TEXT ~ $param` is refused, so is a regular-expression operator (`~*`, `!~*`) against a `$param`, and `LIMIT`, `OFFSET`, `SCOPE`, `scope` conditions, `GROUP BY`, summaries (aggregates with no `GROUP BY`), `SIMILAR TO` and `ORDER BY RANDOM()` are refused. So is every field that tests rows through a link (`ownResources`, `ownNotes`, `notes.name`, `groups.meta.x`; `mrql.ReadsLinkedRows`), because the answer would describe rows the grant does not return.

A query is not refused for reaching the group of a collection grant whose visitors list only their own entries (in any app), because that is a legitimate dashboard, but it shows every visitor everyone's entries. `noteAppOwnReach` (`note_app_store.go`) finds those grants for each query (the same block's grants as saved, plus every other app's stored collection grants with `list` and a `listScope` other than `all`), `AppSummaryNames.OwnReach` carries them, and `summarizeQuery` adds a bold line per grant ("Visitors see every visitor's entries in group “X” (#id) through this query, although grant “Y” shows each visitor only their own", five at most) and a marker in the headline and the brief, so the MCP confirmation and the Approve dialog (which renders the same summary lines, bold when `strong`) both show it.

- `TestSummarizeAppGrant_QueryReachingAnOwnScopedGroupSaysSo`, `TestNoteAppOwnReach_SummaryWarnsAndConfirmationCarriesTheMarker`, `TestNoteAppOwnReach_AllScopedAndWholeSystemQueries`.
- `TestNoteAppDispatch_Queries`, `TestNoteAppDispatch_ScopedSharer`, `TestValidateAppGrants_QueryRules`, `TestValidateAppGrants_QueryScopeRules`, `TestVisitorAttacks_Read` (a scoped grant never returns a row outside its subtree, even when the MRQL names such rows directly).

### 16. Create reserves a slot under a row lock

`maxEntries` is race-free on both databases. `create` runs in three steps: reserve, create, commit or release.

- Reserve is a short transaction that starts with a write to the grant row (an `UPDATE`, which takes the row lock on Postgres, and `BEGIN IMMEDIATE` serializes on SQLite). Still holding the lock it re-reads the grant, published hash, token, pause flag and sharer. It counts entries joined to a live note plus reservations younger than 5 minutes (`noteAppReservationTTL`), and inserts an `app_entries` row with a null `note_id`.
- The entry is created through `CreateOrUpdateNote` outside any transaction, so hooks, mentions, the activity log and `CreatedByUserId` stamping all run.
- The same checks run again after the create. If a pause, revoke or sharer change landed meanwhile, the entry note is deleted and the visitor gets `forbidden`.
- Cleanup (releasing a reservation, the compensating delete) runs on `context.WithoutCancel` with its own 10 s limit, so a disconnected visitor cannot strand either.
- A create that outlives its reservation re-inserts the `app_entries` row at commit. `maxEntries` can then be exceeded by at most the number of such over-long creates.

Update and delete run the same checks while holding a per-entry in-process lock, immediately before the write. A revocation that commits during that one statement can miss it. The lock is per process.

- `TestNoteAppDispatch_MaxEntriesRace`, `TestNoteAppDispatch_RevokeMidCall`, `TestNoteAppDispatch_ParallelUpdates`, `TestNoteAppUpdateEditorSetsEveryNoteEditorField` (fails if `NoteEditor` gains a field the update path does not carry through), run with the `postgres` tag too (`note_app_dispatch_pg_test.go`).

### 17. Cleanup is explicit Go code, not cascades

Postgres migrates with foreign keys disabled, so a declared cascade does nothing there. `DeleteBlock`, `deleteNoteInTransaction`, bulk note delete and `ReplaceNoteAppGrants` delete the dependent rows explicitly, in the same transaction. The FK declarations stay as documentation and as a second line of defence on SQLite. Orphan `app_entries` rows never count toward `maxEntries` or appear in a list, whether or not a cascade fired. Deleting an entry note through any path frees its slot.

`ReplaceNoteAppGrants` drops the `app_entries` rows of a grant the new set does not name, which unlinks live entry notes from the app (the owner's entries view, a visitor editing their own entry and `maxEntries` all read those rows). It does so silently, so the save that reaches it is the one that asks: `PutNoteAppGrants` counts the live entries of every grant it removes (a rename is a removal and an addition) and refuses with 409 `grant_has_entries` unless the body says `dropEntries`. Over MCP `effectiveSafety` makes a real save with `dropEntries` destructive, and its confirmation hook reads `drops` from the same save run as a dry run. When a save needs both flags, `private_entries` is raised first.

- `TestNoteAppStore_PublishControlsAndCleanup`, `TestNoteAppDispatch_DeleteCleanup`, `TestNoteAppOwner_RemovingAGrantWithEntriesNeedsDropEntries`, `TestMCPNoteAppConfirm_DroppingEntriesNeedsAConfirmation`.

### 18. Uniqueness is created explicitly

GORM's `AutoMigrate` never adds a unique index to an existing table, and an `ON CONFLICT` against a missing one fails on Postgres. `EnsureNoteAppIndexes` creates `(block_id, name)` on grants, `(grant_id, note_id)` on entries, `public_id`, and `(block_id, content_hash)` on checks, idempotently.

- `TestEnsureNoteAppIndexes_UpgradesATableMissingTheUniqueIndex`, `TestNoteAppGrant_NameIsUniquePerBlock`, `TestAppEntry_UniquenessAndReservations`.

### 19. The frame is the only place app code runs

The frame route's headers are fixed and pinned to the character: `Content-Security-Policy: sandbox allow-scripts allow-forms; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'`, no `X-Frame-Options`, `nosniff`, `Referrer-Policy: no-referrer` (the URL holds the share token), `Cache-Control: no-cache` and an `ETag` of the published hash plus `noteAppWrapperVersion`. The sandbox in the CSP gives an opaque origin even when the URL is opened directly. The iframe element also carries `sandbox="allow-scripts allow-forms"`. The host bridge accepts messages only from its own iframe's window, rebuilds each request from a fixed key set (`id`, `grant`, `op`, `args`), shows every refusal itself, and replaces a frame that navigates itself.

- `server/note_app_frame_test.go`: `TestNoteAppFrameHeadersArePinned`, `TestNoteAppFrameETag`, `TestNoteAppWrapperVersion` (fails until `noteAppWrapperVersion` is bumped when the shim, CSS or wrapper markup changes), `TestNoteAppFrameDocumentShape`.
- `e2e/tests/note-apps-frame.spec.ts` (Chromium) and `note-apps-frame-engines.spec.ts` (Firefox and WebKit, the `engines` project).

### 20. Stored visitor text stays inert

Visitor values are stored as `Meta` strings and as the note name, and the note name goes through the same sanitizing and validation as any note name. The generated search description keeps letters, digits, combining marks and spaces literally and writes every other character as an HTML numeric entity, and drops format and control characters, so the markdown, mention, shortcode and template pipeline sees plain words.

- `TestNoteAppDescriptionEncodingRoundTrips`, `TestNoteAppDispatch_SearchableDescription`, and the inert-text cases in the visitor attack and edge-case tests.

### 21. Owner routes need the right to edit the note, reads included

`RequireNoteEditable` combines the subtree check with `principal.CanWrite()`. `authz_policy.go` classifies every new route explicitly (`capRead` for the three GETs, `capWrite` for every mutation), and the application-layer check carries the weight for the GETs.

- `TestRequiredCapability_NoteAppOwnerRoutes` (`server/authz_policy_note_apps_test.go`), `TestNoteAppOwner_EveryRouteRefusesGuestReadOnlyAndOutOfSubtree`, `TestNoteAppOwner_DraftHTMLIsNotSentToViewersWhoCannotEdit`.

### 22. Lint is a leaf package

`noteapplint` imports nothing from the module except `constants`, because both `application_context` and `server/mcpserver` call it. A script is parsed with esbuild's Go API (`api.Transform`, no output): a classic script is wrapped as `(function(){...})` so `import`, `export` and top-level `await` are errors as in a browser, and a module script is parsed as ESM. Errors fire only on static certainty (an unlabelled control, an `<img>` without `alt`, a nameless button, `<main>` or document tags in the fragment, a writing form with no live region, a script that does not parse). Whatever lint cannot decide is a warning, and the runtime check in the draft preview covers the rest.

- `internal/arch/layering_test.go`: `TestNoteAppLintStaysBelowItsConsumers`.
- `noteapplint/lint_test.go` (`TestSyntax_ClassicVersusModule`, `TestSyntax_HugeScriptParsesQuickly`), `TestNoteAppLintWiring`.

### 23. Primary-server GETs stay side-effect free

A self-navigating frame's first request leaves before the host can replace it, and it carries no cookie for the main server (opaque origin, `SameSite`). This feature relies on every main-server GET being read-only, as the project's conventions already require. There is no test of this rule here: a state-changing GET would be a bug elsewhere.

## Data model

- `note_app_grants`: `id`, `block_id`, `name`, `kind`, `label`, `config` (the effective config JSON), `state` (`pending`, `enabled`, `disabled`), `version` (up on every saved config or label change), `approved_by_user_id`, `approved_at`, `approved_content_hash`, `approved_label`. A removed and re-added name gets a new `id`, so an approval of the old row never matches the new one.
- `note_app_published`: `block_id` (primary key), `content_hash`, `content`, `published_by_user_id`, `published_at`.
- `note_app_controls`: `block_id`, `paused`, who and when. It is a table of its own, not a field in the block's content or state, because the generic block routes write those and a bearer token could clear the flag there and skip resume's human gate.
- `note_app_health`: counters by fixed code and the last 10 distinct `(class, line, col)` tuples, 24 hour window. No free text and no visitor identifiers.
- `note_app_checks`: the draft preview's runtime accessibility result per `(block_id, content_hash)`.
- `app_entries`: `grant_id`, `note_id` (null while a reservation), `public_id` (128 random bits as 26 lowercase base32 characters, so a visitor learns nothing about note IDs), `visitor_hash` (SHA-256 of the `mah_v` cookie), `source` (`visitor` or `preview`).

The content hash is SHA-256 over the UTF-8 bytes of `title`, `lang` and `html`, in that order, each prefixed by its byte length as an 8-byte big-endian integer, with the default `lang` applied, so no two contents share an input. One function (`block_types.AppContent.Hash`) computes it for review, `get_app` and publish.

## Rejected alternatives

- **An owner-set "agent allowance" so agents get live links without a per-app human confirmation.** The user was asked on 2026-12-14 and chose to keep the human confirmation. An agent on a client that can confirm goes from nothing to a live link with one answer, and any other client ends at an approve link. No bypass exists, matching agents.md for destructive MCP operations.
- **Running the app in the page with the viewer's session.** The app must never act as the viewer, which matters most in the owner's own view. The frame has an opaque origin and no network, and the bridge is its only data path.
- **Grants inside the block's content or state.** Editing HTML could then touch grants, and the generic block routes would write them. Grants have their own table, routes, safety class and log entries.
- **A new storage layer for entries.** Entries are Notes, so they are searchable, taggable and MRQL-able with no new storage.
- **Serving the draft to visitors, or approving by hash alone.** Approval publishes: the reviewed bytes are copied to `note_app_published` in the same transaction as the grant approval, so what visitors run is exactly what a person saw.
- **Checking the draft hash with a conditional `UPDATE`.** The hash cannot be computed in SQL. The publish transaction instead starts by writing the block row (a real change, so nothing treats it as a no-op), which takes the row lock on Postgres and serializes on SQLite. It then reads, hashes and compares. A concurrent content write waits for the publish.
- **Relying on FK cascades for cleanup.** Postgres migrates with foreign keys disabled here. See invariant 17.
- **`ShareReaderFor` for visitor principals.** It returns today's unchanged context for a legacy share. See invariant 1.
- **Pausing by a flag in the block's content.** See `note_app_controls` above.
- **A grant on the query that lets visitors supply text for `TEXT ~`, or compare a `$param` against an unprojected field.** Both would let a visitor probe values they are never shown.
- **Aggregate (`GROUP BY`) query grants, visitor uploads, visitor identity, CAPTCHA, outbound network and plugin-defined grant kinds.** Out of scope for the first version. A dashboard is a list of rows with tallies computed in the page.
- **Dropping `frame-ancestors` on the frame route.** It was the planned fallback if an engine resolved `'self'` against the sandboxed opaque origin and refused the frame. The pre-plan spike ran Chromium, Firefox and WebKit and all rendered the frame with `frame-ancestors 'self'`, so the directive stays. The route replaces the share server's default `X-Frame-Options: DENY` and CSP.
- **Dropping the esbuild dependency and relying on runtime `SyntaxError` reports.** Nothing in the standard library or `go.mod` parses JavaScript (`gopher-lua` is Lua). esbuild is pure Go with no cgo and no transitive dependency beyond `golang.org/x/sys`, and the project already trusts the same code through Vite. A save must refuse a script that does not parse, so the dependency was added.
- **Gating "unchecked" drafts behind an extra flag.** A flag every agent would always pass adds nothing. Enabling an unchecked draft succeeds, and the dialog and the confirmation both state that it was not run in a browser. Only known structural findings need `acknowledgeCheck: "problems"`.
- **Rendering searchable text raw into the description.** The description goes through markdown, mentions, shortcodes and (with sign-in off) trusted HTML. Everything outside letters, digits, marks and spaces is entity-encoded instead.

## Spike results (2026-12-14) that the design rests on

- `@axe-core/playwright` sees inside the sandboxed frame in Chromium, Firefox and WebKit: an unlabelled input in the frame is reported with target `["iframe","input"]`. The committed tests assert the frame was included, with a canary app that must produce that violation.
- The share page needs a labelled `main` per app and unique landmark names, or axe reports `landmark-unique`. The wrapper labels its `main` with the app title, and the host puts its status line and toast inside the app's labelled section.
- Reload app moves the focus to the status line, since the button hides. That line is hidden when it is empty, so once the app is ready the host moves the focus on into the frame; otherwise it would fall back to the top of the page.
- The owner's note page holds several apps' panels, previews and frames at once, so it needs the same unique names. `appLabel` (`blockApp.js`) is the draft title, with " (n)" for the n-th app of the note with that title (the share page's rule). The Live preview, Draft preview, Exposure, App code, Grants (JSON) and Messages landmarks and the preview iframes' titles are built from it ("Exposure of Party (2)"), and the owner frame route (`OwnerFrame`) names its `main` the same way, "Draft of ..." for the draft frame (`TestNoteAppOwnerFrame_LandmarkNamesAreUnique`; the two-app axe scan is in `note-apps-owner.spec.ts`).
- Every panel announces a share change as `note-share-changed` with its `blockId`; a panel skips only its own announcement, so the note's other apps reload.
- Today's share page (before this feature) reported `landmark-one-main`, `region` and, for a level-2 heading block, `heading-order`. The first two are fixed by the `main` landmark and skip link added to every share page. The third is the owner's chosen heading level and stays; it is recorded in `e2e/fixtures/share-page-axe-baseline.json` for notes without an app. An app share page renders no heading blocks.
- A context flag set on the confirmed MCP request reaches the REST handler through the real middleware chain (invariant 5).

## Test map

| Concern | Tests |
|---------|-------|
| Grant validation, defaults, key table | `application_context/note_app_validate_test.go` |
| Narrowing and classification | `note_app_narrowing_test.go` |
| Summaries | `note_app_summary_test.go` |
| Limiter, per-token query slots | `note_app_limiter_test.go` |
| Dispatcher (SQLite) and Postgres | `note_app_dispatch_test.go`, `note_app_dispatch_pg_test.go` |
| Store, unshare, approve transactions | `note_app_store_test.go`, `note_app_owner_test.go`, `note_app_export_test.go` |
| Block type and tables | `models/block_types/app_test.go`, `models/note_app_model_test.go` |
| Lint and syntax | `noteapplint/lint_test.go`, `render_test.go` |
| Architecture rules | `internal/arch/note_app_actor_test.go`, `note_app_grants_writer_test.go`, `note_app_plugin_isolation_test.go`, `human_confirmation_setter_test.go`, `layering_test.go` |
| Frame headers and wrapper | `server/note_app_frame_test.go` |
| Visitor surface: routes, app-only pages, cookie, health | `server/api_tests/note_apps_share_test.go` |
| Visitor matrix (route x token state x grant state x paused), SQLite and Postgres | `note_apps_visitor_matrix_test.go`, `note_apps_visitor_pg_test.go` |
| Visitor attacks (read, write, replay) | `note_apps_visitor_attacks_test.go` |
| Owner REST, body limits, problems, logging | `note_apps_owner_test.go`, `note_apps_owner_pg_test.go` |
| Owner authorization and the human gate | `note_apps_authz_test.go`, `server/authz_policy_note_apps_test.go` |
| Edge cases from the plan | `note_apps_edgecases_test.go`, `note_apps_render_test.go`, `note_apps_plugins_test.go` |
| MCP flow, confirmation text, catalog, guide drift | `mcp_note_apps_test.go`, `mcp_note_app_confirm_test.go` (+ `_pg`), `mcp_human_confirmed_test.go`, `server/mcpserver/app_*_test.go` |
| Admin setting presentation | `server/template_handlers/template_context_providers/admin_settings_presentation_test.go`, `application_context/runtime_setting_spec_test.go` |
| Visitor E2E (keyboard flow, toast, timers, frame canary) | `e2e/tests/note-apps-visitor.spec.ts`, `note-apps-frame.spec.ts`, `note-apps-frame-engines.spec.ts` |
| Owner entries view needs `CanSeeGroup` on the grant's group (route, count, group name) | `note_apps_authz_test.go` (`TestNoteAppOwner_EntriesOfAnOutOfScopeGroupAreNotReadable`) |
| Owner E2E (review, narrow, revoke, find entries, editor, entries dialog) | `note-apps-owner.spec.ts`, `note-apps-owner-flow.spec.ts`, `note-apps-editor.spec.ts`, `note-apps-entries.spec.ts` |
| MCP E2E through `mr mcp` | `note-apps-mcp.spec.ts`, `e2e/tests/cli/cli-mcp.spec.ts`, helper `e2e/helpers/mcp-bridge-client.ts` |
| Auth project | `e2e/tests/auth/note-apps-approve.spec.ts`, `note-apps-viewer.spec.ts` |
| Accessibility | `e2e/tests/accessibility/note-apps.a11y.spec.ts`, `share-page.a11y.spec.ts` |

The `engines` Playwright project (Firefox and WebKit) is added to `e2e/playwright.config.ts` only when `PW_ENGINES=1`, so the all-projects runners never pick it up. `.github/workflows/engines.yml` runs it weekly, on dispatch and on pull requests that touch the frame, the host bridge, the share page or the dispatcher.

## Rules for changing this area

- A new visitor route under `/s/{token}/` must call `s.appOnly(note)` first (the route walk fails otherwise) and, if it is an app route, resolve the token and block before touching the limiter. The call route spends one call (`SpendNoteAppRequest`, a read-class `Allow`) right after it resolves the route, before it checks the content type, reads or decodes the body, so malformed and oversized bodies are not free (`TestShareApp_MalformedCallsCountAgainstTheBudget`). Once the op is decoded it spends only what the op's class adds, a write's budgets or a query's (`SpendNoteAppCallClass`, `NoteAppLimiter.AllowOp`), so the call is not counted twice (`TestShareApp_AWriteCostsOneCallAndOneWrite`). It sets `NoteAppCallInput.RateLimited` so the dispatcher does not count the call at all; a call over budget therefore reads neither the published code nor the grants (`TestShareApp_LimitedCallsNeverReadTheApp`). A write refused by its own budget has already spent its call. A call snapshot reads the published hash, not the code, and loads the code only for `info`'s title.
- A new dispatcher operation must be a method on `appActor` and reach the database only through `actor.ctx` or the store helpers.
- A new write to a note-app table belongs in `note_app_store.go`.
- A new narrowing rule goes in the list in `note_app_narrowing.go` and in the property test's mutation catalog, together.
- A change to the shim, the frame CSS or the wrapper markup bumps `noteAppWrapperVersion`.
- A new exposure value in a grant config must appear in the summary, or `TestSummarizeAppGrant_PropertyEveryExposureValueAppears` fails.
- A new operation that exposes data to visitors joins `humanGated` and `confirmMessageHooks`, and its handler calls `requireHumanApproval` (or `requireHumanToShare`, for one that exposes data only by putting a note on its share link).
