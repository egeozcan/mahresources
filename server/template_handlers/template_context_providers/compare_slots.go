package template_context_providers

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v4"
	"mahresources/models"
)

// A Version Comparison of three to six images (CONTEXT.md) is addressed on the
// same page as a pair: r1…r6 name the resources and v1…v6 their versions. Any
// slot key numbered 3 or higher selects this path, and on it the legacy pair
// shorthands (r1 alone, v2 without r2) do not apply. See
// docs/plans/2026-12-03-multi-image-compare.md, decision 10.

// maxCompareSlots is what y11n-image-compare can show at once.
const maxCompareSlots = 6

var compareSlotKey = regexp.MustCompile(`^([rv])([0-9]+)$`)

// compareSlotRef is one slot as the URL names it.
type compareSlotRef struct {
	resourceID   uint
	version      int
	versionGiven bool
}

// CompareSlot is one image of a multi-slot comparison, as the page and its JSON
// hand it out. It is a projection, never the models themselves: a Resource
// carries its preloaded associations and a version its storage location.
type CompareSlot struct {
	ResourceID    uint      `json:"resourceId"`
	ResourceName  string    `json:"resourceName"`
	VersionID     uint      `json:"versionId"`
	VersionNumber int       `json:"versionNumber"`
	ContentType   string    `json:"contentType"`
	FileSize      int64     `json:"fileSize"`
	Width         uint      `json:"width"`
	Height        uint      `json:"height"`
	Hash          string    `json:"hash"`
	CreatedAt     time.Time `json:"createdAt"`
	Comment       string    `json:"comment"`
	Label         string    `json:"label"`
}

// CompareSlotView holds what only the HTML page needs. Its context key is on the
// JSON renderer's denylist.
type CompareSlotView struct {
	Pickers    []CompareSlotPicker
	Rows       []CompareMetaRow
	ImageLabel string
}

// CompareSlotPicker is one slot's row above the comparison. Options are that
// resource's image versions the URL can address, minus the ones another slot
// already shows.
type CompareSlotPicker struct {
	Slot          int
	Label         string
	ResourceID    uint
	VersionNumber int
	Options       []CompareVersionOption
}

// CompareMetaRow is one row of the metadata table: a cell per slot.
type CompareMetaRow struct {
	Key     string
	Label   string
	Cells   []CompareMetaCell
	Differs bool
}

// CompareMetaCell is one slot's value in a row. SlotLabel names the column for
// a control inside the cell; Href is set for the Resource row.
type CompareMetaCell struct {
	Value     string
	SlotLabel string
	Href      string
}

// compareSlotsRequested reports whether the query names any slot past the pair.
// It reads the raw query, because the schema decoder ignores keys it does not
// know and url.Query drops any pair whose value does not decode: `r3=%ZZ` must
// still reach this path and fail here rather than render a pair.
func compareSlotsRequested(rawQuery string) bool {
	for _, part := range strings.Split(rawQuery, "&") {
		key, _, _ := strings.Cut(part, "=")
		if decoded, err := url.QueryUnescape(key); err == nil {
			key = decoded
		}
		if m := compareSlotKey.FindStringSubmatch(key); m != nil {
			if n, err := strconv.Atoi(m[2]); err != nil || n >= 3 {
				return true
			}
		}
	}
	return false
}

