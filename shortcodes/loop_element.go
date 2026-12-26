package shortcodes

import (
	"context"
	"strings"
)

// loopElement is the [each] element or [relations] entry a loop body is being
// rendered for.
type loopElement struct {
	value any
	index int // 1-based
	// relationEdge marks a [relations] entry; see renderItemValueFor.
	relationEdge bool
}

// renderElementToken renders one of markItems' tokens for el, at its sentinel.
// depth is that of the block whose body held the token; the token renders where
// that body did, at depth+1.
func renderElementToken(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, el loopElement, renderer PluginRenderer, executor QueryExecutor, depth int) string {
	switch sc.Name {
	case "calc":
		return stripNUL(renderCalc(ctx, sc, el.value, true))
	case "inspect":
		// One panel per loop, for its first element.
		if el.index != 1 {
			return ""
		}
		return renderInspectGated(reqCtx, sc, ctx, el.value, true)
	case "using":
		return renderUsingForElement(reqCtx, sc, ctx, el.value, renderer, executor, depth)
	case "conditional":
		return renderConditionalForElement(reqCtx, sc, ctx, el, renderer, executor, depth)
	}
	return stripNUL(renderItemValueFor(ctx, sc, el.value, el.index, el.relationEdge))
}

// renderConditionalForElement renders a [conditional] that reads the element,
// with the element bound in its conditions and in the branch it takes.
func renderConditionalForElement(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, el loopElement, renderer PluginRenderer, executor QueryExecutor, depth int) string {
	if depth+1 >= maxRecursionDepth {
		return shortcodeComment("conditional: maximum nesting depth reached")
	}
	if sc.inStyle {
		reqCtx = WithinCSS(reqCtx)
	}
	return stripNUL(renderConditional(reqCtx, sc, ctx, &el, renderer, executor, depth+1))
}

// renderElementBranch renders the branch a [conditional] took for el. The
// element's values are spliced into the processed output, as [each] does it, so
// they are never template source. [inspect] is left to the processor: nested in
// a block it shows the entity.
func renderElementBranch(reqCtx context.Context, branch string, ctx MetaShortcodeContext, el loopElement, renderer PluginRenderer, executor QueryExecutor, depth int) string {
	m := meterFrom(reqCtx)
	marked, tokens := markTokens(m, branch, readsElement)
	if m.Err() != nil {
		return ""
	}
	rendered := processWithDepth(reqCtx, marked, ctx, renderer, executor, depth+1)
	if m.Err() != nil {
		return ""
	}
	out, _ := spliceLazy(m, rendered, len(tokens), func(idx int) string {
		return renderElementToken(reqCtx, tokens[idx], ctx, el, renderer, executor, depth)
	})
	return out
}

// readsElement reports whether sc, directly in a loop's item branch or in a
// [conditional] there, reads the loop's element.
func readsElement(m *renderMeter, sc Shortcode) bool {
	found := false
	visitElementPaths(m, sc, 0, func(string) { found = true })
	return found
}

// visitElementPaths calls visit with every path into the loop's element that sc
// reads: its own, and for a [conditional] those of its conditions and of the
// tokens directly in its branches. The element itself and its position are "".
// Every other block has no element in its body.
func visitElementPaths(m *renderMeter, sc Shortcode, depth int, visit func(path string)) {
	switch sc.Name {
	case "item":
		if sc.Attrs["index"] == "true" {
			visit("")
		} else {
			visit(sc.Attrs["path"])
		}
	case "calc":
		prog, err := parseCalcExpr(sc.Attrs["expr"])
		if err != nil {
			return
		}
		for _, ref := range prog.refs {
			if ref.root == "item" {
				visit(ref.path)
			}
		}
	case "using":
		if sc.IsBlock && strings.TrimSpace(sc.Attrs["id-item"]) != "" {
			visit(strings.TrimSpace(sc.Attrs["id-item"]))
			visit(strings.TrimSpace(sc.Attrs["type-item"]))
		}
	case "conditional":
		// Every way to read the element spells "item", so a [conditional]
		// without the word is not parsed for it. Past the depth limit nothing
		// renders.
		if !sc.IsBlock || depth >= maxRecursionDepth || !strings.Contains(sc.Raw, "item") {
			return
		}
		visitConditionItems(sc.Attrs, visit)
		if strings.Contains(sc.InnerContent, "[elseif") {
			for _, branch := range splitBranchesM(m, sc.InnerContent) {
				visitConditionItems(branch.Attrs, visit)
			}
		}
		for _, inner := range parseWithBlocksM(m, sc.InnerContent) {
			visitElementPaths(m, inner, depth+1, visit)
		}
	}
}

func visitConditionItems(attrs map[string]string, visit func(path string)) {
	for _, suffix := range conditionSuffixes(attrs) {
		if path, ok := attrs["item"+suffix]; ok {
			visit(strings.TrimSpace(path))
		}
	}
}

// conditionItemValue is the value a [conditional] tests at path in elem, "."
// being elem itself. A number is tested as the text [item] prints for it, so
// eq="1500000" matches what is on the page.
func conditionItemValue(elem any, path string) any {
	v := itemValueAt(elem, path)
	if n, ok := v.(float64); ok {
		return formatFloat(n, 64)
	}
	return v
}
