---
exitCodes: 0 on success; 1 on any error
relatedCmds: categories list, group, groups list
---

# Long

Categories are labels that classify Groups (distinct from ResourceCategory
which labels Resources). A Category has a name, optional description, and
optional presentation fields (CustomDetailTitle, CustomDetailDescription,
CustomCardTitle, CustomCardDescription, CustomHeader, CustomDetailFooter,
CustomSidebar, CustomSummary, CustomPanelSummary, CustomAvatar,
CustomHoverCard, CustomCardFooter, CustomCalendarEntry, CustomDetailBody, CustomSidebarFooter,
CustomOwnEntities, CustomStatistics, CustomRelatedEntities, CustomListHeader, CustomListFooter,
CustomListEmpty, CustomFormGuide, CustomMRQLResult, CustomEntityPickerResult and
CustomCSS). Groups inherit the category's
MetaSchema for structured metadata. SectionConfig controls which sections
render on their detail pages, and its `calendarDate` sets the date the
calendar view of the category's groups goes by.

Use the `category` subcommands to operate on a single Category by ID:
fetch it, create a new one, rename or redescribe it, or delete it. Use
`categories list` to discover categories and `categories timeline` to
view creation activity over time.
