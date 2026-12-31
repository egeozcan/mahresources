package contracts

import (
	"context"
	"errors"
)

// ErrGroupStatsUnavailable reports that the context's principal binding cannot
// safely evaluate group statistics (for example, a scoped principal bound for
// MRQL only without an ORM scope snapshot).
var ErrGroupStatsUnavailable = errors.New("group statistics unavailable for this principal binding")

// GroupStatistics aggregates direct, subtree, and association counts and
// logical storage sizes for a single group as seen by the acting principal.
//
// OwnResourcesSize and TreeResourcesSize sum resources.file_size over current
// owned resources (matching admin storage totals; historical resource_versions
// are excluded and deduplicated storage references are counted per resource
// row). Subtree traversal is cycle-safe up to depth 256.
//
// RelationsCount counts visible directed group_relations edges (outgoing +
// incoming) whose far group and relation type both exist; unlike the Relations
// panel's mirrored-pair row count, it counts each directed edge once.
type GroupStatistics struct {
	GroupID uint `json:"groupId"`

	// Direct (owned immediately by this group)
	OwnResourcesCount int64 `json:"ownResourcesCount"`
	OwnResourcesSize  int64 `json:"ownResourcesSize"`
	OwnSubgroupsCount int64 `json:"ownSubgroupsCount"`
	OwnNotesCount     int64 `json:"ownNotesCount"`

	// Subtree (this group plus all descendant subgroups, cycle-safe)
	TreeResourcesCount int64 `json:"treeResourcesCount"`
	TreeResourcesSize  int64 `json:"treeResourcesSize"`
	TreeSubgroupsCount int64 `json:"treeSubgroupsCount"`
	TreeMaxDepth       int64 `json:"treeMaxDepth"`
	TreeNotesCount     int64 `json:"treeNotesCount"`

	// Associations on this group (confined to visible far entities for scoped principals)
	RelatedResourcesCount int64 `json:"relatedResourcesCount"`
	RelatedNotesCount     int64 `json:"relatedNotesCount"`
	RelatedGroupsCount    int64 `json:"relatedGroupsCount"`
	RelationsCount        int64 `json:"relationsCount"`
	TagsCount             int64 `json:"tagsCount"`
}

// HasAny reports whether the group has any owned, subtree, or associated items.
func (s *GroupStatistics) HasAny() bool {
	if s == nil {
		return false
	}
	return s.TreeResourcesCount > 0 ||
		s.TreeSubgroupsCount > 0 ||
		s.TreeNotesCount > 0 ||
		s.HasAssociations()
}

// HasAssociations reports whether the group has any related entities, typed
// relations, or tags.
func (s *GroupStatistics) HasAssociations() bool {
	if s == nil {
		return false
	}
	return s.RelatedResourcesCount > 0 ||
		s.RelatedNotesCount > 0 ||
		s.RelatedGroupsCount > 0 ||
		s.RelationsCount > 0 ||
		s.TagsCount > 0
}

// GroupStatsReader computes aggregate statistics for a group.
type GroupStatsReader interface {
	GetGroupStatistics(ctx context.Context, groupID uint) (*GroupStatistics, error)
}
