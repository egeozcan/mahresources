package schemaconcrete

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

const (
	// MaxViolationsPerRecord caps stored and returned violations per entity.
	MaxViolationsPerRecord = 50
	// MaxInlineViolationsInError caps the inline summary in ViolationError.Error()
	// so HandleFormError redirect URLs stay well within browser/proxy limits.
	MaxInlineViolationsInError = 5
	// MaxInlineEntitiesInError caps the number of entities named inline on bulk errors.
	MaxInlineEntitiesInError = 3

	defaultCompileCacheSize = 256
)

// Violation describes one concrete schema rule failure on an entity's Meta.
type Violation struct {
	Path    string `json:"path"`
	Keyword string `json:"keyword,omitempty"`
	Message string `json:"message"`
}

// EntityViolation groups concrete schema violations for one entity in a
// multi-entity operation (bulk addMeta, mass edit, series update, import).
type EntityViolation struct {
	EntityType string      `json:"entityType"`
	EntityID   uint        `json:"entityId"`
	EntityName string      `json:"entityName,omitempty"`
	Violations []Violation `json:"violations"`
}

// ViolationError is the structured refusal returned whenever a write violates
// the concrete subset of a category's MetaSchema.
type ViolationError struct {
	CarrierType      string            `json:"carrierType,omitempty"`
	CarrierID        uint              `json:"carrierId,omitempty"`
	CarrierName      string            `json:"carrierName,omitempty"`
	EntityType       string            `json:"entityType,omitempty"`
	EntityID         uint              `json:"entityId,omitempty"`
	Violations       []Violation       `json:"violations,omitempty"`
	EntityViolations []EntityViolation `json:"entityViolations,omitempty"`
}

func (e *ViolationError) Error() string {
	if e == nil {
		return "meta violates concrete schema"
	}
	if len(e.EntityViolations) > 0 {
		var parts []string
		limit := len(e.EntityViolations)
		if limit > MaxInlineEntitiesInError {
			limit = MaxInlineEntitiesInError
		}
		for i := 0; i < limit; i++ {
			ev := e.EntityViolations[i]
			label := fmt.Sprintf("%s #%d", ev.EntityType, ev.EntityID)
			if strings.TrimSpace(ev.EntityName) != "" {
				label = fmt.Sprintf("%s #%d (%q)", ev.EntityType, ev.EntityID, ev.EntityName)
			}
			if len(ev.Violations) > 0 {
				v := ev.Violations[0]
				parts = append(parts, fmt.Sprintf("%s: %s", label, formatViolation(v)))
			} else {
				parts = append(parts, label)
			}
		}
		more := ""
		if len(e.EntityViolations) > limit {
			more = fmt.Sprintf(" (+%d more)", len(e.EntityViolations)-limit)
		}
		return fmt.Sprintf("meta violates concrete schema on %d record(s): %s%s",
			len(e.EntityViolations), strings.Join(parts, "; "), more)
	}

	carrierLabel := humanCarrierLabel(e.CarrierType)
	if strings.TrimSpace(e.CarrierName) != "" {
		carrierLabel = fmt.Sprintf("%s %q", carrierLabel, e.CarrierName)
	}

	if len(e.Violations) == 0 {
		return fmt.Sprintf("meta violates concrete schema for %s", carrierLabel)
	}
	limit := len(e.Violations)
	if limit > MaxInlineViolationsInError {
		limit = MaxInlineViolationsInError
	}
	parts := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		parts = append(parts, formatViolation(e.Violations[i]))
	}
	more := ""
	if len(e.Violations) > limit {
		more = fmt.Sprintf(" (+%d more)", len(e.Violations)-limit)
	}
	if len(e.Violations) == 1 {
		return fmt.Sprintf("meta violates concrete schema for %s: %s", carrierLabel, parts[0])
	}
	return fmt.Sprintf("meta violates concrete schema for %s (%d violations): %s%s",
		carrierLabel, len(e.Violations), strings.Join(parts, "; "), more)
}

func formatViolation(v Violation) string {
	if v.Path == "" || v.Path == "(root)" {
		return v.Message
	}
	return fmt.Sprintf("%s: %s", v.Path, v.Message)
}

