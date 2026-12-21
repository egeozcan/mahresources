package openapi

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"mahresources/models/query_models"
)

// Test types for schema generation
type SimpleStruct struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Count       int    `json:"count"`
	Active      bool   `json:"active"`
}

type NestedStruct struct {
	ID     uint         `json:"id"`
	Name   string       `json:"name"`
	Simple SimpleStruct `json:"simple"`
}

type StructWithTags struct {
	ID        uint      `json:"id" gorm:"primarykey"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Internal  string    `json:"-"`
}

type StructWithSlice struct {
	ID          uint           `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Names       []string       `json:"names"`
	Items       []SimpleStruct `json:"items"`
}

type QueryStruct struct {
	Name   string   `json:"name"`
	Tags   []string `json:"tags"`
	Limit  int      `json:"limit"`
	Active bool     `json:"active"`
}

func TestGenerateSchema_BasicTypes(t *testing.T) {
	g := NewSchemaGenerator()

	tests := []struct {
		name         string
		input        interface{}
		expectedType string
	}{
		{"string", "", "string"},
		{"int", 0, "integer"},
		{"int64", int64(0), "integer"},
		{"float64", float64(0), "number"},
		{"bool", false, "boolean"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema := g.GenerateSchema(reflect.TypeOf(tt.input))
			if schema == nil || schema.Value == nil {
				t.Fatal("expected non-nil schema")
			}
			if schema.Value.Type.Slice()[0] != tt.expectedType {
				t.Errorf("expected type %s, got %v", tt.expectedType, schema.Value.Type)
			}
		})
	}
}

func TestGenerateSchema_TimeType(t *testing.T) {
	g := NewSchemaGenerator()

	schema := g.GenerateSchema(reflect.TypeOf(time.Time{}))
	if schema == nil || schema.Value == nil {
		t.Fatal("expected non-nil schema")
	}
	if schema.Value.Type.Slice()[0] != "string" {
		t.Errorf("expected type string for time.Time, got %v", schema.Value.Type)
	}
	if schema.Value.Format != "date-time" {
		t.Errorf("expected format date-time, got %s", schema.Value.Format)
	}
}

// A time.Duration is encoded as its integer count of nanoseconds, which a bare
// integer schema leaves a client to guess.
func TestGenerateSchema_DurationTypeNamesItsUnit(t *testing.T) {
	g := NewSchemaGenerator()

	schema := g.GenerateSchema(reflect.TypeOf(time.Duration(0)))
	if schema == nil || schema.Value == nil {
		t.Fatal("expected non-nil schema")
	}
	if schema.Value.Type.Slice()[0] != "integer" || schema.Value.Format != "int64" {
		t.Errorf("expected an int64 integer for time.Duration, got %v %q", schema.Value.Type, schema.Value.Format)
	}
	if !strings.Contains(schema.Value.Description, "nanoseconds") {
		t.Errorf("the time.Duration schema does not name its unit: %q", schema.Value.Description)
	}
}

func TestGenerateSchema_Struct(t *testing.T) {
	g := NewSchemaGenerator()

	schema := g.GenerateSchema(reflect.TypeOf(SimpleStruct{}))

	// Should create a reference to a component schema
	if schema.Ref == "" {
		t.Error("expected schema reference for named struct")
	}
	if schema.Ref != "#/components/schemas/SimpleStruct" {
		t.Errorf("expected ref #/components/schemas/SimpleStruct, got %s", schema.Ref)
	}

	// Check that the schema was added to components
	componentSchema, exists := g.Schemas["SimpleStruct"]
	if !exists {
		t.Fatal("expected SimpleStruct schema in components")
	}

	// Verify properties
	props := componentSchema.Value.Properties
	if props["id"] == nil {
		t.Error("expected 'id' property")
	}
	if props["name"] == nil {
		t.Error("expected 'name' property")
	}
	if props["description"] == nil {
		t.Error("expected 'description' property")
	}
	if props["count"] == nil {
		t.Error("expected 'count' property")
	}
	if props["active"] == nil {
		t.Error("expected 'active' property")
	}
}

