package block_types

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// A spreadsheet block's content is the y11n-spreadsheet workbook JSON exactly
// as the component's getWorkbook() returns it (ADR 0013). The component is the
// real parser; this validator checks the envelope and the structure of each
// sheet and cell, and caps the size. It cannot run the component's
// parseWorkbook, so unknown keys pass untouched.
//
// The checked fields are read by exact key out of map[string]json.RawMessage,
// the way y11n's JavaScript reads them. Decoding into structs would not do:
// encoding/json matches struct fields case-insensitively, so
// {"local": true, "Local": false} would pass as not local while y11n reads
// "local".

const (
	// spreadsheetMaxBytes caps the content's compact encoding, measured without
	// HTML escaping (see compactSizeNoHTMLEscape).
	spreadsheetMaxBytes  = 1 << 20
	spreadsheetMaxSheets = 64
	// spreadsheetMaxRows and spreadsheetMaxCols are the component's maxima.
	spreadsheetMaxRows = 1048576
	spreadsheetMaxCols = 16384
	// spreadsheetMaxSheetName is y11n's MAX_SHEET_NAME_LENGTH, in UTF-16 code
	// units because JavaScript's String.length counts those.
	spreadsheetMaxSheetName = 31
)

var (
	// spreadsheetSheetID is y11n's SHEET_ID (src/engine/workbook.ts:131).
	spreadsheetSheetID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// spreadsheetCellKey is a "row:col" key of two canonical non-negative
	// integers. y11n's own CELL_KEY (/^\d+:\d+$/, then Number()) would also
	// accept "05:0" and read it as row 5, but it stores the cell under the
	// literal key "05:0", which the grid never looks up (it asks for "5:0"), so
	// the cell would be invisible. getWorkbook() never emits such a key, so the
	// block rejects it. Signs, spaces and exponents never match either.
	spreadsheetCellKey = regexp.MustCompile(`^(0|[1-9][0-9]{0,7}):(0|[1-9][0-9]{0,7})$`)
)

// SpreadsheetBlockType implements BlockType for y11n workbooks.
type SpreadsheetBlockType struct{}

func (SpreadsheetBlockType) Type() string {
	return "spreadsheet"
}

// compactSizeNoHTMLEscape is the byte length of content's compact encoding
// without HTML escaping: the value decoded (numbers kept as written) and
// encoded again by a json.Encoder with SetEscapeHTML(false), minus the newline
// Encode appends.
//
// Group export decodes content into a map and import re-marshals it
// (groupio/export_context.go, groupio/apply_import.go), and json.Marshal turns
// each <, > and & into six bytes. Measuring raw request bytes would let a
// workbook pass on save and fail on import, and the mr client's own json.Marshal
// would make a valid workbook look six times larger on the wire. Compacting the
// raw bytes is not enough: a client that escaped them sends the six-byte
// \u003c text, and only decoding the string turns it back into one byte.
//
// The size is the larger of two encodings: numbers kept as sent, and numbers
// decoded through float64, which can write one longer than it was sent (1e10
// becomes 10000000000). Group export and import keep block numbers exactly
// (issue #194), so an archive carries the first. The second is what a client
// holding numbers as float64 writes back (JSON.stringify in the browser
// editor does), so content that passes here still passes after that client
// loads and saves it.
func compactSizeNoHTMLEscape(content []byte) (int, error) {
	exact, err := encodedSize(content, true)
	if err != nil {
		return 0, err
	}
	asFloats, err := encodedSize(content, false)
	if err != nil {
		return 0, err
	}
	return max(exact, asFloats), nil
}

func encodedSize(content []byte, useNumber bool) (int, error) {
	dec := json.NewDecoder(bytes.NewReader(content))
	if useNumber {
		dec.UseNumber()
	}
	var v any
	if err := dec.Decode(&v); err != nil {
		return 0, err
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return 0, err
	}
	return out.Len() - 1, nil
}

