// seed-note-app publishes an app block's draft and stores enabled grants for it,
// straight through the note-app store. It stands in for the owner's approve route
// in the browser specs that only need a working app behind a share link; the
// approval flow itself is tested through the real routes.
//
//	go run -tags=json1,fts5,postgres ./e2e/helpers/seed-note-app <SQLITE|POSTGRES> <dsn> <spec.json>
//
// The spec is {"blockId": 7, "publish": true, "grants": [{"name":"rsvps","kind":"collection","label":"RSVPs","config":{...}}]}.
// config is the grant's stored JSON.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/block_types"
)

type grantSpec struct {
	Name   string          `json:"name"`
	Kind   string          `json:"kind"`
	Label  string          `json:"label"`
	Config json.RawMessage `json:"config"`
}

type spec struct {
	BlockID uint        `json:"blockId"`
	Publish bool        `json:"publish"`
	Grants  []grantSpec `json:"grants"`
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: seed-note-app <SQLITE|POSTGRES> <dsn> <spec.json>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dbType, dsn, specPath string) error {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return err
	}
	var sp spec
	if err := json.Unmarshal(raw, &sp); err != nil {
		return err
	}
	db, _, err := models.CreateDatabaseConnection(dbType, dsn, "", 0)
	if err != nil {
		return err
	}

	var block models.NoteBlock
	if err := db.Where("id = ? AND type = ?", sp.BlockID, "app").First(&block).Error; err != nil {
		return fmt.Errorf("app block %d: %w", sp.BlockID, err)
	}
	hash, err := block_types.AppContentHashFromJSON(json.RawMessage(block.Content))
	if err != nil {
		return err
	}
	if sp.Publish {
		if err := application_context.UpsertNoteAppPublished(db, block.ID, hash, json.RawMessage(block.Content), nil); err != nil {
			return err
		}
	}
	if len(sp.Grants) == 0 {
		return nil
	}
	grants := make([]application_context.AppGrant, 0, len(sp.Grants))
	for _, g := range sp.Grants {
		ag := application_context.AppGrant{Name: g.Name, Kind: g.Kind, Label: g.Label}
		switch g.Kind {
		case application_context.AppKindCollection:
			var c application_context.AppCollectionConfig
			if err := json.Unmarshal(g.Config, &c); err != nil {
				return fmt.Errorf("grant %s: %w", g.Name, err)
			}
			ag.Collection = &c
		case application_context.AppKindQuery:
			var q application_context.AppQueryConfig
			if err := json.Unmarshal(g.Config, &q); err != nil {
				return fmt.Errorf("grant %s: %w", g.Name, err)
			}
			ag.Query = &q
		default:
			return fmt.Errorf("grant %s: unknown kind %q", g.Name, g.Kind)
		}
		grants = append(grants, ag)
	}
	if err := application_context.ReplaceNoteAppGrants(db, block.ID, grants); err != nil {
		return err
	}
	return application_context.SeedEnableNoteAppGrants(db, block.ID, hash)
}
