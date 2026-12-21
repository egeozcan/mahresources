package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mahresources/models"
)

// A timeline bar and the list it drills down to are the same set of rows (#242).
// The preview panel (`/<entity>.body`) and the "Show all" link (`/<entity>`)
// used to pass the bar's dates as CreatedAfter/CreatedBefore (or the Updated
// pair), which compare differently from the chart: their upper bound is
// inclusive, on SQLite a bare date compares the stored text rather than the
// instant, and they do not ask that an updated row was ever edited. Each case
// below sits on one of those seams.
func TestTimelineDrillDownListsTheRowsItsBarCounts(t *testing.T) {
	assertTimelineDrillDownMatchesBuckets(t, SetupTestEnv)
}

func assertTimelineDrillDownMatchesBuckets(t *testing.T, setup func(*testing.T) *TestContext) {
	t.Helper()
	east := time.FixedZone("UTC+2", 2*3600)
	april := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	// 22:30 UTC on 31 March, written as 00:30 on 1 April at +02:00: March's bar
	// counts it, and its text sorts after March's bare-date upper bound.
	lateMarchEast := time.Date(2026, 3, 31, 22, 30, 0, 0, time.UTC).In(east)
	midMarch := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	january := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)

	type entity struct {
		table   string
		listKey string
		create  func(tc *TestContext, name string) uint
	}
	entities := []entity{
		{"resources", "resources", func(tc *TestContext, name string) uint {
			row := &models.Resource{Name: name}
			if err := tc.DB.Create(row).Error; err != nil {
				t.Fatalf("create resource: %v", err)
			}
			return row.ID
		}},
		{"notes", "notes", func(tc *TestContext, name string) uint {
			row := &models.Note{Name: name}
			if err := tc.DB.Create(row).Error; err != nil {
				t.Fatalf("create note: %v", err)
			}
			return row.ID
		}},
		{"groups", "groups", func(tc *TestContext, name string) uint {
			row := &models.Group{Name: name}
			if err := tc.DB.Create(row).Error; err != nil {
				t.Fatalf("create group: %v", err)
			}
			return row.ID
		}},
		{"tags", "tags", func(tc *TestContext, name string) uint {
			row := &models.Tag{Name: name}
			if err := tc.DB.Create(row).Error; err != nil {
				t.Fatalf("create tag: %v", err)
			}
			return row.ID
		}},
		{"categories", "categories", func(tc *TestContext, name string) uint {
			row := &models.Category{Name: name}
			if err := tc.DB.Create(row).Error; err != nil {
				t.Fatalf("create category: %v", err)
			}
			return row.ID
		}},
		{"queries", "queries", func(tc *TestContext, name string) uint {
			row := &models.Query{Name: name, Text: "tag = x"}
			if err := tc.DB.Create(row).Error; err != nil {
				t.Fatalf("create query: %v", err)
			}
			return row.ID
		}},
	}

	for _, e := range entities {
		t.Run(e.table, func(t *testing.T) {
			tc := setup(t)
			stamp := func(name string, created, updated time.Time) {
				id := e.create(tc, name)
				if err := tc.DB.Table(e.table).Where("id = ?", id).UpdateColumns(map[string]any{
					"created_at": created,
					"updated_at": updated,
				}).Error; err != nil {
					t.Fatalf("stamp %s: %v", name, err)
				}
			}
			// Created exactly at April's UTC midnight: April's row, which an
			// inclusive upper bound of 2026-04-01 also hands to March.
			stamp("created at midnight", april, april)
			stamp("created late in March east of UTC", lateMarchEast, lateMarchEast)
			// Never edited: updated_at equals created_at, so no updated bar counts it.
			stamp("never edited", midMarch, midMarch)
			stamp("edited in March", january, midMarch.Add(10*24*time.Hour))
			stamp("edited at midnight", january, april)
			stamp("edited late in March east of UTC", january, lateMarchEast)

			cases := []struct {
				name string
				// The list page's own filters, which the chart and the drill-down
				// must both apply.
				filters url.Values
				// Created and updated counts of the March and April bars.
				want [2][2]int64
			}{
				{"no filter", url.Values{}, [2][2]int64{{2, 2}, {1, 1}}},
				{"with a date filter of the user's own", url.Values{"CreatedAfter": {"2026-03-15"}}, [2][2]int64{{1, 0}, {1, 0}}},
			}
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					q := url.Values{}
					for k, v := range c.filters {
						q[k] = v
					}
					q.Set("granularity", "monthly")
					q.Set("anchor", "2026-04-15")
					q.Set("columns", "2")
					rr := tc.MakeRequest(http.MethodGet, "/v1/"+e.table+"/timeline?"+q.Encode(), nil)
					if rr.Code != http.StatusOK {
						t.Fatalf("timeline: status %d: %s", rr.Code, rr.Body.String())
					}
					var resp models.TimelineResponse
					if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
						t.Fatalf("decode timeline: %v", err)
					}
					if len(resp.Buckets) != 2 {
						t.Fatalf("expected 2 buckets, got %d", len(resp.Buckets))
					}

					for i, b := range resp.Buckets {
						for j, mode := range []string{"created", "updated"} {
							count := b.Created
							if mode == "updated" {
								count = b.Updated
							}
							if count != c.want[i][j] {
								t.Errorf("%s bar of %s counts %d, want %d", mode, b.Label, count, c.want[i][j])
							}

							// The parameters timeline.js's _buildDateParams sends.
							drill := url.Values{}
							for k, v := range c.filters {
								drill[k] = v
							}
							drill.Set("TimelineBucket", mode)
							drill.Set("TimelineBucketStart", b.Start.Format(time.RFC3339))
							drill.Set("TimelineBucketEnd", b.End.Format(time.RFC3339))
							got := listedCount(t, tc, "/"+e.table+".json?"+drill.Encode(), e.listKey)
							if got != count {
								t.Errorf("%s bar of %s counts %d, its drill-down lists %d", mode, b.Label, count, got)
							}
						}
					}
				})
			}
		})
	}
}

