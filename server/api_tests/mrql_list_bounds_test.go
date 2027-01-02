package api_tests

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"mahresources/application_context"
	"mahresources/models"
)

// mrqlListPaths are the reads that apply a list's MRQL filter, with the entity
// they list. A page has no status of its own for a filter that failed.
var mrqlListPaths = []struct {
	path, table string
	page        bool
}{
	{"/v1/resources", "resources", false},
	{"/v1/notes", "notes", false},
	{"/v1/groups", "groups", false},
	{"/v1/resources/timeline", "resources", false},
	{"/v1/notes/timeline", "notes", false},
	{"/v1/groups/timeline", "groups", false},
	{"/resources", "resources", true},
	{"/resources.body", "resources", true},
	{"/resources.json", "resources", true},
	{"/resources/timeline", "resources", true},
	{"/resources/calendar", "resources", true},
	{"/notes", "notes", true},
	{"/notes/timeline", "notes", true},
	{"/notes/calendar", "notes", true},
	{"/groups", "groups", true},
	{"/groups/timeline", "groups", true},
	{"/groups/calendar", "groups", true},
}

func getMRQLList(ctx context.Context, tc *TestContext, bearer, path, filter string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path+"?mrql="+url.QueryEscape(filter), nil).WithContext(ctx)
	req.Header.Set("Authorization", bearer)
	if strings.HasPrefix(path, "/v1/") || strings.HasSuffix(path, ".json") {
		req.Header.Set("Accept", "application/json")
	} else {
		req.Header.Set("Accept", "text/html")
	}
	rr := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr, req)
	return rr
}

// holdReads makes every ORM read of table wait until its context ends, or for a
// while when it never does.
func holdReads(t *testing.T, tc *TestContext, table *atomic.Value, started func()) {
	t.Helper()
	const name = "test:hold_reads"
	require.NoError(t, tc.DB.Callback().Query().Before("gorm:query").Register(name, func(db *gorm.DB) {
		if held, _ := table.Load().(string); held == "" || db.Statement.Table != held {
			return
		}
		if _, named := db.Statement.Dest.(*[]*models.Group); named {
			return // the groups the sidebar names, which no MRQL filter selects
		}
		started()
		select {
		case <-db.Statement.Context.Done():
		case <-time.After(3 * time.Second):
		}
	}))
	t.Cleanup(func() { _ = tc.DB.Callback().Query().Remove(name) })
}

func TestMRQLListFilterStopsInTime(t *testing.T) { runMRQLListFilterStopsInTime(t, setupAuthEnv(t)) }

func runMRQLListFilterStopsInTime(t *testing.T, tc *TestContext) {
	f := seedScopeCondition(t, tc)
	require.NoError(t, tc.DB.AutoMigrate(&models.RuntimeSetting{})) // to set the timeout
	for who, bearer := range map[string]string{"admin": roleBearer(t, tc, models.RoleAdmin), "confined": scopedUserBearer(t, tc, f.home.ID)} {
		var held atomic.Value
		var gone atomic.Pointer[context.CancelFunc]
		t.Run(who, func(t *testing.T) {
			holdReads(t, tc, &held, func() {
				if cancel := gone.Load(); cancel != nil {
					(*cancel)()
				}
			})
			for _, p := range mrqlListPaths {
				held.Store("")
				rr := getMRQLList(context.Background(), tc, bearer, p.path, `scope = "Trash"`)
				require.Equal(t, http.StatusOK, rr.Code, "%s: %s", p.path, rr.Body.String())
				require.NotContains(t, rr.Body.String(), "took longer than", p.path)

				held.Store(p.table)
				require.NoError(t, tc.AppCtx.Settings().Set(application_context.KeyMRQLQueryTimeout, "300ms", "", ""))
				began := time.Now()
				rr = getMRQLList(context.Background(), tc, bearer, p.path, `scope = "Trash"`)
				require.Less(t, time.Since(began), 2900*time.Millisecond, p.path)
				// A page shows no rows, and says why where it has a filter bar.
				if p.page {
					require.Equal(t, http.StatusOK, rr.Code, "%s: %s", p.path, rr.Body.String())
				} else {
					require.Equal(t, http.StatusGatewayTimeout, rr.Code, "%s: %s", p.path, rr.Body.String())
				}
				require.NotContains(t, rr.Body.String(), "junk", p.path)
				if !strings.HasSuffix(p.path, ".body") {
					require.Contains(t, rr.Body.String(), "the filter took longer than 300ms and was stopped", p.path)
				}

				// The client leaves while the list is read.
				require.NoError(t, tc.AppCtx.Settings().Set(application_context.KeyMRQLQueryTimeout, "60s", "", ""))
				reqCtx, cancel := context.WithCancel(context.Background())
				gone.Store(&cancel)
				began = time.Now()
				rr = getMRQLList(reqCtx, tc, bearer, p.path, `scope = "Trash"`)
				gone.Store(nil)
				cancel()
				require.Less(t, time.Since(began), 2900*time.Millisecond, p.path)
				require.NotContains(t, rr.Body.String(), "junk", p.path)
			}
		})
	}
}

