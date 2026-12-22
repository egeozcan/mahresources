package mrql

// Node is the interface implemented by all AST nodes.
type Node interface {
	nodeType() string
	Pos() int // start position in the source string
}

// BinaryExpr represents: left AND/OR right
type BinaryExpr struct {
	Left     Node
	Operator Token // AND, OR
	Right    Node
	// Between is set when the node is a BETWEEN: Left is `field >= lo` and Right
	// is `field <= hi`. Both hold for one row where the field reads several, so
	// there it is not the same as two conditions joined by AND.
	Between bool
}

func (b *BinaryExpr) nodeType() string { return "BinaryExpr" }
func (b *BinaryExpr) Pos() int         { return b.Left.Pos() }

// NotExpr represents: NOT expr
type NotExpr struct {
	Token Token
	Expr  Node
}

func (n *NotExpr) nodeType() string { return "NotExpr" }
func (n *NotExpr) Pos() int         { return n.Token.Pos }

// ComparisonExpr represents: field op value
type ComparisonExpr struct {
	Field    *FieldExpr
	Operator Token
	Value    Node // StringLiteral, NumberLiteral, RelDate, FuncCall
}

func (c *ComparisonExpr) nodeType() string { return "ComparisonExpr" }
func (c *ComparisonExpr) Pos() int         { return c.Field.Pos() }

// InExpr represents: field IN ("a", "b") or field NOT IN ("a", "b")
type InExpr struct {
	Field   *FieldExpr
	Negated bool
	Values  []Node // list of StringLiteral or NumberLiteral
	InToken Token
}

func (i *InExpr) nodeType() string { return "InExpr" }
func (i *InExpr) Pos() int         { return i.Field.Pos() }

// IsExpr represents: field IS [NOT] EMPTY/NULL
type IsExpr struct {
	Field   *FieldExpr
	Negated bool
	IsNull  bool // true = IS [NOT] NULL, false = IS [NOT] EMPTY
	IsToken Token
}

func (e *IsExpr) nodeType() string { return "IsExpr" }
func (e *IsExpr) Pos() int         { return e.Field.Pos() }

// TextSearchExpr represents: TEXT ~ "query"
type TextSearchExpr struct {
	TextToken Token
	Value     *StringLiteral
}

func (t *TextSearchExpr) nodeType() string { return "TextSearchExpr" }
func (t *TextSearchExpr) Pos() int         { return t.TextToken.Pos }

// SimilarToExpr represents: SIMILAR TO resource(1234) [WITHIN 5]
// It matches resources whose precomputed perceptual distance to the target
// resource is within the threshold. Within is -1 when no WITHIN was given
// (the runtime similarity threshold applies at translation time).
type SimilarToExpr struct {
	Token    Token // the SIMILAR TO token (for position)
	TargetID int64
	Within   int
}

func (s *SimilarToExpr) nodeType() string { return "SimilarToExpr" }
func (s *SimilarToExpr) Pos() int         { return s.Token.Pos }

// FieldExpr represents a field reference: name, meta.key, parent.name
type FieldExpr struct {
	Parts []Token // e.g., ["parent", "name"] or ["meta", "rating"] or ["name"]

	// Bin is set only for a GROUP BY key written BIN(field, width). Parts then
	// holds the binned field, so Name() is still the source field's name; the
	// output key is GroupKeyAlias(f) ("bin_" + Name()).
	Bin *BinSpec
}

// BinSpec is the structural part of a BIN(field, width) group key. The width is
// a literal, never a parameter: the SQL, the output key and the result metadata
// are all derived from its decimal digits before the query runs.
type BinSpec struct {
	Width    float64 // bin width in the field's base unit (bytes for size units)
	IsInt    bool    // the width is a whole number once units are applied
	Unit     string  // "", "kb", "mb", "gb" (size units are valid only on fileSize)
	Decimals int     // decimal places of the width literal, trailing zeros trimmed; 0 when IsInt
	Token    Token   // the width literal token, for error positions
	Keyword  Token   // the BIN keyword token
}