func TestGenerateSchema_ReadOnlyFields(t *testing.T) {
	g := NewSchemaGenerator()

	g.GenerateSchema(reflect.TypeOf(StructWithTags{}))

	componentSchema, exists := g.Schemas["StructWithTags"]
	if !exists {
		t.Fatal("expected StructWithTags schema in components")
	}

	props := componentSchema.Value.Properties

	// ID with gorm:"primarykey" should be readOnly
	if props["id"].Value == nil || !props["id"].Value.ReadOnly {
		t.Error("expected 'id' to be readOnly (primarykey)")
	}

	// CreatedAt should be readOnly
	if props["createdAt"].Value == nil || !props["createdAt"].Value.ReadOnly {
		t.Error("expected 'createdAt' to be readOnly")
	}

	// UpdatedAt should be readOnly
	if props["updatedAt"].Value == nil || !props["updatedAt"].Value.ReadOnly {
		t.Error("expected 'updatedAt' to be readOnly")
	}

	// Name should not be readOnly
	if props["name"].Value != nil && props["name"].Value.ReadOnly {
		t.Error("expected 'name' to not be readOnly")
	}

	// Internal field with json:"-" should not be present
	if props["Internal"] != nil {
		t.Error("expected 'Internal' field (json:\"-\") to be excluded")
	}
}

func TestGenerateSchema_Slice(t *testing.T) {
	g := NewSchemaGenerator()

	schema := g.GenerateSchema(reflect.TypeOf([]string{}))
	if schema == nil || schema.Value == nil {
		t.Fatal("expected non-nil schema")
	}
	if schema.Value.Type.Slice()[0] != "array" {
		t.Errorf("expected type array, got %v", schema.Value.Type)
	}
	if schema.Value.Items == nil || schema.Value.Items.Value == nil {
		t.Fatal("expected items schema")
	}
	if schema.Value.Items.Value.Type.Slice()[0] != "string" {
		t.Errorf("expected items type string, got %v", schema.Value.Items.Value.Type)
	}
}

func TestGenerateSchema_StructWithSlice(t *testing.T) {
	g := NewSchemaGenerator()

	g.GenerateSchema(reflect.TypeOf(StructWithSlice{}))

	componentSchema, exists := g.Schemas["StructWithSlice"]
	if !exists {
		t.Fatal("expected StructWithSlice schema in components")
	}

	props := componentSchema.Value.Properties

	// Check names array
	if props["names"] == nil || props["names"].Value == nil {
		t.Fatal("expected 'names' property")
	}
	if props["names"].Value.Type.Slice()[0] != "array" {
		t.Errorf("expected 'names' to be array, got %v", props["names"].Value.Type)
	}

	// Check items array (should reference partial schema)
	if props["items"] == nil {
		t.Fatal("expected 'items' property")
	}
}

func TestGenerateQueryParams(t *testing.T) {
	g := NewSchemaGenerator()

	params := g.GenerateQueryParams(reflect.TypeOf(QueryStruct{}))

	if len(params) != 4 {
		t.Errorf("expected 4 parameters, got %d", len(params))
	}

	// Build a map of parameter names to their values
	paramNames := make(map[string]bool)
	var tagsParam *openapi3.Parameter
	for _, p := range params {
		paramNames[p.Value.Name] = true
		if p.Value.Name == "tags" {
			tagsParam = p.Value
		}
	}

	// Check name parameter
	if !paramNames["name"] {
		t.Error("expected 'name' parameter")
	}

	// Check tags parameter (array)
	if !paramNames["tags"] {
		t.Error("expected 'tags' parameter")
	} else if tagsParam != nil {
		if tagsParam.Style != "form" {
			t.Errorf("expected 'tags' parameter to have style 'form', got %s", tagsParam.Style)
		}
	}

	// Check limit parameter
	if !paramNames["limit"] {
		t.Error("expected 'limit' parameter")
	}

	// Check active parameter
	if !paramNames["active"] {
		t.Error("expected 'active' parameter")
	}
}