// A list page checks its filter and then reads its rows, their count and their
// tags. The groups of the filter are looked up once.
func TestMRQLListRequestLooksUpScopeOnce(t *testing.T) {
	runMRQLListRequestLooksUpScopeOnce(t, setupAuthEnv(t))
}

func runMRQLListRequestLooksUpScopeOnce(t *testing.T, tc *TestContext) {
	f := seedScopeCondition(t, tc)
	var lookups atomic.Int32
	const name = "test:count_scope_lookups"
	require.NoError(t, tc.DB.Callback().Row().After("gorm:row").Register(name, func(db *gorm.DB) {
		if strings.Contains(db.Statement.SQL.String(), "WHERE LOWER(name) IN") {
			lookups.Add(1)
		}
	}))
	t.Cleanup(func() { _ = tc.DB.Callback().Row().Remove(name) })
	for who, bearer := range map[string]string{"admin": roleBearer(t, tc, models.RoleAdmin), "confined": scopedUserBearer(t, tc, f.home.ID)} {
		for _, p := range mrqlListPaths {
			for _, filter := range []string{`scope IN ("Home", "Trash")`, `scope = "Home" OR scope != "Trash" OR scope = "home"`} {
				lookups.Store(0)
				rr := getMRQLList(context.Background(), tc, bearer, p.path, filter)
				require.Equal(t, http.StatusOK, rr.Code, "%s: %s", p.path, rr.Body.String())
				require.EqualValues(t, 1, lookups.Load(), "%s, %s: %s", who, p.path, filter)
			}
		}
	}
	// The next request reads them again.
	bearer := roleBearer(t, tc, models.RoleEditor)
	require.Contains(t, getMRQLList(context.Background(), tc, bearer, "/v1/resources", `scope = "Trash"`).Body.String(), "junk")
	require.NoError(t, tc.DB.Model(&f.trash).Update("name", "Bin").Error)
	require.Equal(t, http.StatusBadRequest, getMRQLList(context.Background(), tc, bearer, "/v1/resources", `scope = "Trash"`).Code)
}

// A timeline counts twice for each of its buckets. The limit ends a slow count,
// not a timeline of many quick ones.
func TestMRQLFilterLimitIsForEachTimelineBucket(t *testing.T) {
	tc := setupAuthEnv(t)
	seedScopeCondition(t, tc)
	require.NoError(t, tc.DB.AutoMigrate(&models.RuntimeSetting{}))
	bearer := roleBearer(t, tc, models.RoleAdmin)
	const name = "test:slow_counts"
	require.NoError(t, tc.DB.Callback().Query().Before("gorm:query").Register(name, func(*gorm.DB) { time.Sleep(20 * time.Millisecond) }))
	t.Cleanup(func() { _ = tc.DB.Callback().Query().Remove(name) })
	require.NoError(t, tc.AppCtx.Settings().Set(application_context.KeyMRQLQueryTimeout, "400ms", "", ""))
	for _, path := range []string{"/v1/resources/timeline", "/v1/notes/timeline", "/v1/groups/timeline"} {
		began := time.Now()
		rr := getMRQLList(context.Background(), tc, bearer, path, `name ~ "*"`)
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", path, rr.Body.String())
		require.Greater(t, time.Since(began), 400*time.Millisecond, "%s: too quick to prove anything", path)
	}
}

func TestMassEditFilterStatus(t *testing.T) {
	tc := setupAuthEnv(t)
	f := seedScopeCondition(t, tc)
	require.NoError(t, tc.DB.AutoMigrate(&models.RuntimeSetting{}))
	bearer := roleBearer(t, tc, models.RoleAdmin)
	require.NoError(t, tc.AppCtx.Settings().Set(application_context.KeyMRQLQueryTimeout, "300ms", "", ""))
	var held atomic.Value
	holdReads(t, tc, &held, func() {})
	for _, entity := range []string{"resources", "notes", "groups"} {
		for filter, want := range map[string]int{`name ~ "*"`: http.StatusGatewayTimeout, `nope = 1`: http.StatusBadRequest} {
			held.Store(entity)
			body, err := json.Marshal(map[string]any{
				"Target": "filter", "Filter": "mrql=" + url.QueryEscape(filter), "OwnerOp": "set", "OwnerId": f.home.ID, "DryRun": true,
			})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/v1/"+entity+"/massEdit", bytes.NewReader(body))
			req.Header.Set("Authorization", bearer)
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			tc.Router.ServeHTTP(rr, req)
			require.Equal(t, want, rr.Code, "%s %s: %s", entity, filter, rr.Body.String())
		}
	}
}
