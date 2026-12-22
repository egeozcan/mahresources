package mrql

import (
	"strings"
	"testing"
)

// completeAtMark completes at the "|" in query.
func completeAtMark(t *testing.T, query string) (Completion, string) {
	t.Helper()
	cut := strings.Index(query, "|")
	if cut < 0 {
		t.Fatalf("no cursor mark in %q", query)
	}
	text := query[:cut] + query[cut+1:]
	return CompleteAt(text, utf16Offset(text, cut)), text
}

func TestCompleteAt_WantedValue(t *testing.T) {
	tests := []struct {
		query    string
		source   ValueSource
		entity   EntityType
		prefix   string
		replaced string // the text From:To covers
	}{
		{`tags = "va|`, ValueTags, EntityUnspecified, "va", `"va`},
		{`tags = "va|"`, ValueTags, EntityUnspecified, "va", `"va"`},
		{`tags = |`, ValueTags, EntityUnspecified, "", ``},
		{`tags = va|`, ValueTags, EntityUnspecified, "va", `va`},
		{`tags != "va|`, ValueTags, EntityUnspecified, "va", `"va`},
		{`tags IN (|`, ValueTags, EntityUnspecified, "", ``},
		{`tags IN ("a", "va|`, ValueTags, EntityUnspecified, "va", `"va`},
		{`tags NOT IN ("a", |`, ValueTags, EntityUnspecified, "", ``},
		{`tags = "a \"b\\|`, ValueTags, EntityUnspecified, `a "b\`, `"a \"b\\`},
		// The rest of a closed literal is replaced with it.
		{`tags = "va|cation trip" AND name = "x"`, ValueTags, EntityUnspecified, "va", `"vacation trip"`},
		// An unfinished literal ends at the cursor, not at the next quote.
		{`tags = "va| AND name = "x"`, ValueTags, EntityUnspecified, "va", `"va`},
		{`name = "Ü😀" AND tags = "va|`, ValueTags, EntityUnspecified, "va", `"va`},
		{`type = resource AND category = "Ph|"`, ValueTaxonomy, EntityResource, "Ph", `"Ph"`},
		{`type = group AND category = "Ph|"`, ValueTaxonomy, EntityGroup, "Ph", `"Ph"`},
		{`type = note AND noteType = "Me|"`, ValueTaxonomy, EntityNote, "Me", `"Me"`},
		{`type = resource AND owner.category = "Ph|"`, ValueTaxonomy, EntityGroup, "Ph", `"Ph"`},
		{`type = resource AND contentType = "im|"`, ValueContentTypes, EntityResource, "im", `"im"`},
		{`type = resource AND owner = "Ac|"`, ValueGroups, EntityUnspecified, "Ac", `"Ac"`},
		{`type = resource AND owner.name = "Ac|"`, ValueGroups, EntityUnspecified, "Ac", `"Ac"`},
		{`type = resource AND owner.parent.tags = "Ac|"`, ValueTags, EntityGroup, "Ac", `"Ac"`},
		{`type = group AND name = "Ac|"`, ValueGroups, EntityUnspecified, "Ac", `"Ac"`},
		{`type = group AND parent = |`, ValueGroups, EntityUnspecified, "", ``},
		{`type = note SCOPE "Ac|`, ValueGroups, EntityUnspecified, "Ac", `"Ac`},
		{`type = note SCOPE |`, ValueGroups, EntityUnspecified, "", ``},
		{`type = note AND scope = "Ac|"`, ValueGroups, EntityUnspecified, "Ac", `"Ac"`},
		{`type = note AND scope NOT IN ("Ac|`, ValueGroups, EntityUnspecified, "Ac", `"Ac`},
		{`type = group AND ownResources.contentType = "im|"`, ValueContentTypes, EntityResource, "im", `"im"`},
		{`meta.status = "op|"`, ValueMetaValues, EntityUnspecified, "op", `"op"`},
		{`type = note AND meta.a.b = op|en`, ValueMetaValues, EntityNote, "op", `open`},
		{`type = note AND owner.meta.status IN ("a", "op|"`, ValueMetaValues, EntityGroup, "op", `"op"`},
		{`meta.|`, ValueMetaKeys, EntityUnspecified, "", `meta.`},
		{`type = note AND meta.st|atus = "x"`, ValueMetaKeys, EntityNote, "st", `meta.status`},
		{`type = note AND owner.meta.address.ci|`, ValueMetaKeys, EntityGroup, "address.ci", `owner.meta.address.ci`},
		{`type = note ORDER BY meta.st|`, ValueMetaKeys, EntityNote, "st", `meta.st`},
		{`type = resource SUM(fileSize) , COUNT_IF(tags = "va|`, ValueTags, EntityResource, "va", `"va`},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			c, text := completeAtMark(t, tt.query)
			w := c.Wanted
			if w == nil {
				t.Fatal("no value wanted")
			}
			if w.Source != tt.source || w.Prefix != tt.prefix {
				t.Errorf("source=%v prefix=%q, want %v %q", w.Source, w.Prefix, tt.source, tt.prefix)
			}
			if tt.entity != EntityUnspecified && w.Entity != tt.entity {
				t.Errorf("entity=%v, want %v", w.Entity, tt.entity)
			}
			if got := text[byteOffset(text, w.From):byteOffset(text, w.To)]; got != tt.replaced {
				t.Errorf("range covers %q, want %q", got, tt.replaced)
			}
		})
	}
}

