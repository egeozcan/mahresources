package shortcodes

import (
	"strings"
	"time"
)

// lintConditionSets checks the condition set of a [conditional] opener and of
// every [elseif] in its body, inner, with the renderer's own validation, and
// adds the hints for conditions that cannot do what the author meant.
func lintConditionSets(w *schemaWork, lm *renderMeter, tk token, inner string, add func(start, end int, severity, msg string)) {
	lintConditionSet(w, tk, tk.attrs, add)
	if !w.charge(1+len(inner)/64) || !strings.Contains(inner, "[elseif") || !w.charge(1+2*len(inner)/8) {
		return
	}
	dividers := branchDividerSpansM(lm, inner)
	for i, branch := range splitBranchesM(lm, inner) {
		if i == 0 || branch.IsElse {
			continue
		}
		span := dividers[i-1]
		lintConditionSet(w, token{start: tk.end + span[0], end: tk.end + span[1], raw: inner[span[0]:span[1]]}, branch.Attrs, add)
	}
}

func lintConditionSet(w *schemaWork, guard token, attrs map[string]string, add func(start, end int, severity, msg string)) {
	if attr, problem := conditionProblem(attrs); problem != "" {
		start, end := attrOffsetW(w, guard, attr)
		add(start, end, SeverityError, "[conditional] "+problem)
	}
	for _, suffix := range conditionSuffixes(attrs) {
		if !w.step() {
			return
		}
		for _, op := range []string{"gt", "gte", "lt", "lte"} {
			operand, set := attrs[op+suffix]
			if !set {
				continue
			}
			if _, problem := parseDateOperand("before", operand, time.Time{}); problem == "" {
				start, end := attrOffsetW(w, guard, op+suffix)
				add(start, end, SeverityWarning,
					"[conditional] "+op+" compares numbers, so with a date it is always false: use before, after or on")
			}
		}
		switch operand := attrs["eq"+suffix]; operand {
		case "today", "yesterday", "tomorrow":
			start, end := attrOffsetW(w, guard, "eq"+suffix)
			add(start, end, SeverityInfo,
				`[conditional] eq="`+operand+`" looks for the word; to test a date, use on="`+operand+`"`)
		}
	}
}