func humanCarrierLabel(carrierType string) string {
	switch carrierType {
	case "resource_category":
		return "resource category"
	case "note_type":
		return "note type"
	case "category":
		return "category"
	default:
		if carrierType == "" {
			return "category"
		}
		return carrierType
	}
}

// CompileOptions lets callers inject admission checks and regexp metering
// without creating circular package dependencies.
type CompileOptions struct {
	Admit        func(ctx context.Context, raw string) error
	RegexpEngine func(ctx context.Context) jsonschema.RegexpEngine
}

// CompiledSchema is a ready-to-validate concrete JSON Schema projection.
type CompiledSchema struct {
	Hash                string
	HasConcrete         bool
	RootDeclaresBackups bool
	schema              *jsonschema.Schema
}

// Compile projects rawSchemaJSON and compiles its concrete subset.
// If rawSchemaJSON has no concrete rules, HasConcrete is false and schema is nil.
func Compile(ctx context.Context, rawSchemaJSON string, opts CompileOptions) (*CompiledSchema, error) {
	if strings.TrimSpace(rawSchemaJSON) == "" {
		return &CompiledSchema{}, nil
	}
	if opts.Admit != nil {
		if err := opts.Admit(ctx, rawSchemaJSON); err != nil {
			return nil, err
		}
	}
	proj, err := ExtractConcreteSchema(rawSchemaJSON)
	if err != nil {
		return nil, err
	}
	if !proj.HasConcrete {
		return &CompiledSchema{RootDeclaresBackups: proj.RootDeclaresBackups}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.Admit != nil {
		if err := opts.Admit(ctx, string(proj.ProjectedJSON)); err != nil {
			return nil, err
		}
	}
	return compileProjection(ctx, proj, opts)
}

func compileProjection(ctx context.Context, proj Projection, opts CompileOptions) (*CompiledSchema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(proj.ProjectedJSON))
	if err != nil {
		return nil, fmt.Errorf("concrete schema projection is not valid JSON: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	c.RegisterFormat(&jsonschema.Format{
		Name:     "url",
		Validate: validateURLFormat,
	})
	c.RegisterFormat(&jsonschema.Format{
		Name:     "date-time",
		Validate: validateDateTimeFormat,
	})
	if opts.RegexpEngine != nil {
		c.UseRegexpEngine(opts.RegexpEngine(ctx))
	}
	c.UseLoader(refuseExternalLoader{})
	const id = "mem://concrete-meta-schema.json"
	if err := c.AddResource(id, doc); err != nil {
		return nil, fmt.Errorf("concrete meta JSON schema is not valid: %w", err)
	}
	compiled, err := c.Compile(id)
	if err != nil {
		return nil, fmt.Errorf("concrete meta JSON schema failed to compile: %w", err)
	}
	return &CompiledSchema{
		Hash:                proj.Hash,
		HasConcrete:         true,
		RootDeclaresBackups: proj.RootDeclaresBackups,
		schema:              compiled,
	}, nil
}

// Validate checks metaJSON against the compiled concrete schema.
// Empty, whitespace-only, nil, or literal "null" bytes normalize to "{}".
// When !RootDeclaresBackups and the decoded instance is a JSON object carrying
// the system-managed top-level "backups" key, validation evaluates a shallow
// copy omitting "backups" so merges and post-merge edits/scans work cleanly.
func (cs *CompiledSchema) Validate(metaJSON []byte) ([]Violation, error) {
	if cs == nil || !cs.HasConcrete || cs.schema == nil {
		return nil, nil
	}

	trimmed := bytes.TrimSpace(metaJSON)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	}

	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(trimmed))
	if err != nil {
		return []Violation{{
			Path:    "(root)",
			Keyword: "json",
			Message: "metadata is not valid JSON",
		}}, nil
	}

	if !cs.RootDeclaresBackups {
		if m, ok := inst.(map[string]any); ok {
			if _, hasBackups := m["backups"]; hasBackups {
				cp := make(map[string]any, len(m)-1)
				for k, v := range m {
					if k == "backups" {
						continue
					}
					cp[k] = v
				}
				inst = cp
			}
		}
	}

	verr := cs.schema.Validate(inst)
	if verr == nil {
		return nil, nil
	}
	var jsErr *jsonschema.ValidationError
	if !errors.As(verr, &jsErr) {
		return []Violation{{
			Path:    "(root)",
			Keyword: "schema",
			Message: verr.Error(),
		}}, nil
	}
	return extractViolations(jsErr), nil
}