func TestGeneratePartialSchema(t *testing.T) {
	g := NewSchemaGenerator()

	// Directly test partial schema generation
	// This tests the configurable partial fields feature
	g.generatePartialSchema(reflect.TypeOf(StructWithSlice{}), "StructWithSlicePartial")

	partialSchema, exists := g.Schemas["StructWithSlicePartial"]
	if !exists {
		t.Fatal("expected StructWithSlicePartial schema in components")
	}

	props := partialSchema.Value.Properties

	// Partial should only include default fields: ID, Name (minimal for avoiding deep nesting)
	if props["id"] == nil {
		t.Error("expected 'id' in partial schema")
	}
	if props["name"] == nil {
		t.Error("expected 'name' in partial schema")
	}

	// Partial should NOT include other fields (Description, Names, Items)
	if props["description"] != nil {
		t.Error("expected 'description' to be excluded from partial schema (minimal defaults)")
	}
	if props["names"] != nil {
		t.Error("expected 'names' to be excluded from partial schema")
	}
	if props["items"] != nil {
		t.Error("expected 'items' to be excluded from partial schema")
	}
}

func TestGeneratePartialSchema_CustomFields(t *testing.T) {
	g := NewSchemaGenerator()

	// Configure custom partial fields for StructWithSlice
	g.PartialFields["StructWithSlice"] = []string{"ID", "Name", "Names"}

	// Directly test partial schema generation with custom config
	g.generatePartialSchema(reflect.TypeOf(StructWithSlice{}), "StructWithSlicePartial")

	partialSchema, exists := g.Schemas["StructWithSlicePartial"]
	if !exists {
		t.Fatal("expected StructWithSlicePartial schema in components")
	}

	props := partialSchema.Value.Properties

	// Should include custom fields
	if props["id"] == nil {
		t.Error("expected 'id' in partial schema")
	}
	if props["name"] == nil {
		t.Error("expected 'name' in partial schema")
	}
	if props["names"] == nil {
		t.Error("expected 'names' in partial schema (custom config)")
	}

	// Should NOT include fields not in custom config
	if props["description"] != nil {
		t.Error("expected 'description' to be excluded from partial schema (not in custom config)")
	}
	if props["items"] != nil {
		t.Error("expected 'items' to be excluded from partial schema (not in custom config)")
	}
}

type EmbeddingStruct struct {
	SimpleStruct
	Relation string `json:"relation"`
}

// An embedded struct's fields are the object's own in JSON, so a partial schema
// picks them as it picks any other field.
func TestGeneratePartialSchema_EmbeddedFields(t *testing.T) {
	g := NewSchemaGenerator()
	g.PartialFields["EmbeddingStruct"] = []string{"ID", "Relation"}
	g.generatePartialSchema(reflect.TypeOf(EmbeddingStruct{}), "EmbeddingStructPartial")

	props := g.Schemas["EmbeddingStructPartial"].Value.Properties
	if props["id"] == nil || props["relation"] == nil {
		t.Fatalf("partial properties = %v, want id from the embedded struct and relation", props)
	}
	if props["name"] != nil || props["SimpleStruct"] != nil {
		t.Fatalf("partial properties = %v, want only the configured fields", props)
	}
}

func TestPointerTypes(t *testing.T) {
	g := NewSchemaGenerator()

	// Test pointer to string
	var strPtr *string
	schema := g.GenerateSchema(reflect.TypeOf(strPtr))
	if schema == nil || schema.Value == nil {
		t.Fatal("expected non-nil schema for *string")
	}
	if schema.Value.Type.Slice()[0] != "string" {
		t.Errorf("expected type string for *string, got %v", schema.Value.Type)
	}
	if !schema.Value.Nullable {
		t.Error("expected nullable for pointer type")
	}
}

type DescribedQueryStruct struct {
	Prefix string `openapi_desc:"Exact-case literal prefix filter."`
	Plain  string
}

