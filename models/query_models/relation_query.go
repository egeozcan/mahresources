package query_models

type GroupRelationshipQuery struct {
	Id                  uint
	FromGroupId         uint
	ToGroupId           uint
	GroupRelationTypeId uint
	Name                string
	Description         string
}

type RelationshipTypeQuery struct {
	Name        string
	Description string
	// Filters the from-category from group category - makes things easier in FE
	ForFromGroup uint
	// Filters the to-category from group category
	ForToGroup   uint
	FromCategory uint
	ToCategory   uint
}

type RelationshipTypeEditorQuery struct {
	Id           uint
	Name         string
	Description  string
	FromCategory uint
	ToCategory   uint
	ReverseName  string
}

// RelationEditOptions carries the omitted-field decisions of an edit to the writer,
// which applies them to the row it reads under its own lock.
type RelationEditOptions struct {
	// KeepDescription leaves the stored description as it is instead of writing
	// the query's (empty) one: the request did not send a Description.
	KeepDescription bool
	// ClearName (relations only) sets the name to "" when the query's Name is
	// empty: an HTML form posted an empty Name. Without it an empty Name keeps
	// the stored one.
	ClearName bool
}
