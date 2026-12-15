package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The note app tools (docs/plans/2026-12-14-note-apps.md, "Agent surface (MCP)").
// Each tool wraps exactly one catalog operation and runs it through runOp, so
// the operation's safety class, the confirmation, the per-operation message hook
// (confirm_hooks.go) and the argument guards apply exactly as they do to
// call_operation. A tool only adds three things around that call: defaults
// (app_call tests the draft unless told otherwise), the answer's decoration
// (the MCP-only canApproveHere and approveUrl, absolute links, and nextSteps),
// and the error text, which lists every problem a route reported.

// ShareFacts is what the share links need to know about this deployment. It is
// read per call because an admin can change the public URL without a restart.
type ShareFacts struct {
	// PublicURL is the externally reachable base of the share server ("" when
	// unset). The project never invents one from the bind address.
	PublicURL string
	// Port is the configured -share-port ("" when sharing is off).
	Port string
	// Running is true while the share server is listening.
	Running bool
}

func (c *caller) shareFacts() ShareFacts {
	if c.h.opts.Share == nil {
		return ShareFacts{}
	}
	return c.h.opts.Share()
}

type appToolSpec struct {
	name, title, opID, description string
	// prepare adjusts the arguments before the operation runs.
	prepare func(args map[string]any) map[string]any
	// decorate rewrites a successful JSON answer.
	decorate func(c *caller, req *mcp.CallToolRequest, args map[string]any, m map[string]any)
	// schema, when set, replaces the operation's input schema.
	schema func(op *Operation) map[string]any
}

// appToolNames lists every note app tool, for the uniqueness test.
func appToolNames() []string {
	names := []string{"app_guide"}
	for _, s := range appToolSpecs() {
		names = append(names, s.name)
	}
	return names
}