func (f *FieldExpr) nodeType() string { return "FieldExpr" }
func (f *FieldExpr) Pos() int         { return f.Parts[0].Pos }

func (f *FieldExpr) Name() string {
	if len(f.Parts) == 1 {
		return f.Parts[0].Value
	}
	result := f.Parts[0].Value
	for _, p := range f.Parts[1:] {
		result += "." + p.Value
	}
	return result
}

// StringLiteral is a quoted string value.
type StringLiteral struct {
	Token Token
	Value string // unescaped value
}

func (s *StringLiteral) nodeType() string { return "StringLiteral" }
func (s *StringLiteral) Pos() int         { return s.Token.Pos }

// NumberLiteral is a numeric value, optionally with a unit (kb, mb, gb).
type NumberLiteral struct {
	Token Token
	Value float64
	Unit  string // "", "kb", "mb", "gb"
	Raw   int64  // value converted to base unit (bytes for file sizes)
	Text  string // the text of a string parameter that was read as a number, "" otherwise
}

func (n *NumberLiteral) nodeType() string { return "NumberLiteral" }
func (n *NumberLiteral) Pos() int         { return n.Token.Pos }

// BooleanLiteral is an unquoted true or false value. Quoted values remain
// strings, which matters for JSON metadata whose scalar type is significant.
type BooleanLiteral struct {
	Token Token
	Value bool
}

func (b *BooleanLiteral) nodeType() string { return "BooleanLiteral" }
func (b *BooleanLiteral) Pos() int         { return b.Token.Pos }

// RelDateLiteral is a relative date like -7d, -3m, +1y.
type RelDateLiteral struct {
	Token  Token
	Amount int
	Unit   string // "d", "w", "m", "y"
	Future bool   // written with +
	// Text is the string parameter the date was read from, and empty for one
	// written in the query. A text field takes it as it is.
	Text string
}

func (r *RelDateLiteral) nodeType() string { return "RelDateLiteral" }
func (r *RelDateLiteral) Pos() int         { return r.Token.Pos }

// FuncCall represents a date function like NOW(), START_OF_DAY(), TODAY(), etc.
type FuncCall struct {
	Token Token
	Name  string
	Text  string // as RelDateLiteral.Text
}

func (f *FuncCall) nodeType() string { return "FuncCall" }
func (f *FuncCall) Pos() int         { return f.Token.Pos }

// ParamRef is a parameter placeholder ($name) appearing in a value position.
// It carries no typed value of its own; BindParams replaces each ParamRef with
// a concrete literal node before validation and translation.
type ParamRef struct {
	Token Token
	Name  string // placeholder name without the leading '$'
}

func (p *ParamRef) nodeType() string { return "ParamRef" }
func (p *ParamRef) Pos() int         { return p.Token.Pos }

// AggregateFunc represents an aggregate function call: COUNT(), SUM(field), etc.
type AggregateFunc struct {
	Token Token      // the aggregate keyword token (COUNT, SUM, etc.)
	Name  string     // uppercase: COUNT SUM AVG MIN MAX MEDIAN PERCENTILE IQR STDDEV STDDEV_POP VARIANCE VARIANCE_POP PERCENT COUNT_IF PERCENT_IF
	Field *FieldExpr // nil for COUNT(), PERCENT(), COUNT_IF and PERCENT_IF; the argument otherwise

	// Distinct is set for COUNT(DISTINCT field). The parser also sets it when
	// DISTINCT is written inside any other aggregate so the validator can
	// reject that with a precise message.
	Distinct bool

	// Percentile is the p of PERCENTILE(field, p): a literal in the query text,
	// never a parameter. nil for every other aggregate.
	Percentile *NumberLiteral

	// Condition is the filter expression of COUNT_IF / PERCENT_IF; nil for
	// every other aggregate. ConditionText is its source text (for result
	// metadata labels).
	Condition     Node
	ConditionText string

	// Alias is the AS name that replaces the derived output key ("" when
	// absent). AliasToken is the alias identifier, for error positions.
	Alias      string
	AliasToken Token
}