// parseCompareSlots validates the multi-slot URL grammar. The message names
// the parameter at fault.
func parseCompareSlots(rawQuery string) ([]compareSlotRef, string) {
	type raw struct {
		value string
		ok    bool
	}
	resources := map[int]raw{}
	versions := map[int]raw{}
	highest := 0
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(part, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			return nil, fmt.Sprintf("The parameter %q could not be read.", rawKey)
		}
		m := compareSlotKey.FindStringSubmatch(key)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[2])
		if err != nil || n > maxCompareSlots {
			return nil, fmt.Sprintf("%s: at most %d images can be compared at once.", key, maxCompareSlots)
		}
		// v03 would be filled in as v3 by the redirect and the pickers, and then
		// name the slot twice
		if n < 1 || m[2] != strconv.Itoa(n) {
			return nil, fmt.Sprintf("%s is not a slot. Slots are r1 to r%d and v1 to v%d.", key, maxCompareSlots, maxCompareSlots)
		}
		value, err := url.QueryUnescape(rawValue)
		target := resources
		if m[1] == "v" {
			target = versions
		}
		if _, dup := target[n]; dup {
			return nil, fmt.Sprintf("%s is given more than once.", key)
		}
		target[n] = raw{value: value, ok: err == nil}
		if n > highest {
			highest = n
		}
	}

	refs := make([]compareSlotRef, highest)
	for i := 1; i <= highest; i++ {
		r, present := resources[i]
		if !present {
			if _, hasVersion := versions[i]; hasVersion {
				return nil, fmt.Sprintf("v%d is given without r%d.", i, i)
			}
			return nil, fmt.Sprintf("r%d is missing. Slots must be numbered 1 to %d without gaps.", i, highest)
		}
		id, err := strconv.ParseUint(r.value, 10, 0)
		if !r.ok || err != nil || id == 0 {
			return nil, fmt.Sprintf("r%d must be a resource id.", i)
		}
		refs[i-1].resourceID = uint(id)
		if v, given := versions[i]; given {
			number, err := strconv.Atoi(v.value)
			if !v.ok || err != nil || number < 1 {
				return nil, fmt.Sprintf("v%d must be a version number.", i)
			}
			refs[i-1].version = number
			refs[i-1].versionGiven = true
		}
	}
	return refs, ""
}

// resolvedSlot is a slot after its resource and version were read.
type resolvedSlot struct {
	resource *models.Resource
	versions []models.ResourceVersion
	version  models.ResourceVersion
}

// compareSlotsContext builds the multi-slot page, in the order the plan fixes:
// URL shape, scoped reads, version resolution, image and duplicate checks, and
// only then the redirect that fills in missing versions.
func compareSlotsContext(context ComparePageContext, request *http.Request, baseContext pongo2.Context) pongo2.Context {
	refs, problem := parseCompareSlots(request.URL.RawQuery)
	if problem != "" {
		return addMessageErrContext(problem, http.StatusBadRequest, baseContext)
	}

	slots := make([]resolvedSlot, len(refs))
	read := map[uint]resolvedSlot{} // a resource in several slots is read once
	for i, ref := range refs {
		if cached, ok := read[ref.resourceID]; ok {
			slots[i] = cached
			continue
		}
		// Scoped: a resource outside the reader's subtree is not found, the same
		// answer a resource that does not exist gets.
		resource, err := context.GetResource(ref.resourceID)
		if err != nil {
			return addErrContext(err, baseContext)
		}
		all, err := context.GetVersions(ref.resourceID)
		if err != nil {
			return addErrContext(err, baseContext)
		}
		slots[i] = resolvedSlot{resource: resource, versions: persistedVersions(all)}
		read[ref.resourceID] = slots[i]
	}

	for i, ref := range refs {
		slot := &slots[i]
		name := shortResourceName(slot.resource)
		if len(slot.versions) == 0 {
			return addMessageErrContext(fmt.Sprintf("%s has no version history yet, so it cannot be compared.", name), http.StatusBadRequest, baseContext)
		}
		var matches []models.ResourceVersion
		if ref.versionGiven {
			for _, v := range slot.versions {
				if v.VersionNumber == ref.version {
					matches = append(matches, v)
				}
			}
			if len(matches) == 0 {
				return addMessageErrContext(fmt.Sprintf("%s has no version %d.", name, ref.version), http.StatusNotFound, baseContext)
			}
		} else {
			current := currentVersionRow(slot.resource, slot.versions)
			for _, v := range slot.versions {
				if v.VersionNumber == current.VersionNumber {
					matches = append(matches, v)
				}
			}
			slot.version = current
		}
		if len(matches) > 1 {
			return addMessageErrContext(fmt.Sprintf("%s has more than one version numbered %d, so a link cannot name either of them.", name, matches[0].VersionNumber), http.StatusBadRequest, baseContext)
		}
		if ref.versionGiven {
			slot.version = matches[0]
		}
		if slot.version.VersionNumber < 1 {
			return addMessageErrContext(fmt.Sprintf("The current version of %s has no version number a link can name.", name), http.StatusBadRequest, baseContext)
		}
	}

	for i, slot := range slots {
		if contentCategoryFor(slot.version.ContentType) != "image" {
			return addMessageErrContext(fmt.Sprintf("Slot %d, %s v%d, is not an image. Only images can be compared more than two at a time.",
				i+1, shortResourceName(slot.resource), slot.version.VersionNumber), http.StatusBadRequest, baseContext)
		}
		for j := 0; j < i; j++ {
			if slots[j].version.ID == slot.version.ID {
				return addMessageErrContext(fmt.Sprintf("Slots %d and %d both show %s v%d. Pick a different version for one of them.",
					j+1, i+1, shortResourceName(slot.resource), slot.version.VersionNumber), http.StatusBadRequest, baseContext)
			}
		}
	}

	filled := false
	for _, ref := range refs {
		if !ref.versionGiven {
			filled = true
		}
	}
	if filled {
		// Built from the request's own URL, so a `.json` or `.body` suffix and any
		// other parameter survive the hop; RequestURI keeps it on this host.
		target := &url.URL{}
		*target = *request.URL
		params := target.Query()
		for i, slot := range slots {
			params.Set(fmt.Sprintf("v%d", i+1), strconv.Itoa(slot.version.VersionNumber))
		}
		target.RawQuery = params.Encode()
		return baseContext.Update(pongo2.Context{"_redirect": target.RequestURI()})
	}

	labels := compareSlotLabels(slots)
	projected := make([]CompareSlot, len(slots))
	for i, slot := range slots {
		v := slot.version
		projected[i] = CompareSlot{
			ResourceID: slot.resource.ID, ResourceName: slot.resource.Name,
			VersionID: v.ID, VersionNumber: v.VersionNumber, ContentType: v.ContentType,
			FileSize: v.FileSize, Width: v.Width, Height: v.Height, Hash: v.Hash,
			CreatedAt: v.CreatedAt, Comment: v.Comment, Label: labels[i],
		}
	}

	imageLabel := "Image comparison: " + joinLabels(labels)
	return baseContext.Update(pongo2.Context{
		"pageTitle":    imageLabel,
		"multiCompare": true,
		"slots":        projected,
		"compareSlotView": CompareSlotView{
			Pickers:    compareSlotPickers(slots, projected),
			Rows:       compareMetaRows(projected),
			ImageLabel: imageLabel,
		},
	})
}

