package template_filters

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/application_context"
	"mahresources/contracts"
	"mahresources/shortcodes"
)

type fakeStatsContext struct {
	*application_context.MahresourcesContext
	visibleFn func(uint) (bool, error)
	statsFn   func(context.Context, uint) (*contracts.GroupStatistics, error)
	calls     atomic.Int64
}

func (f *fakeStatsContext) IsGroupVisibleForStats(id uint) (bool, error) {
	if f.visibleFn != nil {
		return f.visibleFn(id)
	}
	return id > 0, nil
}

func (f *fakeStatsContext) GetGroupStatistics(ctx context.Context, id uint) (*contracts.GroupStatistics, error) {
	f.calls.Add(1)
	if f.statsFn != nil {
		return f.statsFn(ctx, id)
	}
	return &contracts.GroupStatistics{GroupID: id, OwnResourcesCount: 7, TreeResourcesCount: 19, TreeResourcesSize: 2048}, nil
}

func (f *fakeStatsContext) MRQLQueryTimeout() time.Duration { return 5 * time.Second }

func TestBuildGroupStatsLoader_CachePreloadedAndBudget(t *testing.T) {
	appCtx, _ := setupExecutorTestContext(t)
	f := &fakeStatsContext{MahresourcesContext: appCtx}

	// 1. Preloaded stats hit memory with 0 DB calls and 0 budget spent.
	preloaded := &contracts.GroupStatistics{GroupID: 10, OwnResourcesCount: 4, TreeResourcesCount: 12}
	loader := BuildGroupStatsLoader(f, preloaded)
	reqCtx := shortcodes.WithGroupStatsLoader(shortcodes.WithQueryBudget(context.Background(), 1), loader)

	got := shortcodes.Process(reqCtx, `[stats metric="own_resources"]/[stats metric="tree_resources"]`, shortcodes.MetaShortcodeContext{EntityType: "group", EntityID: 10}, nil, nil)
	assert.Equal(t, "4/12", got)
	assert.Equal(t, int64(0), f.calls.Load())

	// 2. Uncached group hits DB once and caches across [stats] and [conditional stat=].
	got = shortcodes.Process(reqCtx, `[conditional stat="tree_resources" gt="10"][stats metric="own_resources"]-[stats metric="tree_resource_size" format="filesize"][/conditional]`, shortcodes.MetaShortcodeContext{EntityType: "group", EntityID: 20}, nil, nil)
	assert.Equal(t, "7-2.0 KB", got)
	assert.Equal(t, int64(1), f.calls.Load())

	// 3. Budget of 1 is now exhausted for a third uncached group, wrapping ErrStatsBudget.
	_, err := loader(reqCtx, 30)
	require.ErrorIs(t, err, shortcodes.ErrStatsBudget)
	assert.Equal(t, int64(1), f.calls.Load())
}

func TestBuildGroupStatsLoader_VisibilityAndErrorMapping(t *testing.T) {
	// Invisible group spends 0 budget and 0 DB calls.
	appCtx, _ := setupExecutorTestContext(t)
	f := &fakeStatsContext{
		MahresourcesContext: appCtx,
		visibleFn: func(id uint) (bool, error) {
			switch id {
			case 1:
				return false, nil
			case 2:
				return false, contracts.ErrGroupStatsUnavailable
			case 3:
				return false, errors.New("scope resolution failed")
			default:
				return true, nil
			}
		},
		statsFn: func(context.Context, uint) (*contracts.GroupStatistics, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}

	loader := BuildGroupStatsLoader(f)
	reqCtx := shortcodes.WithQueryBudget(context.Background(), 1)

	stats, err := loader(reqCtx, 1)
	assert.NoError(t, err)
	assert.Nil(t, stats)
	assert.Equal(t, int64(0), f.calls.Load())

	_, err = loader(reqCtx, 2)
	assert.ErrorIs(t, err, shortcodes.ErrStatsUnavailable)
	assert.Equal(t, int64(0), f.calls.Load())

	_, err = loader(reqCtx, 3)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "scope resolution failed")
	assert.Equal(t, int64(0), f.calls.Load())

	// Budget still has its 1 unit left for a visible group returning ErrRecordNotFound -> (nil, nil).
	stats, err = loader(reqCtx, 4)
	assert.NoError(t, err)
	assert.Nil(t, stats)
	assert.Equal(t, int64(1), f.calls.Load())
}
