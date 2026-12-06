package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"mahresources/models"
	"mahresources/models/query_models"
)

// uploadForkTestVersion uploads body as a new version of resourceID through the
// real upload route, so the version has a file on disk.
func uploadForkTestVersion(t *testing.T, tc *TestContext, resourceID uint, body string) models.ResourceVersion {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", "next.txt")
	require.NoError(t, err)
	_, err = part.Write([]byte(body))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	rr := doReq(tc, http.MethodPost, fmt.Sprintf("/v1/resource/versions?resourceId=%d", resourceID),
		map[string]string{"Content-Type": w.FormDataContentType(), "Accept": "application/json"}, nil, &buf)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var v models.ResourceVersion
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &v))
	return v
}

func forkVersion(tc *TestContext, resourceID, versionID uint, headers map[string]string) *forkResult {
	form := url.Values{}
	form.Set("resourceId", fmt.Sprint(resourceID))
	form.Set("versionId", fmt.Sprint(versionID))
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	rr := doReq(tc, http.MethodPost, "/v1/resource/version/fork", h, nil, bytes.NewBufferString(form.Encode()))
	return &forkResult{code: rr.Code, body: rr.Body.Bytes(), location: rr.Header().Get("Location")}
}

type forkResult struct {
	code     int
	body     []byte
	location string
}

func loadFork(t *testing.T, tc *TestContext, res *forkResult) models.Resource {
	t.Helper()
	require.Equal(t, http.StatusOK, res.code, string(res.body))
	var created models.Resource
	require.NoError(t, json.Unmarshal(res.body, &created))
	var fork models.Resource
	require.NoError(t, tc.DB.Preload("Tags").Preload("Groups").Preload("Notes").Preload("Versions").
		First(&fork, created.ID).Error)
	return fork
}

func TestForkVersion_CreatesResourceFromAnOlderVersion(t *testing.T) {
	tc := SetupTestEnv(t)
	owner := tc.CreateDummyGroup("fork-owner")
	related := tc.CreateDummyGroup("fork-related")
	note := tc.CreateDummyNote("fork-note")
	tag := &models.Tag{Name: "fork-tag"}
	require.NoError(t, tc.DB.Create(tag).Error)

	source, err := tc.AppCtx.AddResource(io.NopCloser(bytes.NewReader([]byte("fork body one"))), "one.txt",
		&query_models.ResourceCreator{ResourceQueryBase: query_models.ResourceQueryBase{
			Name: "Fork Source", Description: "described", Meta: `{"k":"v"}`, OwnerId: owner.ID,
			Groups: []uint{related.ID}, Notes: []uint{note.ID}, Tags: []uint{tag.ID},
		}})
	require.NoError(t, err)
	var v1 models.ResourceVersion
	require.NoError(t, tc.DB.Where("resource_id = ? AND version_number = 1", source.ID).First(&v1).Error)
	v2 := uploadForkTestVersion(t, tc, source.ID, "fork body two")

	fork := loadFork(t, tc, forkVersion(tc, source.ID, v1.ID, nil))

	require.NotEqual(t, source.ID, fork.ID)
	require.Equal(t, "Fork Source", fork.Name)
	require.Equal(t, "described", fork.Description)
	require.JSONEq(t, `{"k":"v"}`, string(fork.Meta))
	require.Equal(t, owner.ID, *fork.OwnerId)
	require.Equal(t, source.ResourceCategoryId, fork.ResourceCategoryId)
	require.Equal(t, v1.Hash, fork.Hash)
	require.Equal(t, v1.Location, fork.Location)
	require.Equal(t, v1.FileSize, fork.FileSize)
	require.Equal(t, v1.ContentType, fork.ContentType)
	require.Nil(t, fork.SeriesID)
	require.Len(t, fork.Tags, 1)
	require.Equal(t, tag.ID, fork.Tags[0].ID)
	require.Len(t, fork.Groups, 1)
	require.Equal(t, related.ID, fork.Groups[0].ID)
	require.Len(t, fork.Notes, 1)
	require.Equal(t, note.ID, fork.Notes[0].ID)

	require.Len(t, fork.Versions, 1)
	require.Equal(t, 1, fork.Versions[0].VersionNumber)
	require.Equal(t, v1.Hash, fork.Versions[0].Hash)
	require.Equal(t, fmt.Sprintf("Forked from resource #%d version 1", source.ID), fork.Versions[0].Comment)
	require.NotNil(t, fork.CurrentVersionID)
	require.Equal(t, fork.Versions[0].ID, *fork.CurrentVersionID)

	// The source is untouched.
	var after models.Resource
	require.NoError(t, tc.DB.First(&after, source.ID).Error)
	require.Equal(t, v2.ID, *after.CurrentVersionID)
	require.Equal(t, v2.Hash, after.Hash)
	var sourceVersions int64
	require.NoError(t, tc.DB.Model(&models.ResourceVersion{}).Where("resource_id = ?", source.ID).Count(&sourceVersions).Error)
	require.EqualValues(t, 2, sourceVersions)
}

