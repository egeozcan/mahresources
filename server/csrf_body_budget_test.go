package server

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mahresources/application_context"
	"mahresources/models"
)

func TestHoldInMemoryCountsAgainstTheMemoryBudget(t *testing.T) {
	sp := testSpooler(t, 1024, 4096, 1<<20)
	held, body, err := sp.holdInMemory(strings.NewReader("a=1&b=2"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "a=1&b=2" || held.size != 7 || sp.memoryInUse() != 7 {
		t.Fatalf("body %q size %d memory %d", body, held.size, sp.memoryInUse())
	}
	if got, ok := sp.heldInMemory(held); !ok || got != held {
		t.Fatal("heldInMemory did not recognise an unread held body")
	}
	if _, ok := testSpooler(t, 1024, 4096, 1<<20).heldInMemory(held); ok {
		t.Fatal("another spooler adopted the body")
	}
	if readAllSpooled(t, held) != "a=1&b=2" {
		t.Fatal("held body replays wrong bytes")
	}
	if _, ok := sp.heldInMemory(held); ok {
		t.Fatal("a body already read from was adopted")
	}
	_ = held.Close()
	_ = held.Close()
	if sp.memoryInUse() != 0 {
		t.Fatalf("memory in use after close %d", sp.memoryInUse())
	}
}

func TestHoldInMemoryRefusesPastItsLimitAndTheBudget(t *testing.T) {
	sp := testSpooler(t, 1024, 100, 1<<20)
	if _, _, err := sp.holdInMemory(strings.NewReader(strings.Repeat("x", 51)), 50); !errors.Is(err, errSpoolTooLarge) {
		t.Fatalf("past the limit: %v, want errSpoolTooLarge", err)
	}
	first, _, err := sp.holdInMemory(strings.NewReader(strings.Repeat("x", 60)), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, _, err := sp.holdInMemory(strings.NewReader(strings.Repeat("y", 60)), 1000); !errors.Is(err, errSpoolBusy) {
		t.Fatalf("past the memory budget: %v, want errSpoolBusy", err)
	}
	if sp.memoryInUse() != 60 {
		t.Fatalf("a refused body kept %d bytes held", sp.memoryInUse()-60)
	}
}

// csrfBudgetChain is the part of the server's chain that matters here: the
// CSRF check reads an urlencoded body, and the account recheck that follows
// must take that body over rather than read and hold it a second time.
func csrfBudgetChain(t *testing.T, handler http.HandlerFunc) (http.Handler, *http.Cookie, string) {
	t.Helper()
	appCtx := newRunAccessContext(t, true)
	appCtx.Config.SessionTTL = time.Hour
	user, err := appCtx.CreateUser(&application_context.UserInput{Username: "ed", Password: "password1", Role: models.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	raw, session, err := appCtx.CreateSession(user.ID, time.Hour, "test", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	chain := withAuthentication(appCtx, withAuthenticatedAt(withCSRFProtection(appCtx, withAccountRecheckAfterBody(appCtx, handler))))
	return chain, &http.Cookie{Name: appCtx.SessionCookieName(), Value: raw}, session.CsrfToken
}

// useSpooler swaps requestBodySpooler for sp for the rest of the test.
func useSpooler(t *testing.T, sp *bodySpooler) {
	t.Helper()
	prev := requestBodySpooler
	requestBodySpooler = sp
	t.Cleanup(func() { requestBodySpooler = prev })
}

// The urlencoded body the CSRF check buffers counts against the request body
// memory budget, once: the account recheck replays the same bytes instead of
// copying them, and the budget is given back when the request ends (#98). The
// budget here fits one copy of the body and no disk, so a second copy would be
// refused with 503.
func TestCSRFUrlencodedBodyIsHeldOnceWithinTheSpoolBudget(t *testing.T) {
	var inHandler int64
	var gotBody string
	var gotLength int64
	chain, cookie, token := csrfBudgetChain(t, func(w http.ResponseWriter, r *http.Request) {
		inHandler = requestBodySpooler.memoryInUse()
		b, _ := io.ReadAll(r.Body)
		gotBody, gotLength = string(b), r.ContentLength
		w.WriteHeader(http.StatusNoContent)
	})
	body := "csrf_token=" + url.QueryEscape(token) + "&name=" + strings.Repeat("n", 100_000)
	sp := testSpooler(t, 1<<20, int64(len(body))+100, 0)
	useSpooler(t, sp)
	req := httptest.NewRequest(http.MethodPost, "/v1/tag", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	chain.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if gotBody != body || gotLength != int64(len(body)) {
		t.Fatalf("handler got %d bytes (ContentLength %d), want %d", len(gotBody), gotLength, len(body))
	}
	if inHandler != int64(len(body)) {
		t.Fatalf("budget held during the handler: %d bytes, want %d (once)", inHandler, len(body))
	}
	if after := sp.memoryInUse(); after != 0 {
		t.Fatalf("budget after the request: %d, want 0", after)
	}
}

// With the memory budget spent, the CSRF check cannot hold the body (it has no
// disk to spill to) and answers 503 with Retry-After, as the spool does.
func TestCSRFUrlencodedBodyPastTheMemoryBudgetIs503(t *testing.T) {
	chain, cookie, token := csrfBudgetChain(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("the handler ran without its body held")
	})
	useSpooler(t, testSpooler(t, 1<<20, 100, 1<<20))
	req := httptest.NewRequest(http.MethodPost, "/v1/tag", strings.NewReader("csrf_token="+url.QueryEscape(token)+"&name="+strings.Repeat("n", 200)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	chain.ServeHTTP(rr, req)
	if rr.Code != http.StatusServiceUnavailable || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("status %d (Retry-After %q), want 503 with Retry-After", rr.Code, rr.Header().Get("Retry-After"))
	}
	if requestBodySpooler.memoryInUse() != 0 {
		t.Fatalf("a refused body kept %d bytes held", requestBodySpooler.memoryInUse())
	}
}

// An urlencoded body past the size the CSRF check reads is refused as too
// large, not as a missing token.
func TestCSRFUrlencodedBodyPastTheLimitIs413(t *testing.T) {
	chain, cookie, token := csrfBudgetChain(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("the handler ran for an oversized body")
	})
	sp := testSpooler(t, spoolPerRequestMemory, spoolTotalMemory, spoolTotalDisk)
	useSpooler(t, sp)
	body := "csrf_token=" + url.QueryEscape(token) + "&name=" + strings.Repeat("n", maxURLEncodedCSRFBody)
	req := httptest.NewRequest(http.MethodPost, "/v1/tag", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	chain.ServeHTTP(rr, req)
	if rr.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413: %s", rr.Code, rr.Body.String())
	}
	if after := sp.memoryInUse(); after != 0 {
		t.Fatalf("budget after the refusal: %d, want 0", after)
	}
}

func TestWriteCSRFBodyError(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
	}{
		{errSpoolTooLarge, http.StatusRequestEntityTooLarge},
		{&http.MaxBytesError{Limit: 10}, http.StatusRequestEntityTooLarge},
		{errSpoolBusy, http.StatusServiceUnavailable},
		{io.ErrUnexpectedEOF, http.StatusBadRequest},
	} {
		rr := httptest.NewRecorder()
		writeCSRFBodyError(rr, c.err)
		if rr.Code != c.code {
			t.Errorf("%v: %d, want %d", c.err, rr.Code, c.code)
		}
		if c.code == http.StatusServiceUnavailable && rr.Header().Get("Retry-After") == "" {
			t.Error("503 without Retry-After")
		}
	}
}
