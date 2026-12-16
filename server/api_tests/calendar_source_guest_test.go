package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mahresources/deferredtoken"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// #164: a calendar block's feed URL is a bearer credential for the calendar
// (and may carry a password). A read-only guest never edits the block, so it
// gets the calendars' id, name and color on every surface that serializes
// blocks, and a failed fetch's error text names no part of the URL. A writer
// still gets the full content it edits.
func TestCalendarSourceIsHiddenFromGuests(t *testing.T) {
	tc := setupAuthEnv(t)

	// A loopback port nothing listens on: the fetch fails as a transport error.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	feed := fmt.Sprintf("http://alice:APPPASS@127.0.0.1:%d/private-PATHSECRET/basic.ics?token=QSECRET", port)
	secrets := []string{"APPPASS", "alice", "PATHSECRET", "QSECRET", `"source"`}

	group := &models.Group{Name: "cal-scope"}
	require.NoError(t, tc.DB.Create(group).Error)
	note := &models.Note{Name: "cal-note", OwnerId: &group.ID}
	require.NoError(t, tc.DB.Create(note).Error)
	block := &models.NoteBlock{NoteID: note.ID, Type: "calendar", Position: "a", State: []byte("{}"),
		Content: []byte(fmt.Sprintf(`{"calendars":[{"id":"c1","name":"WorkCal","color":"#f00","source":{"type":"url","url":%q}}]}`, feed))}
	require.NoError(t, tc.DB.Create(block).Error)

	bearer := func(username string, role models.Role, scope *uint) string {
		u, err := tc.AppCtx.CreateUser(&application_context.UserInput{Username: username, Password: "password1", Role: role, ScopeGroupId: scope})
		require.NoError(t, err)
		raw, _, err := tc.AppCtx.CreateApiToken(u.ID, "t", nil)
		require.NoError(t, err)
		return "Bearer " + raw
	}
	guest := bearer("cal-guest", models.RoleGuest, &group.ID)
	editor := bearer("cal-editor", models.RoleEditor, nil)

	get := func(auth, path string) string {
		t.Helper()
		rr := doReq(tc, http.MethodGet, path, map[string]string{"Authorization": auth}, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", path, rr.Body.String())
		return rr.Body.String()
	}
	for _, path := range []string{
		fmt.Sprintf("/v1/note/blocks?noteId=%d", note.ID),
		fmt.Sprintf("/v1/note/block?id=%d", block.ID),
		fmt.Sprintf("/v1/note?id=%d", note.ID),
		fmt.Sprintf("/note.json?id=%d", note.ID),
		fmt.Sprintf("/note?id=%d", note.ID),
		// The edit form's JSON and the hover card embed the note model too.
		fmt.Sprintf("/note/edit.json?id=%d", note.ID),
		fmt.Sprintf("/note/edit?id=%d", note.ID),
		fmt.Sprintf("/hovercard?type=note&id=%d", note.ID),
	} {
		body := get(guest, path)
		if !strings.HasPrefix(path, "/note/edit?") {
			require.Contains(t, body, "WorkCal", "%s: the calendar's name is gone for the guest", path)
		}
		checked := secrets
		if !strings.Contains(path, "json") && !strings.HasPrefix(path, "/v1/") && !strings.HasPrefix(path, "/hovercard") {
			// The HTML page has x-ref="source" of its own; the data is what counts.
			checked = secrets[:4]
		}
		for _, secret := range checked {
			if strings.Contains(body, secret) || strings.Contains(body, strings.ReplaceAll(secret, `"`, "&#34;")) {
				i := strings.Index(body, secret)
				if i < 0 {
					i = strings.Index(body, strings.ReplaceAll(secret, `"`, "&#34;"))
				}
				t.Errorf("%s leaks %s to the guest: ...%s...", path, secret, body[max(0, i-200):min(len(body), i+100)])
			}
		}
	}
	require.Contains(t, get(editor, fmt.Sprintf("/v1/note/blocks?noteId=%d", note.ID)), "PATHSECRET", "an editor lost the source it edits")

	// Writer controls: the edit JSON and the hover card still carry the source.
	for _, path := range []string{
		fmt.Sprintf("/note/edit.json?id=%d", note.ID),
		fmt.Sprintf("/hovercard?type=note&id=%d", note.ID),
	} {
		require.Contains(t, get(editor, path), "PATHSECRET", "%s: an editor lost the source it edits", path)
	}

	for _, auth := range []string{guest, editor} {
		body := get(auth, fmt.Sprintf("/v1/note/block/calendar/events?blockId=%d&start=2026-01-01&end=2026-01-31", block.ID))
		require.Contains(t, body, `"errors"`, "the closed port should fail the fetch: %s", body)
		for _, secret := range append(secrets[:4], "127.0.0.1", fmt.Sprint(port)) {
			if strings.Contains(body, secret) {
				t.Errorf("the events error text leaks %s: %s", secret, body)
			}
		}
	}
}

// #164 (R2-3): a shortcode render of a note must not print a calendar block's
// feed URL for a reader who cannot write. [property path="Blocks.0.Content"]
// reads the block straight off the loaded note, so every surface that renders
// shortcodes against a note projects it for a non-writer first. The editor
// control proves the shortcode does print the source where it is allowed to.
func TestCalendarSourceIsHiddenFromGuestShortcodeRenders(t *testing.T) {
	tc := setupAuthEnv(t)

	group := &models.Group{Name: "cal-render-scope"}
	require.NoError(t, tc.DB.Create(group).Error)
	note := &models.Note{Name: "cal-render-note", OwnerId: &group.ID}
	require.NoError(t, tc.DB.Create(note).Error)
	feed := "https://cal.example.test/private-RENDERSECRET/basic.ics?token=RQSECRET"
	block := &models.NoteBlock{NoteID: note.ID, Type: "calendar", Position: "a", State: []byte("{}"),
		Content: []byte(fmt.Sprintf(`{"calendars":[{"id":"c1","name":"RenderCal","color":"#f00","source":{"type":"url","url":%q}}]}`, feed))}
	require.NoError(t, tc.DB.Create(block).Error)
	textBlock := &models.NoteBlock{NoteID: note.ID, Type: "text", Position: "b", State: []byte("{}"),
		Content: []byte(`{"text":"[property path=\"Blocks.0.Content\"]"}`)}
	require.NoError(t, tc.DB.Create(textBlock).Error)

	bearer := func(username string, role models.Role, scope *uint) string {
		u, err := tc.AppCtx.CreateUser(&application_context.UserInput{Username: username, Password: "password1", Role: role, ScopeGroupId: scope})
		require.NoError(t, err)
		raw, _, err := tc.AppCtx.CreateApiToken(u.ID, "t", nil)
		require.NoError(t, err)
		return "Bearer " + raw
	}
	guest := bearer("calr-guest", models.RoleGuest, &group.ID)
	editor := bearer("calr-editor", models.RoleEditor, nil)

	secrets := []string{"RENDERSECRET", "RQSECRET", "cal.example.test"}
	body := `[property path="Blocks.0.Content"]`
	type surface struct {
		name string
		do   func(auth string) string
	}
	surfaces := []surface{
		{"deferred", func(auth string) string {
			token := deferredtoken.Seal(tc.AppCtx.DeferredSigningKey(), "note", note.ID, body)
			payload, _ := json.Marshal(map[string]any{"token": token})
			rr := doReq(tc, http.MethodPost, "/v1/shortcodes/deferred", map[string]string{"Authorization": auth, "Content-Type": "application/json"}, nil, bytes.NewReader(payload))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			return rr.Body.String()
		}},
		{"renderedTextBlocks", func(auth string) string {
			rr := doReq(tc, http.MethodGet, fmt.Sprintf("/v1/note/renderedTextBlocks?noteId=%d", note.ID), map[string]string{"Authorization": auth}, nil, nil)
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			return rr.Body.String()
		}},
	}
	for _, s := range surfaces {
		got := s.do(guest)
		for _, secret := range secrets {
			if strings.Contains(got, secret) {
				t.Errorf("%s leaks %s to the guest: %s", s.name, secret, got)
			}
		}
		require.Contains(t, s.do(editor), "RENDERSECRET", "%s: the editor control must still see the source", s.name)
	}
}
