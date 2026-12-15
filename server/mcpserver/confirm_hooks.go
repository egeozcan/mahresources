package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"mahresources/application_context"
)

// confirmMessageHook builds the text a person reads before a destructive call
// runs. It replaces the generic preview everywhere that preview is used: in the
// elicitation, and in the refusal sent to a client that cannot confirm. An
// empty string means "nothing special to say here, use the generic preview". An
// error fails the tool call before any elicitation is sent.
//
// A hook only ever describes. The sealed confirmation still binds the call's
// arguments, and the handler re-checks them at redeem, so the text a person
// answers describes exactly what the arguments pin, or the call fails.
type confirmMessageHook func(ctx context.Context, c *caller, op *Operation, args map[string]any) (string, error)

// confirmMessageHooks is keyed by operation ID, so a named tool and
// call_operation, which reach the same runOp with the same operation, show the
// same text. Both delete operations are listed: the hook speaks only for the
// last app block of a shared note.
var confirmMessageHooks = map[string]confirmMessageHook{
	"enableNoteAppGrants": enableNoteAppGrantsMessage,
	"putNoteAppGrants":    putNoteAppGrantsMessage,
	"resumeNoteApp":       resumeNoteAppMessage,
	"rotateNoteShare":     rotateNoteShareMessage,
	"shareNote":           shareNoteMessage,
	"deleteBlock":         deleteAppBlockMessage,
	"deleteBlockPost":     deleteAppBlockMessage,
	"deleteNote":          deleteNoteMessage,
	"bulkDeleteNotes":     deleteNoteMessage,
	"unshareNote":         unshareNoteMessage,
}

