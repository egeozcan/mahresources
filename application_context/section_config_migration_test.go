package application_context

import (
	"encoding/json"
	"testing"

	"mahresources/models"
	"mahresources/models/types"
)

// Issue #154: values stored before ValidateSectionConfig refused "__proto__"
// may still carry the key. The startup migration strips it at any depth.
func TestStripProtoFromSectionConfigText(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"a":1,"__proto__":{"x":1},"b":2}`, `{"a":1,"b":2}`},
		{`{"tags":{"__proto__":{"y":true},"state":"open"}}`, `{"tags":{"state":"open"}}`},
		{`{"list":[{"__proto__":1,"k":"v"},[{"__proto__":null}]]}`, `{"list":[{"k":"v"},[{}]]}`},
		{`{"__proto__":{"x":1},"n":1e5,"big":12345678901234567890}`, `{"n":1e5,"big":12345678901234567890}`},
		{`{"s":"__proto__","a":"<b>"}`, `{"s":"__proto__","a":"<b>"}`},
	}
	for _, c := range cases {
		got, changed, err := stripProtoFromSectionConfigText(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if !changed && got != c.in {
			t.Errorf("%s: unchanged but text differs", c.in)
		}
		if changed != (c.want != c.in) {
			t.Errorf("%s: changed=%v", c.in, changed)
		}
		if got != c.want {
			t.Errorf("%s: got %s want %s", c.in, got, c.want)
		}
	}
	for _, in := range []string{`not json`, `{"a":`, ``} {
		if _, changed, _ := stripProtoFromSectionConfigText(in); changed {
			t.Errorf("%q must not be reported changed", in)
		}
	}
}

func TestMigrateStripProtoFromSectionConfigs(t *testing.T) {
	ctx := createTestContext(t)
	db := ctx.db

	dirty := `{"tags":false,"__proto__":{"polluted":true},"nested":{"__proto__":{"a":1},"keep":[{"__proto__":2,"k":3}]}}`
	clean := `{"tags":false,"nested":{"keep":[{"k":3}]}}`
	untouched := `{"tags":true,  "z": 1.50}`

	cat := models.Category{Name: "dirty-cat", SectionConfig: types.JSON(dirty)}
	catOK := models.Category{Name: "ok-cat", SectionConfig: types.JSON(untouched)}
	rc := models.ResourceCategory{Name: "dirty-rc", SectionConfig: types.JSON(`{"__proto__":{"x":1}}`)}
	nt := models.NoteType{Name: "dirty-nt", SectionConfig: types.JSON(`{"a":[{"__proto__":{}}]}`)}
	for _, v := range []any{&cat, &catOK, &rc, &nt} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	snapRaw := func(sc string) string {
		s, err := models.TemplateSnapshot{"SectionConfig": sc, "Name": "x"}.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	revDirty := models.TemplateRevision{CarrierType: models.TemplateCarrierCategory, CarrierID: cat.ID, Number: 1, Source: "save", Snapshot: snapRaw(dirty)}
	revOK := models.TemplateRevision{CarrierType: models.TemplateCarrierCategory, CarrierID: cat.ID, Number: 2, Source: "save", Snapshot: snapRaw(untouched)}
	for _, v := range []any{&revDirty, &revOK} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	var reloaded models.Category
	db.First(&reloaded, catOK.ID)
	before := reloaded.UpdatedAt

	check := func() {
		t.Helper()
		var got models.Category
		db.Where("id = ?", cat.ID).First(&got)
		assertJSONEqual(t, string(got.SectionConfig), clean)
		var gotOK models.Category
		db.First(&gotOK, catOK.ID)
		got = gotOK
		if string(got.SectionConfig) != untouched {
			t.Errorf("clean row rewritten: %s", got.SectionConfig)
		}
		if !got.UpdatedAt.Equal(before) {
			t.Errorf("UpdatedAt changed on untouched row")
		}
		var gotRC models.ResourceCategory
		db.First(&gotRC, rc.ID)
		assertJSONEqual(t, string(gotRC.SectionConfig), `{}`)
		var gotNT models.NoteType
		db.First(&gotNT, nt.ID)
		assertJSONEqual(t, string(gotNT.SectionConfig), `{"a":[{}]}`)

		var r1, r2 models.TemplateRevision
		db.First(&r1, revDirty.ID)
		db.First(&r2, revOK.ID)
		s1, err := models.ParseTemplateSnapshot(r1.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		assertJSONEqual(t, s1["SectionConfig"].(string), clean)
		if s1["Name"] != "x" {
			t.Errorf("other snapshot fields lost: %v", s1)
		}
		if r2.Snapshot != revOK.Snapshot {
			t.Errorf("clean revision rewritten")
		}
	}

	for run := 1; run <= 2; run++ {
		res, err := MigrateStripProtoFromSectionConfigs(db)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		wantChanged := 0
		if run == 1 {
			wantChanged = 4 // category, resource category, note type, one revision snapshot
		}
		if res.Changed != wantChanged {
			t.Errorf("run %d: changed=%d want %d", run, res.Changed, wantChanged)
		}
		check()
	}
}

func assertJSONEqual(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("got %q: %v", got, err)
	}
	_ = json.Unmarshal([]byte(want), &w)
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Errorf("got %s want %s", got, want)
	}
}