func TestOpenAPIDescTag(t *testing.T) {
	g := NewSchemaGenerator()

	params := g.GenerateQueryParams(reflect.TypeOf(DescribedQueryStruct{}))
	if len(params) != 2 {
		t.Fatalf("expected 2 params, got %d", len(params))
	}
	byName := map[string]*openapi3.Parameter{}
	for _, p := range params {
		byName[p.Value.Name] = p.Value
	}
	if got := byName["Prefix"].Description; got != "Exact-case literal prefix filter." {
		t.Errorf("Prefix query param description = %q, want %q", got, "Exact-case literal prefix filter.")
	}
	if got := byName["Plain"].Description; got != "" {
		t.Errorf("Plain query param description = %q, want empty", got)
	}

	g.GenerateSchema(reflect.TypeOf(DescribedQueryStruct{}))
	comp := g.Schemas["DescribedQueryStruct"]
	if comp == nil || comp.Value == nil {
		t.Fatal("expected DescribedQueryStruct component schema")
	}
	if got := comp.Value.Properties["Prefix"].Value.Description; got != "Exact-case literal prefix filter." {
		t.Errorf("Prefix schema description = %q, want %q", got, "Exact-case literal prefix filter.")
	}
	if got := comp.Value.Properties["Plain"].Value.Description; got != "" {
		t.Errorf("Plain schema description = %q, want empty", got)
	}
}

func TestGenerateQueryParams_MetaQueryIsStringArray(t *testing.T) {
	g := NewSchemaGenerator()

	params := g.GenerateQueryParams(reflect.TypeOf(query_models.ResourceSearchQuery{}))

	var metaParam *openapi3.Parameter
	for _, p := range params {
		if p != nil && p.Value != nil && p.Value.Name == "MetaQuery" {
			metaParam = p.Value
			break
		}
	}
	if metaParam == nil {
		t.Fatal("expected MetaQuery parameter on ResourceSearchQuery")
	}
	if metaParam.In != "query" {
		t.Errorf("MetaQuery In = %q, want query", metaParam.In)
	}
	if metaParam.Style != "form" {
		t.Errorf("MetaQuery Style = %q, want form", metaParam.Style)
	}
	if metaParam.Explode == nil || !*metaParam.Explode {
		t.Errorf("MetaQuery Explode = %v, want true", metaParam.Explode)
	}
	if metaParam.Schema == nil || metaParam.Schema.Value == nil {
		t.Fatal("expected non-nil MetaQuery schema")
	}
	if got := metaParam.Schema.Value.Type.Slice(); len(got) != 1 || got[0] != "array" {
		t.Errorf("MetaQuery schema type = %v, want [array]", got)
	}
	items := metaParam.Schema.Value.Items
	if items == nil {
		t.Fatal("expected non-nil MetaQuery items schema")
	}
	if items.Ref != "" {
		t.Errorf("MetaQuery items Ref = %q, want empty (must not reference ColumnMetaPartial)", items.Ref)
	}
	if items.Value == nil {
		t.Fatal("expected inline MetaQuery items schema value")
	}
	if got := items.Value.Type.Slice(); len(got) != 1 || got[0] != "string" {
		t.Errorf("MetaQuery items type = %v, want [string]", got)
	}
	if items.Value.Pattern != "^[^:]+:" {
		t.Errorf("MetaQuery items pattern = %q, want %q", items.Value.Pattern, "^[^:]+:")
	}
	for _, token := range []string{"key:OP:value", "EQ", "LI", "NE", "NL", "GT", "GE", "LT", "LE"} {
		if !strings.Contains(metaParam.Description, token) {
			t.Errorf("MetaQuery description %q missing %q", metaParam.Description, token)
		}
	}
	if _, exists := g.Schemas["ColumnMetaPartial"]; exists {
		t.Error("expected ColumnMetaPartial not to be generated in component schemas")
	}

	// Custom openapi_desc on a []ColumnMeta field is preserved.
	type customMetaQuery struct {
		MetaQuery []query_models.ColumnMeta `openapi_desc:"Custom meta filter description."`
	}
	customParams := g.GenerateQueryParams(reflect.TypeOf(customMetaQuery{}))
	if len(customParams) != 1 || customParams[0].Value.Description != "Custom meta filter description." {
		t.Errorf("custom MetaQuery description not preserved: %+v", customParams)
	}

	// Component schema generation for ResourceSearchQuery also uses array of string.
	g.GenerateSchema(reflect.TypeOf(query_models.ResourceSearchQuery{}))
	comp := g.Schemas["ResourceSearchQuery"]
	if comp == nil || comp.Value == nil || comp.Value.Properties["MetaQuery"] == nil {
		t.Fatal("expected ResourceSearchQuery.MetaQuery in component schemas")
	}
	prop := comp.Value.Properties["MetaQuery"].Value
	if prop == nil || len(prop.Type.Slice()) != 1 || prop.Type.Slice()[0] != "array" {
		t.Fatalf("ResourceSearchQuery.MetaQuery schema = %+v, want array", prop)
	}
	if prop.Items == nil || prop.Items.Ref != "" || prop.Items.Value == nil || prop.Items.Value.Type.Slice()[0] != "string" {
		t.Errorf("ResourceSearchQuery.MetaQuery items = %+v, want inline string", prop.Items)
	}
	if prop.Items != nil && prop.Items.Value != nil && prop.Items.Value.Pattern != "^[^:]+:" {
		t.Errorf("ResourceSearchQuery.MetaQuery items pattern = %q, want %q", prop.Items.Value.Pattern, "^[^:]+:")
	}
	if _, exists := g.Schemas["ColumnMetaPartial"]; exists {
		t.Error("expected ColumnMetaPartial not to be generated after GenerateSchema")
	}
}