// ConfirmHookOperationIDs lists the operations that carry a confirmation
// message hook, for the catalog tests.
func ConfirmHookOperationIDs() []string {
	ids := make([]string, 0, len(confirmMessageHooks))
	for id := range confirmMessageHooks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

const (
	// confirmMessageCap bounds the whole message, so a client that shows only
	// part of it still shows the part that matters first.
	confirmMessageCap = 8 << 10
	// summaryLineCap is the cap on one grant's headline in the message.
	summaryLineCap = 120
	// How many lint warnings and check findings the message lists.
	maxLintWarningsShown  = 5
	maxCheckFindingsShown = 8
)

// ---- Reading the app as the caller -----------------------------------------

type appSummaryJSON struct {
	FirstLine string `json:"firstLine"`
	Brief     string `json:"brief"`
	Lines     []struct {
		Text string `json:"text"`
	} `json:"lines"`
	MRQL string `json:"mrql"`
}

type appGrantJSON struct {
	ID                   uint           `json:"id"`
	Name                 string         `json:"name"`
	State                string         `json:"state"`
	Version              uint           `json:"version"`
	ApprovedForPublished bool           `json:"approvedForPublished"`
	ApprovedByUserID     *uint          `json:"approvedByUserId"`
	Problem              string         `json:"problem"`
	Summary              appSummaryJSON `json:"summary"`
}

type appFindingJSON struct {
	Rule    string `json:"rule"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Line    int    `json:"line"`
}

type appViewJSON struct {
	BlockID                 uint           `json:"blockId"`
	NoteID                  uint           `json:"noteId"`
	HTML                    string         `json:"html"`
	Shared                  bool           `json:"shared"`
	Paused                  bool           `json:"paused"`
	DraftContentHash        string         `json:"draftContentHash"`
	PublishedContentHash    string         `json:"publishedContentHash"`
	ApproveURL              string         `json:"approveUrl"`
	ActingUserID            *uint          `json:"actingUserId"`
	SharerName              string         `json:"sharerName"`
	ApprovingTakesOverShare bool           `json:"approvingTakesOverShare"`
	Grants                  []appGrantJSON `json:"grants"`
	PrivateEntryCount       int64          `json:"privateEntryCount"`
	Lint                    struct {
		Errors   []appFindingJSON `json:"errors"`
		Warnings []appFindingJSON `json:"warnings"`
	} `json:"lint"`
	Render struct {
		Calls []struct {
			Method  string `json:"method"`
			Grant   string `json:"grant"`
			Dynamic bool   `json:"dynamic"`
			Line    int    `json:"line"`
		} `json:"calls"`
		Problems []string `json:"problems"`
	} `json:"render"`
	Check *struct {
		Findings   []appFindingJSON `json:"findings"`
		Structural int              `json:"structural"`
	} `json:"check"`
	Published *struct {
		HTML string `json:"html"`
	} `json:"published"`
}

// readJSON dispatches a read-only catalog operation as the caller and decodes
// its JSON body into out. A refusal comes back as an error carrying what the
// route said, so the agent sees why the hook could not describe the call.
func (c *caller) readJSON(opID string, args map[string]any, out any) error {
	op, ok := c.h.catalog.Get(opID)
	if !ok {
		return fmt.Errorf("%s is not available over MCP, so this confirmation cannot be described", opID)
	}
	resp, err := dispatch(c.h.opts.Dispatch, c.readOnly(), op, args, 4<<20)
	if err != nil {
		return err
	}
	if resp.Truncated {
		return fmt.Errorf("%s returned too much to describe in a confirmation", opID)
	}
	if resp.Status >= 300 {
		return fmt.Errorf("could not read the state this approval depends on (%s, HTTP %d): %s",
			opID, resp.Status, clipRunes(errorText(resp), 300))
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("could not read the state this approval depends on (%s): %w", opID, err)
	}
	return nil
}

// errorText is the message a route's JSON error carries, or its body.
func errorText(resp *Response) string {
	body := strings.TrimSpace(string(resp.Body))
	var v map[string]any
	if json.Unmarshal(resp.Body, &v) == nil {
		for _, k := range []string{"message", "error", "Error"} {
			if s, ok := v[k].(string); ok && s != "" {
				return s
			}
		}
	}
	return body
}

func (c *caller) noteApp(blockID string) (*appViewJSON, error) {
	var v appViewJSON
	if err := c.readJSON("getNoteApp", map[string]any{"blockId": json.Number(blockID), "include": "diff"}, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// browserOnlyRefusal is the answer to a human-gated call while strict mode is
// on: the note page's address, absolute, and nothing asked or changed.
func (c *caller) browserOnlyRefusal(op *Operation, args map[string]any) string {
	const lead = "This server accepts approval only in the browser, so this was refused without asking for a confirmation and nothing was changed."
	if op.ID == "shareNote" || op.ID == "rotateNoteShare" {
		noteID, err := oneID(args["noteId"])
		if err != nil {
			return lead
		}
		return lead + " Ask the user to open the note page and share it there: " + c.absoluteURL(application_context.NoteAppNotePageURL(uintArg(json.Number(noteID))))
	}
	blockID, err := oneID(args["blockId"])
	if err != nil {
		return lead
	}
	view, err := c.noteApp(blockID)
	if err != nil || view.ApproveURL == "" {
		return lead
	}
	if op.ID == "resumeNoteApp" {
		return lead + " Ask the user to open the note page and press Resume: " + c.absoluteURL(application_context.NoteAppNotePageURL(view.NoteID))
	}
	return lead + " Ask the user to open " + c.absoluteURL(view.ApproveURL)
}

// gateBinds reports whether a human-gated operation's gate binds this call. It
// always does, except for the two share operations, whose handler asks a person
// only when the note holds an enabled app grant (shareNote: and the note is not
// shared yet; rotateNoteShare: the caller approved one and is not the sharer).
// A note it cannot read counts as bound: strict mode errs toward the browser.
func (c *caller) gateBinds(op *Operation, args map[string]any) bool {
	if op.ID != "shareNote" && op.ID != "rotateNoteShare" {
		return true
	}
	noteID, err := oneID(args["noteId"])
	if err != nil {
		return false // the route reports the missing argument
	}
	if op.ID == "shareNote" {
		if facts, err := c.noteFacts(uintArg(json.Number(noteID))); err == nil && facts.shared {
			return false
		}
	}
	views := c.appBlocksOf(noteID)
	for _, v := range views {
		for _, g := range v.Grants {
			if g.State != "enabled" {
				continue
			}
			if op.ID == "shareNote" {
				return true
			}
			// rotateNoteShare: a takeover of grants this caller approved.
			if v.ActingUserID != nil && v.ApprovingTakesOverShare && g.ApprovedByUserID != nil && *g.ApprovedByUserID == *v.ActingUserID {
				return true
			}
		}
	}
	return false
}

func uintArg(v any) uint {
	s, err := scalarString(v)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return uint(n)
}

func oneID(v any) (string, error) {
	ids := idList(v)
	if len(ids) != 1 {
		return "", fmt.Errorf("exactly one id is required")
	}
	return ids[0], nil
}

// absoluteURL makes a site path absolute the way linkResult does: the scheme
// from TLS or X-Forwarded-Proto, the host from the MCP request.
func (c *caller) absoluteURL(path string) string {
	scheme := "http"
	if c.r.TLS != nil || strings.EqualFold(c.r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	pu, err := url.Parse(path)
	if err != nil {
		return path
	}
	return (&url.URL{Scheme: scheme, Host: c.r.Host, Path: pu.Path, RawQuery: pu.RawQuery}).String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ---- enableNoteAppGrants ---------------------------------------------------

type grantRef struct{ id, version uint }

func grantRefs(v any) []grantRef {
	list, _ := v.([]any)
	var out []grantRef
	for _, x := range list {
		m, _ := x.(map[string]any)
		out = append(out, grantRef{id: uintArg(m["id"]), version: uintArg(m["version"])})
	}
	return out
}

// staleError is the 409-style failure for an approval prepared against state
// that has since moved. It carries what moved and the current values, so the
// agent can re-read and approve again.
func staleError(view *appViewJSON, moved []map[string]any) error {
	body := map[string]any{"error": "stale", "draftContentHash": view.DraftContentHash, "grants": moved}
	if moved == nil {
		body["grants"] = []any{}
	}
	raw, _ := json.Marshal(body)
	return fmt.Errorf("409 stale: %s\n%s", "The app changed after you prepared this approval. Call get_app, review the changes, and approve the current versions.", raw)
}

func enableNoteAppGrantsMessage(_ context.Context, c *caller, _ *Operation, args map[string]any) (string, error) {
	blockID, err := oneID(args["blockId"])
	if err != nil {
		return "", fmt.Errorf("blockId is required: %w", err)
	}
	view, err := c.noteApp(blockID)
	if err != nil {
		return "", err
	}

	// The message is rendered from the rows the arguments pin. Anything that
	// moved fails here, before the person is asked.
	hash, _ := args["contentHash"].(string)
	byID := map[uint]*appGrantJSON{}
	for i := range view.Grants {
		byID[view.Grants[i].ID] = &view.Grants[i]
	}
	hashMoved := hash != view.DraftContentHash
	var moved []map[string]any
	var chosen []*appGrantJSON
	for _, ref := range grantRefs(args["grants"]) {
		g, ok := byID[ref.id]
		if !ok {
			moved = append(moved, map[string]any{"id": ref.id, "version": 0, "was": ref.version})
			continue
		}
		if g.Version != ref.version {
			moved = append(moved, map[string]any{"id": ref.id, "version": g.Version, "was": ref.version})
			continue
		}
		chosen = append(chosen, g)
	}
	if hashMoved || len(moved) > 0 {
		return "", staleError(view, moved)
	}

	// The route refuses a draft with lint errors, so nobody is asked about one.
	if len(view.Lint.Errors) > 0 {
		var parts []string
		for i, f := range view.Lint.Errors {
			if i == maxCheckFindingsShown {
				parts = append(parts, fmt.Sprintf("and %d more", len(view.Lint.Errors)-i))
				break
			}
			parts = append(parts, clipRunes(oneLineText(findingText(f)), 160))
		}
		return "", fmt.Errorf("422 lint: the draft has %d %s that block publishing: %s. Fix them with update_app, then approve again.",
			len(view.Lint.Errors), plural(len(view.Lint.Errors), "error", "errors"), strings.Join(parts, "; "))
	}

	share, _ := args["share"].(bool)
	ack, _ := args["acknowledgeCheck"].(string)

	// Line one: the accessibility check, so a client that shows only the start
	// of the message still shows it.
	var head []string
	checkLine, refuse := checkLineFor(view, ack)
	if refuse != "" {
		return "", fmt.Errorf("409 a11y_problems: %s", refuse)
	}
	head = append(head, checkLine)

	// Then every grant's one-line summary.
	if len(chosen) == 0 {
		head = append(head, "No data access is being enabled: visitors get the page's code and nothing it can read or write.")
	} else {
		head = append(head, fmt.Sprintf("Approving turns on %d %s for anyone who opens the share link:", len(chosen), plural(len(chosen), "grant", "grants")))
		for _, g := range chosen {
			head = append(head, "- "+grantLine(g))
		}
	}
	// Approving new code re-pins only the grants it names. An enabled grant that
	// is not named stays approved for the old code, so it stops serving.
	if stopping := stoppingGrants(view, chosen); len(stopping) > 0 {
		head = append(head, fmt.Sprintf("This approval publishes new code and re-approves only the grants above, so %d enabled %s will stop serving until approved again:",
			len(stopping), plural(len(stopping), "grant", "grants")))
		for _, g := range stopping {
			head = append(head, "- "+grantLine(g))
		}
	}

	if share && view.ApprovingTakesOverShare {
		head = append(head, fmt.Sprintf("Visitors will act as you (currently %s). Approving with share takes the share over, and every enabled grant on this note that was not approved by you goes back to pending.", view.SharerName))
	} else if view.ApprovingTakesOverShare {
		head = append(head, fmt.Sprintf("The note is shared by %s, so these approvals only go live under your own share. Call again with share set to true to take it over.", view.SharerName))
	}
	if share {
		head = append(head, c.sharingSentence(view))
		// Sharing a note that is not shared yet also exposes the grants that
		// are already live, in this block or another app block of the note.
		// Taking the share over from another sharer does the same for the grants
		// this person approved earlier, which stayed inert under the old sharer.
		if !view.Shared || view.ApprovingTakesOverShare {
			live, err := c.liveGrantLines(strconv.FormatUint(uint64(view.NoteID), 10), view, chosen)
			if err != nil {
				return "", err
			}
			if len(live) > 0 {
				lead := "Sharing also makes these app grants live:"
				if view.Shared {
					lead = "Taking over the share also makes these app grants live:"
				}
				head = append(head, lead)
				head = append(head, live...)
			}
		}
	}

	head = append(head, c.codeDataLines(view, chosen)...)
	head = append(head, "You are publishing this code. It sees everything visitors type into it.")
	head = append(head, c.codeLine(view))
	for i, f := range view.Lint.Warnings {
		if i == maxLintWarningsShown {
			head = append(head, fmt.Sprintf("... and %d more lint warnings", len(view.Lint.Warnings)-i))
			break
		}
		head = append(head, "Lint warning: "+clipRunes(oneLineText(findingText(f)), 160))
	}
	head = append(head, "Review the code in full on the note page: "+c.absoluteURL(view.ApproveURL))

	// Last, each grant's detail. Every chosen grant gets at least its minimal
	// block; as many full blocks as fit replace them in order. When even the
	// minimal blocks cannot fit, nobody is asked, because a question with grants
	// missing from it is not a confirmation.
	details := make([]grantDetail, 0, len(chosen))
	for _, g := range chosen {
		details = append(details, grantDetailOf(g))
	}
	msg, ok := assembleEnableMessage(head, details)
	if !ok {
		return "", fmt.Errorf("these %d grants and the app's code are too much to show in one confirmation (limit %d bytes), so the call was refused without asking and nothing was changed. Ask the user to review and approve them in the browser: %s",
			len(chosen), confirmMessageCap, c.absoluteURL(view.ApproveURL))
	}
	return msg, nil
}

// stoppingGrants are the enabled grants of the block that are live for the
// published code, are not among the chosen, and lose that approval when this
// approval publishes a different draft.
func stoppingGrants(view *appViewJSON, chosen []*appGrantJSON) []*appGrantJSON {
	if view.PublishedContentHash == "" || view.DraftContentHash == view.PublishedContentHash {
		return nil
	}
	picked := map[uint]bool{}
	for _, g := range chosen {
		picked[g.ID] = true
	}
	var out []*appGrantJSON
	for i := range view.Grants {
		g := &view.Grants[i]
		if g.State == "enabled" && g.ApprovedForPublished && !picked[g.ID] {
			out = append(out, g)
		}
	}
	return out
}

// grantLine is the one line a confirmation shows for a grant: the server's
// brief (what visitors can do, the target group, the fields, then the agent's
// label), or the first summary line from a server that predates it.
func grantLine(g *appGrantJSON) string {
	if g.Summary.Brief != "" {
		return oneLineText(g.Summary.Brief)
	}
	return clipRunes(oneLineText(g.Summary.FirstLine), summaryLineCap)
}

// minGrantLine bounds the compact lines of a grant's minimal detail block. The
// query text is never one of them: it is shown whole or the call is refused.
const minGrantLine = 100

// grantDetail is one grant's detail block in two sizes.
type grantDetail struct{ full, min string }

// grantDetailOf builds a grant's detail block. The minimal block keeps what the
// brief may have cut and what an approver must never miss: the target group
// line, a collection's scopes, and a query's whole MRQL. The MRQL is never
// clipped, because approving a query whose text was cut approves text nobody
// read; when the whole MRQL of every grant cannot fit, the call is refused.
func grantDetailOf(g *appGrantJSON) grantDetail {
	var full, min strings.Builder
	fmt.Fprintf(&full, "%s:", oneLineText(g.Name))
	fmt.Fprintf(&min, "%s:", clipRunes(oneLineText(g.Name), 60))
	lines := g.Summary.Lines
	for i := 1; i < len(lines); i++ {
		full.WriteString("\n  " + oneLineText(lines[i].Text))
	}
	for _, l := range lines {
		if strings.HasPrefix(l.Text, "Entries are saved as notes in") || strings.HasPrefix(l.Text, "Reads ") {
			min.WriteString("\n  " + clipRunes(oneLineText(l.Text), minGrantLine))
			break
		}
	}
	for _, l := range lines {
		if strings.HasPrefix(l.Text, "Scopes:") {
			min.WriteString("\n  " + clipRunes(oneLineText(l.Text), minGrantLine))
			break
		}
	}
	if g.Summary.MRQL != "" {
		query := "\n  Query:\n    " + strings.ReplaceAll(g.Summary.MRQL, "\n", "\n    ")
		full.WriteString(query)
		min.WriteString(query)
	}
	return grantDetail{full: full.String(), min: min.String()}
}

// assembleEnableMessage is assembleMessage for an approval: the head is never
// cut and every grant keeps a detail block. It reports false when the head and
// the minimal blocks together exceed confirmMessageCap.
func assembleEnableMessage(head []string, details []grantDetail) (string, bool) {
	msg := strings.Join(head, "\n")
	if len(msg) > confirmMessageCap {
		return "", false
	}
	if len(details) == 0 {
		return msg, true
	}
	const header = "\n\nWhat each grant allows:"
	const tail = "\n(more detail is on the note page)"
	used := len(msg) + len(header)
	for _, d := range details {
		used += 1 + len(d.min)
	}
	if used > confirmMessageCap {
		return "", false
	}
	// Upgrade grants to their full block in order while the budget allows.
	blocks := make([]string, len(details))
	cut := false
	for i, d := range details {
		blocks[i] = d.min
		if cut {
			continue
		}
		grow := len(d.full) - len(d.min)
		if used+grow+len(tail) > confirmMessageCap {
			cut = true
			continue
		}
		blocks[i] = d.full
		used += grow
	}
	out := msg + header
	for _, b := range blocks {
		out += "\n" + b
	}
	if cut && len(out)+len(tail) <= confirmMessageCap {
		out += tail
	}
	return out, true
}

// maxRenderProblemsShown caps the flagged calls the message lists.
const maxRenderProblemsShown = 5

// codeDataLines says what the code does with data, read from the render report:
// the bridge calls it makes, grouped by grant. It is a static parse, so the
// heading says it is not exhaustive and that the grants above are the limit. A
// call to a grant that does not exist, or that this approval leaves not enabled,
// is flagged, because it will be refused.
func (c *caller) codeDataLines(view *appViewJSON, chosen []*appGrantJSON) []string {
	if len(view.Render.Calls) == 0 && len(view.Render.Problems) == 0 {
		return []string{"Detected bridge calls (not exhaustive; the grants above are the limit): none. The code makes no data calls."}
	}
	ops := map[string][]string{}
	var order []string
	dynamic := 0
	for _, call := range view.Render.Calls {
		if call.Dynamic {
			dynamic++
			continue
		}
		if _, seen := ops[call.Grant]; !seen {
			order = append(order, call.Grant)
		}
		op := call.Method
		if op == "remove" {
			op = "delete"
		}
		dup := false
		for _, o := range ops[call.Grant] {
			dup = dup || o == op
		}
		if !dup {
			ops[call.Grant] = append(ops[call.Grant], op)
		}
	}
	live := map[string]bool{}
	for _, g := range chosen {
		live[g.Name] = true
	}
	byName := map[string]*appGrantJSON{}
	for i := range view.Grants {
		byName[view.Grants[i].Name] = &view.Grants[i]
	}
	lines := []string{"Detected bridge calls (not exhaustive; the grants above are the limit):"}
	for _, name := range order {
		line := fmt.Sprintf("- %s: %s", clipRunes(oneLineText(name), 60), strings.Join(ops[name], ", "))
		g, exists := byName[name]
		switch {
		case !exists:
			line += " (no grant has this name: these calls will be refused)"
		case live[name]:
		case g.State == "enabled" && g.ApprovedForPublished && view.DraftContentHash == view.PublishedContentHash:
		case g.State == "enabled" && g.ApprovedForPublished:
			line += " (not approved again by this approval: these calls will be refused until it is)"
		default:
			line += " (not enabled by this approval: these calls will be refused until it is)"
		}
		lines = append(lines, line)
	}
	if dynamic > 0 {
		lines = append(lines, fmt.Sprintf("- %d %s with a grant name built at run time, which cannot be listed here", dynamic, plural(dynamic, "call", "calls")))
	}
	for i, p := range view.Render.Problems {
		if i == maxRenderProblemsShown {
			lines = append(lines, fmt.Sprintf("... and %d more problems", len(view.Render.Problems)-i))
			break
		}
		lines = append(lines, "Problem: "+clipRunes(oneLineText(p), 160))
	}
	return lines
}

// checkLineFor is the first line of an enable message. refuse is non-empty when
// the draft's stored check has structural findings and the caller did not
// acknowledge them: the route would answer 409, so nobody is asked.
func checkLineFor(view *appViewJSON, ack string) (line, refuse string) {
	if view.Check == nil {
		return "This code has not been run in a browser yet, so it has not been checked for accessibility problems.", ""
	}
	var structural, other []appFindingJSON
	for _, f := range view.Check.Findings {
		if f.Kind == "structural" {
			structural = append(structural, f)
		} else {
			other = append(other, f)
		}
	}
	if len(structural) == 0 {
		if len(other) > 0 {
			return fmt.Sprintf("The draft preview reported no structural accessibility problems and %d contrast %s (advisory; reported by the app's own page, not verified).",
				len(other), plural(len(other), "warning", "warnings")), ""
		}
		return "The draft preview reported no accessibility problems (reported by the app's own page, not verified).", ""
	}
	var parts []string
	for i, f := range structural {
		if i == maxCheckFindingsShown {
			parts = append(parts, fmt.Sprintf("and %d more", len(structural)-i))
			break
		}
		parts = append(parts, clipRunes(oneLineText(findingText(f)), 160))
	}
	listed := strings.Join(parts, "; ")
	if ack != "problems" {
		return "", fmt.Sprintf("the draft preview reported %d accessibility %s: %s. Fix them with update_app, or pass acknowledgeCheck \"problems\" if the user asks to publish anyway.",
			len(structural), plural(len(structural), "problem", "problems"), listed)
	}
	return fmt.Sprintf("This app has %d accessibility %s: %s. Approving publishes it anyway. The app's own page reported these, and they are not verified.",
		len(structural), plural(len(structural), "problem", "problems"), listed), ""
}

func findingText(f appFindingJSON) string {
	msg := f.Message
	if msg == "" {
		msg = f.Rule
	}
	if f.Line > 0 {
		return fmt.Sprintf("%s (line %d)", msg, f.Line)
	}
	return msg
}

// sharingSentence says what sharing the note puts in front of visitors.
func (c *caller) sharingSentence(view *appViewJSON) string {
	s := "Sharing also makes this app available to anyone who has the note's share link."
	facts, err := c.noteFacts(view.NoteID)
	if err != nil {
		return s + " The rest of the note is not shared while it has an app."
	}
	return s + fmt.Sprintf(" The description, %d other %s and %d %s are not shared while this note has an app.",
		facts.otherBlocks, plural(facts.otherBlocks, "block", "blocks"), facts.files, plural(facts.files, "file", "files"))
}

// codeLine is the short hash and size of the code being published, with how it
// differs from what visitors run now.
func (c *caller) codeLine(view *appViewJSON) string {
	short := view.DraftContentHash
	if len(short) > 12 {
		short = short[:12]
	}
	s := fmt.Sprintf("Code: %s, %d bytes. ", short, len(view.HTML))
	if view.Published == nil {
		return s + "Nothing is published yet, so this is the first version visitors would run."
	}
	if view.DraftContentHash == view.PublishedContentHash {
		return s + "It is the version visitors already run."
	}
	added, removed := lineDelta(view.Published.HTML, view.HTML)
	return s + fmt.Sprintf("Against the version visitors run now: about %d lines added and %d removed.", added, removed)
}

// lineDelta counts the lines of next that are not in prev and the reverse, as
// multisets. It is a cheap measure of how much changed, not a diff.
func lineDelta(prev, next string) (added, removed int) {
	count := map[string]int{}
	for _, l := range strings.Split(prev, "\n") {
		count[l]++
	}
	for _, l := range strings.Split(next, "\n") {
		if count[l] > 0 {
			count[l]--
		} else {
			added++
		}
	}
	for _, n := range count {
		removed += n
	}
	return added, removed
}

// oneLineText flattens whitespace so a value can never start a new line of
// the confirmation, and shows control and format characters as ⟨U+XXXX⟩ so a
// user-created name cannot hide or reorder what the person reads.
func oneLineText(s string) string {
	return application_context.EscapeDisplay(strings.Join(strings.Fields(s), " "), false)
}

// assembleMessage joins the sections that must come first with as much detail
// as fits under confirmMessageCap. The head is never cut unless it alone is too
// long, in which case the whole message is clipped at a rune boundary.
func assembleMessage(head, detail []string) string {
	msg := strings.Join(head, "\n")
	if len(detail) > 0 {
		shown := 0
		const header = "\n\nWhat each grant allows:"
		const tail = "\n(more detail is on the note page)"
		out := msg + header
		for _, d := range detail {
			next := out + "\n" + d
			if len(next)+len(tail) > confirmMessageCap {
				break
			}
			out = next
			shown++
		}
		if shown < len(detail) {
			out += tail
		}
		msg = out
	}
	if len(msg) > confirmMessageCap {
		cut := confirmMessageCap - 3
		for cut > 0 && !utf8.RuneStart(msg[cut]) {
			cut--
		}
		msg = msg[:cut] + "..."
	}
	return msg
}

// ---- putNoteAppGrants (stripPrivateFields, dropEntries) --------------------

// putNoteAppGrantsMessage is the confirmation of a grants save that strips
// private fields from entry notes or removes grants that hold entries. The counts
// come from the same save run as a dry run, as the caller, so they are what the
// confirmed call will do.
func putNoteAppGrantsMessage(_ context.Context, c *caller, op *Operation, args map[string]any) (string, error) {
	dry := make(map[string]any, len(args)+1)
	for k, v := range args {
		dry[k] = v
	}
	dry["dryRun"] = true
	resp, err := dispatch(c.h.opts.Dispatch, c.readOnly(), op, dry, 4<<20)
	if err != nil {
		return "", err
	}
	if resp.Truncated {
		return "", fmt.Errorf("%s returned too much to describe in a confirmation", op.ID)
	}
	if resp.Status >= 300 {
		return "", fmt.Errorf("%d %s", resp.Status, errorText(resp))
	}
	var out struct {
		Strips []struct {
			Grant   string   `json:"grant"`
			Keys    []string `json:"keys"`
			Entries int64    `json:"entries"`
		} `json:"strips"`
		Drops []struct {
			Grant   string `json:"grant"`
			Entries int64  `json:"entries"`
		} `json:"drops"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return "", fmt.Errorf("could not read the preview of this save: %w", err)
	}
	if len(out.Strips) == 0 && len(out.Drops) == 0 {
		return "stripPrivateFields or dropEntries is set, but this save removes no private field from an entry and no grant that holds entries, so nothing is lost. The grants are saved as described.\n\n" + c.preview(op, args), nil
	}
	var head []string
	if len(out.Strips) > 0 {
		var total int64
		lines := make([]string, 0, len(out.Strips))
		for _, s := range out.Strips {
			total += s.Entries
			keys := make([]string, len(s.Keys))
			for i, k := range s.Keys {
				keys[i] = clipRunes(oneLineText(k), 60)
			}
			lines = append(lines, fmt.Sprintf("- %s: %s removed from %d %s", clipRunes(oneLineText(s.Grant), 60), strings.Join(keys, ", "), s.Entries, plural(int(s.Entries), "entry", "entries")))
		}
		head = append(head, fmt.Sprintf("This save permanently removes private fields from %d %s in %d %s. This cannot be undone: the values visitors typed are deleted from the entry notes (the notes and their other fields stay).",
			total, plural(int(total), "entry note", "entry notes"), len(out.Strips), plural(len(out.Strips), "grant", "grants")))
		head = append(head, lines...)
	}
	if len(out.Drops) > 0 {
		var total int64
		lines := make([]string, 0, len(out.Drops))
		for _, d := range out.Drops {
			total += d.Entries
			lines = append(lines, fmt.Sprintf("- %s: %d %s", clipRunes(oneLineText(d.Grant), 60), d.Entries, plural(int(d.Entries), "entry", "entries")))
		}
		head = append(head, fmt.Sprintf("This save removes %d %s that hold entries, so %d %s lose their link to the app: they leave the owner's entries view, visitors can no longer edit their own, and they stop counting toward maxEntries. The entry notes themselves stay.",
			len(out.Drops), plural(len(out.Drops), "grant", "grants"), total, plural(int(total), "entry", "entries")))
		head = append(head, lines...)
	}
	return assembleMessage(head, nil) + "\n\n" + c.preview(op, args), nil
}

