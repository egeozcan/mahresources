package application_context

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"mahresources/mrql"
)

// maxUnknownNameHints is how many unknown names of one query are named.
const maxUnknownNameHints = 5

// MRQLHints returns advice about a validated query: what the query alone shows,
// and the names in it that name nothing the principal can see. Hints never
// change what the query returns. Positions are in the parsed text.
func (ctx *MahresourcesContext) MRQLHints(reqCtx context.Context, parsed *mrql.Query) []mrql.Hint {
	hints := mrql.StaticHints(parsed)
	names, more := ctx.unknownNameHints(reqCtx, parsed)
	hints = append(hints, names...)
	sort.SliceStable(hints, func(i, j int) bool { return hints[i].Pos < hints[j].Pos })
	return append(hints, more...)
}

// MRQLHintMessages is MRQLHints as text, for the warnings of an executed query.
// The execution endpoints add it themselves: a result's own warnings mean its
// rows are incomplete, and mass edit and result snapshots depend on that.
func (ctx *MahresourcesContext) MRQLHintMessages(reqCtx context.Context, parsed *mrql.Query) []string {
	var messages []string
	for _, hint := range ctx.MRQLHints(reqCtx, parsed) {
		messages = append(messages, hint.Message)
	}
	return messages
}

// unknownNameHints checks every name the query compares exactly against the
// names the principal can see: one statement per table, and one or two more per
// name that is missing. more is the closing "and N more", if any.
func (ctx *MahresourcesContext) unknownNameHints(reqCtx context.Context, parsed *mrql.Query) (hints, more []mrql.Hint) {
	type nameKey struct {
		kind mrql.NameKind
		name string
	}
	var refs []mrql.NameRef
	names := map[mrql.NameKind][]string{}
	seen := map[nameKey]bool{}
	for _, ref := range mrql.NameRefs(parsed) {
		key := nameKey{ref.Kind, strings.ToLower(ref.Name)}
		if seen[key] || len(ref.Name) > maxLookupNameBytes {
			continue
		}
		seen[key] = true
		refs = append(refs, ref)
		names[ref.Kind] = append(names[ref.Kind], ref.Name)
	}
	if len(refs) == 0 {
		return nil, nil
	}

	reqCtx, cancel := context.WithTimeout(reqCtx, MRQLNameLookupTimeout)
	defer cancel()
	missing := map[nameKey]bool{}
	for kind, wanted := range names {
		found, err := ctx.missingMRQLNames(reqCtx, kind, wanted)
		if err != nil {
			continue
		}
		for _, name := range found {
			missing[nameKey{kind, name}] = true
		}
	}

	extra := 0
	extraRef := mrql.NameRef{}
	for _, ref := range refs {
		if !missing[nameKey{ref.Kind, ref.Name}] {
			continue
		}
		if len(hints) == maxUnknownNameHints {
			if extra == 0 {
				extraRef = ref
			}
			extra++
			continue
		}
		message := fmt.Sprintf("No %s named %q.", mrqlNameTables[ref.Kind].noun, ref.Name)
		message += didYouMean(ctx.closestMRQLName(reqCtx, ref.Kind, ref.Name))
		hints = append(hints, mrql.Hint{Message: message, Pos: ref.Pos, Length: ref.Length})
	}
	if extra > 0 {
		noun := "names"
		if extra == 1 {
			noun = "name"
		}
		more = []mrql.Hint{{
			Message: fmt.Sprintf("And %d more unknown %s.", extra, noun),
			Pos:     extraRef.Pos, Length: extraRef.Length,
		}}
	}
	return hints, more
}

// didYouMean is the sentence that offers a suggestion, or nothing for "".
func didYouMean(suggestion string) string {
	if suggestion == "" {
		return ""
	}
	return fmt.Sprintf(" Did you mean %q?", suggestion)
}
