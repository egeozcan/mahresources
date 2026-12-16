package application_context

import (
	"mime"
	"mime/multipart"
	"testing"

	"github.com/spf13/afero"
	"mahresources/models"
	"mahresources/models/query_models"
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

// UploadNewVersion writes the sniffed type to two rows: the new version and
// the owning resource. Both stored values are read back, so the test fails if
// either write stops using the sanitized result.
func TestUploadNewVersionStoresASanitizedSniffedContentType(t *testing.T) {
	ctx := newThumbnailTestContext(t, "sniffed_charset_upload_version")
	owner := &models.Group{Name: "owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	base, err := ctx.AddResource(newBytesFile([]byte("plain base content")), "base.txt", makeCreator(owner.ID, "base.txt"))
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	for _, c := range sniffedCharsetCases {
		t.Run(c.name, func(t *testing.T) {
			version, err := ctx.UploadNewVersion(base.ID, newBytesFile([]byte(c.body)), &multipart.FileHeader{Filename: c.file}, c.name)
			if err != nil {
				t.Fatalf("UploadNewVersion: %v", err)
			}
			var storedVersion models.ResourceVersion
			if err := ctx.db.First(&storedVersion, version.ID).Error; err != nil {
				t.Fatalf("reload version: %v", err)
			}
			if storedVersion.ContentType != c.want {
				t.Errorf("stored version content type %q, want %q", storedVersion.ContentType, c.want)
			}
			var storedResource models.Resource
			if err := ctx.db.First(&storedResource, base.ID).Error; err != nil {
				t.Fatalf("reload resource: %v", err)
			}
			if storedResource.ContentType != c.want {
				t.Errorf("stored resource content type %q, want %q", storedResource.ContentType, c.want)
			}
		})
	}
}

func TestAddLocalResourceStoresASanitizedSniffedContentType(t *testing.T) {
	ctx := newThumbnailTestContext(t, "sniffed_charset_add_local")
	altFs := afero.NewMemMapFs()
	ctx.altFileSystems["testfs"] = altFs
	for _, c := range sniffedCharsetCases {
		t.Run(c.name, func(t *testing.T) {
			path := "/" + c.file
			if err := afero.WriteFile(altFs, path, []byte(c.body), 0644); err != nil {
				t.Fatalf("write local file: %v", err)
			}
			added, err := ctx.AddLocalResource(c.file, &query_models.ResourceFromLocalCreator{
				ResourceQueryBase: query_models.ResourceQueryBase{Name: c.name},
				LocalPath:         path,
				PathName:          "testfs",
			})
			if err != nil {
				t.Fatalf("AddLocalResource: %v", err)
			}
			var stored models.Resource
			if err := ctx.db.First(&stored, added.ID).Error; err != nil {
				t.Fatalf("reload resource: %v", err)
			}
			if stored.ContentType != c.want {
				t.Errorf("stored content type %q, want %q", stored.ContentType, c.want)
			}
			if stored.CurrentVersionID != nil {
				var v models.ResourceVersion
				if err := ctx.db.First(&v, *stored.CurrentVersionID).Error; err != nil {
					t.Fatalf("reload version: %v", err)
				}
				if v.ContentType != c.want {
					t.Errorf("stored version content type %q, want %q", v.ContentType, c.want)
				}
			}
		})
	}
}

// An auto-detect rule is written against the raw sniffed type, parameter and
// all, and compared verbatim. Sanitizing the stored value must not change
// what the rule sees: the category is applied, the stored type is sanitized.
func TestAutoDetectRuleMatchesTheRawSniffedType(t *testing.T) {
	const body = `<html><head><meta charset="iso_8859-1:1987"></head><body>hi</body></html>`
	const rawType = "text/html; charset=iso_8859-1:1987"
	const rule = `{"contentTypes":["` + rawType + `"],"priority":10}`

	t.Run("AddResource", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "sniffed_raw_rule_add_resource")
		owner := &models.Group{Name: "owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatal(err)
		}
		cat := models.ResourceCategory{Name: "Legacy HTML", AutoDetectRules: rule}
		if err := ctx.db.Create(&cat).Error; err != nil {
			t.Fatal(err)
		}
		added, err := ctx.AddResource(newBytesFile([]byte(body)), "legacy.html", makeCreator(owner.ID, "legacy.html"))
		if err != nil {
			t.Fatalf("AddResource: %v", err)
		}
		var stored models.Resource
		if err := ctx.db.First(&stored, added.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.ResourceCategoryId != cat.ID {
			t.Errorf("category %d, want the rule's category %d", stored.ResourceCategoryId, cat.ID)
		}
		if stored.ContentType != models.SanitizeSniffedContentType(rawType) || stored.ContentType == rawType {
			t.Errorf("stored content type %q, want the sanitized form of %q", stored.ContentType, rawType)
		}
	})

	t.Run("AddLocalResource", func(t *testing.T) {
		ctx := setupLocalResourceDetectContext(t)
		cat := models.ResourceCategory{Name: "Legacy HTML", AutoDetectRules: rule}
		if err := ctx.db.Create(&cat).Error; err != nil {
			t.Fatal(err)
		}
		altFs := afero.NewMemMapFs()
		ctx.altFileSystems["testfs"] = altFs
		if err := afero.WriteFile(altFs, "/legacy.html", []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		res, err := ctx.AddLocalResource("legacy.html", &query_models.ResourceFromLocalCreator{
			ResourceQueryBase: query_models.ResourceQueryBase{Name: "legacy.html"},
			LocalPath:         "/legacy.html",
			PathName:          "testfs",
		})
		if err != nil {
			t.Fatalf("AddLocalResource: %v", err)
		}
		if res.ResourceCategoryId != cat.ID {
			t.Errorf("category %d, want the rule's category %d", res.ResourceCategoryId, cat.ID)
		}
		if res.ContentType != models.SanitizeSniffedContentType(rawType) || res.ContentType == rawType {
			t.Errorf("stored content type %q, want the sanitized form of %q", res.ContentType, rawType)
		}
	})
}
