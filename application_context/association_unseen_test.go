package application_context

import (
	"context"
	"testing"

	"gorm.io/gorm"
)

// namedDialect reports a dialect name over no dialector, enough for the
// inline/JSON choice, which reads only the name.
type namedDialect struct {
	gorm.Dialector
	name string
}

func (d namedDialect) Name() string { return d.name }

// The scope callback binds the caller's subtree next to each chunk, inline
// within the inline budget, so a subtree up to the budget shrinks the chunk to
// stay under the bind limit (review round 8). Past the budget the set binds as
// one JSON parameter, so the chunk keeps its size instead of falling to one
// row per statement (#112).
func TestScopedChunkLeavesRoomForTheAllowList(t *testing.T) {
	txFor := func(allowed int) *gorm.DB {
		ids := make([]uint, allowed)
		ctx := context.WithValue(context.Background(), scopeCtxKey{}, &scopeFilter{allowed: ids})
		return &gorm.DB{Config: &gorm.Config{Dialector: namedDialect{name: "sqlite"}}, Statement: &gorm.Statement{Context: ctx}}
	}
	if got := scopedChunk(&gorm.DB{Statement: &gorm.Statement{Context: context.Background()}}); got != linkChunk {
		t.Errorf("unscoped chunk = %d, want %d", got, linkChunk)
	}
	if got := scopedChunk(txFor(10)); got != linkChunk {
		t.Errorf("small subtree chunk = %d, want %d", got, linkChunk)
	}
	if want := min(linkChunk, bindBudget-sqliteInlineIDBudget); scopedChunk(txFor(sqliteInlineIDBudget)) != want {
		t.Errorf("subtree at the inline budget: chunk = %d, want %d", scopedChunk(txFor(sqliteInlineIDBudget)), want)
	}
	for _, n := range []int{sqliteInlineIDBudget + 1, 31_900, 40_000} {
		if got := scopedChunk(txFor(n)); got != linkChunk {
			t.Errorf("%d-id subtree binds one JSON parameter: chunk = %d, want %d", n, got, linkChunk)
		}
	}
}
