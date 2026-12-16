package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/server/http_utils"
	"mahresources/shortcodes"
)

// withRequestPrincipal stores the principal on ctx, and with it what a template
// rendered for that principal may print: a credential field such as a note's
// share token only for a principal that may share (CanWrite, the capability
// POST /v1/note/share demands, #107) and is not group-limited (#156: whether a
// limited principal may hold a token depends on the note's reach, which
// GET /v1/note and the note page decide through ShareTokenFor). See
// auth.Principal.MayRenderCredentialFields. Every template surface renders from
// this context, so the shortcode resolver answers the same on all of them.
func withRequestPrincipal(ctx context.Context, p *auth.Principal) context.Context {
	ctx = auth.WithPrincipal(ctx, p)
	return shortcodes.WithCredentialFieldsVisible(ctx, p.MayRenderCredentialFields())
}

// withAuthentication resolves the request principal (from a Bearer API token or
// the session cookie) and stores it on the request context. When auth is
// disabled every request runs as an implicit administrator. When auth is enabled
// and no valid principal is present, protected paths are rejected: HTML
// navigations are redirected to /login, API/JSON requests get a 401.
func withAuthentication(appCtx *application_context.MahresourcesContext, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !appCtx.AuthEnabled() {
			// Build the no-auth principal from the root admin so /v1/auth/me and
			// plugin DescribeContext report the real root identity (they read
			// p.Username/p.Role, not just p.UserID). SuperUser stays true, so all
			// no-auth authorization is preserved. Auto-create guarantees a root
			// admin at startup, so this normally always resolves; on error, log
			// loudly and fall back to the system principal (creates then stamp NULL,
			// but the failure is observable rather than silent).
			principal, err := appCtx.RootAdminPrincipal()
			if err != nil {
				log.Printf("WARNING: no-auth request could not resolve root admin principal: %v; "+
					"falling back to anonymous system principal", err)
				principal = auth.SystemPrincipal()
			}
			r = r.WithContext(withRequestPrincipal(r.Context(), principal))
			next.ServeHTTP(w, r)
			return
		}

		principal, csrfToken, mechanism := resolvePrincipal(appCtx, r)
		if principal != nil {
			ctx := withRequestPrincipal(r.Context(), principal)
			ctx = auth.WithAuthenticationMechanism(ctx, mechanism)
			if csrfToken != "" {
				ctx = auth.WithCSRFToken(ctx, csrfToken)
			}
			r = r.WithContext(ctx)
			next.ServeHTTP(w, r)
			return
		}

		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		// Unauthenticated request to a protected path.
		if wantsJSONResponse(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "authentication required"})
			return
		}
		dest := "/login"
		if r.Method == http.MethodGet && r.URL.Path != "/" {
			dest = "/login?next=" + url.QueryEscape(r.URL.RequestURI())
		}
		http.Redirect(w, r, dest, http.StatusFound)
	})
}

// resolvePrincipal attempts to identify the caller from a Bearer API token first
// (non-browser clients), then the session cookie. Returns a nil principal when
// neither yields a valid, enabled account. The second return value is the
// session's CSRF token, set only for cookie-authenticated requests ("" for
// Bearer, which carries no ambient cookie and is exempt from CSRF).
func resolvePrincipal(appCtx *application_context.MahresourcesContext, r *http.Request) (*auth.Principal, string, auth.AuthenticationMechanism) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		raw := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		if user, _, err := appCtx.ValidateApiToken(raw); err == nil {
			if !acceptAccountRole(user) {
				return nil, "", ""
			}
			return auth.FromUser(user), "", auth.AuthenticationMechanismBearer
		}
		// An explicit but invalid bearer token is a failed auth attempt; do not
		// fall through to cookie resolution.
		return nil, "", ""
	}
	if c, err := r.Cookie(appCtx.SessionCookieName()); err == nil {
		if user, session, err := appCtx.ValidateSession(c.Value); err == nil {
			if !acceptAccountRole(user) {
				return nil, "", ""
			}
			return auth.FromUser(user), session.CsrfToken, auth.AuthenticationMechanismCookie
		}
	}
	return nil, "", ""
}

// refusedAccountLogInterval is how often the refusal of one invalid account is
// logged: every request it makes is refused, and logging each would flood the
// log.
const refusedAccountLogInterval = 10 * time.Minute

var (
	// refusedAccountLogged maps an account id to when its refusal was last
	// logged. It holds at most one entry per stored account.
	refusedAccountLogged   sync.Map
	refusedAccountLogClock = time.Now
)

// acceptAccountRole refuses an account whose stored role is not a known one.
// No write path stores such a role; a restore or a direct SQL edit can, and the
// account is then treated as unauthenticated rather than as a reader of
// whatever a role-less principal happens to reach. The refusal is logged at
// most once per account per refusedAccountLogInterval.
func acceptAccountRole(user *models.User) bool {
	if auth.ValidAccountRole(user) {
		return true
	}
	if user != nil {
		now := refusedAccountLogClock()
		last, seen := refusedAccountLogged.Load(user.ID)
		if !seen || now.Sub(last.(time.Time)) >= refusedAccountLogInterval {
			refusedAccountLogged.Store(user.ID, now)
			log.Printf("auth: refusing account %d (%q): stored role %q or a zero scope group is not a valid account", user.ID, user.Username, user.Role)
		}
	}
	return false
}

// isPublicPath lists the paths reachable without authentication so a logged-out
// user can reach the login page and its assets.
func isPublicPath(p string) bool {
	switch {
	case p == "/login":
		return true
	case p == "/v1/auth/login":
		return true
	case p == "/favicon.ico":
		return true
	case strings.HasPrefix(p, "/public/"):
		return true
	default:
		return false
	}
}

// wantsJSONResponse reports whether an unauthenticated request should receive a
// JSON 401 rather than an HTML redirect. API routes and explicit JSON requests
// get JSON; browser navigations (which accept text/html) get a redirect.
func wantsJSONResponse(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasSuffix(r.URL.Path, ".json") {
		return true
	}
	return !http_utils.RequestAcceptsHTML(r)
}

// setSessionCookie writes the session cookie for a freshly-minted session.
func setSessionCookie(w http.ResponseWriter, appCtx *application_context.MahresourcesContext, rawToken string) {
	ttl := appCtx.SessionTTL()
	http.SetCookie(w, &http.Cookie{
		Name:     appCtx.SessionCookieName(),
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   appCtx.SessionCookieSecure(),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	})
}

// clearSessionCookie expires the session cookie on logout.
func clearSessionCookie(w http.ResponseWriter, appCtx *application_context.MahresourcesContext) {
	http.SetCookie(w, &http.Cookie{
		Name:     appCtx.SessionCookieName(),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   appCtx.SessionCookieSecure(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}