func (SpreadsheetBlockType) ValidateContent(content json.RawMessage) error {
	if !json.Valid(content) {
		return errors.New("spreadsheet content is not valid JSON")
	}
	size, err := compactSizeNoHTMLEscape(content)
	if err != nil {
		return err
	}
	if size > spreadsheetMaxBytes {
		return fmt.Errorf("spreadsheet content is %d bytes; at most 1 MiB (%d bytes) is allowed", size, spreadsheetMaxBytes)
	}

	wb, ok := spreadsheetObject(content)
	if !ok {
		return errors.New("a workbook must be an object")
	}
	if !spreadsheetIs(wb["format"], "y11n-workbook") {
		return errors.New(`format must be "y11n-workbook"`)
	}
	if v, ok := spreadsheetNumber(wb["version"]); !ok || v != 1 {
		return errors.New("version must be 1")
	}

	var sheets []json.RawMessage
	if raw, present := wb["sheets"]; !present || json.Unmarshal(raw, &sheets) != nil || len(sheets) == 0 {
		return errors.New("sheets must be a list of at least one sheet")
	}
	if len(sheets) > spreadsheetMaxSheets {
		return fmt.Errorf("sheets must be at most %d sheets", spreadsheetMaxSheets)
	}

	ids := make(map[string]bool, len(sheets))
	var names []string
	for i, raw := range sheets {
		path := fmt.Sprintf("sheets[%d]", i)
		sheet, ok := spreadsheetObject(raw)
		if !ok {
			return fmt.Errorf("%s must be an object", path)
		}

		var id string
		if json.Unmarshal(sheet["id"], &id) != nil || !spreadsheetSheetID.MatchString(id) {
			return fmt.Errorf("%s.id must be 1 to 64 letters, digits, _ or -", path)
		}
		if ids[id] {
			return fmt.Errorf("%s.id: %q is the id of another sheet", path, id)
		}
		ids[id] = true

		var name string
		if json.Unmarshal(sheet["name"], &name) != nil {
			return fmt.Errorf("%s.name must be text", path)
		}
		if msg := sheetNameProblem(name, names); msg != "" {
			return fmt.Errorf("%s.name: %s", path, msg)
		}
		names = append(names, name)

		rows, rowsOK := spreadsheetSize(sheet["rows"], spreadsheetMaxRows)
		if !rowsOK {
			return fmt.Errorf("%s.rows must be a whole number from 1 to %d", path, spreadsheetMaxRows)
		}
		cols, colsOK := spreadsheetSize(sheet["cols"], spreadsheetMaxCols)
		if !colsOK {
			return fmt.Errorf("%s.cols must be a whole number from 1 to %d", path, spreadsheetMaxCols)
		}

		// A local sheet's cells are supplied by the host at load time. This block
		// uses one only as a linked sheet, the view of a table block of the same
		// Note (ADR 0014).
		if rawLocal, present := sheet["local"]; present {
			var local bool
			if json.Unmarshal(rawLocal, &local) != nil {
				return fmt.Errorf("%s.local must be true or left out", path)
			}
			if local {
				if err := validateLinkedSheet(path, sheet, rows, cols); err != nil {
					return err
				}
			}
		}

		if err := validateSpreadsheetCells(path, sheet["cells"], sheet, rows, cols); err != nil {
			return err
		}
	}
	return nil
}

// spreadsheetMaxBlockID is 2^53 - 1, the largest id JavaScript reads exactly.
// It is typed so the build holds where int is 32 bits.
const spreadsheetMaxBlockID int64 = 1<<53 - 1

// linkedSheetLayoutKeys are the members a linked sheet may not store. A filter
// stores the values it keeps, which would copy table rows into the workbook,
// and frozen panes, widths and conditional formats depend on the table's size
// (ADR 0014).
var linkedSheetLayoutKeys = []string{"filter", "frozenRows", "frozenCols", "colWidths", "conditionalFormats"}

