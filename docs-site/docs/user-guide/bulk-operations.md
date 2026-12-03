---
sidebar_position: 6
---

# Bulk Operations

Bulk operations let you modify multiple resources, notes, or groups at once: add/remove tags, update metadata, assign groups, or delete.

## Selecting Items

![Bulk selection toolbar with tag and group operations](/img/bulk-selection.png)

Click the checkbox next to any item in a list view to select it.

| Action | Method |
|--------|--------|
| Toggle selection | Click checkbox, or press Space or Enter |
| Range select | Shift+Click or Right-click |
| Select text range then toggle | Select text with mouse, press Space |

### Range Selection

Select multiple consecutive items:

1. Click the first item's checkbox
2. Hold Shift and click the last item's checkbox
3. All items between are selected

Alternatively, right-click any item to select from the last-clicked item to the right-clicked item.

### Select All

Click the **Select All** button above the list to select all visible items on the current page.

### Deselect All

Click **Deselect All** or clear individual checkboxes to deselect items.

## The Bulk Editor

When you select one or more items, the bulk editor appears inline above the list. It shows all available operations simultaneously (Add Tag, Remove Tag, Add Metadata, etc.) along with Deselect and Select All buttons.

### Available Operations by Entity Type

| Operation | Resources | Notes | Groups | Tags |
|-----------|:---------:|:-----:|:------:|:----:|
| Add Tags | Yes | Yes | Yes | - |
| Remove Tags | Yes | Yes | Yes | - |
| Replace Tags | Card editor + API | - | - | - |
| Add Metadata | Yes | Yes | Yes | - |
| Add Groups | Yes | Yes | - | - |
| Update Dimensions | Yes | - | - | - |
| Compare | Yes (2, or 3 to 6 images) | - | Yes (2 only) | - |
| Merge | Detail page or compare view | - | Detail page only | Yes |
| Find duplicates | Yes | - | Yes | - |
| Export | - | - | Yes | - |
| Plugin actions | Yes | Yes | Yes | - |
| Delete | Yes | Yes | Yes | Yes |

**Export** sends the selected group IDs to `/admin/export`, where the export is configured and run; see [Export & Import](../features/export-import.md).

**Find duplicates** hands the selection to a named Resource Reduction that groups repeated Resources into Clusters for review before anything is deleted. Selected Groups contribute their contents and their descendants rather than themselves. **Find duplicates now** starts the search at once; see [Resource Reduction](../features/resource-reduction.md).

**Plugin actions** appear in the bulk editor for every enabled plugin action declared for that entity type; see [Plugin Actions](../features/plugin-actions.md).

## Adding Tags

1. Select items in the list
2. In the **Add Tag** form in the bulk editor, search for tags using autocomplete
3. Click **Add**

Tags are added immediately. Existing tags on items are preserved. If a tag does not exist yet, type the name and click **+** to create it.

## Removing Tags

1. Select items in the list
2. In the **Remove Tag** form, search for and select tags to remove
3. Click **Remove**

Only the specified Tags are removed. Other Tags remain.

## Replacing Tags

Replace all tags on a resource with a new set. In the UI, click **Edit Tags** on a resource card to open the inline tag editor, adjust the tag set, and submit -- this replaces the card's tags via `POST /v1/resources/replaceTags`. The same endpoint is callable directly. Replace Tags is not exposed in the multi-select bulk editor.

```bash
curl -X POST http://localhost:8181/v1/resources/replaceTags \
  -F "ID=1" -F "ID=2" \
  -F "EditedId=10" -F "EditedId=20"
```

All existing tags on the specified resources are removed and replaced with the given set.

## Adding Metadata

1. Select items in the list
2. In the **Add Metadata** form, enter a key and value
3. Add more key-value pairs if needed
4. Click **Add**

New keys are added to items. Existing keys are overwritten with the new value. Other metadata keys are preserved.

## Adding to Groups

1. Select resources or notes in the list
2. In the **Add Groups** form, search for and select target groups
3. Click **Add**

Resources and notes are added as **related** to the selected groups (not owned). This operation is available for resources and notes.

## Updating Dimensions

Select image resources and click **Update Dimensions** to re-read each file and update stored width/height values.

## Comparing Resources

Compare two resources of any type, or three to six images:

