//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"mahresources/models"
)

// A write made inside plugin A's mah.db.transaction raises a before_* hook that
// plugin B registered. The hook is dispatched with the transaction-bound
// invocation, so B's own mah.db calls must join A's transaction, and a
// mah.db.transaction opened by B must become a SAVEPOINT on the same
// connection. If it took a second connection instead, its advisory-lock
// acquisition would wait on A's locks while A waits on the hook: a deadlock
// Postgres cannot see, which these tests report as a deadline failure.
//
// Joining the transaction is proven two ways: the hook reads a row A wrote and
// has not committed (visible only on the same transaction), and rolling A back
// takes the hook's writes with it.

const nestedHookB = `plugin = { name = "nhb", version = "1.0", description = "hook that opens its own transaction" }
function init()
    mah.on("before_note_update", function(data)
        local seen = mah.db.list_tags({ name = "outer-marker" })
        local n = -1
        if seen then n = #seen end
        local ok, err = mah.db.transaction(function()
            mah.db.create_tag({ name = "hook-inner" })
            mah.db.create_tag({ name = "hook-saw-" .. tostring(n) })
        end)
        if not ok then
            mah.abort("hook transaction failed: " .. tostring(err))
        end
        return data
    end)
end
`

func nestedHookA(noteID uint, failAfter bool) string {
	tail := ""
	if failAfter {
		tail = `error("outer boom")`
	}
	return fmt.Sprintf(`plugin = { name = "nha", version = "1.0", description = "runs the outer transaction" }
function init()
    mah.inject("page_bottom", function(ctx)
        local ok, err = mah.db.transaction(function()
            mah.db.create_tag({ name = "outer-marker" })
            local n, nerr = mah.db.update_note(%d, { name = "renamed" })
            if not n then error("update_note failed: " .. tostring(nerr)) end
            %s
        end)
        return "ok=" .. tostring(ok) .. " err=" .. tostring(err)
    end)
end
`, noteID, tail)
}

func nestedHookTagNames(t *testing.T, ctx *MahresourcesContext) map[string]bool {
	t.Helper()
	var names []string
	if err := ctx.db.Model(&models.Tag{}).Pluck("name", &names).Error; err != nil {
		t.Fatalf("pluck tags: %v", err)
	}
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

func runNestedHook(t *testing.T, failAfter bool) (*MahresourcesContext, *models.Note, string) {
	t.Helper()
	// The note is created before the plugins load; the plugin source needs its id.
	// Ids start at 1 in a fresh test database, so the first note is 1.
	const noteID = 1
	ctx := newPostgresPluginContext(t, map[string]string{
		"nha": nestedHookA(noteID, failAfter),
		"nhb": nestedHookB,
	})
	note := &models.Note{Name: "original"}
	if err := ctx.db.Create(note).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	if note.ID != noteID {
		t.Fatalf("note id = %d, want %d", note.ID, noteID)
	}

	var got string
	_ = runWithDeadline(t, "plugin A's transaction", func() error {
		got = ctx.PluginManager().RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
		return nil
	})
	t.Logf("slot said: %q", got)
	return ctx, note, got
}

func TestPluginNestedHookTransactionPG_CommitKeepsHookWrites(t *testing.T) {
	ctx, note, got := runNestedHook(t, false)

	if !strings.Contains(got, "ok=true") {
		t.Fatalf("outer transaction did not commit cleanly: %q", got)
	}
	tags := nestedHookTagNames(t, ctx)
	if !tags["outer-marker"] || !tags["hook-inner"] {
		t.Errorf("committed tags = %v, want outer-marker and hook-inner", tags)
	}
	// 1 means the hook saw A's uncommitted tag, so it ran on A's connection.
	if !tags["hook-saw-1"] {
		t.Errorf("hook did not see the outer transaction's uncommitted write (tags %v): "+
			"it ran on a different connection", tags)
	}
	var fresh models.Note
	if err := ctx.db.First(&fresh, note.ID).Error; err != nil {
		t.Fatalf("reload note: %v", err)
	}
	if fresh.Name != "renamed" {
		t.Errorf("note name = %q, want renamed", fresh.Name)
	}
}

func TestPluginNestedHookTransactionPG_OuterRollbackDiscardsHookWrites(t *testing.T) {
	ctx, note, got := runNestedHook(t, true)

	if strings.Contains(got, "ok=true") {
		t.Fatalf("outer transaction reported success despite raising: %q", got)
	}
	tags := nestedHookTagNames(t, ctx)
	for _, n := range []string{"outer-marker", "hook-inner", "hook-saw-1", "hook-saw-0", "hook-saw--1"} {
		if tags[n] {
			t.Errorf("tag %q survived the outer rollback: the hook's write was not part of the caller's transaction", n)
		}
	}
	var fresh models.Note
	if err := ctx.db.First(&fresh, note.ID).Error; err != nil {
		t.Fatalf("reload note: %v", err)
	}
	if fresh.Name != "original" {
		t.Errorf("note name = %q, want original", fresh.Name)
	}
}

// The same plugin both opens the transaction and registers the hook. Its VM is
// held by the caller, so the dispatcher skips the hook (skipReentrantHook) with
// a logged warning: the write proceeds, the hook does not run, nothing waits.
func TestPluginNestedHookTransactionPG_SamePluginHookIsSkippedNotDeadlocked(t *testing.T) {
	const src = `plugin = { name = "nhself", version = "1.0", description = "transaction and hook in one plugin" }
function init()
    mah.on("before_note_update", function(data)
        mah.db.create_tag({ name = "self-hook-ran" })
        return data
    end)
    mah.inject("page_bottom", function(ctx)
        local ok, err = mah.db.transaction(function()
            local n, nerr = mah.db.update_note(1, { name = "renamed" })
            if not n then error("update_note failed: " .. tostring(nerr)) end
        end)
        return "ok=" .. tostring(ok) .. " err=" .. tostring(err)
    end)
end
`
	ctx := newPostgresPluginContext(t, map[string]string{"nhself": src})
	note := &models.Note{Name: "original"}
	if err := ctx.db.Create(note).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	var got string
	_ = runWithDeadline(t, "same-plugin transaction", func() error {
		got = ctx.PluginManager().RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
		return nil
	})
	t.Logf("slot said: %q", got)
	if !strings.Contains(got, "ok=true") {
		t.Fatalf("transaction did not commit: %q", got)
	}
	if nestedHookTagNames(t, ctx)["self-hook-ran"] {
		t.Errorf("a plugin's hook ran for a write made while that plugin was running")
	}
	var fresh models.Note
	if err := ctx.db.First(&fresh, note.ID).Error; err != nil {
		t.Fatalf("reload note: %v", err)
	}
	if fresh.Name != "renamed" {
		t.Errorf("note name = %q, want renamed", fresh.Name)
	}
}