// ---- resumeNoteApp ---------------------------------------------------------

func resumeNoteAppMessage(_ context.Context, c *caller, _ *Operation, args map[string]any) (string, error) {
	blockID, err := oneID(args["blockId"])
	if err != nil {
		return "", fmt.Errorf("blockId is required: %w", err)
	}
	view, err := c.noteApp(blockID)
	if err != nil {
		return "", err
	}
	// A grant serves again only if nothing else keeps it inert. With sign-in on
	// that includes its approver being the sharer, which the view reports as the
	// grant's problem; resuming does not change the sharer.
	var live, off []string
	for i := range view.Grants {
		g := &view.Grants[i]
		if g.State != "enabled" || !g.ApprovedForPublished {
			continue
		}
		if g.Problem != "" {
			off = append(off, "- "+grantLine(g)+" ("+clipRunes(oneLineText(g.Problem), 160)+")")
			continue
		}
		live = append(live, "- "+grantLine(g))
	}
	var head []string
	if !view.Paused {
		head = append(head, "This app is not paused, so resuming changes nothing.")
	} else {
		head = append(head, "Resuming gives visitors back exactly what was approved before the pause, nothing more.")
	}
	if len(live) == 0 {
		head = append(head, "Visitors regain the page only: no grant is enabled.")
	} else {
		head = append(head, fmt.Sprintf("Visitors regain %d %s:", len(live), plural(len(live), "grant", "grants")))
		head = append(head, live...)
	}
	if len(off) > 0 {
		head = append(head, fmt.Sprintf("%d enabled %s will stay off after resuming:", len(off), plural(len(off), "grant", "grants")))
		head = append(head, off...)
	}
	if !view.Shared {
		head = append(head, "The note is not shared, so nobody can reach the app until it is.")
	}
	return assembleMessage(head, nil), nil
}