// currentVersionRow is the version matching CurrentVersionID, or the first
// (highest-numbered) one when it is unset or missing, as currentVersionNumber.
func currentVersionRow(resource *models.Resource, versions []models.ResourceVersion) models.ResourceVersion {
	if resource.CurrentVersionID != nil {
		for _, v := range versions {
			if v.ID == *resource.CurrentVersionID {
				return v
			}
		}
	}
	return versions[0]
}

// imageVersionNumbers lists the versions the version panel may put in a
// comparison of three or more: images whose number is positive and names one
// version, which is what the multi-slot page accepts. An import can leave a
// number at 0 or on two versions; those still compare as a pair.
func imageVersionNumbers(versions []models.ResourceVersion) []int {
	count := map[int]int{}
	for _, v := range versions {
		count[v.VersionNumber]++
	}
	numbers := make([]int, 0, len(versions))
	for _, v := range versions {
		if v.VersionNumber >= 1 && count[v.VersionNumber] == 1 && contentCategoryFor(v.ContentType) == "image" {
			numbers = append(numbers, v.VersionNumber)
		}
	}
	return numbers
}

// compareSlotLabels names each slot so that no two read the same: the short
// name, plus the version for a resource that fills several slots, plus the id
// where names still collide, plus the slot number until nothing does.
func compareSlotLabels(slots []resolvedSlot) []string {
	perResource := map[uint]int{}
	for _, s := range slots {
		perResource[s.resource.ID]++
	}
	labels := make([]string, len(slots))
	for i, s := range slots {
		// Whitespace collapsed as the browser shows it, so names that only look
		// alike are caught as colliding
		labels[i] = strings.Join(strings.Fields(shortResourceName(s.resource)), " ")
		if perResource[s.resource.ID] > 1 {
			labels[i] += fmt.Sprintf(" · v%d", s.version.VersionNumber)
		}
	}
	for _, i := range collidingLabels(labels) {
		labels[i] += fmt.Sprintf(" (#%d)", slots[i].resource.ID)
	}
	// Each pass gives the members of a colliding group distinct suffixes, so it ends
	for colliding := collidingLabels(labels); len(colliding) > 0; colliding = collidingLabels(labels) {
		for _, i := range colliding {
			labels[i] += fmt.Sprintf(" · slot %d", i+1)
		}
	}
	return labels
}

