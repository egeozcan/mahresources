package application_context

import "mahresources/contracts"

// Compile-time interface compliance checks for MahresourcesContext.
// These ensure the context implements all required interfaces.
var (
	_ contracts.EntityPickerReader = (*MahresourcesContext)(nil)

	// Existing interfaces
	_ contracts.ResourceMetaReader      = (*MahresourcesContext)(nil)
	_ contracts.ResourceThumbnailLoader = (*MahresourcesContext)(nil)
	_ contracts.GroupMetaReader         = (*MahresourcesContext)(nil)
	_ contracts.NoteMetaReader          = (*MahresourcesContext)(nil)
	_ contracts.NoteTypeReader          = (*MahresourcesContext)(nil)

	// Template Partial interfaces
	_ contracts.TemplatePartialReader  = (*MahresourcesContext)(nil)
	_ contracts.TemplatePartialWriter  = (*MahresourcesContext)(nil)
	_ contracts.TemplatePartialDeleter = (*MahresourcesContext)(nil)

	// Template Revisions
	_ contracts.TemplateRevisionReader = (*MahresourcesContext)(nil)
	_ contracts.TemplateRevisionWriter = (*MahresourcesContext)(nil)

	// Download history (the durable record behind /downloads)
	_ contracts.DownloadHistoryReader   = (*MahresourcesContext)(nil)
	_ contracts.DownloadHistoryWriter   = (*MahresourcesContext)(nil)
	_ contracts.ResourceReductionReader = (*MahresourcesContext)(nil)
	_ contracts.ResourceReductionWriter = (*MahresourcesContext)(nil)

	// Granular Resource interfaces
	_ contracts.ResourceCreator         = (*MahresourcesContext)(nil)
	_ contracts.ResourceEditor          = (*MahresourcesContext)(nil)
	_ contracts.BulkResourceTagEditor   = (*MahresourcesContext)(nil)
	_ contracts.BulkResourceGroupEditor = (*MahresourcesContext)(nil)
	_ contracts.BulkResourceMetaEditor  = (*MahresourcesContext)(nil)
	_ contracts.BulkResourceDeleter     = (*MahresourcesContext)(nil)
	_ contracts.ResourceMerger          = (*MahresourcesContext)(nil)
	_ contracts.ResourceMediaProcessor  = (*MahresourcesContext)(nil)
	_ contracts.ResourceWriter          = (*MahresourcesContext)(nil) // composite
	_ contracts.MassResourceEditor      = (*MahresourcesContext)(nil)
	_ contracts.MassNoteEditor          = (*MahresourcesContext)(nil)
	_ contracts.MassGroupEditor         = (*MahresourcesContext)(nil)

	// Granular Group interfaces
	_ contracts.GroupCreator        = (*MahresourcesContext)(nil)
	_ contracts.GroupUpdater        = (*MahresourcesContext)(nil)
	_ contracts.BulkGroupTagEditor  = (*MahresourcesContext)(nil)
	_ contracts.BulkGroupMetaEditor = (*MahresourcesContext)(nil)
	_ contracts.GroupMerger         = (*MahresourcesContext)(nil)
	_ contracts.GroupDuplicator     = (*MahresourcesContext)(nil)
	_ contracts.GroupCRUD           = (*MahresourcesContext)(nil)
	_ contracts.GroupWriter         = (*MahresourcesContext)(nil) // composite
)

var _ contracts.VersionThumbnailLoader = (*MahresourcesContext)(nil)
var _ contracts.ResourceDisplayConverter = (*MahresourcesContext)(nil)
var _ contracts.SchemaConflictReader = (*MahresourcesContext)(nil)
var _ contracts.SchemaConflictChecker = (*MahresourcesContext)(nil)
var _ contracts.GroupStatsReader = (*MahresourcesContext)(nil)