// HavingComparison is a HAVING leaf condition: aggregate op value.
// A dedicated node (rather than ComparisonExpr) because the left side is an
// aggregate function call, not a field.
type HavingComparison struct {
	Agg      AggregateFunc
	Operator Token
	Value    Node // NumberLiteral, or date value for MIN/MAX on datetime fields
}

func (h *HavingComparison) nodeType() string { return "HavingComparison" }
func (h *HavingComparison) Pos() int         { return h.Agg.Token.Pos }

// GroupByClause holds GROUP BY fields and optional aggregate functions.
type GroupByClause struct {
	Fields        []*FieldExpr    // the fields to group by (deduplicated by validator)
	Aggregates    []AggregateFunc // aggregate functions (empty = bucketed mode)
	Having        Node            // HAVING expression (nil when absent); HavingComparison leaves combined with BinaryExpr/NotExpr
	AllFieldNames map[string]bool // all original field names including dropped aliases (set by validator)

	// SummaryLimit and SummaryOffset record the LIMIT / OFFSET written in the
	// query text, for a summary only (no Fields). Request code rewrites
	// Query.Limit/Offset for pagination; a summary has at most one row, so the
	// SQL builder reads these text values and ignores that rewriting. Set only
	// by the parser and read only by the translator and the fingerprint (an
	// internal/arch test enforces both).
	SummaryLimit  *int
	SummaryOffset *int
}

// OrderByClause is a single ORDER BY column+direction.
// When Random is true the clause is `RANDOM()` (Field is nil, direction ignored).
type OrderByClause struct {
	Field     *FieldExpr
	Ascending bool // true = ASC, false = DESC
	Random    bool // true = ORDER BY RANDOM()
}

// ScopeClause restricts query results to a group's ownership subtree. The same
// test inside the filter is a ScopeCondition.
// Value is either a NumberLiteral (group ID) or StringLiteral (group name).
type ScopeClause struct {
	Token Token // the SCOPE keyword token
	Value Node  // NumberLiteral or StringLiteral
}

// IsSummary reports whether the query is a whole-set summary: aggregates with
// no GROUP BY key. A summary is aggregated mode with exactly one implicit
// group, so every consumer that tests len(GroupBy.Aggregates) > 0 already
// treats it as aggregated.
func (q *Query) IsSummary() bool {
	return q != nil && q.GroupBy != nil && len(q.GroupBy.Fields) == 0 && len(q.GroupBy.Aggregates) > 0
}

// EntityType identifies which entity a query targets.
type EntityType int

const (
	EntityUnspecified EntityType = iota
	EntityResource
	EntityNote
	EntityGroup
)

func (e EntityType) String() string {
	switch e {
	case EntityResource:
		return "resource"
	case EntityNote:
		return "note"
	case EntityGroup:
		return "group"
	default:
		return "unspecified"
	}
}

// Query is the top-level AST node for a complete MRQL query.
type Query struct {
	// Source retains the exact MRQL text supplied to Parse/ParseFilter. It is
	// diagnostic metadata only: translation and validation never inspect it.
	Source      string
	Where       Node            // the filter expression (may be nil)
	Scope       *ScopeClause    // SCOPE clause (nil when absent)
	GroupBy     *GroupByClause  // GROUP BY clause (nil when absent)
	OrderBy     []OrderByClause // ORDER BY clauses (may be empty)
	Limit       int             // -1 if not specified; per-bucket item cap in grouped mode
	Offset      int             // -1 if not specified; bucket page offset in grouped mode
	BucketLimit int             // -1 if not specified; max buckets per page (set by API, not syntax)
	EntityType  EntityType      // populated by validator or caller
}
