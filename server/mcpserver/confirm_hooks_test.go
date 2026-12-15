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