// listedCount is how many rows a list page's JSON form returns under key.
func listedCount(t *testing.T, tc *TestContext, path, key string) int64 {
	t.Helper()
	rr := tc.MakeRequest(http.MethodGet, path, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("%s: status %d: %s", path, rr.Code, rr.Body.String())
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: decode: %v", path, err)
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(body[key], &rows); err != nil {
		t.Fatalf("%s: decode %q: %v (body %s)", path, key, err, rr.Body.String())
	}
	return int64(len(rows))
}

// A malformed bucket is refused, like any other malformed date filter, rather
// than ignored: ignoring it would list every row under a bar's heading.
func TestTimelineDrillDownRefusesAMalformedBucket(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, q := range []string{
		"TimelineBucket=created&TimelineBucketStart=2026-03-01T00:00:00Z",
		"TimelineBucket=deleted&TimelineBucketStart=2026-03-01T00:00:00Z&TimelineBucketEnd=2026-04-01T00:00:00Z",
		"TimelineBucket=created&TimelineBucketStart=March&TimelineBucketEnd=2026-04-01T00:00:00Z",
		"TimelineBucketStart=2026-03-01T00:00:00Z&TimelineBucketEnd=2026-04-01T00:00:00Z",
		"TimelineBucket=created&TimelineBucketStart=0000-12-31T00:00:00Z&TimelineBucketEnd=2026-04-01T00:00:00Z",
		"TimelineBucket=created&TimelineBucketStart=2026-01-01T00:00:00Z&TimelineBucketEnd=9999-12-31T00:00:00Z",
	} {
		rr := tc.MakeRequest(http.MethodGet, "/v1/resources?"+q, nil)
		if rr.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", q, rr.Code, rr.Body.String())
		}
	}
}

// The drill-down bucket narrows the list without any sidebar field showing it,
// so the list page says which bar it holds, links to itself without it, and
// keeps it in the filter form. The preview panel's .body fragment, under the
// bar's own heading, says nothing.
func TestTimelineDrillDownListSaysWhichBarItHolds(t *testing.T) {
	tc := SetupTestEnv(t)
	q := "Name=x&TimelineBucket=updated&TimelineBucketStart=2026-03-01T00:00:00Z&TimelineBucketEnd=2026-04-01T00:00:00Z&page=2"

	page := tc.MakeRequest(http.MethodGet, "/notes?"+q, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("list page: status %d: %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{
		"data-timeline-bucket-notice",
		"updated",
		`<time datetime="2026-03-01">2026-03-01</time>`,
		`<time datetime="2026-04-01">2026-04-01</time>`,
		`href="/notes?Name=x"`,
		// The sidebar form carries the bar on, so refining the list keeps it.
		`<input type="hidden" name="TimelineBucket" value="updated">`,
		`<input type="hidden" name="TimelineBucketStart" value="2026-03-01T00:00:00Z">`,
		`<input type="hidden" name="TimelineBucketEnd" value="2026-04-01T00:00:00Z">`,
		// The view switcher leaves the bar behind on the way to the timeline.
		`href="/notes/timeline?Name=x"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("list page lacks %q", want)
		}
	}

	fragment := tc.MakeRequest(http.MethodGet, "/notes.body?"+q, nil)
	if fragment.Code != http.StatusOK {
		t.Fatalf("preview fragment: status %d: %s", fragment.Code, fragment.Body.String())
	}
	if strings.Contains(fragment.Body.String(), "data-timeline-bucket-notice") {
		t.Error("the preview fragment repeats the bar its panel is headed with")
	}

	plain := tc.MakeRequest(http.MethodGet, "/notes?Name=x", nil)
	if strings.Contains(plain.Body.String(), "data-timeline-bucket-notice") {
		t.Error("a list with no bucket shows the notice")
	}

	// The timeline view draws every bar and never narrows to one, so its form
	// must not carry a bucket back to the list either.
	chart := tc.MakeRequest(http.MethodGet, "/notes/timeline?"+q, nil)
	if chart.Code != http.StatusOK {
		t.Fatalf("timeline page: status %d: %s", chart.Code, chart.Body.String())
	}
	if b := chart.Body.String(); strings.Contains(b, "data-timeline-bucket-notice") || strings.Contains(b, `name="TimelineBucket"`) {
		t.Error("the timeline view shows or carries a drill-down bucket")
	}
}
