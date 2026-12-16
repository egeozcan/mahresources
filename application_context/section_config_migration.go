package application_context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/types"
)

// stripProtoFromSectionConfigText removes every object member named
// "__proto__" at any depth from a JSON document and reports whether it removed
// any. The rewrite is token level: member order, duplicate members, and number
// literals (json.Number keeps the original text) are kept; only insignificant
// whitespace is dropped, and only in a value that changed. Text that is not one
// valid JSON value comes back unchanged with changed false, so a damaged row is
// left for an operator instead of being rewritten. Member names are compared
// after JSON unescaping, so "__proto__" is stripped too.
func stripProtoFromSectionConfigText(raw string) (string, bool, error) {
	if !strings.Contains(raw, "proto") && !strings.Contains(raw, `\u`) {
		return raw, false, nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var out bytes.Buffer
	changed := false
	if err := copyStrippingProto(dec, &out, &changed); err != nil {
		return raw, false, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return raw, false, errors.New("trailing data after the JSON value")
	}
	if !changed {
		return raw, false, nil
	}
	return out.String(), true, nil
}

func writeJSONScalar(out *bytes.Buffer, v any) error {
	if n, ok := v.(json.Number); ok {
		out.WriteString(n.String())
		return nil
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	out.Truncate(out.Len() - 1) // Encode appends a newline
	return nil
}

func copyStrippingProto(dec *json.Decoder, out *bytes.Buffer, changed *bool) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, isDelim := tok.(json.Delim)
	if !isDelim {
		return writeJSONScalar(out, tok)
	}
	if d == '[' {
		out.WriteByte('[')
		first := true
		for dec.More() {
			if !first {
				out.WriteByte(',')
			}
			first = false
			if err := copyStrippingProto(dec, out, changed); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
		out.WriteByte(']')
		return nil
	}
	out.WriteByte('{')
	first := true
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key := keyTok.(string)
		if key == "__proto__" {
			*changed = true
			if err := copyStrippingProto(dec, &bytes.Buffer{}, changed); err != nil {
				return err
			}
			continue
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		if err := writeJSONScalar(out, key); err != nil {
			return err
		}
		out.WriteByte(':')
		if err := copyStrippingProto(dec, out, changed); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	out.WriteByte('}')
	return nil
}

// SectionConfigProtoMigrationResult counts what one run looked at and changed.
type SectionConfigProtoMigrationResult struct {
	Scanned int
	Changed int
	Skipped int
}

// MigrateStripProtoFromSectionConfigs removes "__proto__" members from the
// SectionConfig of every Category, ResourceCategory and NoteType, and from the
// SectionConfig inside every template revision snapshot (issue #154). Values
// stored before ValidateSectionConfig refused the key could still carry it, and
// a revision restore validates the snapshot value, so an unstripped snapshot
// would refuse to restore. Revision snapshots are the one JSON document of
// several fields; only its SectionConfig string is rewritten, and the snapshot
// is re-encoded the way TemplateSnapshot.Marshal writes it.
//
// It is idempotent and keeps no marker: a run over clean data changes nothing,
// and the tables are small. Rows are written with UpdateColumn, so UpdatedAt,
// hooks and the revision recorder do not run. A row whose value is not valid
// JSON is logged and left alone. Each changed row is logged with its carrier
// type, ID and name. Whitespace in a changed value is compacted; member order
// and number text are kept.
func MigrateStripProtoFromSectionConfigs(db *gorm.DB) (SectionConfigProtoMigrationResult, error) {
	var res SectionConfigProtoMigrationResult
	carriers := []struct {
		kind  string
		model any
	}{
		{models.TemplateCarrierCategory, &models.Category{}},
		{models.TemplateCarrierResourceCategory, &models.ResourceCategory{}},
		{models.TemplateCarrierNoteType, &models.NoteType{}},
	}
	names := map[string]map[uint]string{}
	for _, c := range carriers {
		var rows []struct {
			ID            uint
			Name          string
			SectionConfig *string
		}
		if err := db.Model(c.model).
			Select("id, name, CAST(section_config AS TEXT) AS section_config").
			Scan(&rows).Error; err != nil {
			return res, fmt.Errorf("scan %s section configs: %w", c.kind, err)
		}
		names[c.kind] = map[uint]string{}
		for _, r := range rows {
			names[c.kind][r.ID] = r.Name
			if r.SectionConfig == nil {
				continue
			}
			res.Scanned++
			next, changed, err := stripProtoFromSectionConfigText(*r.SectionConfig)
			if err != nil {
				res.Skipped++
				log.Printf("SectionConfig migration: %s %d %q is not valid JSON, left as is: %v", c.kind, r.ID, r.Name, err)
				continue
			}
			if !changed {
				continue
			}
			if err := db.Model(c.model).Where("id = ?", r.ID).
				UpdateColumn("section_config", types.JSON(next)).Error; err != nil {
				return res, fmt.Errorf("update %s %d: %w", c.kind, r.ID, err)
			}
			res.Changed++
			log.Printf("SectionConfig migration: stripped __proto__ from %s %d %q", c.kind, r.ID, r.Name)
		}
	}

	var revs []struct {
		ID          uint
		CarrierType string
		CarrierID   uint
		Number      uint
		Snapshot    string
	}
	if err := db.Model(&models.TemplateRevision{}).
		Select("id, carrier_type, carrier_id, number, snapshot").
		Scan(&revs).Error; err != nil {
		return res, fmt.Errorf("scan template revisions: %w", err)
	}
	for _, r := range revs {
		if !strings.Contains(r.Snapshot, "proto") && !strings.Contains(r.Snapshot, `\u`) {
			continue
		}
		snap, err := models.ParseTemplateSnapshot(r.Snapshot)
		if err != nil {
			res.Skipped++
			log.Printf("SectionConfig migration: revision %d (%s %d #%d) snapshot is not valid JSON, left as is", r.ID, r.CarrierType, r.CarrierID, r.Number)
			continue
		}
		sc, ok := snap["SectionConfig"].(string)
		if !ok {
			continue
		}
		res.Scanned++
		next, changed, err := stripProtoFromSectionConfigText(sc)
		if err != nil {
			res.Skipped++
			log.Printf("SectionConfig migration: revision %d (%s %d #%d) SectionConfig is not valid JSON, left as is: %v", r.ID, r.CarrierType, r.CarrierID, r.Number, err)
			continue
		}
		if !changed {
			continue
		}
		snap["SectionConfig"] = next
		out, err := snap.Marshal()
		if err != nil {
			return res, fmt.Errorf("encode revision %d snapshot: %w", r.ID, err)
		}
		if err := db.Model(&models.TemplateRevision{}).Where("id = ?", r.ID).
			UpdateColumn("snapshot", out).Error; err != nil {
			return res, fmt.Errorf("update revision %d: %w", r.ID, err)
		}
		res.Changed++
		log.Printf("SectionConfig migration: stripped __proto__ from revision %d snapshot (%s %d %q, revision #%d)", r.ID, r.CarrierType, r.CarrierID, names[r.CarrierType][r.CarrierID], r.Number)
	}
	if res.Changed > 0 || res.Skipped > 0 {
		log.Printf("SectionConfig migration: scanned %d, changed %d, skipped %d", res.Scanned, res.Changed, res.Skipped)
	}
	return res, nil
}
