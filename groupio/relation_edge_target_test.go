package groupio

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"mahresources/archive"
	"mahresources/models"
)

type refusingRelations struct{}

func (refusingRelations) AuthorRelationEdge() error { return errors.New("denied") }

// relationToNoteArchive exports group A with a typed relation to group B and a
// note, then rewrites A's relationship so that its to_ref names the note's
// export id: a ref that resolves in idMap (notes are created) but has no group
// payload.
func relationToNoteArchive(t *testing.T, name string) []byte {
	t.Helper()
	src := createGUIDIsolatedContext(t, name)
	root := mustCreateGroup(t, src, "Root", nil)
	a := mustCreateGroup(t, src, "A", &root.ID)
	b := mustCreateGroup(t, src, "B", &root.ID)
	mustCreateNote(t, src, "N", &root.ID)
	rt := mustCreateGroupRelationType(t, src, "points-at")
	mustCreateGroupRelation(t, src, a.ID, b.ID, rt.ID)

	var buf bytes.Buffer
	if err := src.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true, GroupRelations: true},
		SchemaDefs:   archive.ExportSchemaDefs{CategoriesAndTypes: true, GroupRelationTypes: true},
	}, &buf, func(ProgressEvent) {}); err != nil {
		t.Fatalf("export: %v", err)
	}

	type entry struct {
		hdr  *tar.Header
		body []byte
	}
	var entries []entry
	noteRef := ""
	tr := tar.NewReader(bytes.NewReader(buf.Bytes()))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(h.Name, "notes/") && strings.HasSuffix(h.Name, ".json") {
			var np archive.NotePayload
			if err := json.Unmarshal(body, &np); err != nil {
				t.Fatal(err)
			}
			noteRef = np.ExportID
		}
		entries = append(entries, entry{h, body})
	}
	if noteRef == "" {
		t.Fatal("setup: no note in the archive")
	}
	rewritten := 0
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	for _, e := range entries {
		if strings.HasPrefix(e.hdr.Name, "groups/") && strings.HasSuffix(e.hdr.Name, ".json") {
			var gp archive.GroupPayload
			if err := json.Unmarshal(e.body, &gp); err != nil {
				t.Fatal(err)
			}
			for i := range gp.Relationships {
				if gp.Relationships[i].ToRef != "" {
					gp.Relationships[i].ToRef = noteRef
					rewritten++
				}
			}
			b, err := json.Marshal(&gp)
			if err != nil {
				t.Fatal(err)
			}
			e.body = b
		}
		h := *e.hdr
		h.Size = int64(len(e.body))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if rewritten != 1 {
		t.Fatalf("setup: rewrote %d relationships, want 1", rewritten)
	}
	return out.Bytes()
}

// A relationship whose to_ref names a note (or any export id that is not a
// group of the archive) resolves in idMap but has no group payload. The
// import must skip it with a warning, whatever the principal's role: it used to
// dereference the missing payload and panic for a refused role, and insert an
// edge to a non-group id otherwise.
func TestApplyImport_RelationToANonGroupRefIsSkipped(t *testing.T) {
	for name, relations := range map[string]RelationAuthority{
		"unrestricted":  nil,
		"refusing role": refusingRelations{},
	} {
		t.Run(name, func(t *testing.T) {
			tarBytes := relationToNoteArchive(t, "rel_nongroup_src_"+strings.ReplaceAll(name, " ", "_"))
			dst := createGUIDIsolatedContext(t, "rel_nongroup_dst_"+strings.ReplaceAll(name, " ", "_"))
			dst.relations = relations

			result, err := importBlockArchive(t, dst, tarBytes, "", "rel-nongroup-"+strings.ReplaceAll(name, " ", "_"))
			if err != nil {
				t.Fatalf("apply: %v", err)
			}
			var edges int64
			if err := dst.db.Model(&models.GroupRelation{}).Count(&edges).Error; err != nil {
				t.Fatal(err)
			}
			if edges != 0 {
				t.Errorf("want no relation edge, got %d", edges)
			}
			found := false
			for _, w := range result.Warnings {
				if strings.Contains(w, "points-at") && strings.Contains(w, "is not a group") {
					found = true
				}
			}
			if !found {
				t.Errorf("want a warning naming the relation and the ref, got %v", result.Warnings)
			}
		})
	}
}