// ---- rotateNoteShare -------------------------------------------------------

func rotateNoteShareMessage(_ context.Context, c *caller, _ *Operation, args map[string]any) (string, error) {
	noteID, err := oneID(args["noteId"])
	if err != nil {
		return "", fmt.Errorf("noteId is required: %w", err)
	}
	head := []string{
		"Rotating replaces this note's share link. The old link stops working at once: anyone who has it, or a page that links to it, loses access.",
		fmt.Sprintf("Note #%s %s", noteID, c.nameOf("getNote", noteID)),
	}
	// Rotating makes the caller the sharer, which matters when the note has an
	// app whose visitors act as the sharer. The sharer is the note's, so the
	// first app block that can be read says it.
	for _, view := range c.appBlocksOf(noteID) {
		if !view.ApprovingTakesOverShare {
			break
		}
		head = append(head, fmt.Sprintf("Rotating also makes you the sharer, so visitors act as you (currently %s), and every enabled grant on this note that was not approved by you goes back to pending.", view.SharerName))
		live, err := c.liveGrantLines(noteID, nil, nil)
		if err != nil {
			return "", err
		}
		if len(live) > 0 {
			head = append(head, "Rotating also makes these app grants live:")
			head = append(head, live...)
		}
		break
	}
	return assembleMessage(head, nil), nil
}