func appToolSpecs() []appToolSpec {
	grantSchema := compactGrantSchema()
	return []appToolSpec{
		{
			name: "create_app", title: "Create a note app", opID: "createNoteApp",
			description: "Create a note with an app block: a web page (HTML, CSS, JS) that visitors use through the note's share link. Read app_guide first. " +
				"Pass title, html (a body fragment, at most 512 KiB) and grants; name (or noteId, to add the app to an existing note) and ownerId are optional. " +
				"Grants are always saved pending: they expose nothing until a person approves. " + grantSchema + " " +
				"The answer has contentHash, each grant's {id, version}, lint (errors refuse the save with HTTP 422, warnings should be fixed), render (what the code does, read from the HTML) and nextSteps. " +
				"The shortest flow is app_guide, create_app, approve_app_grants with share true.",
			decorate: decorateCreate,
		},
		{
			name: "update_app", title: "Edit a note app's draft", opID: "updateNoteAppContent",
			description: "Change an app's draft: title, html and lang are each optional, and what you omit keeps its value. Pass baseHash (the draftContentHash from get_app or your last update_app) so a draft that changed meanwhile is not overwritten: a stale baseHash is HTTP 409 with the current hash and nothing is saved; without it the last write wins. " +
				"Visitors keep running the published version until a person approves the new one. " +
				"The answer has contentHash, lint and render. Lint errors refuse the edit with HTTP 422.",
			decorate: decorateUpdate,
		},
		{
			name: "propose_app_grants", title: "Propose an app's grants", opID: "putNoteAppGrants",
			description: "Replace an app's whole grant set (what visitors may read or write). Saving never exposes anything: a new grant is pending, and a change that is not a pure narrowing puts an enabled grant back to pending (takenOffline names those first). " +
				"expectedVersions must list every existing grant by name with the version you read (get_app), or the call is HTTP 409. dryRun true validates and returns summaries without saving anything. " +
				"Removing a collection grant, or one of its private fields, while entries hold values for it is HTTP 409 private_entries; stripPrivateFields true removes those fields from the entry notes for good (their other fields stay): it cannot be undone, the user is asked to confirm and is told how many entries lose which keys, so only pass it when the user asks. " +
				"Removing or renaming a grant that holds entries is HTTP 409 grant_has_entries (the entry notes stay but lose their link to the app: the owner's entries view, visitors editing their own entry and maxEntries); dropEntries true saves anyway, the user is asked to confirm and is told how many entries lose their link, so only pass it when the user asks. " +
				grantSchema + " Errors name the JSON path to fix. The answer carries each grant's {id, version}, the app's draftContentHash and the exact approve_app_grants call to make next.",
			decorate: decorateProposeGrants,
		},
		{
			name: "approve_app_grants", title: "Approve an app and its grants", opID: "enableNoteAppGrants",
			description: "Publish the draft and enable grants for visitors. The user is asked to confirm, with a plain-language summary of everything visitors will be able to do, and a client that cannot show the confirmation is refused. " +
				"Pass blockId, contentHash (the draft's, from create_app or get_app) and grants as [{id, version}]. With share true the note is shared in the same step, which is the whole flow in one confirmation; do not also call share_note. " +
				"Stale hashes or versions are HTTP 409: call get_app and approve what is current. Accessibility problems found by the draft preview refuse the call unless acknowledgeCheck is \"problems\". The answer carries shareUrl.",
			decorate: decorateApprove,
		},
		{
			name: "get_app", title: "Read a note app", opID: "getNoteApp",
			description: "Read an app: its state (published or not, shared, paused), every grant with its version, state, summary, entry count and any problem, the draft html with draftContentHash and publishedContentHash, " +
				"lint, render, the browser accessibility check (null until someone opens the draft), visitors' health report (untrusted) and nextSteps. " +
				"canApproveHere says whether this client can finish the approval itself; approveUrl is the page where a person does it. Pass include \"diff\" for the published code.",
			decorate: decorateGet,
		},
		{
			name: "list_app_entries", title: "List a grant's entries", opID: "listNoteAppEntries",
			description: "The owner's view of a collection grant's live entries, newest first, 50 a page. Every field is included, and that includes the private fields visitors typed (emails, notes, anything marked private): they are returned to you, the agent, so handle them as the user's data and do not copy them into app code, summaries or other tools unless the user asks.",
		},
		{
			name: "app_call", title: "Test an app's data bridge", opID: "noteAppCall",
			description: "Call the bridge as your own app would, to test the data path without a browser. Pass blockId, grant, op (info, list, create, update, query) and args as the mah method sends them: " +
				"create {fields: {...}}, update {id, fields: {...}}, list {page?, where?}, query {params?, page?}. " +
				"mode \"draft\" (the default here) answers with sample data and touches nothing; mode \"published\" runs the real thing as you, limited to enabled grants, and a create inserts a real entry " +
				"that counts toward maxEntries and shows in list_app_entries. delete is not available (delete a test entry as a note). A never-published app refuses published mode.",
			prepare: func(args map[string]any) map[string]any {
				if _, ok := args["mode"]; !ok {
					out := make(map[string]any, len(args)+1)
					for k, v := range args {
						out[k] = v
					}
					out["mode"] = "draft"
					return out
				}
				return args
			},
		},
		{
			name: "pause_app", title: "Pause a note app", opID: "pauseNoteApp",
			description: "Refuse every visitor data call at once. Grants and approvals are untouched; resume_app brings back exactly what was approved.",
		},
		{
			name: "resume_app", title: "Resume a note app", opID: "resumeNoteApp",
			description: "Lift a pause. The user is asked to confirm, with the list of grants visitors regain.",
		},
		{
			name: "rotate_share_link", title: "Replace a note's share link", opID: "rotateNoteShare",
			description: "Issue a new share link and kill the old one. The user is asked to confirm. The caller becomes the sharer, which matters when the note has an app: enabled grants on the note that the caller did not approve go back to pending and need approving again.",
			decorate:    decorateShareResult,
		},
		{
			name: "share_note", title: "Share a note", opID: "shareNote",
			description: "Make a note public at a share link. The user is asked to confirm. For a note app, approve_app_grants with share true already shares it in the same single confirmation, so use this for notes without an app. The answer's shareUrl is absolute when the server has a public share URL set.",
			decorate:    decorateShareResult,
		},
	}
}

