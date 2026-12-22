package application_context

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/shortcodes"
)

// A query result's rows load their owner and tags after the result was masked,
// so what they load is masked too, and so is the reason a load failed.
func TestPrivacyMasksTheRelationsQueryRowsLoad(t *testing.T) {
	owner := &models.Group{ID: 7, Name: "OwnerSecretName"}
	var failure error
	read := func(_ context.Context, relation string, rows []shortcodes.RelationRow) (map[shortcodes.RelationKey]any, error) {
		if failure != nil {
			return nil, failure
		}
		out := map[shortcodes.RelationKey]any{}
		for _, row := range rows {
			if relation == "Tags" {
				out[row.RelationKey] = []*models.Tag{{ID: 3, Name: "TagSecretName"}}
			} else {
				out[row.RelationKey] = owner
			}
		}
		return out, nil
	}
	render := func(p *TemplatePrivacy) string {
		executor := func(ctx context.Context, _ string, _ shortcodes.QueryOptions) (*shortcodes.QueryResult, error) {
			result := &shortcodes.QueryResult{EntityType: "note", Mode: "flat", Items: []shortcodes.QueryResultItem{
				{EntityType: "note", EntityID: 1, Entity: &models.Note{ID: 1, Name: "NoteSecretName"}},
			}}
			shortcodes.AttachRelations(result, read)
			if p == nil {
				return result, nil
			}
			return p.QueryResult(ctx, result)
		}
		return shortcodes.Process(context.Background(),
			`[mrql query="type = note"][property path="Name"]|[property path="Owner.Name" default="nobody"]|[property path="Tags" format="list" default="none"][conditional tag="TagSecretName"]confirmed[/conditional][/mrql]`,
			shortcodes.MetaShortcodeContext{}, nil, executor)
	}

	if plain := render(nil); strings.Count(plain, "Secret") != 3 || !strings.Contains(plain, "confirmed") {
		t.Fatalf("control: %s", plain)
	}
	masked := render(NewTemplatePrivacy("en"))
	if strings.Contains(masked, "Secret") || strings.Contains(masked, "confirmed") || strings.Contains(masked, "nobody") || strings.Contains(masked, "none") {
		t.Errorf("a loaded relation was not masked: %s", masked)
	}
	if owner.Name != "OwnerSecretName" {
		t.Error("masking changed the shared record")
	}

	failure = errors.New("no such row: OwnerSecretName")
	if out := render(NewTemplatePrivacy("en")); strings.Contains(out, "Secret") || !strings.Contains(out, privacyRelationFailedText) {
		t.Errorf("a failed load told the model why: %s", out)
	}
}
