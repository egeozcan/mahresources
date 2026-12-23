package mrql

import "strings"

// periodSuggestions are the functions that name a day, week, month or year.
var periodSuggestions = []Suggestion{
	{Value: "TODAY()", Type: "function", Label: "the whole of today"},
	{Value: "YESTERDAY()", Type: "function", Label: "the whole of yesterday"},
	{Value: "TOMORROW()", Type: "function", Label: "the whole of tomorrow"},
	{Value: "THIS_WEEK()", Type: "function", Label: "Monday to Sunday of this week"},
	{Value: "LAST_WEEK()", Type: "function", Label: "Monday to Sunday of last week"},
	{Value: "NEXT_WEEK()", Type: "function", Label: "Monday to Sunday of next week"},
	{Value: "THIS_MONTH()", Type: "function", Label: "this calendar month"},
	{Value: "LAST_MONTH()", Type: "function", Label: "the calendar month before this one"},
	{Value: "NEXT_MONTH()", Type: "function", Label: "the calendar month after this one"},
	{Value: "THIS_YEAR()", Type: "function", Label: "this calendar year"},
	{Value: "LAST_YEAR()", Type: "function", Label: "the calendar year before this one"},
	{Value: "NEXT_YEAR()", Type: "function", Label: "the calendar year after this one"},
}

// dateOperatorLabels say what each comparison means with a day, month or year.
var dateOperatorLabels = map[string]string{
	"=":  "on that day, or in that week, month or year",
	"!=": "outside that day, week, month or year",
	">=": "since",
	"<":  "before",
	"<=": "through the end of",
	">":  "after the end of",
}

// dateValueSuggestions are the dates offered after op. With an operator that
// tests equality the periods come first: hardly any row is written at the exact
// instant -7d names.
func dateValueSuggestions(op Token) []Suggestion {
	first, second := relDateSuggestions, periodSuggestions
	switch op.Type {
	case TokenIs, TokenLike, TokenNotLike:
		return nil
	case TokenEq, TokenNeq, TokenIn:
		first, second = second, first
	}
	out := append([]Suggestion(nil), first...)
	out = append(out, second...)
	return append(out, funcSuggestions...)
}

// operatorSuggestionsFor is the operator list for a field; the comparisons are
// labelled for a date field.
func operatorSuggestionsFor(fieldName string) []Suggestion {
	if !isDateFieldName(fieldName) {
		return operators
	}
	out := append([]Suggestion(nil), operators...)
	for i, s := range out {
		if label, ok := dateOperatorLabels[s.Value]; ok {
			out[i].Label = label
		}
	}
	return out
}

func isMetaFieldName(name string) bool {
	return strings.HasPrefix(name, "meta.") || strings.Contains(name, ".meta.")
}

// isDateFieldName reports whether a simple or dotted name ends on one of the
// date fields.
func isDateFieldName(name string) bool {
	leaf := name[strings.LastIndexByte(name, '.')+1:]
	return !isMetaFieldName(name) && dateFieldNames[strings.ToLower(leaf)]
}
