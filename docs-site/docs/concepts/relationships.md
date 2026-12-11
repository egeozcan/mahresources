---
sidebar_position: 6
---

# Relationships

Typed relationships add meaning to connections between Groups beyond ownership or many-to-many associations. Each relationship is a directed edge with a named type, forming a navigable graph.

![Relations between groups](/img/relation-list.png)

## Relationship Types (RelationTypes)

Relationship Types define the kinds of connections that can exist between groups.

### RelationType Properties

| Property | Description |
|----------|-------------|
| `name` | Name for the relationship type (unique per `fromCategoryId`/`toCategoryId` pair) |
| `description` | Explanation of what this relationship means |
| `fromCategoryId` | Required: the source group must be of this Category |
| `toCategoryId` | Required: the target group must be of this Category |
| `backRelationId` | Optional: FK to the inverse relationship type |
| `createdAt` | Creation timestamp |
| `updatedAt` | Last update timestamp |

### Examples

| RelationType | From Category | To Category | Description |
|--------------|---------------|-------------|-------------|
| "works at" | Person | Company | Employment relationship |
| "employs" | Company | Person | Inverse of "works at" |
| "parent of" | Person | Person | Family relationship |
| "child of" | Person | Person | Inverse of "parent of" |
| "member of" | Person | Group | Membership |
| "located in" | Building | Location | Physical location |

### Category Constraints

Every RelationType is bound to a source and a target Category. Both `fromCategoryId` and `toCategoryId` are required when creating a RelationType.

- **fromCategoryId**: only groups of this Category can be the source
- **toCategoryId**: only groups of this Category can be the target

When a Relation is created, both endpoint groups must have a Category assigned, and those categories must match the RelationType's `fromCategoryId` and `toCategoryId`. A mismatch, or a group with no Category, is rejected.

Examples:
- "works at" only makes sense from Person to Company
- "located in" goes from Building to Location

Because a RelationType is bound to its categories, deleting a Category cascades: every RelationType constrained to it (either direction) is deleted, all Relations of those types are deleted, and `backRelationId` pointers referencing them are cleared.

### Back Relations (Inverse)

RelationTypes can specify their inverse:

```
"works at" <-> "employs"
"parent of" <-> "child of"
```

When creating a Relation with a back Relation Type defined, both directions are physically created:
- The forward Relation is created (A "works at" B)
- The inverse Relation is automatically created (B "employs" A)

When the `ReverseName` parameter equals the `Name` (e.g., "sibling of"), the Relation Type becomes its own inverse -- a single self-referencing back relation. This requires `fromCategoryId` and `toCategoryId` to be the same Category; the create is refused otherwise.

## Relations

Relations are instances of RelationTypes connecting specific groups.

### Relation Properties

| Property | Description |
|----------|-------------|
| `name` | Optional name for this specific relation |
| `description` | Optional description |
| `fromGroupId` | Source group |
| `toGroupId` | Target group |
| `relationTypeId` | Type of relationship |
| `createdAt` | Creation timestamp |
| `updatedAt` | Last update timestamp |

### Creating Relations

```
POST /v1/relation
Content-Type: application/json

{
  "fromGroupId": 1,
  "toGroupId": 2,
  "relationTypeId": 3,
  "name": "Optional specific name",
  "description": "Additional context"
}
```

### Constraints

- A group cannot have a relation to itself
- The combination of (fromGroupId, toGroupId, relationTypeId) must be unique
- Category constraints on the RelationType must be satisfied

## Graph Navigation

Relations form a graph between groups:

```
John Smith (Person)
├── "works at" -> Acme Corp (Company)
├── "parent of" -> Jane Smith (Person)
└── "member of" -> Photography Club (Group)

Acme Corp (Company)
├── "employs" -> John Smith (Person)
├── "employs" -> Bob Jones (Person)
└── "located in" -> New York (Location)
```

### Viewing Relations

A relation reads as a sentence, From, type, To: "Alice Moreau works at Acme Robotics". The group page panel, the `/relations` list, the relation page and the relation edit form draw it that way, with the arrow always pointing from the From group to the To group. The relation type pages draw the same line with the type's From and To categories in place of groups. The create forms show no sentence; they ask for the fields in sentence order.

On a group page, the **Relations** panel has two sections:

- **Outgoing** (from this group): the relations where this group is the From group.
- **Incoming** (to this group): the relations where this group is the To group.

Each section lists up to 50 rows sorted by type name, then the other group's name. A row shows the sentence with this group as "this group", the relation's name and description when it has them, and **Details**. **Edit** and **Delete** appear only for editors (with authentication off, for everyone). Each section header has **See all** when the group has at least one relation in that direction (an empty direction has none); it opens `/relations` filtered to that direction. Editors also get an **Add outgoing** or **Add incoming** button that opens the create form with this group filled in, but only when the group has a category. For a group without a category, editors see a note with a link to edit the group instead. Add, Edit and Delete return to the panel (the edited row for Edit).

