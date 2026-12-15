package server

import (
	"net/http"
	"testing"
)

// Every owner route of note apps has an explicit capability: reads need capRead
// and every write capWrite, the level of sharing a note. The application layer's
// RequireNoteEditable carries the weight for the GETs.
func TestRequiredCapability_NoteAppOwnerRoutes(t *testing.T) {
	cases := []struct {
		method, path string
		want         capability
	}{
		{http.MethodPost, "/v1/note/app", capWrite},
		{http.MethodGet, "/v1/note/app", capRead},
		{http.MethodPut, "/v1/note/app/content", capWrite},
		{http.MethodPut, "/v1/note/app/grants", capWrite},
		{http.MethodPost, "/v1/note/app/grant/enable", capWrite},
		{http.MethodPost, "/v1/note/app/grant/disable", capWrite},
		{http.MethodPost, "/v1/note/app/pause", capWrite},
		{http.MethodPost, "/v1/note/app/resume", capWrite},
		{http.MethodGet, "/v1/note/app/entries", capRead},
		{http.MethodGet, "/v1/note/app/frame", capRead},
		{http.MethodPost, "/v1/note/app/call", capWrite},
		{http.MethodPost, "/v1/note/app/check", capWrite},
		{http.MethodPost, "/v1/note/share/rotate", capWrite},
	}
	for _, c := range cases {
		if got := requiredCapability(c.method, c.path); got != c.want {
			t.Errorf("requiredCapability(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}
