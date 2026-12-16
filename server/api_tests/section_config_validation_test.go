package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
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

func descriptionOf(t *testing.T, tc *TestContext, carrier, name string) string {
	t.Helper()
	var err error
	var desc string
	switch carrier {
	case "category":
		var row models.Category
		err = tc.DB.Where("name = ?", name).First(&row).Error
		desc = row.Description
	case "resourceCategory":
		var row models.ResourceCategory
		err = tc.DB.Where("name = ?", name).First(&row).Error
		desc = row.Description
	case "noteType":
		var row models.NoteType
		err = tc.DB.Where("name = ?", name).First(&row).Error
		desc = row.Description
	}
	if err != nil {
		t.Fatalf("reload %s %q: %v", carrier, name, err)
	}
	return desc
}

// A row stored before SectionConfig was validated can hold a value the
// validator now refuses. A partial edit that leaves SectionConfig out must not
// send that stored value back through the validator: the writers already read
// an empty SectionConfig as "keep the current one". Sending an invalid value
// explicitly is still a 400, and it leaves the legacy value alone.
func TestPartialEditOmittingSectionConfigKeepsLegacyInvalidValue(t *testing.T) {
	carriers := []struct {
		name       string
		updatePath string
		create     func(tc *TestContext, name, legacy string) uint
	}{
		{"category", "/v1/category", func(tc *TestContext, name, legacy string) uint {
			row := models.Category{Name: name, SectionConfig: []byte(legacy)}
			if err := tc.DB.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			return row.ID
		}},
		{"resourceCategory", "/v1/resourceCategory", func(tc *TestContext, name, legacy string) uint {
			row := models.ResourceCategory{Name: name, SectionConfig: []byte(legacy)}
			if err := tc.DB.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			return row.ID
		}},
		{"noteType", "/v1/note/noteType/edit", func(tc *TestContext, name, legacy string) uint {
			row := models.NoteType{Name: name, SectionConfig: []byte(legacy)}
			if err := tc.DB.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			return row.ID
		}},
	}

	for _, c := range carriers {
		for _, legacy := range []string{`[]`, `not json`} {
			t.Run(c.name+"/"+legacy, func(t *testing.T) {
				tc := SetupTestEnv(t)
				name := "legacy-" + c.name
				id := c.create(tc, name, legacy)

				// JSON body without SectionConfig.
				js := tc.MakeRequest(http.MethodPost, c.updatePath, map[string]any{"ID": id, "Name": name, "Description": "json edit"})
				if js.Code != http.StatusOK {
					t.Fatalf("JSON partial edit returned %d, want 200: %s", js.Code, js.Body.String())
				}
				if got := descriptionOf(t, tc, c.name, name); got != "json edit" {
					t.Errorf("after JSON edit Description = %q, want the edit applied", got)
				}
				if got := sectionConfigOf(t, tc, c.name, name); got != legacy {
					t.Errorf("after JSON edit SectionConfig = %q, want %q", got, legacy)
				}

				// Form body without SectionConfig.
				fm := tc.MakeFormRequest(http.MethodPost, c.updatePath, url.Values{
					"ID": {strconv.Itoa(int(id))}, "Name": {name}, "Description": {"form edit"},
				})
				if fm.Code != http.StatusOK {
					t.Fatalf("form partial edit returned %d, want 200: %s", fm.Code, fm.Body.String())
				}
				if got := descriptionOf(t, tc, c.name, name); got != "form edit" {
					t.Errorf("after form edit Description = %q, want the edit applied", got)
				}
				if got := sectionConfigOf(t, tc, c.name, name); got != legacy {
					t.Errorf("after form edit SectionConfig = %q, want %q", got, legacy)
				}

				// Explicit invalid input is still refused.
				bad := tc.MakeRequest(http.MethodPost, c.updatePath, map[string]any{"ID": id, "Name": name, "SectionConfig": `[1]`})
				if bad.Code != http.StatusBadRequest {
					t.Errorf("explicit invalid SectionConfig returned %d, want 400: %s", bad.Code, bad.Body.String())
				}
				if got := descriptionOf(t, tc, c.name, name); got != "form edit" {
					t.Errorf("after refused edit Description = %q, want it left at %q", got, "form edit")
				}
				if got := sectionConfigOf(t, tc, c.name, name); got != legacy {
					t.Errorf("after refused edit SectionConfig = %q, want %q", got, legacy)
				}
			})
		}
	}
}
