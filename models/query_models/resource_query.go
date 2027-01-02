package query_models

type ResourceQueryBase struct {
	Name               string
	Description        string
	OwnerId            uint
	Groups             []uint
	Tags               []uint
	Notes              []uint
	Meta               string
	ContentCategory    string
	Category           string
	ResourceCategoryId uint
	OriginalName       string
	OriginalLocation   string
	Width              uint
	Height             uint
	SeriesSlug         string
	SeriesId           uint
}

type ResourceCreator struct {
	ResourceQueryBase
	PathName string // BH-023: optional alt-fs key; empty = default filesystem
}

type ResourceFromLocalCreator struct {
	ResourceQueryBase
	LocalPath string
	PathName  string // BH-023: optional alt-fs key; empty = default filesystem
}

type ResourceFromRemoteCreator struct {
	ResourceQueryBase
	URL               string
	FileName          string
	GroupCategoryName string
	GroupName         string
	GroupMeta         string
	PathName          string // BH-023: optional alt-fs key; empty = default filesystem
	// Headers are extra request headers this one download sends, on top of the
	// deployment's User-Agent. They exist because a media endpoint may want a
	// Referer or a Cookie that no deployment-wide setting could carry.
	//
	// JSON only (`schema:"-"`): gorilla/schema decodes no map field, so a form
	// post cannot set one, and pretending otherwise would half-support the
	// create-resource form. They are persisted verbatim on the download
	// history row -- which is what makes a retry replay them -- so a Cookie
	// put here is stored in the database; the payload is never rendered to a
	// page.
	//
	// They are sent only to the submitted URL's own host. See hostfetch.
	Headers map[string]string `schema:"-"`
}

type ResourceEditor struct {
	ResourceQueryBase
	ID uint
	// PatchFields is non-nil only for partial plugin writes. Keys absent from
	// this set are preserved from EditResource's post-lock Resource snapshot.
	// HTTP/full-update callers leave it nil and retain replace-all semantics.
	PatchFields map[string]bool `json:"-" schema:"-"`
	// KeepResourceCategory is set by the HTTP handler when a full update did
	// not send ResourceCategoryId: the resource keeps the category it has when
	// EditResource locks it, whatever ResourceCategoryId holds (the handler
	// copies a preliminary read's value there for the before-hook).
	KeepResourceCategory bool `json:"-" schema:"-"`
}

