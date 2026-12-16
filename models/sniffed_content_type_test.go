package models

import (
	"mime"
	"testing"
)

func TestSanitizeSniffedContentType(t *testing.T) {
	cases := map[string]string{
		"image/png":                               "image/png",
		"text/html; charset=utf-8":                "text/html; charset=utf-8",
		"text/plain; charset=ISO-8859-1":          "text/plain; charset=ISO-8859-1",
		"text/html; charset=x');probe('":          "text/html",
		`text/html; charset=a"b<c>d&e`:            "text/html",
		"text/html; charset=x y{{7*7}}":           "text/html",
		"text/html; charset=":                     "text/html",
		"text/html; charset":                      "text/html",
		"text/xml; charset=utf-8; x=a;b":          "text/xml",
		"text/html; charset=utf-8;charset=koi8-r": "text/html",
		"text/html; charset=a;b=c":                "text/html",
		"text/html; CHARSET=utf-8":                "text/html; charset=utf-8",
		"text/html; x=a":                          "text/html",
		"text/html; charset=utf-8; bad=\"q\"":     "text/html",
	}
	for in, want := range cases {
		got := SanitizeSniffedContentType(in)
		if got != want {
			t.Errorf("SanitizeSniffedContentType(%q) = %q, want %q", in, got, want)
		}
		if _, _, err := mime.ParseMediaType(got); err != nil {
			t.Errorf("SanitizeSniffedContentType(%q) = %q, not a media type: %v", in, got, err)
		}
	}
}
