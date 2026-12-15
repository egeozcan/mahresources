package block_types

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// An app block's content is {title, html, lang?}: a body fragment of HTML, CSS
// and JS that runs in a sandboxed frame (docs/plans/2026-12-14-note-apps.md).
//
// This validator checks the content's shape only: the keys, their sizes and the
// lang tag. models/ may import nothing but constants, so the fragment rules and
// the lint live in noteapplint, which application_context calls.
//
// Keys are read by exact name out of map[string]json.RawMessage, with no case
// or Unicode folding, so the validator and the renderer always read the same
// fields. Decoding into a struct would not do: encoding/json matches struct
// fields case-insensitively.

const (
	// AppMaxTitleChars is the longest title, in characters.
	AppMaxTitleChars = 120
	// AppMaxHTMLBytes is the largest fragment, in bytes (512 KiB).
	AppMaxHTMLBytes = 512 << 10
	// AppMaxLangBytes is the longest lang tag, the length BCP 47 recommends
	// readers support.
	AppMaxLangBytes = 35
	// AppDefaultLang is the document language when the content has no lang.
	AppDefaultLang = "en"
)

// ErrAppContentTooLarge marks a fragment over AppMaxHTMLBytes, so the owner
// route can answer 413 rather than 422.
var ErrAppContentTooLarge = errors.New("app content is too large")

// appLangTag is the shape of a BCP 47 tag: a primary language subtag of 2 to 8
// letters (or the private-use and grandfathered prefixes x- and i-), then subtags of 1 to 8 letters or digits. It does not check the
// IANA registry; <html lang> with an unknown tag is harmless.
var appLangTag = regexp.MustCompile(`^(?:[A-Za-z]{2,8}|[xXiI](?:-[A-Za-z0-9]{1,8})+)(?:-[A-Za-z0-9]{1,8})*$`)

// ErrAppContentInvalid marks content ParseAppContent refused for a reason the
// author can fix, so a route can answer 422 with the message and keep every
// other failure out of the response.
var ErrAppContentInvalid = errors.New("app content is invalid")

type appContentInvalid struct{ err error }

func (e appContentInvalid) Error() string        { return e.err.Error() }
func (e appContentInvalid) Unwrap() error        { return e.err }
func (e appContentInvalid) Is(target error) bool { return target == ErrAppContentInvalid }

// AppContent is an app block's content after defaults are applied.
type AppContent struct {
	Title string
	Lang  string
	HTML  string
}

// ParseAppContent validates content and returns it with defaults applied (an
// absent lang is "en").
func ParseAppContent(content json.RawMessage) (AppContent, error) {
	c, err := parseAppContent(content)
	if err != nil {
		return c, appContentInvalid{err}
	}
	return c, nil
}

func parseAppContent(content json.RawMessage) (AppContent, error) {
	var c AppContent
	trimmed := bytes.TrimSpace(content)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return c, errors.New("app block content must be a JSON object")
	}
	if err := RejectAmbiguousBlockKeys("app", content); err != nil {
		return c, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(content, &fields); err != nil {
		return c, err
	}
	for key := range fields {
		switch key {
		case "title", "html", "lang":
		default:
			return c, fmt.Errorf("app block content has an unknown key %q (allowed: title, html, lang)", key)
		}
	}

	title, ok, err := appString(fields, "title")
	if err != nil {
		return c, err
	}
	if !ok || strings.TrimSpace(title) == "" {
		return c, errors.New("app block content must have a non-blank 'title'")
	}
	if n := utf8.RuneCountInString(title); n > AppMaxTitleChars {
		return c, fmt.Errorf("app title is %d characters; the limit is %d", n, AppMaxTitleChars)
	}
	// The title is named in the approval and on the share page: control and
	// format characters could hide or reorder it, as in a grant label
	// (application_context's checkShownText applies the same rule there).
	for _, r := range title {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return c, errors.New("app title contains control or formatting characters")
		}
	}

	html, ok, err := appString(fields, "html")
	if err != nil {
		return c, err
	}
	if !ok {
		return c, errors.New("app block content must have an 'html' field")
	}
	if len(html) > AppMaxHTMLBytes {
		return c, fmt.Errorf("%w: html is %d bytes; the limit is %d", ErrAppContentTooLarge, len(html), AppMaxHTMLBytes)
	}

	lang := AppDefaultLang
	if _, present := fields["lang"]; present {
		l, _, err := appString(fields, "lang")
		if err != nil {
			return c, err
		}
		if len(l) > AppMaxLangBytes {
			return c, fmt.Errorf("app lang is %d bytes; the limit is %d", len(l), AppMaxLangBytes)
		}
		if !appLangTag.MatchString(l) {
			return c, fmt.Errorf("app lang %q is not a BCP 47 language tag (for example en or de-CH)", l)
		}
		lang = l
	}
	return AppContent{Title: title, Lang: lang, HTML: html}, nil
}

// appString reads fields[key] as a JSON string. ok is false when it is absent.
func appString(fields map[string]json.RawMessage, key string) (value string, ok bool, err error) {
	raw, present := fields[key]
	if !present {
		return "", false, nil
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", true, fmt.Errorf("app %s must be a string", key)
	}
	return value, true, nil
}

// Hash is the canonical SHA-256 of the content, as lowercase hex. The input is
// the UTF-8 bytes of title, lang and html in that order, each prefixed by its
// byte length as an 8-byte big-endian integer, so no two different contents
// share an input. An empty lang is "en" before hashing. One function computes
// it for review, get_app and publish.
func (c AppContent) Hash() string {
	lang := c.Lang
	if lang == "" {
		lang = AppDefaultLang
	}
	h := sha256.New()
	var n [8]byte
	for _, part := range []string{c.Title, lang, c.HTML} {
		binary.BigEndian.PutUint64(n[:], uint64(len(part)))
		h.Write(n[:])
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// AppContentHashFromJSON parses stored content and returns its Hash.
func AppContentHashFromJSON(content json.RawMessage) (string, error) {
	c, err := ParseAppContent(content)
	if err != nil {
		return "", err
	}
	return c.Hash(), nil
}

// AppBlockType implements BlockType for note apps.
type AppBlockType struct{}

func (AppBlockType) Type() string { return "app" }

func (AppBlockType) ValidateContent(content json.RawMessage) error {
	_, err := ParseAppContent(content)
	return err
}

// ValidateState accepts only an empty object. An app block has no state: the
// paused flag lives in note_app_controls, where the generic block routes
// cannot clear it.
func (AppBlockType) ValidateState(state json.RawMessage) error {
	var s map[string]json.RawMessage
	if err := json.Unmarshal(state, &s); err != nil {
		return errors.New("app block state must be a JSON object")
	}
	if len(s) != 0 {
		return errors.New("app blocks have no state")
	}
	return nil
}

func (AppBlockType) DefaultContent() json.RawMessage {
	return json.RawMessage(`{"title": "Untitled app", "html": "", "lang": "en"}`)
}

func (AppBlockType) DefaultState() json.RawMessage {
	return json.RawMessage(`{}`)
}

func init() {
	RegisterBlockType(AppBlockType{})
}
