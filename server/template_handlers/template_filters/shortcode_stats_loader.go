package template_filters

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	"gorm.io/gorm"

	"mahresources/application_context"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/shortcodes"
)

// GroupStatsLoaderContext is what [stats] and [conditional stat=] need from
// the application: visibility pre-check, statistics query, timeout, and logger.
type GroupStatsLoaderContext interface {
	IsGroupVisibleForStats(groupID uint) (bool, error)
	GetGroupStatistics(ctx context.Context, groupID uint) (*contracts.GroupStatistics, error)
	MRQLQueryTimeout() time.Duration
	Logger() *application_context.Logger
}

type groupStatsCall struct {
	done  chan struct{}
	stats *shortcodes.GroupStats
	err   error
}

func contractToShortcodeGroupStats(s *contracts.GroupStatistics) *shortcodes.GroupStats {
	if s == nil {
		return nil
	}
	return &shortcodes.GroupStats{
		OwnResourcesCount:     s.OwnResourcesCount,
		OwnResourcesSize:      s.OwnResourcesSize,
		OwnSubgroupsCount:     s.OwnSubgroupsCount,
		OwnNotesCount:         s.OwnNotesCount,
		TreeResourcesCount:    s.TreeResourcesCount,
		TreeResourcesSize:     s.TreeResourcesSize,
		TreeSubgroupsCount:    s.TreeSubgroupsCount,
		TreeMaxDepth:          s.TreeMaxDepth,
		TreeNotesCount:        s.TreeNotesCount,
		RelatedResourcesCount: s.RelatedResourcesCount,
		RelatedNotesCount:     s.RelatedNotesCount,
		RelatedGroupsCount:    s.RelatedGroupsCount,
		RelationsCount:        s.RelationsCount,
		TagsCount:             s.TagsCount,
	}
}

// BuildGroupStatsLoader returns a per-page cached GroupStatsLoader for [stats]
// and [conditional stat=], or nil when appCtx is missing.
//
// Preloaded entries (such as the group detail page's already-computed
// groupStats) are served immediately from memory with zero SQL statements and
// zero query budget spent. Uncached lookups check IsGroupVisibleForStats before
// charging one unit of the page query budget, coalesce concurrent identical
// lookups via singleflight, and never cache errors or missing records.
func BuildGroupStatsLoader(appCtx GroupStatsLoaderContext, preloaded ...*contracts.GroupStatistics) shortcodes.GroupStatsLoader {
	if appCtx == nil {
		return nil
	}
	if v := reflect.ValueOf(appCtx); v.Kind() == reflect.Ptr && v.IsNil() {
		return nil
	}

	var mu sync.Mutex
	calls := make(map[uint]*groupStatsCall, len(preloaded))
	for _, p := range preloaded {
		if p != nil && p.GroupID > 0 {
			done := make(chan struct{})
			close(done)
			calls[p.GroupID] = &groupStatsCall{
				done:  done,
				stats: contractToShortcodeGroupStats(p),
			}
		}
	}

	return func(reqCtx context.Context, groupID uint) (*shortcodes.GroupStats, error) {
		visible, visErr := appCtx.IsGroupVisibleForStats(groupID)
		if visErr != nil {
			if errors.Is(visErr, contracts.ErrGroupStatsUnavailable) {
				return nil, shortcodes.ErrStatsUnavailable
			}
			return nil, visErr
		}
		if !visible {
			return nil, nil
		}

		mu.Lock()
		if c, ok := calls[groupID]; ok {
			mu.Unlock()
			select {
			case <-c.done:
				return c.stats, c.err
			case <-reqCtx.Done():
				return nil, reqCtx.Err()
			}
		}
		c := &groupStatsCall{done: make(chan struct{})}
		calls[groupID] = c
		mu.Unlock()

		c.stats, c.err = lookupGroupStats(reqCtx, appCtx, groupID)
		if c.err != nil || c.stats == nil {
			mu.Lock()
			delete(calls, groupID)
			mu.Unlock()
		}
		close(c.done)
		return c.stats, c.err
	}
}

func lookupGroupStats(reqCtx context.Context, appCtx GroupStatsLoaderContext, groupID uint) (*shortcodes.GroupStats, error) {
	if err := chargeLookupStatementWith(reqCtx, appCtx, shortcodes.ErrStatsBudget); err != nil {
		return nil, err
	}
	bounded, cancel := context.WithTimeout(reqCtx, appCtx.MRQLQueryTimeout())
	defer cancel()

	stats, err := appCtx.GetGroupStatistics(bounded, groupID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if errors.Is(err, contracts.ErrGroupStatsUnavailable) {
			return nil, shortcodes.ErrStatsUnavailable
		}
		if bounded.Err() != nil {
			err = fmt.Errorf("%w: %v", bounded.Err(), err)
		}
		if logger := appCtx.Logger(); logger != nil {
			logger.Warning(models.LogActionSystem, "shortcode", nil, "",
				fmt.Sprintf("[stats] lookup for group %d failed: %v", groupID, err),
				map[string]interface{}{"groupId": groupID})
		}
		return nil, err
	}
	return contractToShortcodeGroupStats(stats), nil
}