// liveGrantLines is the one-line summary of every app grant on the note that
// sharing it would put in front of visitors: enabled, approved for the
// published code and, with sign-in on, approved by the person who would become
// the sharer. An unreadable block list yields none.
func (c *caller) liveGrantLines(noteID string, approving *appViewJSON, chosen []*appGrantJSON) ([]string, error) {
	blocks, err := c.noteBlocks(noteID)
	if err != nil {
		return nil, nil
	}
	var live []string
	for _, b := range blocks {
		if b.Type != "app" {
			continue
		}
		view, err := c.noteApp(strconv.FormatUint(uint64(b.ID), 10))
		if err != nil {
			return nil, err
		}
		// An approval in progress re-pins only the grants it chose, and the chosen
		// ones are listed with it. When it publishes different code, the rest of
		// its block stops serving, so none of them is live.
		inApproval := approving != nil && b.ID == approving.BlockID
		stops := inApproval && approving.PublishedContentHash != "" && approving.DraftContentHash != approving.PublishedContentHash
		for _, g := range view.Grants {
			if g.State != "enabled" || !g.ApprovedForPublished {
				continue
			}
			if inApproval {
				if stops {
					continue
				}
				chosenHere := false
				for _, ch := range chosen {
					chosenHere = chosenHere || ch.ID == g.ID
				}
				if chosenHere {
					continue
				}
			}
			// With sign-in on, a grant serves only while its approver is the
			// sharer, and the person confirming becomes the sharer.
			if view.ActingUserID != nil && (g.ApprovedByUserID == nil || *g.ApprovedByUserID != *view.ActingUserID) {
				continue
			}
			live = append(live, "- "+grantLine(&g))
		}
	}
	return live, nil
}

