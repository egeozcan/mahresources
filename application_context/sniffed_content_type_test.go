package application_context

import (
	"mime"
	"testing"

	"mahresources/models"
)

// Issue #178: mimetype copies an HTML <meta charset> or an XML <?xml
// encoding?> into the detected type verbatim, so an uploader chose the
// charset parameter of the stored content type, quotes and parentheses
// included. The sniffed base type is trustworthy; the parameter is not.
var sniffedCharsetCases = []struct {
	name, file, body, want string
}{
	{"html hostile charset", "a.html", `<html><head><meta charset="x');probe('"></head><body>hi</body></html>`, "text/html"},
	{"xml hostile encoding", "b.xml", `<?xml version="1.0" encoding="x');probe('"?><root/>`, "text/xml"},
	{"html quoted junk", "c.html", `<html><head><meta charset='a"b<c>d&e'></head><body>hi</body></html>`, "text/html"},
	{"html charset smuggles a second charset", "e.html", `<html><head><meta charset="utf-8;charset=koi8-r"></head><body>hi</body></html>`, "text/html"},
	{"html charset smuggles a parameter", "f.html", `<html><head><meta charset="a;b=c"></head><body>hi</body></html>`, "text/html"},
	{"html benign charset", "d.html", `<html><head><meta charset="utf-8"></head><body>hi</body></html>`, "text/html; charset=utf-8"},
}

func TestAddResourceDropsAHostileSniffedCharset(t *testing.T) {
	ctx := newThumbnailTestContext(t, "sniffed_charset_add_resource")
	owner := &models.Group{Name: "owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	for _, c := range sniffedCharsetCases {
		t.Run(c.name, func(t *testing.T) {
			added, err := ctx.AddResource(newBytesFile([]byte(c.body)), c.file, makeCreator(owner.ID, c.file))
			if err != nil {
				t.Fatalf("AddResource: %v", err)
			}
			var stored models.Resource
			if err := ctx.db.First(&stored, added.ID).Error; err != nil {
				t.Fatalf("reload: %v", err)
			}
			if stored.ContentType != c.want {
				t.Errorf("stored content type %q, want %q", stored.ContentType, c.want)
			}
			if _, _, err := mime.ParseMediaType(stored.ContentType); err != nil {
				t.Errorf("stored content type %q is not a media type: %v", stored.ContentType, err)
			}
		})
	}
}

func TestVersionUploadDropsAHostileSniffedCharset(t *testing.T) {
	for _, c := range sniffedCharsetCases {
		if got := detectContentType([]byte(c.body)); got != c.want {
			t.Errorf("%s: detectContentType = %q, want %q", c.name, got, c.want)
		}
	}
}