// buildAppTools returns the note app tools resolved against c.
func buildAppTools(c *Catalog) ([]namedTool, error) {
	out := []namedTool{{
		tool: &mcp.Tool{
			Name:  "app_guide",
			Title: "Note app authoring guide",
			Description: "How to build a note app, a web page that visitors use through a share link: the mah bridge API, the wrapper and lint rules, " +
				"the grant schema, two complete example apps (an RSVP form and a read-only dashboard), the approval flow and error recovery. Read it before create_app.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: annotationsFor(ReadOnly, false, http.MethodGet),
		},
		handle: func(context.Context, *caller, *mcp.CallToolRequest, map[string]any) *mcp.CallToolResult {
			return textResult(AppGuide())
		},
	}}
	for _, spec := range appToolSpecs() {
		spec := spec
		op, ok := c.Get(spec.opID)
		if !ok {
			return nil, fmt.Errorf("named tool %s: operation %s is not exposed", spec.name, spec.opID)
		}
		schema := op.InputSchema
		if spec.schema != nil {
			schema = spec.schema(op)
		}
		out = append(out, namedTool{
			tool: &mcp.Tool{
				Name:        spec.name,
				Title:       spec.title,
				Description: spec.description + " (operation " + op.ID + ")",
				InputSchema: schema,
				Annotations: annotationsFor(op.Safety, op.OpenWorld, op.Method),
			},
			handle: func(ctx context.Context, c *caller, req *mcp.CallToolRequest, args map[string]any) *mcp.CallToolResult {
				if spec.prepare != nil {
					args = spec.prepare(args)
				}
				res, ran := c.runOp(ctx, req, spec.name, op, args)
				if !ran || res.IsError || spec.decorate == nil {
					return res
				}
				return c.decorateJSON(res, func(m map[string]any) { spec.decorate(c, req, args, m) })
			},
		})
	}
	return out, nil
}

// decorateJSON applies edit to a JSON object answer. Anything else is returned
// as it is.
func (c *caller) decorateJSON(res *mcp.CallToolResult, edit func(m map[string]any)) *mcp.CallToolResult {
	for _, content := range res.Content {
		tc, ok := content.(*mcp.TextContent)
		if !ok {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(tc.Text))
		dec.UseNumber()
		var m map[string]any
		if dec.Decode(&m) != nil || m == nil {
			return res
		}
		edit(m)
		return orderedResult(m, "takenOffline", "nextSteps")
	}
	return res
}

