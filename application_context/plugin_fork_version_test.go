package application_context

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

const forkPlugin = `plugin = { name = "forker", version = "1.0", description = "forks a version" }
function init()
    mah.inject("page_bottom", function(ctx)
        local res, err = mah.db.fork_resource_version(ctx.rid, ctx.vid)
        if err then return "error:" .. err end
        return "forked:" .. tostring(math.floor(res.id)) .. ":" .. res.name
    end)
end
`

func TestPluginForkResourceVersion(t *testing.T) {
	ctx := newTwoPluginContext(t, map[string]string{"forker": forkPlugin})
	source, err := ctx.AddResource(io.NopCloser(bytes.NewReader([]byte("plugin fork body"))), "p.txt",
		&query_models.ResourceCreator{ResourceQueryBase: query_models.ResourceQueryBase{Name: "Plugin Fork"}})
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	var v1 models.ResourceVersion
	if err := ctx.db.Where("resource_id = ?", source.ID).First(&v1).Error; err != nil {
		t.Fatalf("load v1: %v", err)
	}

	got := ctx.PluginManager().RenderSlot(context.Background(), "page_bottom",
		map[string]any{"rid": float64(source.ID), "vid": float64(v1.ID)}, nil)

	var fork models.Resource
	if err := ctx.db.Where("id <> ?", source.ID).First(&fork).Error; err != nil {
		t.Fatalf("no fork row (slot said %q): %v", got, err)
	}
	if want := fmt.Sprintf("forked:%d:Plugin Fork", fork.ID); got != want {
		t.Errorf("slot = %q, want %q", got, want)
	}
	if fork.Hash != v1.Hash {
		t.Errorf("fork hash = %q, want %q", fork.Hash, v1.Hash)
	}
}