type ResourceSearchQuery struct {
	Name string
	// NamePrefix keeps only rows whose name starts with it (exact case,
	// byte/codepoint order), backed by a B-tree prefix index on both SQLite
	// and Postgres. Powers clickable path segments on path-like resource names.
	NamePrefix string `openapi_desc:"Filter to resources whose name starts with this exact-case prefix (byte/codepoint order, backed by the name prefix index). SQL wildcards (% and _) are matched literally. Indexed prefix-range seeks require UTF-8 encoding on both SQLite and PostgreSQL (UTF-16 SQLite databases and non-UTF-8 PostgreSQL encodings such as LATIN1, WIN1252, or SQL_ASCII fall back to exact non-indexed substring matching; UTF-8 is recommended for large libraries)."`
	// ExactName keeps only rows whose whole name equals it, case-insensitively,
	// as MRQL compares names. The list-page MRQL bar resolves a quoted name to
	// its entity through it.
	ExactName          string
	Description        string
	ContentType        string
	ContentTypes       []string
	OwnerId            uint
	ResourceCategoryId uint
	// SeriesId restricts results to one series. It lives on ResourceQueryBase
	// (the create/edit shape) too, and its absence here meant the schema decoder
	// silently dropped ?seriesId= on every list request.
	SeriesId         uint
	Groups           []uint
	Tags             []uint
	Notes            []uint
	Ids              []uint
	CreatedBefore    string
	CreatedAfter     string
	UpdatedBefore    string
	UpdatedAfter     string
	MetaQuery        []ColumnMeta
	SortBy           []string
	MaxResults       uint
	OriginalName     string
	OriginalLocation string
	Hash             string
	ShowWithoutOwner bool
	ShowWithSimilar  bool
	MinWidth         uint
	MinHeight        uint
	MaxWidth         uint
	MaxHeight        uint
	// BH-037: filter resources whose perceptual DHash is zero — these are
	// usually BH-018 solid-colour images that pollute similarity matches.
	// The admin-overview drill-down links here.
	ShowDhashZero bool
	// Untagged restricts results to resources with zero rows in resource_tags.
	// Powers the lightbox "Tag untagged" launcher.
	Untagged bool
	// IncludeSubgroups widens the OwnerId filter to the whole group subtree
	// (owner and all descendant subgroups, recursively). No-op when OwnerId is 0.
	IncludeSubgroups bool
	// MRQL is an optional MRQL filter expression (package 5 list-page bar). It is
	// parsed with mrql.ParseFilter (WHERE-clause grammar only, type = "resource"
	// implied) and composed as an id-membership predicate. Empty = no MRQL filter.
	MRQL string

	// TimelineBucket ("created" or "updated"), TimelineBucketStart and
	// TimelineBucketEnd (instants, end exclusive) name one timeline bar, so the
	// list a bar drills down to holds exactly the rows the bar counts.
	TimelineBucket      string
	TimelineBucketStart string
	TimelineBucketEnd   string

	// CalendarDate (created, updated, meta.<key>) and CalendarDay
	// (YYYY-MM-DD) name one day of the calendar view, so the list a day links to
	// holds exactly the rows the day counts. CalendarDate alone narrows nothing.
	CalendarDate string
	CalendarDay  string

	// HasSchemaConflict restricts results to resources currently recorded in schema_conflicts.
	HasSchemaConflict bool
}

type ResourceThumbnailQuery struct {
	ID     uint
	Width  uint
	Height uint
	// Fallback "none" asks for a 404 instead of the generic placeholder redirect
	// when the resource has no preview, so a caller's <img> onerror can draw its
	// own placeholder.
	Fallback string
}

// ResourceDisplayQuery selects the file GET /v1/resource/display converts.
type ResourceDisplayQuery struct {
	ID uint
	// V is the hash the caller expects the file to have. It only decides whether
	// the response may be cached for good.
	V string
	// VersionId converts that version's file instead of the current one.
	VersionId uint
}

type RotateResourceQuery struct {
	ID      uint
	Degrees int
}

type CropResourceQuery struct {
	ID      uint
	X       int
	Y       int
	Width   int
	Height  int
	Comment string
	// AsNewResource saves the crop as a separate resource and leaves the source
	// untouched. Omitted (false) keeps the historical behaviour: the crop becomes
	// a new version of the source.
	AsNewResource bool
}

// SaveVideoFrameQuery describes the multipart fields of POST
// /v1/resources/frame beside the frame image itself. Time is the frame's
// position in a video, in seconds; FrameIndex is its 1-based position in an
// animated image. Exactly one of them applies, by the source's content type.
type SaveVideoFrameQuery struct {
	ID uint `json:"id" openapi:"required"`
	// Time is required for a video and ignored for an animated image.
	Time float64 `json:"time"`
	// FrameIndex (1 to 100000) is required for an animated GIF, WebP, AVIF or APNG and rejected for a video.
	// It only names the saved resource; the server does not check it against the animation.
	FrameIndex int `json:"frameIndex"`
	// VersionId captures from one of the resource's historical versions instead of its current file.
	VersionId uint   `json:"versionId"`
	Comment   string `json:"comment"`
}

// FrameSource says where a saved frame sits in its source: a time for a video, a 1-based frame
// index for an animated image, optionally in one of the resource's versions.
type FrameSource struct {
	TimeSeconds float64
	HasTime     bool
	// TimeInvalid is a `time` that was sent but is not a number. Only a video reads it, so only a video refuses it.
	TimeInvalid   bool
	FrameIndex    int
	HasFrameIndex bool
	VersionID     uint
}

type TrimVideoQuery struct {
	ID      uint
	Start   string
	End     string
	Comment string
}
