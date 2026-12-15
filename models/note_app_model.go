package models

import (
	"crypto/rand"
	"encoding/base32"
	"strings"
	"time"

	"gorm.io/gorm"

	"mahresources/models/types"
)

// The tables behind note apps (docs/plans/2026-12-14-note-apps.md). Grants, the
// published code and the entry origin rows are kept out of the app block's own
// content on purpose: the generic block routes write content and state, and a
// token that can edit HTML must never be able to touch what is exposed.
//
// Every table here is outside the saved-SQL allow-list (saved_sql_tables.go).
//
// Foreign keys are declared as documentation and as a second line of defence on
// SQLite. Postgres migrates with DisableForeignKeyConstraintWhenMigrating, so
// cleanup is explicit Go code in the delete transactions, never a cascade.

// Grant states. A grant is created pending; only a human enables it.
const (
	NoteAppGrantPending  = "pending"
	NoteAppGrantEnabled  = "enabled"
	NoteAppGrantDisabled = "disabled"
)

// Grant kinds.
const (
	NoteAppGrantKindCollection = "collection"
	NoteAppGrantKindQuery      = "query"
)

// Entry sources: a visitor through a share link, or the owner's live preview.
const (
	AppEntrySourceVisitor = "visitor"
	AppEntrySourcePreview = "preview"
)

// NoteAppGrant is one named permission of an app block. (BlockID, Name) is
// unique (EnsureNoteAppIndexes). Version goes up on every saved config or
// label change, so an approval is pinned to the exact row it was shown.
type NoteAppGrant struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	// UpdatedAt is also the write-first lock of the reserve transaction.
	UpdatedAt time.Time  `json:"updatedAt"`
	BlockID   uint       `gorm:"not null;index" json:"blockId"`
	Block     *NoteBlock `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Name      string     `gorm:"size:40;not null" json:"name"`
	Kind      string     `gorm:"size:16;not null" json:"kind"`
	Label     string     `gorm:"size:200;not null;default:''" json:"label"`
	Config    types.JSON `gorm:"not null;default:'{}'" json:"config"`
	State     string     `gorm:"size:16;not null;default:'pending'" json:"state"`
	Version   uint       `gorm:"not null;default:1" json:"version"`

	// Set at approval. A grant serves visitors only while ApprovedContentHash
	// equals the published hash. ApprovedByUserID is NULL for an approval made
	// with auth off, so it never matches a sharer once auth is on.
	ApprovedContentHash string     `gorm:"size:64;not null;default:''" json:"approvedContentHash"`
	ApprovedLabel       string     `gorm:"size:200;not null;default:''" json:"approvedLabel"`
	ApprovedByUserID    *uint      `json:"approvedByUserId,omitempty"`
	ApprovedAt          *time.Time `json:"approvedAt,omitempty"`
}

func (NoteAppGrant) TableName() string { return "note_app_grants" }

// NoteAppPublished is the code visitors run: the draft as it was when a person
// approved it.
type NoteAppPublished struct {
	BlockID           uint       `gorm:"primaryKey;autoIncrement:false" json:"blockId"`
	Block             *NoteBlock `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	ContentHash       string     `gorm:"size:64;not null" json:"contentHash"`
	Content           types.JSON `gorm:"not null" json:"content"`
	PublishedByUserID *uint      `json:"publishedByUserId,omitempty"`
	PublishedAt       time.Time  `json:"publishedAt"`
}

func (NoteAppPublished) TableName() string { return "note_app_published" }

