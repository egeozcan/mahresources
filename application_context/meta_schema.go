package application_context

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"mahresources/schemaconcrete"
)

// Findings 17/93: a Category's, Note Type's or Resource Category's Meta JSON
// Schema was accepted and persisted verbatim whatever it contained. `{ not valid
// json ][` saved with no lint marker, no client validation and no server
// rejection, and every entity form in that category then silently fell back to
// the freeform meta editor with nothing to say why. SectionConfig, the field
// declared right beside it, is stored as types.JSON and so has always been
// parse-checked — the gap was local to MetaSchema.
//
// Validation lives here rather than in each context file because four entry
// points write the field (Category create/update, Note Type create/update,
// Resource Category create/update, and the generic CRUD writers), and a rule
// enforced in three of four places is not a rule.

// ValidateMetaSchema checks that a Meta JSON Schema is usable: it must parse as
// JSON and compile as a JSON Schema. An empty or whitespace-only value is valid
// and means "no schema" — that is how a carrier with a freeform meta editor is
// spelled.
//
// The returned error quotes the parser's own message, which is what the editor
// shows the author, so a rejection says where the problem is rather than that
// there is one.
func ValidateMetaSchema(schemaJSON string) error {
	return ValidateMetaSchemaContext(context.Background(), schemaJSON)
}

// ValidateMetaSchemaContext is ValidateMetaSchema that stops at the context
// between its phases. The compile itself cannot be interrupted (the library
// takes no context), so what it is handed is admitted first.
func ValidateMetaSchemaContext(ctx context.Context, schemaJSON string) error {
	if strings.TrimSpace(schemaJSON) == "" {
		return nil
	}

	if _, err := compileMetaSchema(ctx, schemaJSON); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Validate x-concrete annotations, project the concrete subset, and compile
	// it with format assertions enabled so no saved schema can later fail
	// projection or compilation on entity writes or conflict scans.
	if err := schemaconcrete.ValidateConcreteAnnotations(schemaJSON); err != nil {
		return err
	}
	if _, err := schemaconcrete.Compile(ctx, schemaJSON, schemaconcrete.CompileOptions{
		Admit:        admitMetaSchema,
		RegexpEngine: meterRegexpEngine,
	}); err != nil {
		return err
	}
	return ctx.Err()
}

// compileMetaSchema compiles a whole Meta JSON Schema, not only its concrete part.
func compileMetaSchema(ctx context.Context, schemaJSON string) (*jsonschema.Schema, error) {
	// The compiler cannot be interrupted, so what it may see is admitted first.
	if err := admitMetaSchema(ctx, schemaJSON); err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schemaJSON))
	if err != nil {
		return nil, fmt.Errorf("meta JSON schema is not valid JSON: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.UseRegexpEngine(meterRegexpEngine(ctx))
	c.UseLoader(refuseExternalSchemaLoader{})
	const id = "mem://meta-schema.json"
	if err := c.AddResource(id, doc); err != nil {
		return nil, fmt.Errorf("meta JSON schema is not a valid JSON Schema: %w", err)
	}
	schema, err := c.Compile(id)
	if err != nil {
		return nil, fmt.Errorf("meta JSON schema is not a valid JSON Schema: %w", err)
	}
	return schema, nil
}

// errExternalSchemaRef refuses every URL the compiler would fetch. The default
// loader opens file:// references, so a schema could make the server read (or,
// with a FIFO, block on) any local file. The standard metaschemas are embedded
// in the library and resources added with AddResource resolve before a loader is
// consulted, so local #/... references and the draft $schema values still work.
var errExternalSchemaRef = errors.New("external schema references are not supported; use a local #/$defs reference")

type refuseExternalSchemaLoader struct{}

func (refuseExternalSchemaLoader) Load(string) (any, error) { return nil, errExternalSchemaRef }
