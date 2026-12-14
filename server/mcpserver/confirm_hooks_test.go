package mcpserver

import (
	"strings"
	"testing"
	"unicode/utf8"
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
