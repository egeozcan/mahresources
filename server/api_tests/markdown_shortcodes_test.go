package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"mahresources/models"
	"mahresources/models/types"
)

const markdownWithShortcodes = `Before [mrql query='type = note AND name ~ "md-task*" ORDER BY name' scope="global" limit="1" pager="true"] after

[tabs]
[tab label="One"]
first **panel**
[/tab]
[tab label="Two"]

second panel

- with a list

[/tab]
[/tabs]

[calendar mrql="type = note" scope="global" by="createdAt"]
[autorefresh]

now [property path="Name"]

[/autorefresh]

The end`

// Markdown puts shortcodes into paragraphs. As a browser reads the page, every
// interactive element still holds its own content, on the page of an entity, in
// a note's text block and in the editor's preview, with and without the
// sanitizing that accounts bring.
func TestBlockShortcodesInMarkdownKeepTheirContent(t *testing.T) {
	for _, authEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("auth %t", authEnabled), func(t *testing.T) {
			var tc *TestContext
			bearer := ""
			if authEnabled {
				tc = setupAuthEnv(t)
				bearer = roleBearer(t, tc, models.RoleAdmin)
			} else {
				tc = SetupTestEnv(t)
			}
			group := &models.Group{Name: "md-group", Description: markdownWithShortcodes}
			mkSim(t, tc, group)
			for i := 1; i <= 3; i++ {
				mkSim(t, tc, &models.Note{Name: fmt.Sprintf("md-task %d", i), OwnerId: &group.ID})
			}
			note := &models.Note{Name: "md-note", OwnerId: &group.ID}
			mkSim(t, tc, note)
			content, _ := json.Marshal(map[string]string{"text": markdownWithShortcodes})
			mkSim(t, tc, &models.NoteBlock{NoteID: note.ID, Type: "text", Position: "a", Content: types.JSON(content)})

			get := func(path string) string {
				rr := doReq(tc, http.MethodGet, path, map[string]string{"Authorization": bearer, "Accept": "text/html"}, nil, nil)
				if rr.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
				}
				return rr.Body.String()
			}
			for surface, markup := range map[string]string{
				"group page":      get(fmt.Sprintf("/group?id=%d", group.ID)),
				"note page":       get(fmt.Sprintf("/note?id=%d", note.ID)),
				"note text page":  get(fmt.Sprintf("/note/text?id=%d", note.ID)),
				"rendered blocks": get(fmt.Sprintf("/v1/note/renderedTextBlocks?noteId=%d", note.ID)),
			} {
				checkMarkdownShortcodes(t, surface, markup, true)
			}
			checkMarkdownShortcodes(t, "preview", previewHTML(t, previewDescription(tc, bearer, "group", group.ID, markdownWithShortcodes)), false)
		})
	}
}

// checkMarkdownShortcodes parses markup as a browser does. live says that the
// surface can serve another page of a pager.
func checkMarkdownShortcodes(t *testing.T, surface, markup string, live bool) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	type wanted struct{ tag, text string }
	want := []wanted{{"tabs-shortcode", "first panel"}, {"tabs-shortcode", "with a list"}, {"calendar-shortcode", "Sunday"}}
	if live {
		want = append(want, wanted{"mrql-pager", "md-task 1"}, wanted{"mrql-pager", "Showing 1 of 3"}, wanted{"autorefresh-shortcode", "now md-"})
	}
	found := map[wanted]bool{}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for _, w := range want {
				text := nodeText(n)
				if n.Data == w.tag && strings.Contains(text, w.text) {
					found[w] = true
					if strings.Contains(text, "The end") {
						t.Errorf("%s: <%s> swallows what follows it", surface, w.tag)
					}
				}
			}
			if n.Data == "p" && len(n.Attr) == 0 && n.FirstChild == nil {
				t.Errorf("%s: an empty paragraph is left beside a shortcode", surface)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	for _, w := range want {
		if !found[w] {
			t.Errorf("%s: no <%s> holding %q", surface, w.tag, w.text)
		}
	}
}

func nodeText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(nodeText(c))
	}
	return b.String()
}