// CompileCache caches compiled concrete schemas keyed by (rawHash / concreteHash)
// with a bounded size to keep hot writes and large scans allocation-light.
type CompileCache struct {
	mu      sync.RWMutex
	maxSize int
	byRaw   map[string]*CompiledSchema
	byHash  map[string]*CompiledSchema
}

// NewCompileCache creates a bounded thread-safe CompileCache.
func NewCompileCache(maxSize int) *CompileCache {
	if maxSize <= 0 {
		maxSize = defaultCompileCacheSize
	}
	return &CompileCache{
		maxSize: maxSize,
		byRaw:   make(map[string]*CompiledSchema),
		byHash:  make(map[string]*CompiledSchema),
	}
}

// GetOrCompile returns a cached CompiledSchema for rawSchemaJSON or compiles
// and caches it.
func (c *CompileCache) GetOrCompile(ctx context.Context, rawSchemaJSON string, opts CompileOptions) (*CompiledSchema, error) {
	if strings.TrimSpace(rawSchemaJSON) == "" {
		return &CompiledSchema{}, nil
	}
	rawKey := rawDigest(rawSchemaJSON)

	c.mu.RLock()
	if hit, ok := c.byRaw[rawKey]; ok {
		c.mu.RUnlock()
		return hit, nil
	}
	c.mu.RUnlock()

	if opts.Admit != nil {
		if err := opts.Admit(ctx, rawSchemaJSON); err != nil {
			return nil, err
		}
	}
	proj, err := ExtractConcreteSchema(rawSchemaJSON)
	if err != nil {
		return nil, err
	}
	if !proj.HasConcrete {
		empty := &CompiledSchema{RootDeclaresBackups: proj.RootDeclaresBackups}
		c.put(rawKey, "", empty)
		return empty, nil
	}

	c.mu.RLock()
	if hit, ok := c.byHash[proj.Hash]; ok {
		c.mu.RUnlock()
		c.put(rawKey, proj.Hash, hit)
		return hit, nil
	}
	c.mu.RUnlock()

	if opts.Admit != nil {
		if err := opts.Admit(ctx, string(proj.ProjectedJSON)); err != nil {
			return nil, err
		}
	}
	compiled, err := compileProjection(ctx, proj, opts)
	if err != nil {
		return nil, err
	}
	c.put(rawKey, proj.Hash, compiled)
	return compiled, nil
}

func (c *CompileCache) put(rawKey, hashKey string, cs *CompiledSchema) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.byRaw) >= c.maxSize {
		c.byRaw = make(map[string]*CompiledSchema)
	}
	if len(c.byHash) >= c.maxSize {
		c.byHash = make(map[string]*CompiledSchema)
	}
	c.byRaw[rawKey] = cs
	if hashKey != "" {
		c.byHash[hashKey] = cs
	}
}

