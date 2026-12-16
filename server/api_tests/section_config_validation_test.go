package api_tests

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mahresources/models"
)

// Issue #154: SectionConfig was stored exactly as submitted. A "__proto__" key
// then reached sectionConfigForm.js, whose merge ran Object.assign on
// Object.prototype in the browser of whoever opened the carrier's edit page;
// an editor could plant that for an admin through a Note Type. Non-JSON and
// non-object values were accepted silently too.
func TestInvalidSectionConfigIsRejectedOnEveryCarrier(t *testing.T) {
	carriers := []struct {
		name       string
		createPath string
		updatePath string
	}{
		{"category", "/v1/category", "/v1/category"},
		{"resourceCategory", "/v1/resourceCategory", "/v1/resourceCategory"},
		{"noteType", "/v1/note/noteType", "/v1/note/noteType/edit"},
	}
	const valid = `{"tags":false,"ownEntities":{"state":"collapsed"}}`
	invalid := []string{
		`{"__proto__":{"polluted":"yes"}}`,
		`{"ownEntities":{"__proto__":{"polluted":"yes"}}}`,
		`not json`,
		`[1,2]`,
		`"text"`,
		// Whitespace-only is not the empty "keep the current value" sentinel the
		// writers test for with == "", so it must not pass and overwrite.
		"   ",
		"\n",
	}

	for _, c := range carriers {
		t.Run(c.name, func(t *testing.T) {
			tc := SetupTestEnv(t)
			name := "sc-" + c.name

			// Positive control: a valid config saves on both paths.
			ok := tc.MakeRequest(http.MethodPost, c.createPath, map[string]any{"Name": name, "SectionConfig": valid})
			if ok.Code != http.StatusOK {
				t.Fatalf("a VALID SectionConfig was rejected with %d: %s", ok.Code, ok.Body.String())
			}
			var created map[string]any
			_ = json.Unmarshal(ok.Body.Bytes(), &created)
			id, _ := created["ID"].(float64)
			if id == 0 {
				t.Fatalf("no ID in the create response: %s", ok.Body.String())
			}
			if up := tc.MakeRequest(http.MethodPost, c.updatePath, map[string]any{"ID": id, "Name": name, "SectionConfig": valid}); up.Code != http.StatusOK {
				t.Fatalf("POST %s with a VALID SectionConfig returned %d: %s", c.updatePath, up.Code, up.Body.String())
			}

			for _, bad := range invalid {
				cr := tc.MakeRequest(http.MethodPost, c.createPath, map[string]any{"Name": name + "-bad", "SectionConfig": bad})
				if cr.Code != http.StatusBadRequest {
					t.Errorf("create with SectionConfig %s returned %d, want 400: %s", bad, cr.Code, cr.Body.String())
				}
				up := tc.MakeRequest(http.MethodPost, c.updatePath, map[string]any{"ID": id, "Name": name, "SectionConfig": bad})
				if up.Code != http.StatusBadRequest {
					t.Errorf("update with SectionConfig %s returned %d, want 400: %s", bad, up.Code, up.Body.String())
				}
				if !strings.Contains(strings.ToLower(up.Body.String()), "section config") {
					t.Errorf("the rejection does not name the field: %s", up.Body.String())
				}
			}

			if stored := sectionConfigOf(t, tc, c.name, name); stored != valid {
				t.Errorf("stored SectionConfig = %q, want the last valid value %q", stored, valid)
			}
		})
	}
}

func sectionConfigOf(t *testing.T, tc *TestContext, carrier, name string) string {
	t.Helper()
	var raw []byte
	var err error
	switch carrier {
	case "category":
		var row models.Category
		err = tc.DB.Where("name = ?", name).First(&row).Error
		raw = row.SectionConfig
	case "resourceCategory":
		var row models.ResourceCategory
		err = tc.DB.Where("name = ?", name).First(&row).Error
		raw = row.SectionConfig
	case "noteType":
		var row models.NoteType
		err = tc.DB.Where("name = ?", name).First(&row).Error
		raw = row.SectionConfig
	}
	if err != nil {
		t.Fatalf("reload %s %q: %v", carrier, name, err)
	}
	return string(raw)
}