// validateLinkedSheet checks a local sheet: it must link a table block through
// meta.mahresources.tableBlockId and store no cells, size or layout.
func validateLinkedSheet(path string, sheet map[string]json.RawMessage, rows, cols int) error {
	linkRule := fmt.Errorf("%s.local: a local sheet must link a table block through meta.mahresources.tableBlockId, a whole number from 1 to %d", path, spreadsheetMaxBlockID)
	meta, ok := spreadsheetObject(sheet["meta"])
	if !ok {
		return linkRule
	}
	mah, ok := spreadsheetObject(meta["mahresources"])
	if !ok {
		return linkRule
	}
	id, ok := spreadsheetNumber(mah["tableBlockId"])
	if !ok || id < 1 || id > float64(spreadsheetMaxBlockID) || id != float64(int64(id)) {
		return linkRule
	}
	if raw, present := sheet["cells"]; present {
		cells, ok := spreadsheetObject(raw)
		if !ok || len(cells) != 0 {
			return fmt.Errorf("%s.cells: a linked sheet stores no cells; cells must be {} or left out", path)
		}
	}
	if rows != 1 || cols != 1 {
		return fmt.Errorf("%s: a linked sheet stores no size; it must have rows: 1 and cols: 1", path)
	}
	for _, key := range linkedSheetLayoutKeys {
		if _, present := sheet[key]; present {
			return fmt.Errorf("%s.%s: a linked sheet stores no %s", path, key, key)
		}
	}
	return nil
}

func validateSpreadsheetCells(path string, rawCells json.RawMessage, sheet map[string]json.RawMessage, rows, cols int) error {
	if _, present := sheet["cells"]; !present {
		return nil
	}
	cells, ok := spreadsheetObject(rawCells)
	if !ok {
		return fmt.Errorf(`%s.cells must be an object keyed by "row:col"`, path)
	}
	for key, rawCell := range cells {
		cellPath := fmt.Sprintf("%s.cells[%q]", path, key)
		m := spreadsheetCellKey.FindStringSubmatch(key)
		if m == nil {
			return fmt.Errorf(`%s must be a "row:col" key of whole numbers`, cellPath)
		}
		var r, c int
		fmt.Sscanf(m[1], "%d", &r)
		fmt.Sscanf(m[2], "%d", &c)
		if r >= rows || c >= cols {
			return fmt.Errorf("%s is outside the %d x %d sheet", cellPath, rows, cols)
		}
		cell, ok := spreadsheetObject(rawCell)
		if !ok {
			return fmt.Errorf("%s must be an object", cellPath)
		}
		// rawValue is decoded into a *string: encoding/json decodes null into
		// a plain string without error, while y11n rejects it.
		var rawValue *string
		if json.Unmarshal(cell["rawValue"], &rawValue) != nil || rawValue == nil {
			return fmt.Errorf("%s.rawValue must be text", cellPath)
		}
	}
	return nil
}

// spreadsheetObject reads raw as a JSON object. A JSON null, which
// encoding/json decodes into a nil map without error, is not one.
func spreadsheetObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

func spreadsheetIs(raw json.RawMessage, want string) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && s == want
}

func spreadsheetNumber(raw json.RawMessage) (float64, bool) {
	var f float64
	if len(raw) == 0 || json.Unmarshal(raw, &f) != nil {
		return 0, false
	}
	return f, true
}

// spreadsheetSize reads a rows or cols value: a whole number from 1 to max.
func spreadsheetSize(raw json.RawMessage, max int) (int, bool) {
	f, ok := spreadsheetNumber(raw)
	if !ok || f != float64(int(f)) || f < 1 || f > float64(max) {
		return 0, false
	}
	return int(f), true
}

