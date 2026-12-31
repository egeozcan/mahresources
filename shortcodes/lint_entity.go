package shortcodes

import "strings"

// The problems of a shortcode that needs an entity of a certain type, shared by
// the renderer's error marker and lint.
const (
	galleryResourceProblem = "[gallery] on a resource needs query=; for lookalikes use [similar]"
	galleryCarrierProblem  = "[gallery] needs query= here; only a group or a note has images of its own"
	similarTypeProblem     = `[similar] works only on a resource; use [using type="resource" …] to target one`
)

// otherEntitySpans returns the parts of the text that render for another entity
// than the page's: the row template of an [mrql] and the body of a [using]. The
// [header], [footer] and [else] of an [mrql] and the [else] of a [using] render
// for the entity around the block.
func otherEntitySpans(w *schemaWork, lm *renderMeter, input string, tokens []token) [][2]int {
	var spans [][2]int
	for i := range tokens {
		tk := &tokens[i]
		if tk.closing || !tk.matched || tk.name != "mrql" && tk.name != "using" {
			continue
		}
		from, end := tk.end, tokens[tk.closeAt].start
		inner := input[from:end]
		if !w.charge(1 + len(inner)/64) {
			return nil
		}
		var tags [][2]int
		if strings.Contains(inner, elseTag) || strings.Contains(inner, "["+mrqlHeaderTag+"]") || strings.Contains(inner, "["+mrqlFooterTag+"]") {
			// Finding the slot tags parses the body again.
			if !w.charge(1 + 2*len(inner)/8) {
				return nil
			}
			tags = slotTagSpansM(lm, tk.name, inner)
		}
	slots:
		for _, tag := range tags {
			switch text := inner[tag[0]:tag[1]]; {
			case strings.HasPrefix(text, "[/"):
				from = tk.end + tag[1]
			case text == elseTag:
				spans = append(spans, [2]int{from, tk.end + tag[0]})
				from = end // the rest is the [else] branch
				break slots
			default:
				spans = append(spans, [2]int{from, tk.end + tag[0]})
			}
		}
		if from < end {
			spans = append(spans, [2]int{from, end})
		}
	}
	return spans
}

// entityProblem is the mistake of a shortcode that needs another entity than
// the one it renders for: entityType is that entity's type, "" when it is not
// known, and carrier says that there is none.
func entityProblem(tk token, entityType string, carrier bool) string {
	switch {
	case !carrier && entityType == "":
		return ""
	case tk.name == "gallery" && strings.TrimSpace(tk.attrs["query"]) == "":
		if carrier {
			return galleryCarrierProblem
		}
		if entityType == "resource" {
			return galleryResourceProblem
		}
	case tk.name == "thumbnail" && (carrier || entityType != "resource"):
		return thumbnailTypeProblem
	case tk.name == "similar" && (carrier || entityType != "resource"):
		return similarTypeProblem
	case tk.name == "stats" && (carrier || entityType != "group"):
		return statsTypeProblem
	}
	return ""
}