func TestCompleteAt_NoValueWanted(t *testing.T) {
	for _, query := range []string{
		`|`,
		`tags|`,
		`tags |`,
		`tags = "vacation"|`,
		`tags = "vacation" |`,
		`tags IS |`,
		`type = resource AND name = "va|"`,
		`type = resource AND resources.name = "va|"`,
		`type = note AND description ~ "va|"`,
		`type = note AND category = "va|"`,
		`category = "va|"`,
		`hash = "va|"`,
		`TEXT ~ "va|"`,
		`shared = "tr|"`,
		`type = re|`,
		`created > |`,
		`created.|`,
		`tags.|`,
		`meta|`,
		`type = note SCOPE|`,
		`type = note GROUP BY tags COUNT() HAVING COUNT() = |`,
		`type = resource AND SIMILAR TO resource(|`,
	} {
		if c, _ := completeAtMark(t, query); c.Wanted != nil {
			t.Errorf("%s: want no value, got %+v", query, *c.Wanted)
		}
	}
}

func TestCompleteAt_MetaKeyAndPattern(t *testing.T) {
	c, _ := completeAtMark(t, `type = note AND owner.meta.address.city ~ "Ber|`)
	if c.Wanted == nil || c.Wanted.MetaKey != "address.city" || !c.Wanted.Pattern {
		t.Fatalf("wanted = %+v", c.Wanted)
	}
	c, _ = completeAtMark(t, `type = note AND owner.meta.address.ci|`)
	if c.Wanted == nil || c.Wanted.Chain != "owner.meta." {
		t.Fatalf("wanted = %+v", c.Wanted)
	}
}

// The cursor counts UTF-16 units. Read as bytes it would stop inside "tags",
// five bytes short, and offer fields.
func TestComplete_CursorCountsUTF16Units(t *testing.T) {
	query := `name = "Übü😀" AND type = `
	units := 0
	for _, r := range query {
		units++
		if r > 0xFFFF {
			units++
		}
	}
	if !hasSuggestion(Complete(query, units), "resource") {
		t.Errorf("no entity types offered at the end of %q", query)
	}
}

func TestComplete_DottedAndNegatedFields(t *testing.T) {
	// A meta key called "created" holds any value, so a plain value comes first;
	// a relation's date is a date.
	if got := Complete(`meta.created = `, 100); len(got) == 0 || got[0].Value != `"value"` {
		t.Errorf("a meta key offers no plain value first: %v", got)
	}
	if got := Complete(`type = resource AND owner.created > `, 100); !hasSuggestion(got, "-7d") {
		t.Errorf("no date suggestions for owner.created: %v", got)
	}
	if got := Complete(`type NOT IN (`, 100); !hasSuggestion(got, "resource") {
		t.Errorf("no entity types inside NOT IN: %v", got)
	}
}

func TestQuoteStringRoundTrips(t *testing.T) {
	for _, s := range []string{`plain`, `a "b"`, `C:\dir\`, `\"`, `Über`, ``} {
		tok := NewLexer(QuoteString(s)).Next()
		if tok.Type != TokenString || tok.Value != s {
			t.Errorf("QuoteString(%q) = %s reads back as %q", s, QuoteString(s), tok.Value)
		}
	}
}

func TestIsMetaPath(t *testing.T) {
	for path, want := range map[string]bool{
		"status": true, "a.b_c.d2": true, "type": true, "": false, "a b": false, "a. b": false,
		"due-date": false, "2024": false, "in": false, "größe": false, "a.": false, `a"`: false,
	} {
		if got := IsMetaPath(path); got != want {
			t.Errorf("IsMetaPath(%q) = %v, want %v", path, got, want)
		}
	}
}