func TestOpenAPI_MetaQueryPatternAllowsMultilineValues(t *testing.T) {
	g := NewSchemaGenerator()
	schema := g.GenerateSchema(reflect.TypeOf(query_models.ColumnMeta{}))
	if schema == nil || schema.Value == nil {
		t.Fatal("expected non-nil ColumnMeta schema")
	}
	if schema.Value.Pattern != "^[^:]+:" {
		t.Fatalf("ColumnMeta pattern = %q, want %q", schema.Value.Pattern, "^[^:]+:")
	}
	re := regexp.MustCompile(schema.Value.Pattern)
	for _, valid := range []string{
		"title:EQ:one\ntwo",
		"color:red",
		"title:",
		"url:EQ:https://example.com/a\nb",
	} {
		if !re.MatchString(valid) {
			t.Errorf("pattern %q failed to match valid MetaQuery %q", schema.Value.Pattern, valid)
		}
	}
	for _, invalid := range []string{
		"",
		"no_colon",
		":missing_key",
		":EQ:value",
	} {
		if re.MatchString(invalid) {
			t.Errorf("pattern %q unexpectedly matched invalid MetaQuery %q", schema.Value.Pattern, invalid)
		}
	}
}

func TestGenerateQueryParams_NamePrefixDocumentsSQLiteAndPostgresUTF8(t *testing.T) {
	g := NewSchemaGenerator()

	params := g.GenerateQueryParams(reflect.TypeOf(query_models.ResourceSearchQuery{}))
	var npParam *openapi3.Parameter
	for _, p := range params {
		if p != nil && p.Value != nil && p.Value.Name == "NamePrefix" {
			npParam = p.Value
			break
		}
	}
	if npParam == nil {
		t.Fatal("expected NamePrefix parameter on ResourceSearchQuery")
	}
	for _, token := range []string{"exact-case", "%", "_", "UTF-8", "SQLite", "PostgreSQL"} {
		if !strings.Contains(npParam.Description, token) {
			t.Errorf("NamePrefix query param description %q missing %q", npParam.Description, token)
		}
	}

	g.GenerateSchema(reflect.TypeOf(query_models.ResourceSearchQuery{}))
	comp := g.Schemas["ResourceSearchQuery"]
	if comp == nil || comp.Value == nil || comp.Value.Properties["NamePrefix"] == nil || comp.Value.Properties["NamePrefix"].Value == nil {
		t.Fatal("expected ResourceSearchQuery.NamePrefix in component schemas")
	}
	schemaDesc := comp.Value.Properties["NamePrefix"].Value.Description
	for _, token := range []string{"exact-case", "%", "_", "UTF-8", "SQLite", "PostgreSQL"} {
		if !strings.Contains(schemaDesc, token) {
			t.Errorf("ResourceSearchQuery.NamePrefix schema description %q missing %q", schemaDesc, token)
		}
	}
}