Creating a relation whose type has a reverse type also creates the reverse row, so the pair is stored as two rows (A works at B, B employs A). Only relations created while their type has a reverse type get a reverse row; existing rows are not backfilled. When both sections are shown, the panel lists such a pair once: the outgoing row says "paired with: employs", and the incoming section says how many of its rows are folded into outgoing ones. An incoming row is folded only when it is the reverse of an outgoing row that is shown, so with more than 50 outgoing rows the incoming reverse of an outgoing row past the cap stays in the incoming list. The pairing follows the type's reverse only: an outgoing row's type must point back at the incoming row's type. When the paired row has a name of its own, or a description with text outside `[comment]` blocks, "paired with" links to it and shows its name and description. The **Show Descriptions** setting (the ⚙ menu) hides that description, in the line and in its tooltip, but the link stays. With the **Outgoing** or **Incoming** switch under Relations in the category's Section visibility off (`forwardRelations` or `reverseRelations`), that direction is not shown and nothing is folded; a row in the remaining direction can still show its "paired with" line.

Deleting a relation deletes its reverse row too. The confirmation names both when the reverse row exists, and says "its reverse, if any" when the type has a reverse type but no reverse row was found.

The `/relations` page lists every row, including both halves of a pair, one row per relation with the same sentence, paired line and Details. Edit and Delete appear only for editors. When a row on the page has a reverse row, a note above the list says reverse rows are listed separately. Edit and Delete return to the list with the same filters and page. If the page is left empty (after a delete, or after an edit that makes a row stop matching a Name or Description filter), the list moves to the last page that still has rows; if no row matches the filters any more, it stays on the same address and shows the empty list.

### Creating and Editing Relations in the App

The create form asks for **From Group**, **Type**, **To Group**, then **Name** and **Description**. The relation type form asks for **From Category**, **Name**, **To Category**, **Reverse Relation Name** and **Description**, in that order; when you edit a type it shows the sentence and the reverse type and changes only the name and description. The three pickers narrow each other: once a From or To group is chosen, the Type list shows only types whose category fits it, and once a Type is chosen, each group list shows only groups in that side's category. Removing a selection widens the lists again. A group with no category fits no type; when the form is opened with such a group filled in (From Group or To Group in the URL), it says so and offers editors an **Edit** link named after the group (for example **Edit Alice Moreau**), which goes to the group's edit page. Other viewers are told to ask an editor to set a category. A type with a reverse type also creates the reverse relation.

The pickers only narrow what a search offers: a selection already in the form stays where it is, even when it no longer fits the others (for example, a prefilled group, or a group whose category changed in another tab or by another user while the form is open). Save checks the combination and rejects one that does not fit. Save then returns the form with every field kept and an error message. The message names each mismatched group, which side it is on (From or To), the relation type, and the category the type requires for that side, for example `category mismatch: "Bob" is the To group and relation type "works at" requires its To group to be in category "Company"`. If both sides do not match, the message has one such clause for each, separated by a semicolon. If either group or the type has no category, the message is "both groups and the relation type must have categories assigned".

The edit form shows the relation as a sentence and changes only its name and description: the type and the groups cannot be changed, so to relate different groups delete the relation and create a new one. If the relation has a reverse row, the form says it keeps its own name and description and offers editors an **Edit reverse** link.

### Relation Type Pages

The Relation Types list shows each type as a sentence of its From category, the type name and its To category, with "reverse: employs" when it has a reverse type. The type's page has a **Shape** panel with the same line, the reverse type (or "No reverse type"), the number of relations of the type and, when the reverse type is a different type, of the reverse type, a link to see the type's relations in `/relations`, and for editors an **Add relation of this type** button when both categories are set. The counts are shown only to accounts that are not confined to a group subtree. The delete confirmation says the type's relations are deleted too; for an editor who is not confined to a subtree it also gives the number of relations that go with the type and, when the reverse type is a different type, with that reverse type, which is itself kept. A type that is its own reverse, such as "knows", has only the one count.

### Showing Relations in Templates

A category template can list a group's relations with the [`[relations]`](../features/shortcodes.md#relations----relations-and-links) shortcode: `[relations type="Depends on"]` in a `CustomSummary` shows each card's dependencies on a list page, and a block body can read the related group's Meta. It lists only relations whose two groups the viewer may see. Turn the built-in panels off with the category's Section Visibility when the template shows them instead.

### Querying Relations

Find Groups whose Category is a Relation Type's from-side or to-side Category, that is Groups eligible for that side of the relation. It does not select Groups that actually participate in a relation, so a Group with no relations at all still matches. Use `RelationSide` to pick the side (0 = from side, non-zero = to side):

```
GET /v1/groups?RelationTypeId=1&RelationSide=0
```

## Use Cases

### People and Organizations

Model employment and membership:

```
Person "works at" Company
Person "member of" Organization
Person "studied at" University
```

### Family Trees

Model family relationships:

```
Person "parent of" Person (back: "child of")
Person "sibling of" Person (back: "sibling of")
Person "married to" Person (back: "married to")
```

### Project Management

Model project structure:

```
Project "owned by" Team
Task "assigned to" Person
Task "blocks" Task (back: "blocked by")
```

### Geographic Hierarchy

Model locations:

```
Building "located in" City
City "located in" Country
Event "held at" Venue
```

## API Operations

For full API details -- creating relation types, setting up inverse pairs, creating relations, and querying -- see [API: Other Endpoints](../api/other-endpoints.md).

## Tips

- Use verb phrases for Relation Type names ("works at", not "employment") so Relations read naturally: "John Smith works at Acme Corp"
- Define inverses for bidirectional navigation
- Use Category constraints to prevent nonsensical Relations
