---
sidebar_position: 4
---

# Organizing with Groups

Groups are the primary organizational structure. They support hierarchical nesting, own other entities, and form typed relationships with each other.

For an overview of Group concepts (ownership vs relationships, deletion behavior, query parameters), see [Concepts: Groups](../concepts/groups.md).

## Creating Groups

### Basic Creation

1. Navigate to **Groups** in the top menu
2. Click the **Add** button
3. Fill in required fields:
   - **Name** - Display name (required)
4. Optionally add:
   - **Category** - The type of group
   - **Description** - Text describing the group. Type `@` to mention and link to resources, notes, other groups, or tags (see [Mentions](../features/mentions.md))
   - **URL** - External link associated with the group
   - **Tags** - Labels for the group itself
   - **Groups** - Related groups
   - **Owner** - Parent group that owns this one
   - **Meta** - Custom metadata
5. Click **Save**

### Creating Sub-Groups

Create groups nested under a parent:

1. Navigate to the parent group's detail page
2. In **Own Entities**, find **Sub-Groups**
3. Click **New**
4. The owner is pre-filled with the parent group
5. Fill in remaining fields and save

## Group Hierarchy

![Hierarchical group tree view](/img/group-tree.png)

Groups form a hierarchical tree through ownership:

```
Project Alpha (Group)
  Documents (Sub-Group)
    Meeting Notes (Note)
    Spec Document (Resource)
  Media (Sub-Group)
    Photos (Sub-Sub-Group)
      photo1.jpg (Resource)
```

### Navigating Hierarchy

- **Breadcrumbs** - Show the path from root to current group
- **Own Entities > Sub-Groups** - Lists direct children
- **Owner** - Shows the parent group in the sidebar
- **Tree View** - Navigate to `/group/tree` for a visual tree of the full group hierarchy

### Viewing Group Contents

![Group detail page with owned resources and notes](/img/group-detail.png)

The group detail page shows content in expandable sections:

**Own Entities** (items this group owns)
- Notes - Text content owned by this group
- Sub-Groups - Child groups
- Resources - Files owned by this group

**Related Entities** (items associated with this group)
- Related Groups - Other groups linked to this one
- Related Resources - Files associated but not owned
- Related Notes - Notes associated but not owned

## Categories

Categories define the type of a Group and can provide custom metadata schemas and templates. See [Tags and Categories](../concepts/tags-categories.md) for details.

When a Category has a metadata schema defined, the Group edit form shows structured fields matching the schema instead of free-form inputs.

## Group Relations

Relations connect groups with typed, directional relationships.

### Understanding Relations

A relation has:
- **From Group** - The source group
- **To Group** - The target group
- **Relation Type** - Defines the nature of the connection
- **Name** (optional) - Specific instance name
- **Description** (optional) - Details about this relationship

Example: "John Smith" --[works at]--> "Acme Corp"

### Creating Relations

1. Navigate to a group's detail page
2. In the **Relations** panel, click **Add outgoing** (this group is the From group) or **Add incoming** (this group is the To group). These buttons are for editors and appear only when the group has a category
3. The form lists **From Group**, **Type** and **To Group** in that order. The group you came from is filled in. Choose the rest: the lists narrow each other, so Type shows only types that fit the chosen groups' categories
4. Optionally add a name and a description
5. Click **Save**. You return to the group's Relations panel

A type with a reverse type (for example "works at" and "employs") also creates the reverse relation. A group with no category fits no type. When the form is opened with such a group filled in, it says so; editors also get an **Edit** link named after the group (for example **Edit Alice Moreau**), which goes to the group's edit page, and other viewers are told to ask an editor to set a category.

### Viewing Relations

On a group's detail page, the **Relations** panel shows:

- **Outgoing** - Relations from this group to others
- **Incoming** - Relations from others to this group

Each row reads as a sentence ("this group works at Acme Robotics") with a link to the other group, and has **Details**. Editors also get **Edit** and **Delete**. When both sections are shown and an outgoing row's type has a reverse type, the incoming row of that reverse type between the same two groups is shown once, with the outgoing row: the outgoing row says "paired with: employs" and the incoming section counts the rows folded into outgoing ones (only reverses of outgoing rows that are shown, up to 50 per section, are folded). **See all** opens the full list on `/relations`, filtered to that direction; it appears only when the group has a relation in that direction.