func collidingLabels(labels []string) []int {
	count := map[string]int{}
	for _, l := range labels {
		count[l]++
	}
	var out []int
	for i, l := range labels {
		if count[l] > 1 {
			out = append(out, i)
		}
	}
	return out
}

// joinLabels reads "A, B, C and D".
func joinLabels(labels []string) string {
	if len(labels) < 2 {
		return strings.Join(labels, "")
	}
	return strings.Join(labels[:len(labels)-1], ", ") + " and " + labels[len(labels)-1]
}

// compareSlotPickers lists, for each slot, the versions its picker may offer:
// images whose number is positive and names one version, that no other slot of
// the same resource shows. The slot's own version is always among them.
func compareSlotPickers(slots []resolvedSlot, projected []CompareSlot) []CompareSlotPicker {
	pickers := make([]CompareSlotPicker, len(slots))
	for i, s := range slots {
		taken := map[uint]bool{}
		for j, other := range slots {
			if j != i && other.resource.ID == s.resource.ID {
				taken[other.version.ID] = true
			}
		}
		numberCount := map[int]int{}
		for _, v := range s.versions {
			numberCount[v.VersionNumber]++
		}
		var offered []models.ResourceVersion
		for _, v := range s.versions {
			if taken[v.ID] || v.VersionNumber < 1 || numberCount[v.VersionNumber] > 1 || contentCategoryFor(v.ContentType) != "image" {
				continue
			}
			offered = append(offered, v)
		}
		pickers[i] = CompareSlotPicker{
			Slot: i + 1, Label: projected[i].Label, ResourceID: s.resource.ID, VersionNumber: s.version.VersionNumber,
			Options: versionOptions(offered, currentVersionNumber(s.resource, s.versions)),
		}
	}
	return pickers
}

// compareMetaRows is the metadata table. A row differs when any two of its
// values do, compared by the exact value even where the cell shows a rounded
// one; Dimensions and Comment are left out when no slot has one.
func compareMetaRows(slots []CompareSlot) []CompareMetaRow {
	// show is what the cell reads; compareBy decides Differs (show when nil)
	row := func(key, label string, show, compareBy func(CompareSlot) string) CompareMetaRow {
		if compareBy == nil {
			compareBy = show
		}
		r := CompareMetaRow{Key: key, Label: label, Cells: make([]CompareMetaCell, len(slots))}
		for i, s := range slots {
			r.Cells[i] = CompareMetaCell{Value: show(s), SlotLabel: s.Label}
			if i > 0 && compareBy(s) != compareBy(slots[0]) {
				r.Differs = true
			}
		}
		return r
	}
	rows := []CompareMetaRow{
		row("contentType", "Content Type", func(s CompareSlot) string { return s.ContentType }, nil),
		row("fileSize", "File Size", func(s CompareSlot) string { return versionSizeLabel(s.FileSize) },
			func(s CompareSlot) string { return strconv.FormatInt(s.FileSize, 10) }),
	}
	hasDimensions, hasComment := false, false
	for _, s := range slots {
		hasDimensions = hasDimensions || s.Width > 0
		hasComment = hasComment || strings.TrimSpace(s.Comment) != ""
	}
	if hasDimensions {
		rows = append(rows, row("dimensions", "Dimensions", func(s CompareSlot) string {
			if s.Width == 0 {
				return "\u2014"
			}
			return fmt.Sprintf("%d\u00d7%d", s.Width, s.Height)
		}, nil))
	}
	rows = append(rows,
		row("hash", "Hash", func(s CompareSlot) string { return s.Hash }, nil),
		row("created", "Created", func(s CompareSlot) string { return s.CreatedAt.Format("Jan 02, 2006 15:04") },
			func(s CompareSlot) string { return strconv.FormatInt(s.CreatedAt.UnixNano(), 10) }),
		// By id, since two resources may share a name; shown as linked names
		row("resource", "Resource", func(s CompareSlot) string { return s.ResourceName },
			func(s CompareSlot) string { return strconv.FormatUint(uint64(s.ResourceID), 10) }),
	)
	resourceRow := &rows[len(rows)-1]
	for i, s := range slots {
		resourceRow.Cells[i].Href = fmt.Sprintf("/resource?id=%d", s.ResourceID)
	}
	if hasComment {
		rows = append(rows, row("comment", "Comment", func(s CompareSlot) string { return s.Comment }, nil))
	}
	return rows
}
