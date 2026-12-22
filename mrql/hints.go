package mrql

// Hint is advice about a query that is valid and runs as written: it never
// changes rows, status or validity. Pos and Length are byte positions in the
// query text, as in ParseError.
type Hint struct {
	Message string `json:"message"`
	Pos     int    `json:"pos"`
	Length  int    `json:"length"`
}

// hintRules are the hints that need only the parsed query. Hints that need the
// database (unknown names) are computed in application_context.
var hintRules = []func(q *Query) []Hint{
	relatedNotOwnHints,
}

// StaticHints returns the hints for a validated query, in source order of the
// rules.
func StaticHints(q *Query) []Hint {
	var hints []Hint
	for _, rule := range hintRules {
		hints = append(hints, rule(q)...)
	}
	return hints
}