// ---- shareNote -------------------------------------------------------------

func shareNoteMessage(_ context.Context, c *caller, op *Operation, args map[string]any) (string, error) {
	noteID, err := oneID(args["noteId"])
	if err != nil {
		return "", nil // the route reports the missing argument
	}
	facts, err := c.noteFacts(uintArg(json.Number(noteID)))
	if err != nil || facts.shared {
		// Sharing a shared note returns its existing link and changes nothing.
		return "", nil
	}
	live, err := c.liveGrantLines(noteID, nil, nil)
	if err != nil {
		return "", err
	}
	if len(live) == 0 {
		return "", nil
	}
	head := append([]string{"Sharing also makes these app grants live:"}, live...)
	return assembleMessage(head, nil) + "\n\n" + c.preview(op, args), nil
}

// ---- deleteBlock / deleteBlockPost -----------------------------------------

func deleteAppBlockMessage(_ context.Context, c *caller, op *Operation, args map[string]any) (string, error) {
	blockID, err := oneID(args["id"])
	if err != nil {
		return "", nil
	}
	noteID, err := oneID(args["noteId"])
	if err != nil {
		return "", nil
	}
	blocks, err := c.noteBlocks(noteID)
	if err != nil {
		return "", nil
	}
	apps, isApp := 0, false
	for _, b := range blocks {
		if b.Type != "app" {
			continue
		}
		apps++
		if strconv.FormatUint(uint64(b.ID), 10) == blockID {
			isApp = true
		}
	}
	if !isApp {
		return "", nil
	}
	var lines []string
	if apps == 1 {
		if facts, err := c.noteFacts(uintArg(json.Number(noteID))); err == nil && facts.shared {
			lines = append(lines, fmt.Sprintf("Deleting this app makes the share page show the rest of this note again: the description, %d blocks and %d files.",
				len(blocks)-1, facts.files))
		}
	}
	// Removing the grants removes the only marker of which entry fields are
	// private, so the delete strips those fields from the entry notes.
	if view, err := c.noteApp(blockID); err == nil && view.PrivateEntryCount > 0 {
		noun := "entries"
		if view.PrivateEntryCount == 1 {
			noun = "entry"
		}
		lines = append(lines, fmt.Sprintf("Deleting this app removes the private fields of %d %s from their notes. The entry notes stay.", view.PrivateEntryCount, noun))
	}
	if len(lines) == 0 {
		return "", nil
	}
	return strings.Join(lines, "\n") + "\n\n" + c.preview(op, args), nil
}

