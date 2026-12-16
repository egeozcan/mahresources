package api_tests

import (
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// jsStringLiteralValue decodes the body of a single-quoted JavaScript string
// literal (the text between the quotes): \uXXXX, \xXX and single-character
// escapes.
func jsStringLiteralValue(t *testing.T, lit string) string {
	t.Helper()
	var out strings.Builder
	for i := 0; i < len(lit); i++ {
		c := lit[i]
		if c != '\\' {
			out.WriteByte(c)
			continue
		}
		i++
		require.Less(t, i, len(lit), "dangling backslash in %q", lit)
		switch lit[i] {
		case 'u':
			require.LessOrEqual(t, i+5, len(lit), "short \\u escape in %q", lit)
			n, err := strconv.ParseUint(lit[i+1:i+5], 16, 32)
			require.NoError(t, err)
			out.WriteRune(rune(n))
			i += 4
		case 'x':
			require.LessOrEqual(t, i+3, len(lit), "short \\x escape in %q", lit)
			n, err := strconv.ParseUint(lit[i+1:i+3], 16, 32)
			require.NoError(t, err)
			out.WriteRune(rune(n))
			i += 2
		default:
			out.WriteByte(lit[i])
		}
	}
	return out.String()
}

// #166: the share page put a todos item id into single-quoted JavaScript
// string literals inside Alpine attributes with HTML escaping only. The
// browser decodes &#39; back to ' before Alpine reads the attribute, so an id
// holding a quote ended the literal and the rest ran as expression code. Each
// decoded attribute must be the exact expression the template builds, with the
// id as one string literal that decodes back to the original id.
func TestShareTodosItemIdStaysInsideItsStringLiteral(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	const itemID = `x');document.title='pwned';('\q"<b>`
	idJSON, err := json.Marshal(itemID)
	require.NoError(t, err)
	note := &models.Note{Name: "todos-note"}
	require.NoError(t, tc.DB.Create(note).Error)
	createBlock(t, tc, note.ID, "todos", "a",
		[]byte(`{"items":[{"id":`+string(idJSON)+`,"label":"Task"}]}`))
	token := shareNote(t, tc, note.ID)

	rr := shareGet(t, shareRouter, "/s/"+token)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	body := rr.Body.String()

	call := regexp.MustCompile(`^(.*?)(isChecked|toggleItem)\('((?:[^'\\]|\\.)*)'\)(.*)$`)
	wantShape := map[string]string{
		":checked": "isChecked('ID')",
		"@change":  "toggleItem('ID')",
		":class":   "{ 'line-through text-stone-400': isChecked('ID') }",
	}
	seen := 0
	for attr, shape := range wantShape {
		re := regexp.MustCompile(regexp.QuoteMeta(attr) + `="([^"]*)"`)
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			decoded := html.UnescapeString(m[1])
			if !strings.Contains(decoded, "isChecked(") && !strings.Contains(decoded, "toggleItem(") {
				continue
			}
			seen++
			parts := call.FindStringSubmatch(decoded)
			require.NotNil(t, parts, "%s decodes to %q: not one call with one string literal", attr, decoded)
			require.Equal(t, itemID, jsStringLiteralValue(t, parts[3]), "%s decodes to %q", attr, decoded)
			require.Equal(t, shape, parts[1]+parts[2]+"('ID')"+parts[4], "%s decodes to %q", attr, decoded)
		}
	}
	require.Equal(t, 3, seen, "expected the three todos attributes on the page")
}
