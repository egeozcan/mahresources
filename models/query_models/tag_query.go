package query_models

type TagCreator struct {
	Name        string
	Description string
	ID          uint
}

type TagQuery struct {
	Name string
	// ExactName keeps only rows whose whole name equals it, case-insensitively,
	// as MRQL compares names. The list-page MRQL bar resolves a quoted name to
	// its entity through it.
	ExactName     string
	Description   string
	CreatedBefore string
	CreatedAfter  string
	UpdatedBefore string
	UpdatedAfter  string
	SortBy        []string
}