// sheetNameProblem ports y11n's sheetNameProblem (src/utils/sheet-names.ts:
// 21-39) and its English messages (src/i18n/ns/sheetNames.ts). It returns ""
// when name is fine next to the names of the sheets before it.
func sheetNameProblem(name string, others []string) string {
	trimmed := strings.TrimFunc(name, isJSWhitespace)
	if trimmed == "" {
		return "A sheet name cannot be empty"
	}
	if name != trimmed {
		return "A sheet name cannot start or end with a space"
	}
	if utf16Len(name) > spreadsheetMaxSheetName {
		return fmt.Sprintf("A sheet name cannot be longer than %d characters", spreadsheetMaxSheetName)
	}
	if strings.ContainsAny(name, `:\/?*[]`) {
		return `A sheet name cannot contain : \ / ? * [ or ]`
	}
	if strings.HasPrefix(name, "'") || strings.HasSuffix(name, "'") {
		return "A sheet name cannot start or end with an apostrophe"
	}
	folded := foldSheetName(name)
	for _, other := range others {
		if foldSheetName(other) == folded {
			return fmt.Sprintf("There is already a sheet named %q", name)
		}
	}
	return ""
}

// isJSWhitespace is the set JavaScript's String.prototype.trim strips: tab,
// VT, FF, space, no-break space, BOM, line terminators and the Zs category.
// It differs from unicode.IsSpace (U+0085 and U+001C to U+001F are not
// whitespace to JavaScript, U+FEFF is).
func isJSWhitespace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0xFEFF, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// foldSheetName is y11n's foldCase (src/engine/values.ts:362):
// s.toLowerCase().replace(/i\u0307/g, "i"). Go's per-rune ToLower matches
// JavaScript's toLowerCase except for two rules of the Unicode lowercase
// mapping, which are applied here: U+0130 lowercases to i + U+0307 (which the
// replace then turns into a plain i, as Go's ToLower gives directly), and a
// capital sigma is final, ς, when a cased letter precedes it and none follows
// it, skipping case-ignorable characters (combining marks, for instance) on
// both sides (Unicode's Final_Sigma condition). The replace applies to an
// i + U+0307 typed as such too.
func foldSheetName(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if r == 'Σ' && finalSigma(runes, i) {
			b.WriteRune('ς')
			continue
		}
		if r == 0x130 {
			// JavaScript lowercases it to i + U+0307, which the replace below may
			// pair with an i only once: İ + U+0307 stays i + U+0307
			b.WriteString("i\u0307")
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.ReplaceAll(b.String(), "i\u0307", "i")
}

// finalSigma is Unicode's Final_Sigma condition for the sigma at runes[i].
func finalSigma(runes []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if caseIgnorable(runes[j]) {
			continue
		}
		before = cased(runes[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(runes); j++ {
		if caseIgnorable(runes[j]) {
			continue
		}
		return !cased(runes[j])
	}
	return true
}

// cased is Unicode's Cased property: Lu, Ll and Lt, and the Other_Uppercase
// and Other_Lowercase characters (circled letters, for instance).
func cased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Uppercase, r) || unicode.Is(unicode.Other_Lowercase, r)
}

// caseIgnorable is Unicode's Case_Ignorable property: nonspacing, enclosing and
// format marks, modifier letters and symbols, and the word-internal
// punctuation (Word_Break MidLetter, MidNumLet and Single_Quote).
func caseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', '\u00B7', '\u0387', '\u05F4', '\u2018', '\u2019', '\u2024', '\u2027', '\uFE13', '\uFE52', '\uFE55', '\uFF07', '\uFF0E', '\uFF1A':
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// ValidateState accepts only {}: sort, filters, widths, frozen panes and
// conditional formats all live in the content.
func (SpreadsheetBlockType) ValidateState(state json.RawMessage) error {
	m, ok := spreadsheetObject(state)
	if !ok || len(m) != 0 {
		return errors.New("spreadsheet state must be {}")
	}
	return nil
}

func (SpreadsheetBlockType) DefaultContent() json.RawMessage {
	return json.RawMessage(`{"format":"y11n-workbook","version":1,"sheets":[{"id":"sheet-1","name":"Sheet1","rows":20,"cols":8,"cells":{}}]}`)
}

func (SpreadsheetBlockType) DefaultState() json.RawMessage {
	return json.RawMessage(`{}`)
}

func init() {
	RegisterBlockType(SpreadsheetBlockType{})
}