func rawDigest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// extractViolations collects leaf validation errors from jsonschema/v6,
// normalizes instance paths to dot/bracket notation, deduplicates, stably sorts,
// and caps at MaxViolationsPerRecord.
func extractViolations(root *jsonschema.ValidationError) []Violation {
	var collected []Violation
	seen := map[string]bool{}
	printer := message.NewPrinter(language.English)

	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if e == nil {
			return
		}
		if len(e.Causes) > 0 {
			for _, cause := range e.Causes {
				walk(cause)
			}
			return
		}
		path := formatInstancePath(e.InstanceLocation)
		kw := keywordFromErrorKind(e.ErrorKind)
		msg := ""
		if e.ErrorKind != nil {
			msg = e.ErrorKind.LocalizedString(printer)
		}
		if msg == "" {
			msg = e.Error()
		}
		// Special-case missing required properties so the path points at the missing field.
		if kw == "required" && e.ErrorKind != nil {
			if reqMsg, fields := parseMissingRequired(msg); len(fields) > 0 {
				for _, field := range fields {
					fp := joinFieldPath(path, field)
					key := fp + "|" + kw + "|" + reqMsg
					if !seen[key] {
						seen[key] = true
						collected = append(collected, Violation{
							Path:    fp,
							Keyword: kw,
							Message: reqMsg,
						})
					}
				}
				return
			}
		}
		key := path + "|" + kw + "|" + msg
		if !seen[key] {
			seen[key] = true
			collected = append(collected, Violation{
				Path:    path,
				Keyword: kw,
				Message: msg,
			})
		}
	}
	walk(root)

	if len(collected) == 0 {
		collected = append(collected, Violation{
			Path:    formatInstancePath(root.InstanceLocation),
			Keyword: keywordFromErrorKind(root.ErrorKind),
			Message: root.Error(),
		})
	}

	sort.Slice(collected, func(i, j int) bool {
		if collected[i].Path != collected[j].Path {
			return collected[i].Path < collected[j].Path
		}
		if collected[i].Keyword != collected[j].Keyword {
			return collected[i].Keyword < collected[j].Keyword
		}
		return collected[i].Message < collected[j].Message
	})
	if len(collected) > MaxViolationsPerRecord {
		collected = collected[:MaxViolationsPerRecord]
	}
	return collected
}

func formatInstancePath(loc []string) string {
	if len(loc) == 0 {
		return "(root)"
	}
	var b strings.Builder
	for i, seg := range loc {
		if _, err := strconv.Atoi(seg); err == nil {
			b.WriteByte('[')
			b.WriteString(seg)
			b.WriteByte(']')
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(seg)
	}
	return b.String()
}

func joinFieldPath(parent, field string) string {
	if parent == "" || parent == "(root)" {
		return field
	}
	return parent + "." + field
}

func keywordFromErrorKind(ek jsonschema.ErrorKind) string {
	if ek == nil {
		return ""
	}
	kp := ek.KeywordPath()
	if len(kp) == 0 {
		return ""
	}
	return kp[len(kp)-1]
}

// parseMissingRequired extracts missing property names from jsonschema/v6's
// default English message: `missing property 'foo'` or `missing properties 'a', 'b'`.
func parseMissingRequired(msg string) (string, []string) {
	if !strings.HasPrefix(msg, "missing propert") {
		return "", nil
	}
	var fields []string
	rest := msg
	for {
		start := strings.IndexByte(rest, '\'')
		if start < 0 {
			break
		}
		rest = rest[start+1:]
		end := strings.IndexByte(rest, '\'')
		if end < 0 {
			break
		}
		fields = append(fields, rest[:end])
		rest = rest[end+1:]
	}
	if len(fields) == 0 {
		return "", nil
	}
	return "is required", fields
}

// validateURLFormat validates JSON Schema format: "url" (used by Mahresources UI).
func validateURLFormat(v any) error {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	if strings.TrimSpace(s) == "" {
		return errors.New("must be a valid URL")
	}
	u, err := url.ParseRequestURI(s)
	if err != nil || u.Scheme == "" || (u.Host == "" && u.Opaque == "") {
		return errors.New("must be a valid URL")
	}
	return nil
}

// validateDateTimeFormat validates JSON Schema format: "date-time", accepting
// both strict RFC 3339 (with Z or timezone offset) and HTML <input type="datetime-local">
// values (YYYY-MM-DDTHH:MM, YYYY-MM-DDTHH:MM:SS, optional fractional seconds)
// emitted by Mahresources' schema-form-mode.
func validateDateTimeFormat(v any) error {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
	}
	for _, layout := range layouts {
		if _, err := time.Parse(layout, s); err == nil {
			return nil
		}
	}
	// Also allow lowercase 't' or 'z' per RFC 3339.
	upper := strings.ToUpper(s)
	if upper != s {
		for _, layout := range layouts {
			if _, err := time.Parse(layout, upper); err == nil {
				return nil
			}
		}
	}
	return errors.New("must be a valid date-time (RFC 3339 or YYYY-MM-DDTHH:MM)")
}

var errExternalRef = errors.New("external schema references are not supported; use a local #/$defs reference")

type refuseExternalLoader struct{}

func (refuseExternalLoader) Load(string) (any, error) { return nil, errExternalRef }
