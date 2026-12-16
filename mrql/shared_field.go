package mrql

// The note-only `shared` field is a derived boolean backed by share_token
// presence. One policy covers validation, translation and completion: =/!=
// against true or false, plus IS [NOT] NULL/EMPTY. IN, NOT IN, ordering,
// contains and regex operators, and non-boolean values are refused.

// sharedOperatorMessage is the error for any unsupported use of `shared`.
const sharedOperatorMessage = "shared only supports = or != with true or false"

// sharedFieldName is the only field name the policy applies to.
const sharedFieldName = "shared"

// isSharedFieldExpr reports whether f is the note-only `shared` field.
func isSharedFieldExpr(f *FieldExpr, entityType EntityType) bool {
	return entityType == EntityNote && f != nil && len(f.Parts) == 1 && f.Parts[0].Value == sharedFieldName
}

// sharedComparisonAllowed reports whether `shared <op> value` is runnable.
// An unbound ParamRef is deferred: the bound literal is checked again by the
// translator.
func sharedComparisonAllowed(op Token, value Node) bool {
	if op.Type != TokenEq && op.Type != TokenNeq {
		return false
	}
	switch value.(type) {
	case *BooleanLiteral, *ParamRef:
		return true
	}
	return false
}

// sharedOperatorSuggestions narrows the operator list to what `shared` accepts.
func sharedOperatorSuggestions(all []Suggestion) []Suggestion {
	var out []Suggestion
	for _, s := range all {
		switch s.Value {
		case "=", "!=", "IS":
			out = append(out, s)
		}
	}
	return out
}
