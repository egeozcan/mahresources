package http_utils

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mahresources/constants"
	"mahresources/schemaconcrete"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// ErrInvalidSortColumn is returned when a sort column does not exist in the database.
var ErrInvalidSortColumn = errors.New("invalid sort column")

// IsDateFilterError checks whether an error wraps the ErrInvalidDateFilter sentinel
// from the database_scopes package. When true, the handler should return HTTP 400.
func IsDateFilterError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "invalid date filter value")
}

// IsColumnError checks whether an error is a database "no such column" error
// (from SQLite) or "column ... does not exist" (from Postgres).
// When true, the raw error should not be exposed to the client.
func IsColumnError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "no such column") ||
		strings.Contains(msg, "does not exist")
}

func GetIntQueryParameter(request *http.Request, paramName string, defVal int64) int64 {
	paramFromRes := GetQueryParameter(request, paramName, "")

	if paramFromRes == "" {
		return defVal
	}

	param, err := strconv.ParseInt(paramFromRes, 10, 0)

	if err != nil {
		return defVal
	}

	return param
}

func GetUIntQueryParameter(request *http.Request, paramName string, defVal uint) uint {
	paramFromRes := GetQueryParameter(request, paramName, "")

	if paramFromRes == "" {
		return defVal
	}

	param, err := strconv.ParseUint(paramFromRes, 10, 0)

	if err != nil {
		return defVal
	}

	return uint(param)
}

// GetUIntFormValue reads a uint parameter from the request using FormValue,
// which checks URL query parameters, application/x-www-form-urlencoded bodies,
// and multipart/form-data bodies. Returns defVal if the parameter is missing or
// cannot be parsed.
func GetUIntFormValue(request *http.Request, paramName string, defVal uint) uint {
	// Go's FormValue only parses bodies for POST/PUT/PATCH. For DELETE
	// (and other methods) we need to manually parse the body first.
	if request.Method == http.MethodDelete && request.PostForm == nil {
		ct := request.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "application/x-www-form-urlencoded") && request.Body != nil {
			bodyBytes, err := io.ReadAll(request.Body)
			if err == nil {
				request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
				if parsed, err := url.ParseQuery(string(bodyBytes)); err == nil {
					request.PostForm = parsed
				}
			}
		}
	}

	val := request.FormValue(paramName)
	if val == "" {
		return defVal
	}

	parsed, err := strconv.ParseUint(val, 10, 0)
	if err != nil {
		return defVal
	}

	return uint(parsed)
}

func RedirectIfHTMLAccepted(writer http.ResponseWriter, request *http.Request, defaultURL string) bool {
	requestedBackUrl := GetQueryParameter(request, "redirect", "")

	if requestedBackUrl != "" && IsSafeLocalPath(requestedBackUrl) {
		http.Redirect(writer, request, requestedBackUrl, http.StatusSeeOther)

		return true
	}

	backUrl := defaultURL

	if defaultURL == "" {
		backUrl = request.Referer()
	}

	if backUrl == "" {
		return false
	}

	if RequestAcceptsHTML(request) {
		http.Redirect(writer, request, backUrl, http.StatusSeeOther)

		return true
	}

	return false
}

func RemoveValue(items []string, item string) []string {
	var newItems []string

	for _, i := range items {
		if i != item {
			newItems = append(newItems, i)
		}
	}

	return newItems
}

// SanitizeSchemaError rewrites raw gorilla/schema conversion errors into
// user-friendly messages. If the error is not a schema error, it is returned
// unchanged.
func SanitizeSchemaError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if !strings.Contains(msg, "schema: error converting value") &&
		!strings.Contains(msg, "schema: invalid path") {
		return err
	}
	return fmt.Errorf("invalid value for %s: must be a valid number", extractSchemaFieldName(msg))
}

// extractSchemaFieldName extracts the quoted field name from a gorilla/schema
// error message like `schema: error converting value for "id"` or
// `schema: error converting value for index 0 of "Tags"`.
func extractSchemaFieldName(msg string) string {
	// Look for the last quoted string in the message
	lastQuote := strings.LastIndex(msg, "\"")
	if lastQuote <= 0 {
		return "parameter"
	}
	penultimateQuote := strings.LastIndex(msg[:lastQuote], "\"")
	if penultimateQuote < 0 {
		return "parameter"
	}
	return "\"" + msg[penultimateQuote+1:lastQuote] + "\""
}

