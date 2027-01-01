package shortcodes

import (
	"strings"
	"time"
)

// lintConditionSets checks the condition set of a [conditional] opener and of
// every [elseif] in its body, inner, with the renderer's own validation, and
// adds the hints for conditions that cannot do what the author meant. bound says
// a loop element is in reach; entityType is the current entity type ("" when
// unknown or inside another entity's span); pageProps are the schema's
// top-level properties, nil when there is nothing to check a path against.
func lintConditionSets(w *schemaWork, lm *renderMeter, tk token, inner string, bound, noEntity bool, entityType string, pageProps []string, tagExists func(string) bool, add func(start, end int, severity, msg string)) {
	lintConditionSet(w, tk, tk.attrs, bound, noEntity, entityType, pageProps, tagExists, add)
	if !w.charge(1+len(inner)/64) || !strings.Contains(inner, "[elseif") || !w.charge(1+2*len(inner)/8) {
		return
	}
	dividers := branchDividerSpansM(lm, inner)
	for i, branch := range splitBranchesM(lm, inner) {
		if i == 0 || branch.IsElse {
			continue
		}
		span := dividers[i-1]
		lintConditionSet(w, token{start: tk.end + span[0], end: tk.end + span[1], raw: inner[span[0]:span[1]]}, branch.Attrs, bound, noEntity, entityType, pageProps, tagExists, add)
	}
}

func statAttr(attrs map[string]string) string {
	for _, suffix := range conditionSuffixes(attrs) {
		if _, ok := attrs["stat"+suffix]; ok {
			return "stat" + suffix
		}
	}
	return ""
}

func lintConditionSet(w *schemaWork, guard token, attrs map[string]string, bound, noEntity bool, entityType string, pageProps []string, tagExists func(string) bool, add func(start, end int, severity, msg string)) {
	if attr, problem := conditionProblem(attrs, bound); problem != "" {
		start, end := attrOffsetW(w, guard, attr)
		add(start, end, SeverityError, "[conditional] "+problem)
	} else {
		if attr := tagAttr(attrs); noEntity && attr != "" {
			start, end := attrOffsetW(w, guard, attr)
			add(start, end, SeverityError, errNoTags.Error())
		} else {
			lintTagCondition(w, guard, attrs, tagExists, add)
		}
		if attr := statAttr(attrs); attr != "" && (noEntity || (entityType != "" && entityType != "group")) {
			start, end := attrOffsetW(w, guard, attr)
			add(start, end, SeverityError, conditionalStatTypeErrMsg)
		}
	}
	for _, suffix := range conditionSuffixes(attrs) {
		if !w.step() {
			return
		}
		if path := strings.TrimSpace(attrs["path"+suffix]); bound && metaPathIssue(path, pageProps) != "" &&
			attrs["mrql"+suffix] == "" && attrs["field"+suffix] == "" {
			start, end := attrOffsetW(w, guard, "path"+suffix)
			add(start, end, SeverityWarning,
				`[conditional] path="`+path+`" reads the page's Meta, whose schema has no such property; use item="`+path+`" to test the current element`)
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
