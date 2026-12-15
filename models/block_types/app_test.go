package block_types

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAppBlockType_IsRegistered(t *testing.T) {
	bt := GetBlockType("app")
	require.NotNil(t, bt)
	assert.Equal(t, "app", bt.Type())
	assert.NoError(t, bt.ValidateContent(bt.DefaultContent()), "the default content must validate")
	assert.NoError(t, bt.ValidateState(bt.DefaultState()))
}

func TestAppBlockType_ValidateContent(t *testing.T) {
	bt := GetBlockType("app")
	long := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{"minimal", `{"title":"RSVP","html":""}`, ""},
		{"with lang", `{"title":"RSVP","html":"<p>x</p>","lang":"de-CH"}`, ""},
		{"private use tag", `{"title":"RSVP","html":"","lang":"x-klingon"}`, ""},
		{"title at limit", `{"title":"` + long(120) + `","html":""}`, ""},
		{"title counts characters not bytes", `{"title":"` + strings.Repeat("é", 120) + `","html":""}`, ""},
		{"title too long", `{"title":"` + long(121) + `","html":""}`, "title"},
		{"title missing", `{"html":""}`, "title"},
		{"title blank", `{"title":"   ","html":""}`, "title"},
		{"title not a string", `{"title":5,"html":""}`, "title"},
		{"title with a bidi override", `{"title":"Safe\u202eevil","html":""}`, "control or formatting"},
		{"title with a zero-width space", `{"title":"a\u200bb","html":""}`, "control or formatting"},
		{"title with a musical format character", `{"title":"a\ud834\udd73b","html":""}`, "control or formatting"},
		{"title with a newline", `{"title":"a\nb","html":""}`, "control or formatting"},
		{"title with a control character", `{"title":"a\u0007b","html":""}`, "control or formatting"},
		{"title with a line separator", `{"title":"a\u2028b","html":""}`, "control or formatting"},
		{"title with ordinary non-ASCII text", `{"title":"Caf\u00e9 \u4e2d\u6587 \ud83c\udf89","html":""}`, ""},
		{"html missing", `{"title":"x"}`, "html"},
		{"html not a string", `{"title":"x","html":{}}`, "html"},
		{"html at limit", `{"title":"x","html":"` + long(AppMaxHTMLBytes) + `"}`, ""},
		{"html over limit", `{"title":"x","html":"` + long(AppMaxHTMLBytes+1) + `"}`, "html"},
		{"lang too long", `{"title":"x","html":"","lang":"en-` + long(40) + `"}`, "lang"},
		{"lang malformed", `{"title":"x","html":"","lang":"not a tag"}`, "lang"},
		{"lang empty", `{"title":"x","html":"","lang":""}`, "lang"},
		{"lang not a string", `{"title":"x","html":"","lang":1}`, "lang"},
		{"unknown key", `{"title":"x","html":"","extra":1}`, "extra"},
		{"case-folded key", `{"Title":"x","html":""}`, "Title"},
		{"duplicate after fold", `{"title":"x","Title":"y","html":""}`, "duplicate keys"},
		{"unicode folded key", `{"title":"x","htmſl":"","html":""}`, "htmſl"},
		{"not an object", `[1]`, "object"},
		{"null", `null`, "object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := bt.ValidateContent(json.RawMessage(tc.content))
			if tc.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestAppBlockType_OversizeHTMLIsDistinguishable(t *testing.T) {
	bt := GetBlockType("app")
	err := bt.ValidateContent(json.RawMessage(`{"title":"x","html":"` + strings.Repeat("a", AppMaxHTMLBytes+1) + `"}`))
	assert.True(t, errors.Is(err, ErrAppContentTooLarge), "the route maps this to 413")
}

func TestAppBlockType_StateIsEmptyOnly(t *testing.T) {
	bt := GetBlockType("app")
	assert.NoError(t, bt.ValidateState(json.RawMessage(`{}`)))
	assert.Error(t, bt.ValidateState(json.RawMessage(`{"paused":false}`)), "paused lives in note_app_controls, never in state")
}

func TestParseAppContent_AppliesDefaults(t *testing.T) {
	c, err := ParseAppContent(json.RawMessage(`{"title":"T","html":"<p>x</p>"}`))
	require.NoError(t, err)
	assert.Equal(t, AppContent{Title: "T", Lang: "en", HTML: "<p>x</p>"}, c)
}

// The hash input is length-prefixed so no two different contents share it. The
// expected digest below was computed outside this code with
//
//	python3 -c 'import hashlib,struct; p=lambda s: struct.pack(">Q",len(s.encode()))+s.encode(); print(hashlib.sha256(p("RSVP")+p("en")+p("<p>hi</p>")).hexdigest())'
func TestAppContentHash_PinnedOutput(t *testing.T) {
	c := AppContent{Title: "RSVP", HTML: "<p>hi</p>"}
	assert.Equal(t, "66f52b63afeedf16694d0a3584fa55191145160632dd355e5a8b904843802ae3", c.Hash())
	// An absent lang is "en", so spelling it out cannot change the hash.
	assert.Equal(t, c.Hash(), AppContent{Title: "RSVP", Lang: "en", HTML: "<p>hi</p>"}.Hash())
	assert.NotEqual(t, c.Hash(), AppContent{Title: "RSVP", Lang: "de", HTML: "<p>hi</p>"}.Hash())
}

func TestAppContentHash_FieldBoundariesCannotShift(t *testing.T) {
	a := AppContent{Title: "ab", Lang: "c", HTML: "d"}
	b := AppContent{Title: "a", Lang: "bc", HTML: "d"}
	c := AppContent{Title: "ab", Lang: "cd", HTML: ""}
	assert.NotEqual(t, a.Hash(), b.Hash())
	assert.NotEqual(t, a.Hash(), c.Hash())
}

func TestAppContentHash_RawContentMatchesParsed(t *testing.T) {
	raw := json.RawMessage(`{"html":"<p>hi</p>","title":"RSVP"}`)
	got, err := AppContentHashFromJSON(raw)
	require.NoError(t, err)
	assert.Equal(t, AppContent{Title: "RSVP", HTML: "<p>hi</p>"}.Hash(), got, "key order and defaults do not matter")
}