1. Select 2 to 6 resources. With three or more selected, every one must be an image (SVG does not count).
2. The **Compare** button becomes enabled. It is always visible; when the selection does not fit, it stays disabled and a hint says why, for example `Select at least 2 items.`, `Select at most 6 items.` or `Only images can be compared more than two at a time.`
3. Click **Compare**
4. A comparison view opens, with the resources in the order you selected them. When images are compared, the first one you selected is the Base image.

For two resources, the comparison view shows metadata differences between them: size delta, whether they share the same hash, content type match, and dimension differences. Three to six images get a metadata table with one column per image instead, where a row whose values are not all the same is marked **Differs**.

For image resources, six visual comparison modes are available: Side-by-Side, Toggle, Fade, Wipe, Onion and Diff (see [Image Comparison](../features/versioning.md#image-comparison)). For text-based resources, a unified or split diff view highlights line-level changes. Cross-resource version comparison is also supported.

Three to six images open the same page with one row per image instead of two sides, and no Merge panel. See [Comparing More Than Two Images](../features/versioning.md#comparing-more-than-two-images).

When two resources are compared, a collapsed **Merge** panel is always present at the bottom of the compare view. Its controls are enabled only when the two resources are different (not two versions of the same resource) and both are at their current version; otherwise they are disabled and the panel states the reason. When it is available, select which resource wins, optionally keep the loser as an older version of the winner, then confirm. This is equivalent to the merge operation available on resource detail pages.

## Comparing Groups

Compare two groups side-by-side:

1. Select exactly 2 groups
2. Click **Compare**, which becomes enabled at exactly two selections
3. The group comparison page opens

The page reports same or different for the core fields (name, category, owner, URL, created and updated timestamps), and shows inline text diffs for the description and Meta JSON. Tags, owned groups, notes and resources, related groups, notes and resources, and forward and reverse relations are each split into left-only, shared and right-only lists; each section heading shows the number of items compared. A summary strip at the top reports how many sections differ and how many core fields differ.

Either side can be re-picked on the page itself: each has its own group picker, so you can walk through a set of groups without going back to the list.

## Bulk Deletion

Delete multiple items at once:

1. Select items to delete
2. Click **Delete Selected** in the bulk editor
3. Confirm the deletion in the popup

:::warning

Bulk deletion removes database records. For Resources, files are backed up to the `/deleted/` directory before removal. Files are only physically deleted if no other Resources or versions reference the same hash.

:::

## Merging Resources

Merge two resources from either of two places:

**From the similar resources section** on a resource detail page:

1. The similar resources section shows visually similar images
2. Click **Merge Others To This**
3. Confirm the merge

**From the compare view**, reached by bulk-selecting exactly 2 resources and clicking **Compare** (see [Comparing Resources](#comparing-resources)):

1. Open the **Merge** panel at the bottom of the compare view; its controls are enabled when both resources are at their current version
2. Select which resource wins, optionally keep the loser as an older version of the winner
3. Confirm the merge

Both paths post to `/v1/resources/merge`.

The merge operation:
- Keeps the winner resource
- Transfers metadata from merged resources
- Deletes the merged (loser) resources

## Merging Tags

Combine duplicate tags into one:

1. Select tags in the tag list
2. Use the merge operation
3. Select the winner tag

All entity associations from the loser tags transfer to the winner. The loser tags are deleted.

## Merging Groups

Combine multiple groups into one:

1. Navigate to the "winner" group
2. In the sidebar, use the merge autocomplete
3. Select groups to merge
4. Click **Merge**

The merge operation:
- Moves all owned content to the winner
- Updates relations to point to the winner
- Deletes the merged groups

## Limitations

- Operations apply only to items on the current page. For large sets, work in batches.
- Bulk operations cannot be undone. Restore from backups if needed.
- Partial failures are possible: some items may already be modified if an operation fails midway. Check results and retry.
- Deleting many resources may be slow because files must be removed from disk.

## Keyboard Shortcuts Summary

| Shortcut | Action |
|----------|--------|
| Click checkbox | Toggle single selection |
| Shift + Click | Select range |
| Right-click | Select range (alternative) |
| Space or Enter | Toggle the focused item |
| Space (with text selected) | Toggle selected checkboxes |