// Forking the current version gives two resources over one stored file.
// Deleting the source must leave the file for the fork.
func TestForkVersion_SharedFileSurvivesDeletingTheSource(t *testing.T) {
	tc := SetupTestEnv(t)
	source := newCompareResource(t, tc, "Shared Fork", "shared fork body")

	fork := loadFork(t, tc, forkVersion(tc, source.ID, currentVersionOf(t, tc, source.ID), nil))
	require.Equal(t, source.Hash, fork.Hash)
	require.Equal(t, source.Location, fork.Location)

	require.NoError(t, tc.AppCtx.DeleteResource(source.ID))
	exists, err := afero.Exists(tc.Fs, fork.Location)
	require.NoError(t, err)
	require.True(t, exists, "the fork's file was removed with the source")
}

func TestForkVersion_DoesNotJoinTheSeries(t *testing.T) {
	tc := SetupTestEnv(t)
	source, err := tc.AppCtx.AddResource(io.NopCloser(bytes.NewReader([]byte("series fork body"))), "s.txt",
		&query_models.ResourceCreator{ResourceQueryBase: query_models.ResourceQueryBase{Name: "In Series", SeriesSlug: "fork-series"}})
	require.NoError(t, err)
	require.NotNil(t, source.SeriesID)

	fork := loadFork(t, tc, forkVersion(tc, source.ID, currentVersionOf(t, tc, source.ID), nil))
	require.Nil(t, fork.SeriesID)
	require.JSONEq(t, `{}`, string(fork.OwnMeta))
}

func TestForkVersion_Errors(t *testing.T) {
	tc := SetupTestEnv(t)
	a := newCompareResource(t, tc, "Fork A", "fork a body")
	b := newCompareResource(t, tc, "Fork B", "fork b body")

	res := forkVersion(tc, a.ID, currentVersionOf(t, tc, b.ID), nil)
	require.Equal(t, http.StatusBadRequest, res.code, string(res.body))

	res = forkVersion(tc, a.ID, 999999, nil)
	require.Equal(t, http.StatusNotFound, res.code, string(res.body))

	var count int64
	require.NoError(t, tc.DB.Model(&models.Resource{}).Count(&count).Error)
	require.EqualValues(t, 2, count)
}

func TestForkVersion_HTMLRedirectsToTheFork(t *testing.T) {
	tc := SetupTestEnv(t)
	source := newCompareResource(t, tc, "Fork Redirect", "fork redirect body")

	res := forkVersion(tc, source.ID, currentVersionOf(t, tc, source.ID), map[string]string{"Accept": "text/html"})
	require.Equal(t, http.StatusSeeOther, res.code, string(res.body))
	var fork models.Resource
	require.NoError(t, tc.DB.Where("id <> ?", source.ID).First(&fork).Error)
	require.Equal(t, fmt.Sprintf("/resource?id=%d", fork.ID), res.location)
}

func TestForkVersion_ScopeAndRole(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildScopingFixture(t, tc)
	in := addCompareVersion(t, tc, f.rInID, 1, "text/plain", "")
	out := addCompareVersion(t, tc, f.rOutID, 1, "text/plain", "")
	require.NoError(t, tc.DB.Model(&models.Resource{ID: f.rInID}).Association("Groups").
		Append([]*models.Group{{ID: f.childID}, {ID: f.outsideID}}))
	require.NoError(t, tc.DB.Model(&models.Resource{ID: f.rInID}).Association("Notes").
		Append([]*models.Note{{ID: f.nInID}, {ID: f.nOutID}}))
	scoped := map[string]string{"Authorization": f.bearer}

	// Outside the subtree: not found, nothing created.
	res := forkVersion(tc, f.rOutID, out.ID, scoped)
	require.Equal(t, http.StatusNotFound, res.code, string(res.body))

	// Inside: the fork keeps only the groups and notes the caller can see.
	fork := loadFork(t, tc, forkVersion(tc, f.rInID, in.ID, scoped))
	require.Equal(t, f.childID, *fork.OwnerId)
	require.Len(t, fork.Groups, 1)
	require.Equal(t, f.childID, fork.Groups[0].ID)
	require.Len(t, fork.Notes, 1)
	require.Equal(t, f.nInID, fork.Notes[0].ID)

	// A guest cannot fork.
	guest := map[string]string{"Authorization": roleBearer(t, tc, models.RoleGuest)}
	res = forkVersion(tc, f.rInID, in.ID, guest)
	require.Equal(t, http.StatusForbidden, res.code, string(res.body))
}

func currentVersionOf(t *testing.T, tc *TestContext, resourceID uint) uint {
	t.Helper()
	var r models.Resource
	require.NoError(t, tc.DB.First(&r, resourceID).Error)
	require.NotNil(t, r.CurrentVersionID)
	return *r.CurrentVersionID
}