// ---- deleteNote / bulkDeleteNotes / unshareNote -----------------------------

// maxNotesChecked bounds how many notes of a bulk delete are read for apps.
const maxNotesChecked = 25

// appBlocksOf reads each app block of the note as the caller. A block that
// cannot be read is skipped, since the hook only describes.
func (c *caller) appBlocksOf(noteID string) []*appViewJSON {
	blocks, err := c.noteBlocks(noteID)
	if err != nil {
		return nil
	}
	var out []*appViewJSON
	for _, b := range blocks {
		if b.Type != "app" {
			continue
		}
		if view, err := c.noteApp(strconv.FormatUint(uint64(b.ID), 10)); err == nil {
			out = append(out, view)
		}
	}
	return out
}

// deleteNoteMessage says what deleting notes does to the apps they hold: the
// private fields of their entries are removed from the entry notes, and a share
// link that serves an app stops working. A note without an app adds nothing.
func deleteNoteMessage(_ context.Context, c *caller, op *Operation, args map[string]any) (string, error) {
	var ids []string
	for _, key := range []string{"Id", "ID", "id", "Ids"} {
		if got := idList(args[key]); len(got) > 0 {
			ids = got
			break
		}
	}
	var lines []string
	for i, id := range ids {
		if i == maxNotesChecked {
			lines = append(lines, fmt.Sprintf("%d more notes were not checked for apps.", len(ids)-i))
			break
		}
		apps := c.appBlocksOf(id)
		if len(apps) == 0 {
			continue
		}
		var entries int64
		for _, v := range apps {
			entries += v.PrivateEntryCount
		}
		line := fmt.Sprintf("Note #%s %s holds %d %s.", id, c.nameOf("getNote", id), len(apps), plural(len(apps), "app", "apps"))
		if entries > 0 {
			line += fmt.Sprintf(" Deleting it means the private fields of %d %s will be removed from their notes (the entry notes stay).",
				entries, plural(int(entries), "entry", "entries"))
		}
		if apps[0].Shared {
			line += " Its share link stops working."
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "", nil
	}
	return strings.Join(lines, "\n") + "\n\n" + c.preview(op, args), nil
}

// unshareNoteMessage names the enabled grants that go back to pending, because
// sharing again does not bring an old approval back.
func unshareNoteMessage(_ context.Context, c *caller, op *Operation, args map[string]any) (string, error) {
	noteID, err := oneID(args["noteId"])
	if err != nil {
		return "", nil // the route reports the missing argument
	}
	var enabled []string
	for _, view := range c.appBlocksOf(noteID) {
		if !view.Shared {
			return "", nil // nothing to unshare: the route answers
		}
		for i := range view.Grants {
			if view.Grants[i].State == "enabled" {
				enabled = append(enabled, "- "+grantLine(&view.Grants[i]))
			}
		}
	}
	if len(enabled) == 0 {
		return "", nil
	}
	head := append([]string{fmt.Sprintf("Unsharing stops the share link at once. %d enabled app %s go back to pending, so sharing again does not bring %s back: each needs a new approval.",
		len(enabled), plural(len(enabled), "grant", "grants"), plural(len(enabled), "it", "them"))}, enabled...)
	return assembleMessage(head, nil) + "\n\n" + c.preview(op, args), nil
}

// ---- note facts ------------------------------------------------------------

type noteBlockJSON struct {
	ID   uint   `json:"id"`
	Type string `json:"type"`
}

func (c *caller) noteBlocks(noteID string) ([]noteBlockJSON, error) {
	var blocks []noteBlockJSON
	if err := c.readJSON("getBlocksForNote", map[string]any{"noteId": json.Number(noteID)}, &blocks); err != nil {
		return nil, err
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].ID < blocks[j].ID })
	return blocks, nil
}

type noteFactsJSON struct {
	shared      bool
	otherBlocks int
	files       int
}

// noteFacts reads, as the caller, whether the note is shared and what else it
// holds besides its app blocks.
func (c *caller) noteFacts(noteID uint) (*noteFactsJSON, error) {
	id := strconv.FormatUint(uint64(noteID), 10)
	var note struct {
		HasShare  bool  `json:"hasShare"`
		Resources []any `json:"Resources"`
	}
	if err := c.readJSON("getNote", map[string]any{"id": json.Number(id)}, &note); err != nil {
		return nil, err
	}
	blocks, err := c.noteBlocks(id)
	if err != nil {
		return nil, err
	}
	f := &noteFactsJSON{shared: note.HasShare, files: len(note.Resources)}
	for _, b := range blocks {
		if b.Type != "app" {
			f.otherBlocks++
		}
	}
	return f, nil
}

// clipRunes cuts s to at most n runes, with an ellipsis when it cut.
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
