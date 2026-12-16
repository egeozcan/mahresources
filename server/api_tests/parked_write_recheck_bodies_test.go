package api_tests

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"mahresources/models"
	"mahresources/server"
)

// parkRequestAs parks a request of any method after its first bytes. It is
// parkPostAs without the POST.
func parkRequestAs(t *testing.T, tc *TestContext, method, bearer, path, contentType, first string) func(rest string) *httptest.ResponseRecorder {
	t.Helper()
	return parkRequestOn(t, tc.Router, method, path, map[string]string{
		"Content-Type": contentType, "Accept": "application/json", "Authorization": bearer,
	}, nil, first)
}

// parkRequestOn parks a request to handler after its first bytes. The request
// is dispatched at once; the returned func sends the rest of the body.
func parkRequestOn(t *testing.T, handler http.Handler, method, path string, headers map[string]string, cookies []*http.Cookie, first string) func(rest string) *httptest.ResponseRecorder {
	t.Helper()
	pr, pw := io.Pipe()
	req := httptest.NewRequest(method, path, pr)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(rec, req)
		// A handler that refuses the body stops reading it; a blocked writer
		// must not wait on a reader that is gone.
		_ = pr.Close()
	}()
	write := func(chunk string, mayBeRefused bool) {
		t.Helper()
		wrote := make(chan error, 1)
		go func() {
			_, err := pw.Write([]byte(chunk))
			wrote <- err
		}()
		select {
		case err := <-wrote:
			if err != nil && !(mayBeRefused && errors.Is(err, io.ErrClosedPipe)) {
				t.Fatalf("write parked body: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the handler never read the parked body")
		}
	}
	write(first, false)
	return func(rest string) *httptest.ResponseRecorder {
		t.Helper()
		write(rest, true)
		_ = pw.Close()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("the parked request never completed")
		}
		return rec
	}
}

// shortenRecheckInterval makes every streamed read re-check the account, so a
// test needs no real one-second wait.
func shortenRecheckInterval(t *testing.T) {
	t.Helper()
	old := server.AccountRecheckInterval
	server.AccountRecheckInterval = time.Nanosecond
	t.Cleanup(func() { server.AccountRecheckInterval = old })
}

func listFiles(t *testing.T, fs afero.Fs) map[string]bool {
	t.Helper()
	files := map[string]bool{}
	require.NoError(t, afero.Walk(fs, "/", func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			files[p] = true
		}
		return nil
	}))
	return files
}

// A parked PUT whose body is JSON under a media type the middleware does not
// announce as JSON is still refused: the handler decodes it all the same.
func TestParkedSettingWithTextPlainBodyIsRefusedAfterDemotion(t *testing.T) {
	tc := setupAuthEnv(t)
	parkedID, parked := adminBearerWithID(t, tc, "parked-admin")
	_, other := adminBearerWithID(t, tc, "other-admin")
	before := tc.AppCtx.Settings().MaxUploadSize()

	send := parkRequestAs(t, tc, http.MethodPut, parked, "/v1/admin/settings/max_upload_size", "text/plain", `{"value":`)
	adminPost(t, tc, other, "/v1/user", fmt.Sprintf(`{"id":%d,"role":"user"}`, parkedID))
	rec := send(`"1048576"}`)

	require.Equal(t, http.StatusForbidden, rec.Code, "parked setting: %s", rec.Body.String())
	require.Equal(t, before, tc.AppCtx.Settings().MaxUploadSize())
}

// A multipart import streams, so the account is re-read as its bytes arrive.
func TestParkedImportIsRefusedAfterDemotion(t *testing.T) {
	shortenRecheckInterval(t)
	tc := setupAuthEnv(t)
	unpinConnections(t, tc)
	parkedID, parked := adminBearerWithID(t, tc, "parked-admin")
	_, other := adminBearerWithID(t, tc, "other-admin")

	body, ct := makeMultipartUpload(t, "file", "export.tar", bytes.Repeat([]byte("x"), 4096), nil)
	raw := body.String()
	send := parkRequestAs(t, tc, http.MethodPost, parked, "/v1/groups/import/parse", ct, raw[:20])
	adminPost(t, tc, other, "/v1/user", fmt.Sprintf(`{"id":%d,"role":"user"}`, parkedID))
	rec := send(raw[20:])

	require.Equal(t, http.StatusForbidden, rec.Code, "parked import: %s", rec.Body.String())
	require.NotContains(t, rec.Body.String(), "jobId")
}

// A request to a public path is not pre-read.
func TestAccountRecheckSkipsPublicPaths(t *testing.T) {
	tc := setupAuthEnv(t)
	rec := doReq(tc, http.MethodPost, "/v1/auth/login", map[string]string{
		"Content-Type": "application/json", "Accept": "application/json",
	}, nil, bytes.NewReader([]byte(`{"username":"nobody","password":"wrong"}`)))
	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
}

var _ = multipart.NewWriter
var _ = models.RoleUser

// unpinConnections lifts setupAuthEnv's single-connection pin: a streamed body's
// re-check is a second query issued while the handler's request is in flight.
func unpinConnections(t *testing.T, tc *TestContext) {
	t.Helper()
	sqlDB, err := tc.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
}
