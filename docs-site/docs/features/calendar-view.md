---
sidebar_position: 20
title: Calendar View
---

# Calendar View

The calendar view shows one month of a list, with each item on the day of one of its dates: when it was created or updated, or a date you keep in its metadata, such as a due date or a date of birth. It is available for Resources, Notes and Groups.

| Entity | Calendar URL |
|--------|--------------|
| Resources | `/resources/calendar` |
| Notes | `/notes/calendar` |
| Groups | `/groups/calendar` |

Click **Calendar** in the view switcher at the top of a list. The sidebar filters and the MRQL filter you applied stay in place, and decide which items the calendar places.

## Reading a Month

Weeks start on Monday. A day shows its date, how many items it holds, and the first 3 of them in order of time. **+N more** and the count both open the [list of that day](#the-list-of-a-day).

The two month links and **Today** move through the calendar. To go further, pick a month in **Month** and click **Show**. Years 1000 to 9999 are supported.

A month without items says so, and links to the closest earlier and later months that have some. On a narrow screen the month becomes a list of only the days that have items.

The month and the date are part of the address, so the back button, a bookmark and a [saved search](../user-guide/search.md) bring the same calendar back. A saved search without a month opens on the current one.

## Choosing the Date

**Date** selects where items are placed. Click **Show** to apply it.

| Choice | `calendarDate` | The day |
|--------|----------------|---------|
| **Created** | `created` | When the item was created, on the server's local clock |
| **Updated** | `updated` | When the item was last edited, on the server's local clock. An item that was never edited after it was created is not placed |
| **Start date**, **End date** | `startDate`, `endDate` | Notes only. The date as you entered it |
| A metadata key | `meta.<key>` | The date as it is written in the metadata |

When the list shows only one category, resource category or note type with a [metadata schema](./meta-schemas.md), the schema's fields of format `date` and `date-time` are offered under **Metadata**. **Other key…** takes any key, and suggests the keys in use. Separate nested keys with dots: `event.date` reads `{"event": {"date": "2026-03-04"}}`.

A metadata value is placed when it is text that starts with a date as `YYYY-MM-DD`, alone or followed by a time: `2026-03-04`, `2026-03-04T18:30` and `2026-03-04 18:30:00+02:00` all land on 4 March. A time zone in the value moves nothing. Anything else is not placed: a number, a list, other date formats such as `04.03.2026`, and days that do not exist.

Each item appears on one day. A note that has both a start and an end date is not stretched across the days between them.

:::note The Timeline counts days in UTC
[Timeline](./timeline-view.md) bars are UTC periods, and the calendar uses the server's local date, the one the lists print. An item created close to midnight can be on another day there.
:::

## The List of a Day

A day's count opens the normal list with that day as one more filter, so you can select, sort, refine and bulk edit what is on it. The list says which day it shows, with a link to remove the day, and holds exactly the items the calendar counted.

The day is two parameters, and they work on any resource, note or group list, including the API:

| Parameter | Description |
|-----------|-------------|
| `calendarDate` | One of the values above. Alone it filters nothing |
| `calendarDay` | The day, as `YYYY-MM-DD`. It needs a valid `calendarDate`; otherwise the request is refused with HTTP 400 |

```bash
# Everything due on 4 March 2026
curl "http://localhost:8181/v1/notes?calendarDate=meta.due&calendarDay=2026-03-04"
```

The `/calendar` pages also read `calendarMonth` (`YYYY-MM`, the current month by default). They ignore `calendarDay`.

## Per Category

A category, resource category or note type can shape its own calendar. Both settings are on its edit page.

### The date it opens on

**Calendar date**, under **Section visibility**, sets the date the calendar goes by when the list shows only that category and the address names no date. Write it as in the `calendarDate` column above, for example `meta.due`. Empty means `created`, and so does a value the calendar cannot read, such as `startDate` on a category of groups. It is stored in the [Section Config](./custom-templates.md#section-configuration) as `calendarDate`:

```bash
mr note-type edit --id 5 --section-config '{"calendarDate": "meta.due"}'
```

### How its entries look

An entry is the item's name, linked to its page. **Custom Calendar Entry** replaces all of it with your own template, including the link. See [CustomCalendarEntry](./custom-templates.md#customcalendarentry).

## Related

- [`[calendar]`](./shortcodes.md#calendar----month-grid-of-dated-entities) draws a month inside a template, description or text block. It has its own look: `CustomCalendarEntry` and `calendarDate` do not change it.
- [Timeline View](./timeline-view.md) charts how many items were created or updated per week, month or year.