// NoteAppControl holds the pause flag. It is a table of its own so the generic
// block routes cannot clear it. No row means not paused.
type NoteAppControl struct {
	BlockID        uint       `gorm:"primaryKey;autoIncrement:false" json:"blockId"`
	Block          *NoteBlock `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Paused         bool       `gorm:"not null;default:false" json:"paused"`
	PausedByUserID *uint      `json:"pausedByUserId,omitempty"`
	PausedAt       *time.Time `json:"pausedAt,omitempty"`
}

func (NoteAppControl) TableName() string { return "note_app_controls" }

// NoteAppHealth is what visitors' browsers reported about a block: counters
// and the last distinct error tuples, no free text and no visitor identifiers.
type NoteAppHealth struct {
	BlockID         uint       `gorm:"primaryKey;autoIncrement:false" json:"blockId"`
	Block           *NoteBlock `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	Counters        types.JSON `gorm:"not null;default:'{}'" json:"counters"`
	RecentErrors    types.JSON `gorm:"not null;default:'[]'" json:"recentErrors"`
	WindowStartedAt time.Time  `json:"windowStartedAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

func (NoteAppHealth) TableName() string { return "note_app_health" }

// NoteAppCheck is the owner's draft preview's accessibility result for one
// version of the code. (BlockID, ContentHash) is unique.
type NoteAppCheck struct {
	ID          uint       `gorm:"primarykey" json:"id"`
	BlockID     uint       `gorm:"not null;uniqueIndex:idx_note_app_checks_block_hash,priority:1" json:"blockId"`
	Block       *NoteBlock `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	ContentHash string     `gorm:"size:64;not null;uniqueIndex:idx_note_app_checks_block_hash,priority:2" json:"contentHash"`
	Findings    types.JSON `gorm:"not null;default:'[]'" json:"findings"`
	CheckedAt   time.Time  `json:"checkedAt"`
}

func (NoteAppCheck) TableName() string { return "note_app_checks" }

// AppEntry records which grant created a note. NoteID is NULL while the row is
// a reservation (created by the reserve step, younger than 5 minutes it counts
// toward maxEntries). (GrantID, NoteID) is unique, so a note belongs to a grant
// once; the NULLs of concurrent reservations do not collide.
//
// PublicID is the entry's opaque id for visitors: 128 random bits as a
// 26-character lowercase base32 string.
type AppEntry struct {
	ID          uint          `gorm:"primarykey" json:"id"`
	CreatedAt   time.Time     `json:"createdAt"`
	UpdatedAt   time.Time     `json:"updatedAt"`
	GrantID     uint          `gorm:"not null;uniqueIndex:idx_app_entries_grant_note,priority:1" json:"grantId"`
	Grant       *NoteAppGrant `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	NoteID      *uint         `gorm:"index:idx_app_entries_note_id;uniqueIndex:idx_app_entries_grant_note,priority:2" json:"noteId,omitempty"`
	Note        *Note         `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"-"`
	PublicID    string        `gorm:"size:26;not null;uniqueIndex:idx_app_entries_public_id" json:"publicId"`
	VisitorHash string        `gorm:"size:64;not null;default:'';index:idx_app_entries_visitor_hash" json:"-"`
	Source      string        `gorm:"size:16;not null;default:'visitor'" json:"source"`
}

func (AppEntry) TableName() string { return "app_entries" }

var appEntryIDEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewAppEntryPublicID returns a fresh entry id: 128 bits from crypto/rand as 26
// lowercase base32 characters.
func NewAppEntryPublicID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return strings.ToLower(appEntryIDEncoding.EncodeToString(b[:])), nil
}

// IsAppEntryPublicID reports whether s has the shape NewAppEntryPublicID makes.
func IsAppEntryPublicID(s string) bool {
	if len(s) != 26 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z') && !(c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

// NoteAppTables lists the tables of this feature, in creation order.
var NoteAppTables = []string{
	"note_app_grants", "note_app_published", "note_app_controls",
	"note_app_health", "note_app_checks", "app_entries",
}

// EnsureNoteAppIndexes creates the indexes the feature's correctness rests on,
// explicitly and idempotently. GORM's AutoMigrate never adds uniqueness to a
// table that already exists, and the grant rules (a name once per block) and the
// entry rules (a note once per grant, a public id once) are only as strong as
// these indexes. The names match the model tags, so AutoMigrate finds them.
func EnsureNoteAppIndexes(db *gorm.DB) error {
	for _, q := range []string{
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_note_app_grants_block_name ON note_app_grants (block_id, name)",
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_note_app_checks_block_hash ON note_app_checks (block_id, content_hash)",
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_app_entries_grant_note ON app_entries (grant_id, note_id)",
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_app_entries_public_id ON app_entries (public_id)",
		"CREATE INDEX IF NOT EXISTS idx_app_entries_note_id ON app_entries (note_id)",
		"CREATE INDEX IF NOT EXISTS idx_app_entries_visitor_hash ON app_entries (visitor_hash)",
	} {
		if err := db.Exec(q).Error; err != nil {
			return err
		}
	}
	return nil
}