// HandleFormError writes an appropriate error response for a form submission.
//
// For HTML-accepting requests (browser forms), it 302-redirects to redirectURL
// with the submitted form values preserved as query parameters and an "error"
// param containing the user-facing message. For JSON-accepting requests or
// .json URL suffixes, it delegates to HandleError (preserves JSON 400 behaviour).
//
// BH-006: native form POST errors previously rendered a bare error page,
// discarding all user input. This helper keeps the user on the create/edit
// form with their data intact (Post-Redirect-Get pattern).
// sensitiveFormFields are never round-tripped through a redirect URL, whatever
// case the form spells them in.
var sensitiveFormFields = map[string]bool{
	"password":           true,
	"newpassword":        true,
	"currentpassword":    true,
	"confirmpassword":    true,
	"token":              true,
	"apitoken":           true,
	"csrf_token":         true,
	"create_admin_token": true,
}

func isSensitiveFormField(name string) bool {
	return sensitiveFormFields[strings.ToLower(name)]
}

func HandleFormError(w http.ResponseWriter, r *http.Request, redirectURL string, err error, form url.Values) {
	HandleFormErrorWithStatus(w, r, redirectURL, err, form, http.StatusBadRequest)
}

// HandleFormErrorWithStatus is HandleFormError for a caller that already knows
// the status its error deserves. The browser path is identical; only the JSON
// fallback differs, which matters where an error maps to something other than
// 400 (a duplicate username is a 409, a missing user a 404).
func HandleFormErrorWithStatus(w http.ResponseWriter, r *http.Request, redirectURL string, err error, form url.Values, statusCode int) {
	// A subtree lookup failure is the server's, and its cause must not reach
	// the redirect URL: HandleError answers it with the generic 500.
	if IsScopeUnavailable(err) || !RequestAcceptsHTML(r) || strings.HasSuffix(r.URL.Path, ".json") {
		HandleError(err, w, r, statusCode)
		return
	}

	q := url.Values{}
	for k, vs := range form {
		// Never echo sensitive fields back via URL. Matched case-insensitively:
		// the admin create-user form spells its field "password", so an
		// exact-case check would have echoed the password into the address bar
		// the moment that form started using this helper.
		if isSensitiveFormField(k) {
			continue
		}
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	q.Set("error", err.Error())

	sep := "?"
	if strings.Contains(redirectURL, "?") {
		sep = "&"
	}
	http.Redirect(w, r, redirectURL+sep+q.Encode(), http.StatusFound)
}

// HTMLErrorRenderer renders an error as a full page in the application's own
// chrome. It is installed once at router construction (server/routes.go) rather
// than imported, because http_utils cannot depend on template_handlers:
// template_context_providers already imports http_utils, so a direct dependency
// would be an import cycle.
type HTMLErrorRenderer func(writer http.ResponseWriter, request *http.Request, statusCode int, message string)

var (
	htmlErrorRendererMu sync.RWMutex
	htmlErrorRenderer   HTMLErrorRenderer
)

// SetHTMLErrorRenderer installs the renderer HandleError uses for HTML-accepting
// requests. With none installed — a package used on its own, or a test that never
// builds a router — HandleError falls back to the self-contained document below,
// so http_utils stays usable without the template layer.
func SetHTMLErrorRenderer(renderer HTMLErrorRenderer) {
	htmlErrorRendererMu.Lock()
	defer htmlErrorRendererMu.Unlock()
	htmlErrorRenderer = renderer
}

func currentHTMLErrorRenderer() HTMLErrorRenderer {
	htmlErrorRendererMu.RLock()
	defer htmlErrorRendererMu.RUnlock()
	return htmlErrorRenderer
}

// errScopeUnavailable is the public text for a subtree lookup failure.
var errScopeUnavailable = errors.New("your group access could not be resolved")

// ScopeUnavailableMessage is the text a response shows for a group-limited
// principal's subtree that could not be read; the cause stays in the log.
var ScopeUnavailableMessage = errScopeUnavailable.Error()

// IsScopeUnavailable reports whether err is a group-limited principal's
// subtree that could not be read (application_context marks it). It is the
// server's failure whatever status a handler picked for its own errors.
func IsScopeUnavailable(err error) bool {
	var scopeErr interface{ ScopeUnavailable() bool }
	return errors.As(err, &scopeErr) && scopeErr.ScopeUnavailable()
}

func HandleError(err error, writer http.ResponseWriter, request *http.Request, responseCode int) {
	err = SanitizeSchemaError(err)
	fmt.Printf("\n[ERROR]: %v\n", err)
	// A group-limited principal's subtree that could not be read is the
	// server's failure, whatever status the handler picked for its own errors
	// (often 404). Its cause stays in the log above.
	if IsScopeUnavailable(err) {
		err = errScopeUnavailable
		responseCode = http.StatusInternalServerError
	}
	var ve *schemaconcrete.ViolationError
	isViolation := errors.As(err, &ve)
	if isViolation {
		responseCode = http.StatusBadRequest
	}

	if RequestAcceptsHTML(request) {
		// BH-WS3 (findings 16/92, 56/91, 34, 119): a rejected form POST used to
		// land the reader on a chrome-less document whose only way out was
		// javascript:history.back(). Render the app's own error page instead.
		if renderer := currentHTMLErrorRenderer(); renderer != nil {
			renderer(writer, request, responseCode, err.Error())
			return
		}

		writer.Header().Set("Content-Type", "text/html")
		writer.WriteHeader(responseCode)
		_, _ = fmt.Fprintf(writer, `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Error %d</title>
    <link rel="stylesheet" href="/public/tailwind.css">
    <link rel="stylesheet" href="/public/index.css">
    <style>
        .error-container { max-width: 40rem; margin: 4rem auto; padding: 2rem; }
        .error-heading { font-size: 1.5rem; font-weight: 700; color: #991b1b; margin-bottom: 1rem; }
        .error-detail { background: #fef2f2; border: 1px solid #fecaca; border-radius: 0.5rem; padding: 1rem; }
        .error-detail code { font-size: 0.875rem; color: #7f1d1d; white-space: pre-wrap; word-break: break-word; }
        .error-back { margin-top: 1.5rem; }
        .error-back a { color: #2563eb; text-decoration: underline; }
    </style>
</head>
<body>
    <div class="error-container">
        <h1 class="error-heading">An error has occurred</h1>
        <div class="error-detail"><pre><code>%v</code></pre></div>
        <p class="error-back"><a href="javascript:history.back()">Go back</a></p>
    </div>
</body>
</html>`, responseCode, html.EscapeString(err.Error()))
		return
	}

	writer.Header().Set("Content-Type", constants.JSON)
	writer.WriteHeader(responseCode)
	if isViolation {
		payload := map[string]any{
			"error": err.Error(),
			"code":  "concrete_schema_violation",
		}
		if ve.CarrierType != "" {
			payload["carrierType"] = ve.CarrierType
		}
		if ve.CarrierID != 0 {
			payload["carrierId"] = ve.CarrierID
		}
		if ve.CarrierName != "" {
			payload["carrierName"] = ve.CarrierName
		}
		if ve.EntityType != "" {
			payload["entityType"] = ve.EntityType
		}
		if ve.EntityID != 0 {
			payload["entityId"] = ve.EntityID
		}
		if len(ve.Violations) > 0 {
			payload["violations"] = ve.Violations
		}
		if len(ve.EntityViolations) > 0 {
			payload["entityViolations"] = ve.EntityViolations
		}
		_ = json.NewEncoder(writer).Encode(payload)
		return
	}
	_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
}

// IsSafeLocalPath reports whether raw is a same-site absolute path that is safe
// to use as a redirect target or link. It rejects absolute URLs, scheme-relative
// ("//host") targets, and any backslash or control character: browsers following
// the WHATWG URL rules treat a backslash as "/" in http(s) URLs, so "/\host"
// becomes the cross-origin "//host" even though Go's url.Parse sees a plain path.
// A percent-encoded backslash ("%5C") stays a local path and is accepted.
func IsSafeLocalPath(raw string) bool {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if c := raw[i]; c == '\\' || c < 0x20 || c == 0x7f {
			return false
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return false
	}
	return true
}

// TemplateRequestWantsJSON reports whether a template route answers this request
// with its page context as JSON rather than a rendered page: a `.json` path, or
// an Accept header that names JSON at all, whatever else it names. It is the
// renderer's own rule, and a page route that redirects must exempt exactly these
// requests, so there is one copy of it.
func TemplateRequestWantsJSON(request *http.Request) bool {
	return strings.HasSuffix(request.URL.Path, ".json") || strings.Contains(request.Header.Get("Accept"), constants.JSON)
}

// RequestAcceptsHTML reports whether the request's Accept header includes text/html.
func RequestAcceptsHTML(request *http.Request) bool {
	accepts := request.Header["Accept"]

	if len(accepts) == 0 {
		return false
	}

	for _, val := range accepts {

		if strings.Contains(val, "text/html") {
			return true
		}
	}

	return false
}

// maxPage is a safe upper bound that prevents integer overflow when computing
// offset = (page-1) * perPage.  For perPage up to 200 (the template-layer
// maximum), (maxPage-1)*200 is well within int64 range.
const maxPage int64 = 1_000_000_000

// GetPageParameter returns the "page" query parameter, clamped to [1, maxPage].
// The upper bound prevents integer overflow when computing pagination offsets.
func GetPageParameter(request *http.Request) int64 {
	page := GetIntQueryParameter(request, "page", 1)
	if page < 1 {
		page = 1
	}
	if page > maxPage {
		page = maxPage
	}
	return page
}

// SetPaginationHeaders sets standard pagination response headers.
// totalCount of -1 means the total is unknown (header will not be set).
func SetPaginationHeaders(writer http.ResponseWriter, page, perPage int, totalCount int64) {
	writer.Header().Set("X-Page", strconv.Itoa(page))
	writer.Header().Set("X-Per-Page", strconv.Itoa(perPage))
	if totalCount >= 0 {
		writer.Header().Set("X-Total-Count", strconv.FormatInt(totalCount, 10))
	}
}

// GetUIntFormParameter reads a uint parameter from the request body
// (form-encoded) first, then falls back to URL query string. Unlike
// http.Request.FormValue, this explicitly parses the body for all HTTP
// methods including DELETE, which Go's standard library skips.
func GetUIntFormParameter(request *http.Request, paramName string, defVal uint) uint {
	// Ensure the form body is parsed for all methods. Go's ParseForm only
	// reads the body for POST, PUT, and PATCH, so for DELETE (and other
	// methods) we need to parse it manually.
	if request.PostForm == nil {
		ct := request.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
			if request.Body != nil {
				bodyBytes, err := io.ReadAll(request.Body)
				if err == nil {
					// Restore the body so it can be read again if needed
					request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
					parsed, err := url.ParseQuery(string(bodyBytes))
					if err == nil {
						request.PostForm = parsed
					}
				}
			}
		}
	}

	// Check POST body first, then URL query string
	val := ""
	if request.PostForm != nil {
		val = request.PostForm.Get(paramName)
	}
	if val == "" {
		val = request.URL.Query().Get(paramName)
	}
	if val == "" {
		return defVal
	}
	param, err := strconv.ParseUint(val, 10, 0)
	if err != nil {
		return defVal
	}
	return uint(param)
}

func GetQueryParameter(request *http.Request, paramName string, defVal string) string {
	paramFromRes := request.URL.Query().Get(paramName)

	if paramFromRes != "" {
		return paramFromRes
	}

	return defVal
}

// IsURLEncodedForm reports whether a Content-Type header value names
// application/x-www-form-urlencoded, exactly as net/http's ParseForm decides
// it: ParseForm takes the media type as the text before the first ';',
// trimmed and lowercased, and parses the body whatever the parameters after it
// hold (a malformed or duplicated charset included). A type that merely starts
// with the form type does not match.
func IsURLEncodedForm(contentType string) bool {
	base, _, _ := strings.Cut(contentType, ";")
	return strings.EqualFold(strings.TrimSpace(base), "application/x-www-form-urlencoded")
}
