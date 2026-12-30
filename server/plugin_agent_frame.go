package server

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"mahresources/application_context"
)

// The review frame of a plugin's AI request: a document of the host's inside a page of
// the plugin's. The sandbox in its CSP gives it an opaque origin, so the page's script
// can neither read what it shows nor press Send in it
// (docs/plans/2026-12-30-plugin-agent.md, "Why a frame, and what it proves").

//go:embed plugin_agent_frame.html
var pluginAgentFrameHTML string

//go:embed plugin_agent_frame.css
var pluginAgentFrameCSS string

//go:embed plugin_agent_frame.js
var pluginAgentFrameJS string

// pluginAgentFrameCSP is the policy of the frame; %[1]s is the response's nonce.
const pluginAgentFrameCSP = "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; default-src 'none'; " +
	"script-src 'nonce-%[1]s'; style-src 'nonce-%[1]s'; img-src data:; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"

var pluginAgentFrame = template.Must(template.New("frame").Funcs(template.FuncMap{
	"shown": func(text string) template.HTML { return template.HTML(shownText(text)) },
	"plain": func(text string) string {
		return spelledOut(text, func(code string) string { return "[" + code + "]" })
	},
	"pictureURL": func(f *application_context.PluginAgentFile) template.URL {
		return template.URL("data:" + f.MediaType + ";base64," + base64.StdEncoding.EncodeToString(f.Data))
	},
	"size":    shownSize,
	"letters": countLetters,
	"amount":  countAll,
	"formatLetters": func(d application_context.PluginAgentDestination) string {
		if d.Tool == nil {
			return countLetters(d.Format)
		}
		return countLetters(append(slices.Clone(d.Format), application_context.PluginAgentSegment{Text: d.Tool.Description + d.Tool.Schema}))
	},
}).Parse(pluginAgentFrameHTML))

func countLetters(segments []application_context.PluginAgentSegment) string {
	n := 0
	for _, s := range segments {
		n += utf8.RuneCountInString(s.Text)
	}
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%d,%03d", n/1000, n%1000)
}

// countAll says how much a message is, "2 files, 340 characters", since not all of it is
// in view at once.
func countAll(message []application_context.PluginAgentSegment) string {
	files := 0
	for _, s := range message {
		if s.File != nil || s.IsTextFile {
			files++
		}
	}
	text := countLetters(message) + " characters"
	switch files {
	case 0:
		return text
	case 1:
		return "1 file, " + text
	}
	return fmt.Sprintf("%d files, %s", files, text)
}

func shownSize(bytes int64) string {
	switch {
	case bytes < 1000:
		return fmt.Sprintf("%d bytes", bytes)
	case bytes < 1_000_000:
		return fmt.Sprintf("%d KB", (bytes+500)/1000)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
}

// shownText is text as HTML, with every character that cannot be seen spelled out: a
// model reads them all.
func shownText(text string) string {
	const open, closing = "\ue000", "\ue001" // private use, so spelledOut leaves none of them in text
	marked := spelledOut(text, func(code string) string { return open + code + closing })
	return strings.NewReplacer(open, "<code>", closing, "</code>").Replace(template.HTMLEscapeString(marked))
}

// spelledOut replaces each character that cannot be seen by what name makes of its code.
func spelledOut(text string, name func(code string) string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var b strings.Builder
	var before rune
	runes := []rune(text)
	for i, c := range runes {
		var next rune
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		if cannotBeSeen(before, c, next) {
			b.WriteString(name(fmt.Sprintf("U+%04X", c)))
		} else {
			b.WriteRune(c)
		}
		before = c
	}
	return b.String()
}

func cannotBeSeen(before, c, next rune) bool {
	switch {
	case c == '\n' || c == '\t':
		return false
	case c == '\u200d':
		// Between two pictures it makes one of them, as in a family.
		return !joinsPictures(before) || !joinsPictures(next)
	case c == '\ufe0e' || c == '\ufe0f':
		// One after a sign chooses how that is drawn; more of them carry something else.
		return before == 0 || unicode.Is(unicode.Variation_Selector, before) || unicode.IsLetter(before) || unicode.IsSpace(before)
	case unicode.Is(unicode.Variation_Selector, c):
		return true
	case unicode.In(c, unicode.Cc, unicode.Cf, unicode.Co, unicode.Zl, unicode.Zp):
		return true
	case unicode.Is(unicode.Other_Default_Ignorable_Code_Point, c):
		return true
	case c == '\u2800' || c == utf8.RuneError:
		return true
	}
	return !unicode.IsGraphic(c)
}

func joinsPictures(c rune) bool {
	return unicode.In(c, unicode.So, unicode.Sk) || c == '\ufe0f'
}

// setPluginAgentFrameHeaders replaces the application's default headers on the frame.
func setPluginAgentFrameHeaders(h http.Header, nonce string) {
	h.Del("X-Frame-Options")
	h.Set("Content-Security-Policy", fmt.Sprintf(pluginAgentFrameCSP, nonce))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
}

// writePluginAgentFrame answers the review document for v, or the one that says the
// request is gone when v is nil.
func writePluginAgentFrame(w http.ResponseWriter, v *application_context.PluginAgentView) error {
	random := make([]byte, 18)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	data := struct {
		Nonce string
		CSS   template.CSS
		JS    template.JS
		View  *application_context.PluginAgentView
	}{base64.StdEncoding.EncodeToString(random), template.CSS(pluginAgentFrameCSS), template.JS(pluginAgentFrameJS), v}
	name := "review"
	if v == nil || v.State == "finished" {
		name = "gone"
	}
	var page bytes.Buffer
	if err := pluginAgentFrame.ExecuteTemplate(&page, name, data); err != nil {
		return err
	}
	setPluginAgentFrameHeaders(w.Header(), data.Nonce)
	_, err := page.WriteTo(w)
	return err
}