Deleting a relation also deletes its reverse, and the confirmation says so (when the type has a reverse type).

### Relation Types

Define relation types before creating relations:

1. Navigate to **Relation Types** and click **Add**
2. Enter, in this order:
   - **From Category** (required) - The category the source group must have
   - **Name** (required) - Describes the relationship (e.g., "works at", "parent of")
   - **To Category** (required) - The category the target group must have
   - **Reverse Relation Name** (optional) - How the relation reads from the To side (e.g., "employs" for "works at"). If a relation type with that name and the categories swapped already exists, it is linked as the reverse; otherwise a new one is created. The save is refused when the existing type is already linked to another relation type. The same name as the type, with the same category on both sides, makes a two-way type such as "knows". Leave it empty for a one-way type.
   - **Description** (optional) - Details about this relation type
3. Click **Save**

When you edit a type, the form shows it as a sentence with its reverse type (or "No reverse type") and changes only the name and description. The categories and the reverse type can't be changed there.

## Merging Groups

Combine multiple groups into one:

1. Navigate to the group that should remain (the "winner")
2. In the sidebar, find the **Merge** section
3. Use the autocomplete to select groups to merge
4. Click **Merge**

The merge operation:
- Moves all owned content to the winner group
- Updates all relations to point to the winner
- Merges the losers' metadata into the winner's, with the winner's own keys winning on conflict and the lowest-id loser winning among losers
- Stores a JSON snapshot of each loser in the winner's metadata under `backups`, keyed `group_<id>`
- Deletes the merged ("loser") groups

:::warning

Merging is irreversible. The merged group rows are permanently deleted, though their data survives in the winner's `backups` metadata key.

:::

## Cloning Groups

Create a copy of a group:

1. Navigate to the group detail page
2. In the sidebar, find **Clone group?**
3. Click **Clone**

Cloning creates a new Group with:
- The same name, description, metadata, URL, owner, and Category
- Copies of all association references (related Resources, Notes, Groups, and Tags)
- Copies of the group's typed relations, incoming and outgoing, pointing at the same far-end groups (relations reaching outside a scope-limited user's subtree are skipped)
- A new unique ID

Cloning does not copy owned entities -- only relationship references.

## Group Metadata

### Schema-Based Metadata

When the group's category has a metadata schema defined, the edit form shows structured fields matching the schema instead of free-form inputs.

### Free-Form Metadata

Without a schema, use the **Meta Data** section to add arbitrary key-value pairs:

1. Enter a key name
2. Enter a value
3. Add more fields as needed

## Working with Owned Content

### Adding Owned Items

From a group's detail page:

1. Expand **Own Entities**
2. Find the section (Notes, Sub-Groups, or Resources)
3. Click **New**
4. Complete the creation form (owner is pre-filled)

### Viewing All Owned Items

Click **See All** next to any owned entity section to view a filtered list of all items owned by this group.

### Transferring Ownership

To move content to a different group:

1. Edit the item (resource, note, or group)
2. Change the **Owner** field to the new group
3. Save

## Tips for Organization

### Hierarchical vs Flat

Choose based on your content:
- **Hierarchical** - When there's a natural parent-child relationship
- **Flat with Relations** - When items connect in complex, non-hierarchical ways

### Categories for Structure

Use categories to enforce structure:
- Create categories for different entity types (Person, Project, Topic)
- Define metadata schemas for consistent data capture
- Use category-specific templates for display customization

### Tags vs Groups

- **Tags** - Quick labels, many per item, no hierarchy
- **Groups** - Containers with hierarchy, ownership, and relations

Use tags for attributes; use groups for structure.

## Adding Groups to Notes via References Block

Notes can reference groups using the **References block** in the block editor. This creates visual links to related groups.

### Adding Groups

1. Open a note and click **Edit Blocks**
2. Add a **References** block or find an existing one
3. Click **+ Select Groups**
4. In the picker modal:
   - Search by group name
   - Filter by category
   - Click groups to select them
   - Click **Confirm** to add

### Viewing References

In view mode, referenced groups appear as clickable pills showing:
- Group name
- Parent group breadcrumb (if applicable)

Click any group pill to navigate to that group's detail page.

### Removing Groups

In edit mode:
1. Find the group pill you want to remove
2. Click the **×** button on the pill
