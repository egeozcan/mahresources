package api_tests

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// #166: the share page put a todos item id into single-quoted JavaScript
// string literals inside Alpine attributes with HTML escaping only. The
// browser decodes &#39; back to ' before Alpine reads the attribute, so an id
// holding a quote ended the literal and the rest ran as expression code. Each
// decoded attribute must keep the id inside its string literal.
func TestShareTodosItemIdStaysInsideItsStringLiteral(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	note := &models.Note{Name: "todos-note"}
	require.NoError(t, tc.DB.Create(note).Error)
	createBlock(t, tc, note.ID, "todos", "a",
		[]byte(`{"items":[{"id":"x');document.title='pwned';('","label":"Task"}]}`))
	token := shareNote(t, tc, note.ID)

	rr := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	body := rr.Body.String()

	quotesOutsideId := map[string]int{":checked": 2, "@change": 2, ":class": 4}
	seen := 0
	for attr, want := range quotesOutsideId {
		re := regexp.MustCompile(regexp.QuoteMeta(attr) + `="([^"]*)"`)
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			decoded := html.UnescapeString(m[1])
			if !strings.Contains(decoded, "isChecked(") && !strings.Contains(decoded, "toggleItem(") {
				continue
			}
			seen++
			if got := strings.Count(decoded, "'"); got != want {
				t.Errorf("%s decodes to %q: the id's quote ends the string literal", attr, decoded)
			}
		}
	}
	require.Equal(t, 3, seen, "expected the three todos attributes on the page")
}
