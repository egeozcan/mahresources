package api_tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/types"
)

type valueSuggestion struct {
	Value string `json:"value"`
	Label string `json:"label"`
	From  *int   `json:"from"`
	To    *int   `json:"to"`
}

// completeAs completes at the "|" in query as bearer (without auth, the
// implicit admin) and returns the suggestions that carry a range: the real names.
func completeAs(t *testing.T, tc *TestContext, bearer, query string, extra map[string]any) []valueSuggestion {
	t.Helper()
	cut := strings.Index(query, "|")
	body := map[string]any{"query": query[:cut] + query[cut+1:], "cursor": cut}
	for k, v := range extra {
		body[k] = v
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Accept": "application/json", "Content-Type": "application/json"}
	if bearer != "" {
		headers["Authorization"] = bearer
	}
	rr := doReq(tc, http.MethodPost, "/v1/mrql/complete", headers, nil, bytes.NewReader(raw))
	if rr.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", rr.Code, rr.Body)
	}
	var resp struct {
		Suggestions []valueSuggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	var real []valueSuggestion
	for _, s := range resp.Suggestions {
		if s.From != nil && s.To != nil {
			real = append(real, s)
		}
	}
	return real
}

func suggestionValues(suggestions []valueSuggestion) string {
	values := make([]string, len(suggestions))
	for i, s := range suggestions {
		values[i] = s.Value
	}
	return strings.Join(values, " ")
}

func TestMRQLCompleteValuesOverHTTP(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, name := range []string{"vacation", "work"} {
		if err := tc.DB.Create(&models.Tag{Name: name}).Error; err != nil {
			t.Fatal(err)
		}
	}
	got := completeAs(t, tc, "", `type = resource AND tags = "va|"`, nil)
	if suggestionValues(got) != `"vacation"` || *got[0].From != 27 || *got[0].To != 31 {
		t.Errorf("editor: %+v", got)
	}
	// The filter bar's text has no type clause, and its ranges are its own.
	got = completeAs(t, tc, "", `tags = "va|`, map[string]any{"entityType": "resource", "filter": true})
	if suggestionValues(got) != `"vacation"` || *got[0].From != 7 || *got[0].To != 10 {
		t.Errorf("filter bar: %+v", got)
	}
}

// The endpoint's context has no ORM scope filter. A confined user is offered
// only what they can see, also after an unconfined request filled the cache.
func TestMRQLCompleteValuesStayInScopeOverHTTP(t *testing.T) {
	tc := setupAuthEnv(t)
	mk := func(v any) {
		t.Helper()
		if err := tc.DB.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk(&models.Tag{Name: "shared tag"})
	outside := &models.Group{Name: "acme hidden", Meta: types.JSON(`{}`)}
	mk(outside)
	root := &models.Group{Name: "acme root", OwnerId: &outside.ID, Meta: types.JSON(`{}`)}
	mk(root)
	mk(&models.Resource{Name: "in", OwnerId: &root.ID, ContentType: "image/png", Meta: types.JSON(`{"color":"red"}`)})
	mk(&models.Resource{Name: "out", OwnerId: &outside.ID, ContentType: "video/hidden", Meta: types.JSON(`{"color":"rose","hiddenKey":"x"}`)})
	bearer := scopedUserBearer(t, tc, root.ID)
	admin := roleBearer(t, tc, models.RoleAdmin)

	queries := map[string]string{
		`owner = "acme|"`:     `"acme root"`,
		`contentType = "|"`:   `"image/png"`,
		`meta.|`:              `meta.color`,
		`meta.color = "|"`:    `"red"`,
		`meta.hiddenKey = "|`: ``,
		`tags = "sha|"`:       `"shared tag"`,
	}
	for range 2 {
		for query, want := range queries {
			got := completeAs(t, tc, bearer, "type = resource AND "+query, nil)
			if suggestionValues(got) != want {
				t.Errorf("confined %s: %s, want %s", query, suggestionValues(got), want)
			}
			for _, s := range got {
				if strings.Contains(s.Label, "hidden") {
					t.Errorf("confined %s: label %q names a hidden parent", query, s.Label)
				}
			}
			all := suggestionValues(completeAs(t, tc, admin, "type = resource AND "+query, nil))
			if !strings.HasPrefix(query, "tags") && all == want {
				t.Errorf("unconfined %s sees no more than the confined user: %s", query, all)
			}
		}
	}
}
