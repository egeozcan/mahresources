package mcpserver

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"mahresources/application_context"
)

func TestAssembleMessageKeepsTheHeadAndCapsTheWhole(t *testing.T) {
	head := []string{"CHECK", "- grant one", "- grant two"}
	var detail []string
	for i := 0; i < 50; i++ {
		detail = append(detail, strings.Repeat("é", 400))
	}
	msg := assembleMessage(head, detail)
	if len(msg) > confirmMessageCap {
		t.Fatalf("message is %d bytes, cap %d", len(msg), confirmMessageCap)
	}
	if !strings.HasPrefix(msg, "CHECK\n- grant one\n- grant two") {
		t.Fatalf("head not first: %q", msg[:40])
	}
	if !utf8.ValidString(msg) {
		t.Fatal("message is not valid UTF-8")
	}
	if !strings.Contains(msg, "more detail is on the note page") {
		t.Fatal("a cut message does not say so")
	}
	// A head alone over the cap is clipped on a rune boundary.
	huge := assembleMessage([]string{strings.Repeat("é", confirmMessageCap)}, nil)
	if len(huge) > confirmMessageCap || !utf8.ValidString(huge) {
		t.Fatalf("clip: %d bytes, valid=%v", len(huge), utf8.ValidString(huge))
	}
}

// Twenty grants that each expose everything still show their scope marker in the
// head of a capped confirmation: the headline carries it, and the detail is what
// gets cut.
func TestAssembleMessageKeepsWideScopeMarkersForTwentyGrants(t *testing.T) {
	var head, detail []string
	for i := 0; i < 20; i++ {
		g := application_context.AppGrant{Name: "g", Kind: application_context.AppKindCollection, Label: strings.Repeat("label ", 40),
			Collection: &application_context.AppCollectionConfig{
				GroupID: 1, TitleField: "name", Permissions: []string{"list", "create", "update", "delete"},
				ListScope: application_context.AppScopeAll, EditScope: application_context.AppScopeAll, MaxEntries: 10,
				Fields: []application_context.AppField{{Name: "name", Type: application_context.AppFieldString}},
			}}
		s := application_context.SummarizeAppGrant(g, application_context.AppSummaryNames{})
		head = append(head, "- "+clipRunes(oneLineText(s.FirstLine()), summaryLineCap))
		detail = append(detail, strings.Repeat("d", 900))
	}
	msg := assembleMessage(head, detail)
	if len(msg) > confirmMessageCap {
		t.Fatalf("message is %d bytes, cap %d", len(msg), confirmMessageCap)
	}
	if n := strings.Count(msg, "everyone sees every entry"); n != 20 {
		t.Fatalf("%d of 20 headlines kept the list marker", n)
	}
	if n := strings.Count(msg, "anyone can edit any entry"); n != 20 {
		t.Fatalf("%d of 20 headlines kept the edit marker", n)
	}
}

// Every grant's minimal detail block is always shown, however large the full
// details are; when even the minimal blocks cannot fit, nothing is assembled.
func TestAssembleEnableMessageAlwaysShowsEveryGrantsMinimalDetail(t *testing.T) {
	head := []string{"CHECK", "- brief one", "- brief two"}
	var details []grantDetail
	for i := 0; i < 20; i++ {
		details = append(details, grantDetail{
			full: fmt.Sprintf("grant%02d:\n  %s", i, strings.Repeat("x", 4000)),
			min:  fmt.Sprintf("grant%02d: minimal", i),
		})
	}
	msg, ok := assembleEnableMessage(head, details)
	if !ok {
		t.Fatal("minimal blocks fit but the message was refused")
	}
	if len(msg) > confirmMessageCap {
		t.Fatalf("message is %d bytes, cap %d", len(msg), confirmMessageCap)
	}
	for i := 0; i < 20; i++ {
		if !strings.Contains(msg, fmt.Sprintf("grant%02d:", i)) {
			t.Fatalf("grant %d has no detail block", i)
		}
	}

	// A head that leaves no room for the minimal blocks is refused, not clipped.
	if _, ok := assembleEnableMessage([]string{strings.Repeat("h", confirmMessageCap-100)}, details); ok {
		t.Fatal("a message that cannot show every grant was assembled")
	}
	if _, ok := assembleEnableMessage([]string{strings.Repeat("h", confirmMessageCap+1)}, nil); ok {
		t.Fatal("an oversized head was assembled")
	}
}

// A query grant's MRQL is what visitors run, so even the minimal detail block
// carries all of it, and a collection's keeps the target group line.
func TestGrantDetailNeverClipsAQueryAndKeepsTheGroupLine(t *testing.T) {
	mrql := "type = note AND name ~ \"" + strings.Repeat("x", 4096) + "\""
	q := &appGrantJSON{Name: "q"}
	q.Summary.MRQL = mrql
	q.Summary.Lines = []struct {
		Text string `json:"text"`
	}{{Text: "Visitors can run a fixed query: Q"}, {Text: "Reads notes inside group “Inbox” (#12) and its subgroups"}}
	d := grantDetailOf(q)
	if !strings.Contains(d.min, mrql) || !strings.Contains(d.full, mrql) {
		t.Fatal("a detail block clipped the query")
	}
	if !strings.Contains(d.min, "Reads notes inside group “Inbox” (#12)") {
		t.Fatalf("minimal block lost the group line: %q", d.min[:200])
	}

	c := &appGrantJSON{Name: "c"}
	c.Summary.Lines = []struct {
		Text string `json:"text"`
	}{{Text: "Visitors can list entries: C"}, {Text: "Entries are saved as notes in group “Inbox” (#12)"}, {Text: "Scopes: listScope: own, editScope: own"}}
	if m := grantDetailOf(c).min; !strings.Contains(m, "group “Inbox” (#12)") || !strings.Contains(m, "Scopes:") {
		t.Fatalf("collection minimal block: %q", m)
	}

	// Several 4 KiB queries cannot all be shown whole: no message is built.
	var details []grantDetail
	for i := 0; i < 3; i++ {
		details = append(details, grantDetailOf(q))
	}
	if _, ok := assembleEnableMessage([]string{"CHECK"}, details); ok {
		t.Fatal("a message that cannot show every query whole was assembled")
	}
	if msg, ok := assembleEnableMessage([]string{"CHECK"}, details[:1]); !ok || !strings.Contains(msg, mrql) {
		t.Fatal("one 4 KiB query fits and must be shown whole")
	}
}

// Names in a confirmation are user-created text: hidden and reordering
// characters show as ⟨U+XXXX⟩ and whitespace flattens.
func TestOneLineTextEscapesHiddenCharacters(t *testing.T) {
	got := oneLineText("Party\u202e  list\r\n\x1b[2J\u200b")
	if got != "Party⟨U+202E⟩ list ⟨U+001B⟩[2J⟨U+200B⟩" {
		t.Fatalf("got %q", got)
	}
}