// orderedResult is jsonResult with the named keys first (when present), so an
// agent reading the start of a long answer sees them. The rest follow sorted.
func orderedResult(m map[string]any, first ...string) *mcp.CallToolResult {
	var buf bytes.Buffer
	buf.WriteByte('{')
	n := 0
	put := func(k string) {
		v, ok := m[k]
		if !ok {
			return
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return
		}
		if n > 0 {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(raw)
		n++
	}
	done := map[string]bool{}
	for _, k := range first {
		if _, ok := m[k]; ok {
			put(k)
			done[k] = true
		}
	}
	rest := make([]string, 0, len(m))
	for k := range m {
		if !done[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		put(k)
	}
	buf.WriteByte('}')
	return jsonBytesResult(buf.Bytes())
}

// ---- Links ------------------------------------------------------------------

// shareLinks returns the link a visitor opens for a site-relative share path,
// a guess when the server has no public URL set, and the sentence that goes with
// the guess or with a deployment that cannot share at all.
func (c *caller) shareLinks(rel string) (link, guess, note string) {
	f := c.shareFacts()
	if f.PublicURL != "" {
		return strings.TrimRight(f.PublicURL, "/") + rel, "", ""
	}
	port := strings.TrimPrefix(f.Port, ":")
	if port == "" {
		return rel, "", "Sharing is off on this server: ask the admin to set -share-port."
	}
	if !f.Running {
		return rel, "", "The share server is not running (it is configured on port " + port + " but did not start): ask the admin to check the server log."
	}
	host := c.r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	scheme := "http"
	if c.r.TLS != nil || strings.EqualFold(c.r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	guess = scheme + "://" + net.JoinHostPort(host, port) + rel
	note = "This link assumes visitors reach the share server at the same host on port " + port + ". If that is wrong (for example behind a reverse proxy), ask the admin to set the share URL in Admin settings."
	return rel, guess, note
}

// setShare rewrites a relative shareUrl in m and adds shareUrlGuess. It returns
// the sentence to pass on, which is empty when the link is final.
func (c *caller) setShare(m map[string]any) (link, note string) {
	rel, _ := m["shareUrl"].(string)
	if !strings.HasPrefix(rel, "/s/") {
		return rel, ""
	}
	link, guess, note := c.shareLinks(rel)
	m["shareUrl"] = link
	if guess != "" {
		m["shareUrlGuess"] = guess
	}
	return link, note
}

func (c *caller) setApproveURL(m map[string]any) string {
	rel, _ := m["approveUrl"].(string)
	if rel == "" || !strings.HasPrefix(rel, "/") {
		return rel
	}
	abs := c.absoluteURL(rel)
	m["approveUrl"] = abs
	return abs
}

// ---- Decorations --------------------------------------------------------------

type grantPair struct {
	ID      uint
	Version uint
	Name    string
	State   string
	// Approved is get_app's approvedForPublished: the approval is pinned to the
	// code visitors run now. Only a read of the app carries it.
	Approved bool
}

func pairsOf(v any) []grantPair {
	list, _ := v.([]any)
	var out []grantPair
	for _, x := range list {
		g, _ := x.(map[string]any)
		if g == nil {
			continue
		}
		name, _ := g["name"].(string)
		state, _ := g["state"].(string)
		approved, _ := g["approvedForPublished"].(bool)
		out = append(out, grantPair{ID: uintArg(g["id"]), Version: uintArg(g["version"]), Name: name, State: state, Approved: approved})
	}
	return out
}

func pairsJSON(ps []grantPair) string {
	var parts []string
	for _, p := range ps {
		parts = append(parts, fmt.Sprintf(`{"id":%d,"version":%d}`, p.ID, p.Version))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// pendingPairs are the grants that need approval, by get_app's rule: not enabled,
// or enabled but approved only for older published code.
func pendingPairs(ps []grantPair) []grantPair {
	var out []grantPair
	for _, p := range ps {
		if p.State != "enabled" || !p.Approved {
			out = append(out, p)
		}
	}
	return out
}

func names(ps []grantPair) string {
	var n []string
	for _, p := range ps {
		n = append(n, p.Name)
	}
	return strings.Join(n, ", ")
}

// approveSteps tells the agent how to get from a proposal to a live link on this
// client: one confirmation when it can show one, an approve link when it cannot.
func approveSteps(canHere bool, blockID any, hash string, pending []grantPair, approveURL string) []string {
	if canHere {
		call := fmt.Sprintf("approve_app_grants with blockId %v, contentHash %q, grants %s and share true", blockID, hash, pairsJSON(pending))
		who := ""
		if len(pending) > 0 {
			who = " (approves " + names(pending) + ", publishes the code and shares the note)"
		} else {
			who = " (publishes the code and shares the note)"
		}
		return []string{"Call " + call + ": it asks the user once to confirm" + who + ". Ask the user to approve it on the note page instead if you prefer: " + approveURL}
	}
	return []string{"This client cannot show the user a confirmation, so approve_app_grants would be refused. Ask the user to open " + approveURL +
		" and press Approve: the pending grants are selected and \"also share\" is ticked, so one click publishes and shares. Then call get_app for the share link."}
}

func decorateCreate(c *caller, req *mcp.CallToolRequest, _ map[string]any, m map[string]any) {
	approveURL := c.setApproveURL(m)
	canHere := c.canApproveHere(req)
	m["canApproveHere"] = canHere
	hash, _ := m["contentHash"].(string)
	m["nextSteps"] = lintSteps(m, approveSteps(canHere, m["blockId"], hash, pairsOf(m["grants"]), approveURL))
}

func decorateUpdate(c *caller, req *mcp.CallToolRequest, _ map[string]any, m map[string]any) {
	canHere := c.canApproveHere(req)
	m["canApproveHere"] = canHere
	steps := []string{"This changed the draft only: visitors keep running the published version. To publish this draft, call get_app for the grants' current {id, version} pairs, then approve_app_grants with contentHash " +
		fmt.Sprintf("%q", m["contentHash"]) + " and the grants to keep live."}
	m["nextSteps"] = lintSteps(m, steps)
}

// lintSteps puts a reminder about lint warnings and render problems ahead of the
// approval steps.
func lintSteps(m map[string]any, steps []string) []string {
	var lead []string
	if lint, _ := m["lint"].(map[string]any); lint != nil {
		if w, _ := lint["warnings"].([]any); len(w) > 0 {
			lead = append(lead, fmt.Sprintf("Fix the %d lint %s before approving (lint.warnings).", len(w), plural(len(w), "warning", "warnings")))
		}
	}
	if r, _ := m["render"].(map[string]any); r != nil {
		if p, _ := r["problems"].([]any); len(p) > 0 {
			lead = append(lead, fmt.Sprintf("The code has %d call %s that cannot work (render.problems): fix the code or the grants.", len(p), plural(len(p), "problem", "problems")))
		}
	}
	return append(lead, steps...)
}

func decorateProposeGrants(c *caller, req *mcp.CallToolRequest, args map[string]any, m map[string]any) {
	canHere := c.canApproveHere(req)
	m["canApproveHere"] = canHere
	var steps []string
	if off, _ := m["takenOffline"].([]any); len(off) > 0 {
		var n []string
		for _, x := range off {
			n = append(n, fmt.Sprintf("'%v'", x))
		}
		verb := "is"
		if len(n) > 1 {
			verb = "are"
		}
		steps = append(steps, strings.Join(n, ", ")+" "+verb+" now offline for visitors until approved.")
	}
	if dry, _ := m["dryRun"].(bool); dry {
		m["nextSteps"] = append(steps, "This was a dry run: nothing was saved. Call propose_app_grants again without dryRun to save these grants.")
		return
	}
	blockID, err := oneID(args["blockId"])
	if err != nil {
		m["nextSteps"] = steps
		return
	}
	var view struct {
		DraftContentHash string `json:"draftContentHash"`
		ApproveURL       string `json:"approveUrl"`
		Grants           []any  `json:"grants"`
	}
	if err := c.readJSON("getNoteApp", map[string]any{"blockId": json.Number(blockID)}, &view); err != nil {
		m["nextSteps"] = append(steps, "Call get_app for the draft's contentHash and the grants' current {id, version} pairs, then approve_app_grants.")
		return
	}
	m["draftContentHash"] = view.DraftContentHash
	m["approveUrl"] = c.absoluteURL(view.ApproveURL)
	pending := pendingPairs(pairsOf(view.Grants))
	if len(pending) == 0 {
		m["nextSteps"] = append(steps, "Every grant is already enabled; visitors see the saved set as it is. A changed draft still needs approve_app_grants to publish.")
		return
	}
	m["nextSteps"] = append(steps, approveSteps(canHere, json.Number(blockID), view.DraftContentHash, pending, c.absoluteURL(view.ApproveURL))...)
}

func decorateApprove(c *caller, _ *mcp.CallToolRequest, _ map[string]any, m map[string]any) {
	shared, _ := m["shared"].(bool)
	var steps []string
	if shared {
		link, note := c.setShare(m)
		steps = append(steps, "The app is live. Visitors open "+link+".")
		if note != "" {
			steps = append(steps, note)
		}
	} else {
		steps = append(steps, "The grants are enabled and the code is published, but the note is not shared. Call approve_app_grants again with share true (or ask the user to share the note) to get a link.")
	}
	m["nextSteps"] = steps
}

func decorateShareResult(c *caller, _ *mcp.CallToolRequest, _ map[string]any, m map[string]any) {
	link, note := c.setShare(m)
	if link == "" {
		return
	}
	steps := []string{"Share this link: " + link}
	if note != "" {
		steps = append(steps, note)
	}
	m["nextSteps"] = steps
}

func decorateGet(c *caller, req *mcp.CallToolRequest, _ map[string]any, m map[string]any) {
	canHere := c.canApproveHere(req)
	m["canApproveHere"] = canHere
	rel, _ := m["approveUrl"].(string)
	approveURL := c.setApproveURL(m)

	var steps []string
	for _, s := range stringList(m["nextSteps"]) {
		if rel != "" {
			s = strings.ReplaceAll(s, rel, approveURL)
		}
		steps = append(steps, s)
	}

	hash, _ := m["draftContentHash"].(string)
	published, _ := m["publishedContentHash"].(string)
	var needsApproval []grantPair
	if g, _ := m["grants"].([]any); g != nil {
		for _, x := range g {
			gm, _ := x.(map[string]any)
			ok, _ := gm["approvedForPublished"].(bool)
			state, _ := gm["state"].(string)
			if state != "enabled" || !ok {
				name, _ := gm["name"].(string)
				needsApproval = append(needsApproval, grantPair{ID: uintArg(gm["id"]), Version: uintArg(gm["version"]), Name: name, State: state})
			}
		}
	}
	shared, _ := m["shared"].(bool)
	if len(needsApproval) > 0 || published == "" || published != hash || !shared {
		if len(needsApproval) > 0 {
			steps = append(steps, "Ask the user to approve grants "+names(needsApproval)+" on the note page.")
		}
		steps = append(steps, approveSteps(canHere, m["blockId"], hash, needsApproval, approveURL)...)
	}
	if shared {
		link, note := c.setShare(m)
		steps = append(steps, "Visitors open "+link+" (once the grants above are approved and the published code is current).")
		if note != "" {
			steps = append(steps, note)
		}
	} else if f := c.shareFacts(); strings.TrimPrefix(f.Port, ":") == "" {
		steps = append(steps, "Sharing is off on this server: ask the admin to set -share-port.")
	}
	m["nextSteps"] = dedupe(steps)
}

func stringList(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---- Errors -----------------------------------------------------------------

func isNoteAppOp(op *Operation) bool {
	for _, t := range op.Tags {
		if t == "note-apps" {
			return true
		}
	}
	return false
}

// noteAppHTTPError turns a note app route's refusal into a tool error that lists
// every problem: the message, each entry of errors (a JSON path or a source line
// with what is wrong), and the other keys the route sent (the current hash and
// versions on a 409, the approve link on a 403), so an agent can fix what it was
// told to and nothing else.
func noteAppHTTPError(resp *Response) *mcp.CallToolResult {
	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader(resp.Body))
	dec.UseNumber()
	if dec.Decode(&body) != nil || body == nil {
		return httpError(resp)
	}
	code, _ := body["error"].(string)
	message, _ := body["message"].(string)
	var b strings.Builder
	switch {
	case message != "" && code != "" && code != message:
		fmt.Fprintf(&b, "HTTP %d (%s): %s", resp.Status, code, message)
	case message != "":
		fmt.Fprintf(&b, "HTTP %d: %s", resp.Status, message)
	default:
		fmt.Fprintf(&b, "HTTP %d: %s", resp.Status, code)
	}
	if errs, _ := body["errors"].([]any); len(errs) > 0 {
		for _, e := range errs {
			em, _ := e.(map[string]any)
			msg, _ := em["message"].(string)
			switch {
			case em["path"] != nil:
				fmt.Fprintf(&b, "\n- %v: %s", em["path"], msg)
			case em["line"] != nil:
				fmt.Fprintf(&b, "\n- line %v: %s", em["line"], msg)
			case msg != "":
				fmt.Fprintf(&b, "\n- %s", msg)
			}
		}
	}
	extra := map[string]any{}
	for k, v := range body {
		if k != "error" && k != "message" && k != "errors" {
			extra[k] = v
		}
	}
	if len(extra) > 0 {
		raw, _ := json.Marshal(extra)
		fmt.Fprintf(&b, "\nDetails: %s", raw)
	}
	if resp.Status == http.StatusConflict && code == "stale" {
		b.WriteString("\nCall get_app to read the current state, review what changed, and try again with the current values.")
	}
	return toolError(clip(b.String(), 8000))
}

// canApproveHere reports whether this client can finish an approval itself: it
// can show a confirmation, and the note-app strict mode is off (strict mode
// refuses approve_app_grants and resume before asking, whatever the client can
// show).
func (c *caller) canApproveHere(req *mcp.CallToolRequest) bool {
	if bo := c.h.opts.BrowserApprovalOnly; bo != nil && bo() {
		return false
	}
	return canConfirm(req)
}
