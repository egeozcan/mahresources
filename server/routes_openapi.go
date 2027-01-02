package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"time"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/server/api_handlers"
	"mahresources/server/openapi"
	"mahresources/server/template_presets"
)

// RegisterAPIRoutesWithOpenAPI registers all API routes with the OpenAPI registry.
// This function is called by the openapi-gen CLI tool to generate the spec.
func RegisterAPIRoutesWithOpenAPI(registry *openapi.Registry) {
	// Authentication
	registerAuthRoutes(registry)

	// Users & account management
	registerUserAccountRoutes(registry)
	registerSavedSearchRoutes(registry)
	registerAssistantOpenAPI(registry)

	// Notes
	registerNoteRoutes(registry)

	// NoteTypes
	registerNoteTypeRoutes(registry)

	// Note Sharing
	registerNoteShareRoutes(registry)
	registerNoteAppOwnerRoutesOpenAPI(registry)

	// Note Blocks
	registerBlockRoutes(registry)

	// Groups
	registerGroupRoutes(registry)

	// Relations
	registerRelationRoutes(registry)

	// Resources
	registerResourceRoutes(registry)

	// Resource Versions
	registerVersionRoutes(registry)

	// Series
	registerSeriesRoutes(registry)

	// Tags
	registerTagRoutes(registry)
	registerDescriptionPreviewRoutes(registry)

	// Categories
	registerCategoryRoutes(registry)

	// Resource Categories
	registerResourceCategoryRoutes(registry)

	// Template Revisions of all three carrier types
	registerTemplateRevisionRoutes(registry)

	// Concrete schema conflict routes for carriers and entities
	registerSchemaConflictRoutes(registry)

	// Template Partials
	registerTemplatePartialRoutes(registry)

	// Queries
	registerQueryRoutes(registry)

	// Search
	registerSearchRoutes(registry)

	// MRQL (Mahresources Query Language)
	registerMRQLRoutes(registry)

	// Logs
	registerLogRoutes(registry)

	// Downloads
	registerDownloadRoutes(registry)
	if canonicalJobAPICutoverComplete {
		registerCanonicalJobRoutesOpenAPI(registry)
	}

	// Exports
	registerExportRoutes(registry)

	// Imports
	registerImportRoutes(registry)

	// Plugins
	registerPluginRoutes(registry)

	// Admin
	registerAdminRoutes(registry)

	// Timeline
	registerTimelineRoutes(registry)
}

// registerCanonicalJobRoutesOpenAPI mirrors registerCanonicalJobRoutes. Keep
// this behind the same Task 17 gate so the generated public contract does not
// advertise endpoints before their complete-Kind and retirement readiness
// checks pass.
func registerCanonicalJobRoutesOpenAPI(r *openapi.Registry) {
	// Array items use partial schemas; these DTOs are flat, so their partial
	// form is their whole wire shape.
	r.SetPartialFields("JobMetricResponse", "Key", "Label", "Value", "Total", "Unit", "Graph")
	r.SetPartialFields("JobSeriesPointResponse", "T", "C", "R", "V")
	r.RegisterSchemaType(reflect.TypeOf(api_handlers.JobSnapshotResponse{}))
	r.RegisterSchemaType(reflect.TypeOf(api_handlers.JobProgressFrame{}))
	r.RegisterSchemaType(reflect.TypeOf(api_handlers.JobSummaryExportRequest{}))
	filterParams := canonicalJobFilterQueryParams()
	listParams := append(append([]openapi.QueryParam(nil), filterParams...),
		openapi.QueryParam{Name: "cursor", Type: "string", Description: "Opaque keyset cursor returned by the prior page."},
		openapi.QueryParam{Name: "limit", Type: "integer", Description: "Page size, bounded by the server."},
	)
	listOnlyParams := append(append([]openapi.QueryParam(nil), listParams...),
		openapi.QueryParam{Name: "include", Type: "string", Description: "Set to progressSeries to include each Job's bounded progress history (progress.series). Any other value is refused with 400."},
		openapi.QueryParam{Name: "order", Type: "string", Description: "accepted (the default) lists newest accepted first; stateEntered lists by when each Job entered its current state (stateEnteredAt), newest first. A cursor continues the order it was issued in; naming another order beside it is refused with 400."},
	)
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/jobs", OperationID: "listCanonicalJobs",
		Summary: "List visible canonical Jobs", Tags: []string{"jobs"},
		ExtraQueryParams: listOnlyParams, ResponseType: reflect.TypeOf(api_handlers.JobListResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       jobAPIErrorResponses(),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/jobs/summary", OperationID: "summarizeCanonicalJobs",
		Summary: "Summarize visible Jobs over a bounded window", Tags: []string{"jobs"},
		ExtraQueryParams: append(append([]openapi.QueryParam(nil), filterParams...),
			openapi.QueryParam{Name: "window", Type: "string", Description: "Positive duration, at most 90 days; defaults to 30 days."},
		),
		ResponseType:         reflect.TypeOf(api_handlers.JobSummaryResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       jobAPIErrorResponses(),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/jobs/summary/export", OperationID: "exportCanonicalJobSummary",
		Summary: "Queue a filtered long-range Job summary export", Tags: []string{"jobs"},
		Description: "Accepts an owner-visible durable Job for CSV or JSON aggregate export. The range must exceed the interactive 90-day limit; list filters are accepted as query parameters, except the `partial` state and the inbound relationship filters, which are refused with 400 because an export's filter is stored and may be run by a worker from an older release that does not know them.",
		RequestType: reflect.TypeOf(api_handlers.JobSummaryExportRequest{}), RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ExtraQueryParams: summaryExportFilterQueryParams(filterParams),
		ResponseType:     reflect.TypeOf(api_handlers.JobSummaryExportResponse{}), SuccessStatus: http.StatusAccepted,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       map[int]string{http.StatusBadRequest: "Invalid filter, date range, or format", http.StatusForbidden: "Insufficient permissions"},
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/jobs/{id}", OperationID: "getCanonicalJob",
		Summary: "Get a visible Job with commands, outputs, and lineage", Tags: []string{"jobs"},
		PathParams:           []openapi.PathParam{{Name: "id", Type: "string", Description: "Canonical Job ID."}},
		ResponseType:         reflect.TypeOf(api_handlers.JobDetailResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       jobAPIErrorResponses(),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/jobs/{id}/events", OperationID: "getCanonicalJobTimeline",
		Summary: "Read a visible Job timeline", Tags: []string{"jobs"},
		PathParams: []openapi.PathParam{{Name: "id", Type: "string", Description: "Canonical Job ID."}},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "afterSequence", Type: "integer", Description: "Return events after this per-Job sequence."},
			{Name: "cursor", Type: "integer", Description: "Alias for afterSequence."},
			{Name: "limit", Type: "integer", Description: "Page size, bounded by the server."},
		},
		ResponseType:         reflect.TypeOf(api_handlers.JobTimelineResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       jobAPIErrorResponses(),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/jobs/events", OperationID: "streamCanonicalJobEvents",
		Summary: "Stream resumable canonical Job events", Tags: []string{"jobs"},
		Description:            "Set version=2 to select the canonical stream and resume with a v2:<delivery-sequence> cursor or Last-Event-ID. With start=head and neither of those, the stream starts at the newest delivery sequence this database has issued and replays nothing; its job-caught-up then carries that cursor as its SSE id. owner=me narrows every event, progress frame and reset to the viewer's own Jobs. After its initial replay, the stream emits a non-durable job-caught-up control event with the last-delivered cursor and no SSE id. A resume cursor above the highest delivery sequence this database has issued (one issued by a database since restored or wiped) is answered from the viewer's own head, and job-caught-up then also carries a reset field set to true and, that once, the new cursor as its SSE id: nothing missed is replayed, so the client discards its cursor state and reads again. From then on, each poll also emits a job-progress event (a JobProgressFrame) for every visible Job whose progress changed; like an ordinary job-caught-up it has no SSE id, never moves the cursor, and is not replayed on reconnect. Omit version to retain the legacy compatibility stream.",
		LegacyJobCompatibility: true,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "version", Type: "string", Description: "Set to 2 for the canonical stream; omit to retain the legacy compatibility stream."},
			{Name: "cursor", Type: "string", Description: "Resume at a canonical v2 delivery cursor."},
			{Name: "start", Type: "string", Description: "Set to head to start at the newest delivery sequence when no cursor or Last-Event-ID is given, replaying nothing. Any other value is refused with 400."},
			{Name: "owner", Type: "string", Description: "Set to me to receive only the viewer's own Jobs. Any other value is refused with 400."},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentType("text/event-stream")},
		ErrorResponses:       jobAPIErrorResponses(),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/jobs/{id}/outputs", OperationID: "openCanonicalJobOutput",
		Summary: "Open a currently authorized typed Job output", Tags: []string{"jobs"},
		Description:      "The output key comes from the Job detail response. The handler rechecks Job visibility, current principal capability, and output availability. Stored filesystem paths are never returned.",
		PathParams:       []openapi.PathParam{{Name: "id", Type: "string", Description: "Canonical Job ID."}},
		ExtraQueryParams: []openapi.QueryParam{{Name: "key", Type: "string", Required: true, Description: "Advertised output key."}},
		ResponseContentTypes: []openapi.ContentType{
			openapi.ContentTypeJSON, openapi.ContentType("application/octet-stream"), openapi.ContentType("text/plain"),
		},
		ErrorResponses: map[int]string{
			http.StatusBadRequest: "Invalid output key", http.StatusNotFound: "Job or output not found",
			http.StatusGone: "Output is no longer available", http.StatusInternalServerError: "Output could not be opened",
			http.StatusSeeOther: "Output resolves to an authorized entity or external link",
		},
	})
	commandRequest := reflect.TypeOf(struct {
		ExpectedVersion uint64 `json:"expectedVersion" openapi:"required"`
		IdempotencyKey  string `json:"idempotencyKey,omitempty"`
		Origin          string `json:"origin,omitempty"`
	}{})
	commandErrors := jobAPIErrorResponses()
	commandErrors[http.StatusConflict] = "Command was not advertised, its idempotency key conflicted, or the visible Job version changed"
	commandErrorTypes := map[int]reflect.Type{
		http.StatusConflict: reflect.TypeOf(api_handlers.JobCommandConflictResponse{}),
	}
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/jobs/{id}/commands/{command}", OperationID: "executeCanonicalJobCommand",
		Summary: "Execute an advertised Job command", Tags: []string{"jobs"},
		Description: "Send Idempotency-Key as a header or idempotencyKey in the JSON body. If both are set they must match. A stale visible Job returns 409 with its fresh snapshot.",
		PathParams: []openapi.PathParam{
			{Name: "id", Type: "string", Description: "Canonical Job ID."},
			{Name: "command", Type: "string", Description: "Advertised command key."},
		},
		RequestType: commandRequest, RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType:         reflect.TypeOf(api_handlers.JobCommandResultResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON}, ErrorResponses: commandErrors,
		ErrorResponseTypes: commandErrorTypes,
	})
	bulkRequest := reflect.TypeOf(struct {
		JobIDs         []string `json:"jobIds" openapi:"required"`
		IdempotencyKey string   `json:"idempotencyKey,omitempty"`
		Origin         string   `json:"origin,omitempty"`
	}{})
	bulkErrors := jobAPIErrorResponses()
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/jobs/commands/{command}", OperationID: "executeBulkCanonicalJobCommand",
		Summary: "Execute an advertised bulk command across Jobs", Tags: []string{"jobs"},
		Description: "Send Idempotency-Key as a header or idempotencyKey in the JSON body. If both are set they must match; select at most 200 Jobs and the response includes one result per selected Job.",
		PathParams:  []openapi.PathParam{{Name: "command", Type: "string", Description: "Advertised bulk command key."}},
		RequestType: bulkRequest, RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType: reflect.TypeOf(struct {
			Results []api_handlers.JobCommandResultResponse `json:"results"`
		}{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON}, ErrorResponses: bulkErrors,
	})
}

// summaryExportFilterQueryParams is the list filter a summary export accepts:
// the same parameters without the ones it refuses (unsealableSummaryFilterDimension
// in application_context), so the contract does not offer what a submission
// answers with 400.
func summaryExportFilterQueryParams(listParams []openapi.QueryParam) []openapi.QueryParam {
	out := make([]openapi.QueryParam, 0, len(listParams))
	for _, param := range listParams {
		switch param.Name {
		case "inboundRelationship", "noInboundRelationship":
			continue
		case "state", "states":
			param.Description = "Filter by state; repeat or comma-separate values. The `partial` token is refused for exports."
		}
		out = append(out, param)
	}
	return out
}

func canonicalJobFilterQueryParams() []openapi.QueryParam {
	return []openapi.QueryParam{
		{Name: "state", Type: "array", ItemType: "string", Description: "Filter by state; repeat or comma-separate values. Besides the lifecycle states, `partial` selects succeeded Jobs whose phase is `partial`."},
		{Name: "states", Type: "array", ItemType: "string", Description: "Filter by states; repeat or comma-separate values. Besides the lifecycle states, `partial` selects succeeded Jobs whose phase is `partial`."},
		{Name: "kind", Type: "array", ItemType: "string", Description: "Filter by Kind; repeat or comma-separate values."},
		{Name: "kinds", Type: "array", ItemType: "string", Description: "Filter by Kinds; repeat or comma-separate values."},
		{Name: "origin", Type: "array", ItemType: "string", Description: "Filter by origin; repeat or comma-separate values."},
		{Name: "origins", Type: "array", ItemType: "string", Description: "Filter by origins; repeat or comma-separate values."},
		{Name: "search", Type: "string", Description: "Search a Job's id, title, the values in its sanitized summary (not its field names), its failure message and its output labels, ignoring case (ASCII letters only on SQLite) and spaces around the term."},
		{Name: "relationship", Type: "string", Description: "Filter by a supported lineage relationship."},
		{Name: "inboundRelationship", Type: "string", Description: "Filter to Jobs a visible Job links to with this lineage relationship: retried or continued (retry-of), repeated (repeat-of), or a child stage (parent-child)."},
		{Name: "noInboundRelationship", Type: "string", Description: "Filter to Jobs no visible Job links to with this lineage relationship, for example not yet retried (retry-of)."},
		{Name: "ownerId", Type: "integer", Description: "Filter by owner user ID."},
		{Name: "actorId", Type: "integer", Description: "Filter by actor user ID."},
		{Name: "owner", Type: "string", Description: "me filters to the asking account's own Jobs without naming its id; cannot be combined with ownerId or ownerDeleted. A summary export refuses it."},
		{Name: "ownerDeleted", Type: "boolean", Description: "true filters to Jobs whose owner was an account that has since been deleted; cannot be combined with ownerId. A summary export refuses it."},
		{Name: "acceptedAfter", Type: "string", Description: "Inclusive lower bound: an RFC3339 instant, or a server-local YYYY-MM-DD, YYYY-MM-DDTHH:MM or YYYY-MM-DDTHH:MM:SS meaning the start of that day, minute or second."},
		{Name: "acceptedBefore", Type: "string", Description: "Inclusive upper bound: an RFC3339 instant, or a server-local YYYY-MM-DD, YYYY-MM-DDTHH:MM or YYYY-MM-DDTHH:MM:SS meaning the end of that day, minute or second."},
		{Name: "pinned", Type: "string", Enum: []string{"true", "false", "any"}, Description: "Filter this viewer's pin state. `any`, like omitting the parameter, applies no filter."},
		{Name: "dismissed", Type: "string", Enum: []string{"true", "false", "any"}, Description: "Filter this viewer's dismissal state. `any`, like omitting the parameter, applies no filter."},
		{Name: "command", Type: "string", Description: "Filter to Jobs currently advertising this command to the asking principal; evaluated before pagination and summary aggregation."},
	}
}

func jobAPIErrorResponses() map[int]string {
	return map[int]string{
		http.StatusBadRequest:          "Invalid filter or request",
		http.StatusNotFound:            "Job not found or not visible",
		http.StatusInternalServerError: "Job request failed",
	}
}

// authLoginRequestType documents the JSON body accepted by POST /v1/auth/login.
// The body both /v1/downloads mutations take: a list of history row ids. Declared
// here rather than reused from api_handlers because that type is unexported —
// the shape is the contract, and it is one field.
var downloadIDListRequestType = reflect.TypeOf(struct {
	IDs []uint `json:"ids"`
}{})

var downloadRetryIDListRequestType = reflect.TypeOf(struct {
	IDs            []uint `json:"ids"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}{})

var legacyJobIdempotencyHeader = []openapi.HeaderParam{{
	Name:        "Idempotency-Key",
	Type:        "string",
	Description: "Optional stable key for replaying the same legacy command after its handle moves.",
}}

// The bodies the Resource Reduction endpoints take.
var (
	reductionCreatorType  = reflect.TypeOf(query_models.ResourceReductionCreator{})
	reductionEditorType   = reflect.TypeOf(query_models.ResourceReductionEditor{})
	reductionOverrideType = reflect.TypeOf(query_models.ReductionOverride{})
	reductionApplyType    = reflect.TypeOf(query_models.ReductionApply{})
	reductionBulkType     = reflect.TypeOf(query_models.ReductionBulkOverride{})
)

var authLoginRequestType = reflect.TypeOf(struct {
	Username string `json:"username"`
	Password string `json:"password"`
}{})

// LogoutResponse is the body of POST /v1/auth/logout.
type LogoutResponse struct {
	OK bool `json:"ok"`
}

// AuthMeResponse is the body of GET /v1/auth/me (APIMeHandler).
type AuthMeResponse struct {
	AuthEnabled  bool        `json:"authEnabled"`
	UserID       uint        `json:"userId"`
	Username     string      `json:"username"`
	Role         models.Role `json:"role"`
	ScopeGroupID *uint       `json:"scopeGroupId"`
	IsAdmin      bool        `json:"isAdmin"`
	CanWrite     bool        `json:"canWrite"`
	SuperUser    bool        `json:"superUser"`
	// CSRFToken is the session's token for cookie-authenticated clients to send
	// as X-CSRF-Token on state-changing requests; empty for Bearer requests.
	CSRFToken string `json:"csrfToken"`
}

func registerAuthRoutes(r *openapi.Registry) {
	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/auth/login",
		OperationID:          "login",
		Summary:              "Authenticate and start a session",
		Description:          "Exchanges a username/password for a session cookie and returns the account. Only meaningful when auth is enabled. When -login-max-attempts is set, refused attempts are rate limited per client and per username (429).",
		Tags:                 []string{"auth"},
		Public:               true,
		RequestType:          authLoginRequestType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         reflect.TypeOf(models.User{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses: map[int]string{
			http.StatusUnauthorized:          "Invalid username or password",
			http.StatusRequestEntityTooLarge: "Request body too large",
			http.StatusTooManyRequests:       "Too many login attempts; try again later",
			http.StatusInternalServerError:   "Login could not be completed",
			http.StatusServiceUnavailable:    "Login temporarily unavailable; retry after the Retry-After delay",
		},
		ErrorResponseHeaders: map[int]map[string]string{
			http.StatusServiceUnavailable: {"Retry-After": "Seconds to wait before retrying."},
		},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/auth/logout",
		OperationID:          "logout",
		Summary:              "End the current session",
		Description:          "Revokes the session cookie's session. A cookie-authenticated call must send X-CSRF-Token.",
		Tags:                 []string{"auth"},
		ResponseType:         reflect.TypeOf(LogoutResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses: map[int]string{
			http.StatusForbidden: "A cookie-authenticated request without a valid X-CSRF-Token",
		},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/auth/me",
		OperationID:          "currentUser",
		Summary:              "Return the authenticated principal and its capabilities",
		Description:          "For a cookie session, csrfToken is the token to send as X-CSRF-Token on state-changing requests.",
		Tags:                 []string{"auth"},
		ResponseType:         reflect.TypeOf(AuthMeResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses: map[int]string{
			http.StatusUnauthorized: "Not authenticated",
		},
	})
}

// Operation-specific user/account schemas keep create requirements, partial
// update semantics, and one-time credential responses distinct in OpenAPI.
type CreateUserRequest struct {
	Username     string `json:"username" openapi:"required"`
	DisplayName  string `json:"displayName"`
	Password     string `json:"password" openapi:"required"`
	Role         string `json:"role" openapi:"required"`
	ScopeGroupId *uint  `json:"scopeGroupId"`
	Disabled     bool   `json:"disabled"`
}

type UpdateUserRequest struct {
	ID           uint   `json:"id" openapi:"required"`
	Username     string `json:"username"`
	DisplayName  string `json:"displayName"`
	Password     string `json:"password"`
	Role         string `json:"role"`
	ScopeGroupId *uint  `json:"scopeGroupId"`
	Disabled     bool   `json:"disabled"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword" openapi:"required"`
	NewPassword     string `json:"newPassword" openapi:"required"`
}

type CreateTokenRequest struct {
	Name      string `json:"name"`
	ExpiresIn string `json:"expiresIn"`
}

type OneTimeTokenResponse struct {
	Token  string `json:"token" openapi:"required"`
	ID     uint   `json:"id" openapi:"required"`
	Name   string `json:"name" openapi:"required"`
	Prefix string `json:"prefix" openapi:"required"`
}

type UserManagementResponse struct {
	ID           uint   `json:"ID" openapi:"required"`
	Username     string `json:"username" openapi:"required"`
	DisplayName  string `json:"displayName" openapi:"required"`
	Role         string `json:"role" openapi:"required"`
	ScopeGroupId *uint  `json:"scopeGroupId"`
	Disabled     bool   `json:"disabled" openapi:"required"`
}

type ApiTokenMetadataResponse struct {
	ID         uint       `json:"ID" openapi:"required"`
	CreatedAt  time.Time  `json:"CreatedAt" openapi:"required"`
	UpdatedAt  time.Time  `json:"UpdatedAt" openapi:"required"`
	UserID     uint       `json:"userId" openapi:"required"`
	Name       string     `json:"name" openapi:"required"`
	Prefix     string     `json:"prefix" openapi:"required"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	Disabled   bool       `json:"disabled" openapi:"required"`
}

type AccountOKResponse struct {
	OK bool `json:"ok" openapi:"required"`
}

// CropResourceResponse is the crop endpoint's JSON body. ID names the resource
// the crop was saved as, and is present only when AsNewResource was set — the
// in-place version path rewrites the resource that was already addressed and so
// answers with ok alone.
type CropResourceResponse struct {
	OK bool `json:"ok" openapi:"required"`
	ID uint `json:"id,omitempty"`
}

var (
	createUserRequestType     = reflect.TypeOf(CreateUserRequest{})
	updateUserRequestType     = reflect.TypeOf(UpdateUserRequest{})
	changePasswordRequestType = reflect.TypeOf(ChangePasswordRequest{})
	createTokenRequestType    = reflect.TypeOf(CreateTokenRequest{})
	oneTimeTokenResponseType  = reflect.TypeOf(OneTimeTokenResponse{})
	userManagementType        = reflect.TypeOf(UserManagementResponse{})
	apiTokenMetadataType      = reflect.TypeOf(ApiTokenMetadataResponse{})
	accountOKResponseType     = reflect.TypeOf(AccountOKResponse{})
	cropResponseType          = reflect.TypeOf(CropResourceResponse{})
)

func userManagementErrors(statuses ...int) map[int]string {
	descriptions := map[int]string{
		http.StatusBadRequest:      "Invalid input",
		http.StatusUnauthorized:    "Authentication required or credentials invalid",
		http.StatusForbidden:       "Insufficient permissions",
		http.StatusTooManyRequests: "Too many failed attempts; try again later",
		http.StatusNotFound:        "User or token not found",
		http.StatusConflict:        "Username, administrator invariant, scope dependency, or token limit conflict",
	}
	result := make(map[int]string, len(statuses))
	for _, status := range statuses {
		result[status] = descriptions[status]
	}
	return result
}

// userSettingRequestType is the PUT body for a per-user setting: an opaque JSON value.
var userSettingRequestType = reflect.TypeOf(struct {
	Value json.RawMessage `json:"value"`
}{})

func registerUserAccountRoutes(r *openapi.Registry) {
	// Array schemas normally use deliberately small partials to avoid expanding
	// model associations. These response DTOs have no associations, so their list
	// partials must include the complete stable JSON shape.
	r.SetPartialFields("UserManagementResponse", "ID", "Username", "DisplayName", "Role", "ScopeGroupId", "Disabled")
	r.SetPartialFields("ApiTokenMetadataResponse", "ID", "CreatedAt", "UpdatedAt", "UserID", "Name", "Prefix", "ExpiresAt", "LastUsedAt", "Disabled")

	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/users", OperationID: "listUsers",
		Summary: "List user accounts (admin)", Tags: []string{"users"},
		ResponseType:         reflect.SliceOf(userManagementType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusUnauthorized, http.StatusForbidden),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/users", OperationID: "createUser",
		Summary: "Create a user account (admin)",
		Description: fmt.Sprintf("Creates an account. username, password, and role are required. Passwords require at least %d Unicode code points and at most %d UTF-8 bytes. Passwords are accepted but never returned.",
			auth.MinPasswordLength, auth.MaxPasswordBytes),
		Tags:                 []string{"users"},
		RequestType:          createUserRequestType,
		ResponseType:         userManagementType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/user", OperationID: "getUser",
		Summary: "Get a user account (admin)", Tags: []string{"users"},
		IDQueryParam: "id", IDRequired: true,
		ResponseType:         userManagementType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/user", OperationID: "updateUser",
		Summary:              "Partially update a user account (admin)",
		Description:          "Only supplied fields are changed; id is required. Omitted fields are preserved. To clear an optional group scope, send JSON null, or send scopeGroupId empty or zero in form/query input. JSON password:null is rejected; an omitted or blank password preserves the credential. Null is rejected for every other non-scope field.",
		Tags:                 []string{"users"},
		RequestType:          updateUserRequestType,
		ResponseType:         userManagementType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/user/delete", OperationID: "deleteUser",
		Summary: "Delete a user account (admin)", Tags: []string{"users"},
		IDQueryParam: "id", IDRequired: true,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict),
	})

	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/account/password", OperationID: "changeOwnPassword",
		Summary: "Change the authenticated user's password",
		Description: fmt.Sprintf("Requires the current password. The new password requires at least %d Unicode code points and at most %d UTF-8 bytes. On success, other browser sessions are invalidated while the current browser session remains active. Existing API tokens remain valid. Failed current-password checks count against the login rate limit (-login-max-attempts) for the account and client IP.",
			auth.MinPasswordLength, auth.MaxPasswordBytes),
		Tags:                 []string{"account"},
		RequestType:          changePasswordRequestType,
		ResponseType:         accountOKResponseType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/account/tokens", OperationID: "listOwnTokens",
		Summary: "List the authenticated user's API tokens", Tags: []string{"account"},
		ResponseType:         reflect.SliceOf(apiTokenMetadataType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/account/tokens", OperationID: "createOwnToken",
		Summary:              "Mint a new API token (returned once)",
		Description:          "Returns the raw bearer token exactly once. Store it before dismissing the response; later token listings contain metadata only.",
		Tags:                 []string{"account"},
		RequestType:          createTokenRequestType,
		ResponseType:         oneTimeTokenResponseType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict),
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/account/tokens/delete", OperationID: "revokeOwnToken",
		Summary: "Revoke one of the authenticated user's API tokens", Tags: []string{"account"},
		IDQueryParam: "id", IDRequired: true,
		ResponseType:         accountOKResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound),
	})

	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/account/settings", OperationID: "listOwnSettings",
		Summary:              "List the authenticated user's UI settings",
		Description:          "Returns all per-user UI preferences (e.g. lightbox quick tags) as a key → JSON value object.",
		Tags:                 []string{"account"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodPut, Path: "/v1/account/settings/{key}", OperationID: "setOwnSetting",
		Summary:     "Set one of the authenticated user's UI settings",
		Description: "Upserts a single per-user setting. The body is {\"value\": <json>}.",
		Tags:        []string{"account"},
		PathParams: []openapi.PathParam{
			{Name: "key", Type: "string", Description: "Setting key (max 128 chars)."},
		},
		RequestType:          userSettingRequestType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodDelete, Path: "/v1/account/settings/{key}", OperationID: "deleteOwnSetting",
		Summary:     "Delete one of the authenticated user's UI settings",
		Description: "Removes a single per-user setting. Deleting a missing key is a no-op.",
		Tags:        []string{"account"},
		PathParams: []openapi.PathParam{
			{Name: "key", Type: "string", Description: "Setting key (max 128 chars)."},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

func registerNoteShareRoutes(r *openapi.Registry) {
	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/note/share",
		OperationID: "shareNote",
		Summary:     "Share a note via public link",
		Description: `Returns {shareToken, shareUrl}, minting a token if the note is not shared. For a
note that is already shared the existing token is returned, except to a
group-limited user who is not the account that shared it (or any group-limited
user when the share has no recorded sharer): that caller gets 403. A
group-limited user minting a new share is refused with 403 when a block of the
note references something outside its group.`,
		Tags:                 []string{"notes"},
		IDQueryParam:         "noteId",
		IDRequired:           true,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodDelete,
		Path:                 "/v1/note/share",
		OperationID:          "unshareNote",
		Summary:              "Remove public sharing for a note",
		Tags:                 []string{"notes"},
		IDQueryParam:         "noteId",
		IDRequired:           true,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	// BH-035: /admin/shares dashboard bulk-revoke endpoint. Accepts a form-
	// encoded body with repeated ids=<noteId> entries; non-numeric and
	// non-existent IDs are silently skipped. Responds 303 See Other
	// redirecting back to /admin/shares by default, or JSON summary if the
	// caller sends Accept: application/json.
	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/admin/shares/bulk-revoke",
		OperationID: "bulkRevokeShares",
		Summary:     "Revoke share tokens for a list of note IDs",
		Tags:        []string{"notes", "admin"},
		// The handler reads request.Form, which merges the query string and a
		// form body, so ids may be sent either way.
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "ids", Type: "array", ItemType: "integer", Required: true, Description: "IDs of the notes whose share tokens to revoke. Repeat for several."},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

func registerBlockRoutes(r *openapi.Registry) {
	renderedTextBlocks := openapi.NewRoute(http.MethodGet, "/v1/note/renderedTextBlocks", "getRenderedTextBlocks", "Render a note's text blocks for display", "blocks").
		WithIDParam("noteId", true)
	renderedTextBlocks.ResponseContentTypes = []openapi.ContentType{openapi.ContentTypeHTML}
	r.Register(renderedTextBlocks.
		WithDescription(`Every text block of the note, rendered the way the note page renders
them: markdown, then @-mentions, then shortcodes against the note, sharing one
page render context (MRQL cache, query budget, deadline). The response is HTML,
one <template data-rendered-text-block="ID" data-source="TEXT"> element per
text block, where data-source is the block text it was rendered from. Confined
to a group-limited principal's subtree.`))

	noteBlockType := reflect.TypeOf(models.NoteBlock{})
	noteBlockEditorType := reflect.TypeOf(query_models.NoteBlockEditor{})
	noteBlockReorderType := reflect.TypeOf(query_models.NoteBlockReorderEditor{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/note/blocks",
		OperationID:          "getBlocksForNote",
		Summary:              "Get all blocks for a note",
		Tags:                 []string{"blocks"},
		IDQueryParam:         "noteId",
		IDRequired:           true,
		ResponseType:         reflect.SliceOf(noteBlockType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/note/block",
		OperationID:          "getBlock",
		Summary:              "Get a specific block",
		Tags:                 []string{"blocks"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         noteBlockType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/note/block/types",
		OperationID:          "getBlockTypes",
		Summary:              "Get all available block types",
		Tags:                 []string{"blocks"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/note/block",
		OperationID:          "createBlock",
		Summary:              "Create a new block",
		Tags:                 []string{"blocks"},
		RequestType:          noteBlockEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType:         noteBlockType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPut,
		Path:                 "/v1/note/block",
		OperationID:          "updateBlockContent",
		Summary:              "Update a block's content",
		Tags:                 []string{"blocks"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ExtraQueryParams:     []openapi.QueryParam{{Name: "noteId", Type: "integer", Required: true, Description: "The note that owns the block. A block belonging to a different note is refused with 400."}},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType:         noteBlockType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPatch,
		Path:                 "/v1/note/block/state",
		OperationID:          "updateBlockState",
		Summary:              "Update a block's state",
		Tags:                 []string{"blocks"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ExtraQueryParams:     []openapi.QueryParam{{Name: "noteId", Type: "integer", Required: true, Description: "The note that owns the block. A block belonging to a different note is refused with 400."}},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType:         noteBlockType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:           http.MethodDelete,
		Path:             "/v1/note/block",
		OperationID:      "deleteBlock",
		Summary:          "Delete a block",
		Tags:             []string{"blocks"},
		IDQueryParam:     "id",
		IDRequired:       true,
		ExtraQueryParams: []openapi.QueryParam{{Name: "noteId", Type: "integer", Required: true, Description: "The note that owns the block. A block belonging to a different note is refused with 400."}},
	})

	r.Register(openapi.RouteInfo{
		Method:           http.MethodPost,
		Path:             "/v1/note/block/delete",
		OperationID:      "deleteBlockPost",
		Summary:          "Delete a block (POST alternative)",
		Tags:             []string{"blocks"},
		IDQueryParam:     "id",
		IDRequired:       true,
		ExtraQueryParams: []openapi.QueryParam{{Name: "noteId", Type: "integer", Required: true, Description: "The note that owns the block. A block belonging to a different note is refused with 400."}},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/note/blocks/reorder",
		OperationID:         "reorderBlocks",
		Summary:             "Reorder blocks within a note",
		Tags:                []string{"blocks"},
		RequestType:         noteBlockReorderType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/note/blocks/rebalance",
		OperationID:  "rebalanceBlocks",
		Summary:      "Rebalance block positions for a note",
		Tags:         []string{"blocks"},
		IDQueryParam: "noteId",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/note/block/table/query",
		OperationID:          "getTableBlockQueryData",
		Summary:              "Get query data for a table block",
		Tags:                 []string{"blocks"},
		IDQueryParam:         "blockId",
		IDRequired:           true,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodGet,
		Path:         "/v1/note/block/calendar/events",
		OperationID:  "getCalendarBlockEvents",
		Summary:      "Get events for a calendar block",
		Tags:         []string{"blocks"},
		IDQueryParam: "blockId",
		IDRequired:   true,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "start", Type: "string", Required: true, Description: "Start date (YYYY-MM-DD)"},
			{Name: "end", Type: "string", Required: true, Description: "End date (YYYY-MM-DD)"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

func registerVersionRoutes(r *openapi.Registry) {
	versionType := reflect.TypeOf(models.ResourceVersion{})
	versionRestoreType := reflect.TypeOf(query_models.VersionRestoreQuery{})
	versionCleanupType := reflect.TypeOf(query_models.VersionCleanupQuery{})
	bulkCleanupType := reflect.TypeOf(query_models.BulkVersionCleanupQuery{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resource/versions",
		OperationID:          "listVersions",
		Summary:              "List versions for a resource",
		Tags:                 []string{"versions"},
		IDQueryParam:         "resourceId",
		IDRequired:           true,
		ResponseType:         reflect.SliceOf(versionType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resource/version",
		OperationID:          "getVersion",
		Summary:              "Get a specific version",
		Tags:                 []string{"versions"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         versionType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resource/versions",
		OperationID:          "uploadVersion",
		Summary:              "Upload a new version of a resource",
		Tags:                 []string{"versions"},
		HasFileUpload:        true,
		FileFieldName:        "file",
		ResponseType:         versionType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "resourceId", Type: "integer", Required: true, Description: "Resource ID"},
		},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resource/version/restore",
		OperationID:          "restoreVersion",
		Summary:              "Restore a previous version",
		Tags:                 []string{"versions"},
		RequestType:          versionRestoreType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         versionType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resource/version/fork",
		OperationID:          "forkVersion",
		Summary:              "Fork a version into a new resource",
		Description:          "Creates a new resource whose only version holds the chosen version's file (shared on disk, not copied). The new resource copies the source's name, description, meta, categories, owner, tags, groups and notes, but not its Series. The source is not changed. A group-limited caller's fork keeps only the groups and notes inside its subtree.",
		Tags:                 []string{"versions"},
		RequestType:          reflect.TypeOf(query_models.VersionForkQuery{}),
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         reflect.TypeOf(models.Resource{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodDelete,
		Path:        "/v1/resource/version",
		OperationID: "deleteVersion",
		Summary:     "Delete a version",
		Tags:        []string{"versions"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "resourceId", Type: "integer", Required: true, Description: "Resource ID"},
			{Name: "versionId", Type: "integer", Required: true, Description: "Version ID"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/resource/version/delete",
		OperationID: "deleteVersionPost",
		Summary:     "Delete a version (POST alternative)",
		Tags:        []string{"versions"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "resourceId", Type: "integer", Required: true, Description: "Resource ID"},
			{Name: "versionId", Type: "integer", Required: true, Description: "Version ID"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodGet,
		Path:         "/v1/resource/version/preview",
		OperationID:  "getVersionThumbnail",
		Summary:      "Get a version's JPEG thumbnail (not persisted)",
		Tags:         []string{"versions"},
		IDQueryParam: "versionId", IDRequired: true,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "width", Type: "integer", Description: "Width, capped at 600; omitted axis is derived"},
			{Name: "height", Type: "integer", Description: "Height, capped at 600; omitted axis is derived"},
			{Name: "v", Type: "string", Description: "Version content hash for immutable caching"},
		},
		ResponseContentTypes: []openapi.ContentType{"image/jpeg"},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodGet,
		Path:         "/v1/resource/version/file",
		OperationID:  "getVersionFile",
		Summary:      "Download a version's file",
		Tags:         []string{"versions"},
		IDQueryParam: "versionId",
		IDRequired:   true,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "disposition", Type: "string", Description: "Set to \"inline\" to render the file in place rather than download it. Honoured for application/pdf only."},
		},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resource/versions/cleanup",
		OperationID:          "cleanupVersions",
		Summary:              "Clean up old versions for a resource",
		Tags:                 []string{"versions"},
		RequestType:          versionCleanupType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resources/versions/cleanup",
		OperationID:          "bulkCleanupVersions",
		Summary:              "Bulk clean up old versions",
		Tags:                 []string{"versions"},
		RequestType:          bulkCleanupType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/resource/versions/compare",
		OperationID: "compareVersions",
		Summary:     "Compare two versions of a resource",
		Tags:        []string{"versions"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "resourceId", Type: "integer", Required: true, Description: "Resource ID"},
			{Name: "v1", Type: "integer", Required: true, Description: "First version ID"},
			{Name: "v2", Type: "integer", Required: true, Description: "Second version ID"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

func registerSeriesRoutes(r *openapi.Registry) {
	seriesType := reflect.TypeOf(models.Series{})
	seriesQueryType := reflect.TypeOf(query_models.SeriesQuery{})
	seriesEditorType := reflect.TypeOf(query_models.SeriesEditor{})
	seriesCreatorType := reflect.TypeOf(query_models.SeriesCreator{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/seriesList",
		OperationID:          "listSeries",
		Summary:              "List series",
		Tags:                 []string{"series"},
		QueryType:            seriesQueryType,
		ResponseType:         reflect.SliceOf(seriesType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/series/create",
		OperationID:          "createSeries",
		Summary:              "Create a new series",
		Tags:                 []string{"series"},
		RequestType:          seriesCreatorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         seriesType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/series",
		OperationID:          "getSeries",
		Summary:              "Get a specific series",
		Tags:                 []string{"series"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         seriesType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/series",
		OperationID:          "updateSeries",
		Summary:              "Update a series",
		Tags:                 []string{"series"},
		RequestType:          seriesEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         seriesType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/series/delete",
		OperationID:  "deleteSeries",
		Summary:      "Delete a series",
		Tags:         []string{"series"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/series/editName",
		OperationID: "editSeriesName",
		Summary:     "Edit a series name inline",
		Tags:        []string{"series"},
		RequestType: reflect.TypeOf(query_models.BasicEntityQuery{}),
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "id", Type: "integer", Required: true, Description: "Series ID"},
		},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/resource/removeSeries",
		OperationID:  "removeResourceFromSeries",
		Summary:      "Remove a resource from its series",
		Tags:         []string{"series"},
		IDQueryParam: "id",
		IDRequired:   true,
	})
}

func registerNoteRoutes(r *openapi.Registry) {
	noteType := reflect.TypeOf(models.Note{})
	noteQueryType := reflect.TypeOf(query_models.NoteQuery{})
	noteEditorType := reflect.TypeOf(query_models.NoteEditor{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/notes",
		OperationID:          "listNotes",
		Summary:              "List notes",
		Description:          "Get all notes, paginated, with optional filters.",
		Tags:                 []string{"notes"},
		QueryType:            noteQueryType,
		ResponseType:         reflect.SliceOf(noteType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/notes/meta/keys",
		OperationID:          "getNoteMetaKeys",
		Summary:              "Get all unique meta keys used in notes",
		Tags:                 []string{"notes"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/note",
		OperationID: "getNote",
		Summary:     "Get a specific note",
		Description: `hasShare is true when the note is shared. The response also carries the
note's shareToken (omitted when it is not shared), but only for a principal that
may share the note (admin, editor or user, or any request with auth disabled)
and that is not group-limited, or is the account that shared the note. A guest
gets hasShare alone, and so does a group-limited user who is not the sharer,
whatever the note's blocks hold, including a note whose share has no recorded
sharer. No other note payload (lists, MRQL, notes nested in groups, resources,
tags and note types) carries the token; POST /v1/note/share returns it under the
same rule.`,
		Tags:                 []string{"notes"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         noteType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/note",
		OperationID:          "createOrUpdateNote",
		Summary:              "Create or update a note",
		Tags:                 []string{"notes"},
		RequestType:          noteEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         noteType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/note/delete",
		OperationID:         "deleteNote",
		Summary:             "Delete a note",
		Tags:                []string{"notes"},
		IDQueryParam:        "Id",
		IDRequired:          true,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/note/editName", "editNoteName", "Edit a note's name", "notes").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/note/editDescription", "editNoteDescription", "Edit a note's description", "notes").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(registerMetaEditRoute("note", "notes"))

	// Bulk note operations
	bulkQueryType := reflect.TypeOf(query_models.BulkQuery{})
	bulkEditQueryType := reflect.TypeOf(query_models.BulkEditQuery{})
	bulkEditMetaQueryType := reflect.TypeOf(query_models.BulkEditMetaQuery{})
	massEditQueryType := reflect.TypeOf(query_models.MassEditQuery{})
	massEditResultType := reflect.TypeOf(contracts.MassEditResult{})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/notes/addTags",
		OperationID:         "bulkAddTagsToNotes",
		Summary:             "Bulk add tags to notes",
		Tags:                []string{"notes"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/notes/massEdit",
		OperationID:          "massEditNotes",
		Summary:              "Mass edit notes in one transaction",
		Tags:                 []string{"notes"},
		RequestType:          massEditQueryType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         massEditResultType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/notes/removeTags",
		OperationID:         "bulkRemoveTagsFromNotes",
		Summary:             "Bulk remove tags from notes",
		Tags:                []string{"notes"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/notes/addGroups",
		OperationID:         "bulkAddGroupsToNotes",
		Summary:             "Bulk add groups to notes",
		Tags:                []string{"notes"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/notes/addMeta",
		OperationID:         "bulkAddMetaToNotes",
		Summary:             "Bulk add/merge meta to notes",
		Tags:                []string{"notes"},
		RequestType:         bulkEditMetaQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/notes/delete",
		OperationID:         "bulkDeleteNotes",
		Summary:             "Bulk delete notes",
		Tags:                []string{"notes"},
		RequestType:         bulkQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})
}

func registerNoteTypeRoutes(r *openapi.Registry) {
	noteTypeType := reflect.TypeOf(models.NoteType{})
	noteTypeQueryType := reflect.TypeOf(query_models.NoteTypeQuery{})
	noteTypeEditorType := reflect.TypeOf(query_models.NoteTypeEditor{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/note/noteTypes",
		OperationID:          "getNoteTypes",
		Summary:              "Get all note types",
		Tags:                 []string{"notes"},
		QueryType:            noteTypeQueryType,
		ResponseType:         reflect.SliceOf(noteTypeType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/note/noteType",
		OperationID:          "createNoteType",
		Summary:              "Create a new note type",
		Tags:                 []string{"notes"},
		RequestType:          noteTypeEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         noteTypeType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/note/noteType/edit",
		OperationID:          "editNoteType",
		Summary:              "Edit a note type",
		Tags:                 []string{"notes"},
		RequestType:          noteTypeEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         noteTypeType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/note/noteType/delete",
		OperationID:  "deleteNoteType",
		Summary:      "Delete a note type",
		Tags:         []string{"notes"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/noteType/editName", "editNoteTypeName", "Edit a note type's name", "notes").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/noteType/editDescription", "editNoteTypeDescription", "Edit a note type's description", "notes").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))
}

func registerGroupRoutes(r *openapi.Registry) {
	groupType := reflect.TypeOf(models.Group{})
	groupQueryType := reflect.TypeOf(query_models.GroupQuery{})
	groupEditorType := reflect.TypeOf(query_models.GroupEditor{})
	bulkQueryType := reflect.TypeOf(query_models.BulkQuery{})
	bulkEditQueryType := reflect.TypeOf(query_models.BulkEditQuery{})
	bulkEditMetaQueryType := reflect.TypeOf(query_models.BulkEditMetaQuery{})
	mergeQueryType := reflect.TypeOf(query_models.MergeQuery{})
	massEditQueryType := reflect.TypeOf(query_models.MassEditQuery{})
	massEditResultType := reflect.TypeOf(contracts.MassEditResult{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/groups",
		OperationID:          "listGroups",
		Summary:              "List groups",
		Tags:                 []string{"groups"},
		QueryType:            groupQueryType,
		ResponseType:         reflect.SliceOf(groupType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/groups/meta/keys",
		OperationID:          "getGroupMetaKeys",
		Summary:              "Get all unique meta keys used in groups",
		Tags:                 []string{"groups"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/group",
		OperationID:          "getGroup",
		Summary:              "Get a specific group",
		Tags:                 []string{"groups"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         groupType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/group/stats",
		OperationID:          "getGroupStats",
		Summary:              "Get direct, subtree, and association statistics for a group",
		Description:          "Returns direct owned counts and logical file sizes, recursive subtree totals (cycle-safe up to depth 256), and visible association counts for the requested group. Storage sizes sum resources.file_size for current resource files (excluding historical resource_versions).",
		Tags:                 []string{"groups"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         reflect.TypeOf(contracts.GroupStatistics{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/group/parents",
		OperationID:          "getGroupParents",
		Summary:              "Get parents of a group",
		Tags:                 []string{"groups"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         reflect.SliceOf(groupType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/group/tree/children",
		OperationID: "getGroupTreeChildren",
		Summary:     "Get tree children of a group (or root groups if no parentId)",
		Tags:        []string{"groups"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "parentId", Type: "integer", Description: "Parent group ID (omit for root groups)"},
			{Name: "limit", Type: "integer", Description: "Maximum number of children to return (default: 50, max: 100)"},
		},
		ResponseType:         reflect.SliceOf(reflect.TypeOf(query_models.GroupTreeNode{})),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/group/clone",
		OperationID:          "cloneGroup",
		Summary:              "Clone a group",
		Tags:                 []string{"groups"},
		RequestType:          reflect.TypeOf(query_models.EntityIdQuery{}),
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         groupType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/group",
		OperationID:          "createOrUpdateGroup",
		Summary:              "Create or update a group",
		Tags:                 []string{"groups"},
		RequestType:          groupEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         groupType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/group/delete",
		OperationID:  "deleteGroup",
		Summary:      "Delete a group",
		Tags:         []string{"groups"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/groups/addTags",
		OperationID:         "bulkAddTagsToGroups",
		Summary:             "Bulk add tags to groups",
		Tags:                []string{"groups"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/groups/massEdit",
		OperationID:          "massEditGroups",
		Summary:              "Mass edit groups in one transaction",
		Tags:                 []string{"groups"},
		RequestType:          massEditQueryType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         massEditResultType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/groups/removeTags",
		OperationID:         "bulkRemoveTagsFromGroups",
		Summary:             "Bulk remove tags from groups",
		Tags:                []string{"groups"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/groups/addMeta",
		OperationID:         "bulkAddMetaToGroups",
		Summary:             "Bulk add/merge meta to groups",
		Tags:                []string{"groups"},
		RequestType:         bulkEditMetaQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/groups/delete",
		OperationID:         "bulkDeleteGroups",
		Summary:             "Bulk delete groups",
		Tags:                []string{"groups"},
		RequestType:         bulkQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/groups/merge",
		OperationID:         "mergeGroups",
		Summary:             "Merge groups",
		Tags:                []string{"groups"},
		RequestType:         mergeQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/group/editName", "editGroupName", "Edit a group's name", "groups").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/group/editDescription", "editGroupDescription", "Edit a group's description", "groups").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(registerMetaEditRoute("group", "groups"))
}

func registerRelationRoutes(r *openapi.Registry) {
	relationType := reflect.TypeOf(models.GroupRelation{})
	relationTypeType := reflect.TypeOf(models.GroupRelationType{})
	relationQueryType := reflect.TypeOf(query_models.GroupRelationshipQuery{})
	relationTypeQueryType := reflect.TypeOf(query_models.RelationshipTypeQuery{})
	relationTypeEditorType := reflect.TypeOf(query_models.RelationshipTypeEditorQuery{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/relation",
		OperationID:          "createOrUpdateRelation",
		Summary:              "Create or edit a group relation instance",
		Tags:                 []string{"relations"},
		RequestType:          relationQueryType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         relationType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/relation/delete",
		OperationID:  "deleteRelation",
		Summary:      "Delete a group relation instance",
		Tags:         []string{"relations"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/relationType",
		OperationID:          "createRelationType",
		Summary:              "Create a new relation type",
		Tags:                 []string{"relations"},
		RequestType:          relationTypeEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         relationTypeType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/relationType/delete",
		OperationID:  "deleteRelationType",
		Summary:      "Delete a relation type",
		Tags:         []string{"relations"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/relationType/edit",
		OperationID:          "editRelationType",
		Summary:              "Edit an existing relation type",
		Tags:                 []string{"relations"},
		RequestType:          relationTypeEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         relationTypeType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/relationTypes",
		OperationID:          "listRelationTypes",
		Summary:              "List relation types",
		Tags:                 []string{"relations"},
		QueryType:            relationTypeQueryType,
		ResponseType:         reflect.SliceOf(relationTypeType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/relation/editName", "editRelationName", "Edit a relation instance's name", "relations").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/relation/editDescription", "editRelationDescription", "Edit a relation instance's description", "relations").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/relationType/editName", "editRelationTypeName", "Edit a relation type's name", "relations").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/relationType/editDescription", "editRelationTypeDescription", "Edit a relation type's description", "relations").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))
}

func structTypeWithoutFields(t reflect.Type, omit ...string) reflect.Type {
	omitSet := make(map[string]bool, len(omit))
	for _, name := range omit {
		omitSet[name] = true
	}
	fields := make([]reflect.StructField, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || omitSet[f.Name] {
			continue
		}
		f.Offset = 0
		f.Index = nil
		fields = append(fields, f)
	}
	return reflect.StructOf(fields)
}

func registerResourceRoutes(r *openapi.Registry) {
	resourceType := reflect.TypeOf(models.Resource{})
	resourceQueryType := reflect.TypeOf(query_models.ResourceSearchQuery{})
	resourceViewQueryType := structTypeWithoutFields(resourceQueryType, "MaxResults")
	resourceEditorType := reflect.TypeOf(query_models.ResourceEditor{})
	resourceCreatorType := reflect.TypeOf(query_models.ResourceFromRemoteCreator{})
	resourceLocalCreatorType := reflect.TypeOf(query_models.ResourceFromLocalCreator{})
	bulkQueryType := reflect.TypeOf(query_models.BulkQuery{})
	bulkEditQueryType := reflect.TypeOf(query_models.BulkEditQuery{})
	bulkEditMetaQueryType := reflect.TypeOf(query_models.BulkEditMetaQuery{})
	mergeQueryType := reflect.TypeOf(query_models.MergeQuery{})
	rotateQueryType := reflect.TypeOf(query_models.RotateResourceQuery{})
	cropQueryType := reflect.TypeOf(query_models.CropResourceQuery{})
	trimQueryType := reflect.TypeOf(query_models.TrimVideoQuery{})
	massEditQueryType := reflect.TypeOf(query_models.MassEditQuery{})
	massEditResultType := reflect.TypeOf(contracts.MassEditResult{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resource",
		OperationID:          "getResource",
		Summary:              "Get a specific resource",
		Tags:                 []string{"resources"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         resourceType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resource/suggestedTags",
		OperationID:          "getSuggestedTags",
		Summary:              "Get context-aware tag suggestions for a resource",
		Tags:                 []string{"resources"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         reflect.TypeOf(api_handlers.SuggestedTagsResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resources",
		OperationID:          "listResources",
		Summary:              "List resources",
		Tags:                 []string{"resources"},
		QueryType:            resourceQueryType,
		ResponseType:         reflect.SliceOf(resourceType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resources/meta/keys",
		OperationID:          "getResourceMetaKeys",
		Summary:              "Get all unique meta keys used in resources",
		Tags:                 []string{"resources"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resource",
		OperationID:          "createResource",
		Summary:              "Create a resource (upload file or from URL)",
		Description:          "Uploads one or more files, or fetches a URL. `Headers` are extra request headers for a URL fetch, accepted on a JSON body only (a multipart or form post carries no header map); they are sent to the submitted URL's own origin and nowhere else, and connection-level headers, `Proxy-*`, `Keep-Alive` and `Range` are refused with HTTP 400.",
		Tags:                 []string{"resources"},
		HasFileUpload:        true,
		FileFieldName:        "resource",
		MultipleFiles:        true,
		RequestType:          resourceCreatorType,
		ResponseType:         resourceType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resource/local",
		OperationID:          "addLocalResource",
		Summary:              "Add a resource from a local server path",
		Description:          "Admin only when authentication is enabled. Paths in private application storage (a top-level entry starting with '_' or '.', anything resolving into a configured private root, or any path with a '..' segment) are refused with 403 for every role.",
		Tags:                 []string{"resources"},
		RequestType:          resourceLocalCreatorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         resourceType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resource/remote",
		OperationID:         "addRemoteResource",
		Summary:             "Add a resource from a remote URL",
		Tags:                []string{"resources"},
		RequestType:         resourceCreatorType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "background", Type: "boolean", Description: "Queue the download as a background job and return the job instead of waiting for the file."},
		},
		ResponseType:         resourceType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/resource/delete",
		OperationID:  "deleteResource",
		Summary:      "Delete a resource",
		Tags:         []string{"resources"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resource/edit",
		OperationID:          "editResource",
		Summary:              "Edit a resource",
		Tags:                 []string{"resources"},
		RequestType:          resourceEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         resourceType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:        http.MethodGet,
		Path:          "/v1/resource/view",
		OperationID:   "viewResource",
		Summary:       "View a resource's content",
		Description:   "Redirects (302 Found) to the stored file for the resource selected by `id`. When `id` is omitted, decodes the resource search query parameters (`NamePrefix`, `Name`, `Tags`, `OwnerId`, `SortBy`, etc.) and selects the first matching resource (HTTP 400 if neither `id` nor any search criterion is supplied, or if a search parameter such as `MRQL`, `SortBy`, or a date filter is invalid; HTTP 404 if no resource matches or it is outside the caller's scope). When `v` matches the resource's hash and authentication is off, the redirect response is cached for a day (`private, max-age=86400`).",
		Tags:          []string{"resources"},
		QueryType:     resourceViewQueryType,
		IDQueryParam:  "id",
		IDRequired:    false,
		SuccessStatus: http.StatusFound,
		SuccessResponseHeaders: map[string]string{
			"Location": "Redirect URL to the matched resource's stored file.",
		},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "v", Type: "string", Description: "Expected file hash. When it matches the resource's current hash and authentication is off, the redirect is cached for a day."},
		},
		ErrorResponses: map[int]string{
			http.StatusBadRequest:          "Invalid id, invalid query parameters, or neither id nor search criteria were supplied",
			http.StatusNotFound:            "No matching resource found or outside the caller's group scope",
			http.StatusInternalServerError: "Internal server error",
		},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodGet,
		Path:         "/v1/resource/display",
		OperationID:  "getResourceDisplay",
		Summary:      "Get a resource's image converted to a browser-decodable JPEG or PNG",
		Description:  "Converts a TIFF, HEIC, HEIF, PSD, JPEG XL, JPEG 2000, BMP or AVIF file to a JPEG, or a PNG when the image has alpha, whose long edge is at most 2560 px (never enlarged), upright and in 8-bit sRGB. JPEG, PNG, GIF, WebP and SVG are not converted (415). TIFF and BMP are decoded in Go, and go to ImageMagick when Go cannot read the file or its decoded size would exceed 128 MB; the other types need ImageMagick on the server (422 without it). Files over 200 MB or 200 megapixels are refused with 422. The response is not cached on error. Without sign-in, `v` equal to the file's hash makes the response cacheable for a year (`private, max-age=31536000, immutable`); otherwise, and always with sign-in, it is `private, no-cache` with an ETag, and a matching If-None-Match answers 304 only after the same scoped lookup as /v1/resource/view has passed.",
		Tags:         []string{"resources"},
		IDQueryParam: "id",
		IDRequired:   true,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "v", Type: "string", Description: "The file's hash. When it matches (and sign-in is off) the response is cached for a year."},
			{Name: "versionId", Type: "integer", Description: "Convert this version's file instead of the current one. It must belong to the resource, or the answer is 404."},
		},
		ResponseContentTypes: []openapi.ContentType{"image/jpeg", "image/png"},
		SuccessResponseHeaders: map[string]string{
			"X-Original-Width":  "Pixel width of the stored file, upright. The database often lacks it for these formats.",
			"X-Original-Height": "Pixel height of the stored file, upright.",
		},
		ErrorResponses: map[int]string{
			http.StatusBadRequest:           "Missing or invalid id",
			http.StatusNotFound:             "No such resource or version, outside the caller's group scope, or its file is missing",
			http.StatusUnsupportedMediaType: "The file is not one of the convertible image types",
			http.StatusUnprocessableEntity:  "The file is over 200 MB or 200 megapixels, cannot be decoded, or needs ImageMagick and the server has none. Sent with Cache-Control: no-store",
		},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodGet,
		Path:         "/v1/resource/preview",
		OperationID:  "getResourcePreview",
		Summary:      "Get a preview image for a resource",
		Tags:         []string{"resources"},
		IDQueryParam: "ID",
		IDRequired:   true,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "Width", Type: "integer"},
			{Name: "Height", Type: "integer"},
			{Name: "Fallback", Type: "string", Description: `"none" answers 404 (Cache-Control: no-cache) instead of redirecting to the generic placeholder when the resource has no preview. The body is JSON: {"reason":"no-picture"} when the file has no picture (ffmpeg ran and found none, or the type has no preview) or {"reason":"unavailable"} when ffmpeg is missing, timed out or failed, so asking again later may succeed`},
		},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resource/preview",
		OperationID:         "setCustomResourceThumbnail",
		Summary:             "Replace a resource's thumbnail with a user-uploaded image",
		Tags:                []string{"resources"},
		IDQueryParam:        "ID",
		IDRequired:          true,
		HasFileUpload:       true,
		FileFieldName:       "thumbnail",
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeMultipart},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodDelete,
		Path:         "/v1/resource/preview",
		OperationID:  "clearResourceThumbnail",
		Summary:      "Clear stored thumbnails so the next request regenerates them from source",
		Tags:         []string{"resources"},
		IDQueryParam: "ID",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/resource/preview/clear",
		OperationID:  "clearResourceThumbnailViaPost",
		Summary:      "Clear stored thumbnails (POST alias of DELETE /v1/resource/preview)",
		Tags:         []string{"resources"},
		IDQueryParam: "ID",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resource/recalculateDimensions",
		OperationID:         "bulkRecalculateDimensions",
		Summary:             "Recalculate dimensions for resources (bulk)",
		Tags:                []string{"resources"},
		RequestType:         bulkQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/setDimensions",
		OperationID:         "setResourceDimensions",
		Summary:             "Set dimensions for a resource",
		Tags:                []string{"resources"},
		RequestType:         resourceEditorType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/addTags",
		OperationID:         "bulkAddTagsToResources",
		Summary:             "Bulk add tags to resources",
		Tags:                []string{"resources"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resources/massEdit",
		OperationID:          "massEditResources",
		Summary:              "Mass edit resources in one transaction",
		Tags:                 []string{"resources"},
		RequestType:          massEditQueryType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         massEditResultType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/addGroups",
		OperationID:         "bulkAddGroupsToResources",
		Summary:             "Bulk add groups to resources",
		Tags:                []string{"resources"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/removeTags",
		OperationID:         "bulkRemoveTagsFromResources",
		Summary:             "Bulk remove tags from resources",
		Tags:                []string{"resources"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/replaceTags",
		OperationID:         "bulkReplaceTagsOfResources",
		Summary:             "Bulk replace tags of resources",
		Tags:                []string{"resources"},
		RequestType:         bulkEditQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/addMeta",
		OperationID:         "bulkAddMetaToResources",
		Summary:             "Bulk add/merge meta to resources",
		Tags:                []string{"resources"},
		RequestType:         bulkEditMetaQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/delete",
		OperationID:         "bulkDeleteResources",
		Summary:             "Bulk delete resources",
		Tags:                []string{"resources"},
		RequestType:         bulkQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/merge",
		OperationID:         "mergeResources",
		Summary:             "Merge resources",
		Tags:                []string{"resources"},
		RequestType:         mergeQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/rotate",
		OperationID:         "rotateResource",
		Summary:             "Rotate a resource image",
		Tags:                []string{"resources"},
		RequestType:         rotateQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/crop",
		OperationID:         "cropResource",
		Summary:             "Crop a resource image, saving the result as a new version or as a new resource",
		Tags:                []string{"resources"},
		RequestType:         cropQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:        cropResponseType,
		ErrorResponses: map[int]string{
			http.StatusBadRequest:           "Invalid crop rectangle",
			http.StatusNotFound:             "Resource not found",
			http.StatusConflict:             "A resource with identical content already exists (AsNewResource only)",
			http.StatusUnsupportedMediaType: "Resource is not a raster image the pipeline can decode",
			http.StatusInternalServerError:  "Internal server error",
		},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/frame",
		OperationID:         "saveResourceVideoFrame",
		Summary:             "Save a frame captured from a video or an animated image as a new image resource",
		Description:         "The caller sends the frame's pixels (PNG or JPEG) and where it sits in the source: `time` in seconds for a video (required for a video, ignored for an animated image), or `frameIndex` (1 to 100000, required for an animated GIF, WebP, AVIF or APNG, rejected for a video). frameIndex only names the saved resource; the server does not check it against the animation. `versionId` captures from one of the resource's historical versions, whose content type then decides what the source is. The source is not changed. The new resource takes the source's owner, tags, resource category and the groups the caller can see, and is named after the source and the timestamp or frame number.",
		Tags:                []string{"resources"},
		RequestType:         reflect.TypeOf(query_models.SaveVideoFrameQuery{}),
		HasFileUpload:       true,
		FileFieldName:       "frame",
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeMultipart},
		ResponseType:        cropResponseType,
		ErrorResponses: map[int]string{
			http.StatusBadRequest:          "Missing id, time or frameIndex, the frame is not a PNG or JPEG image, the resource is not a video or an animated image, or the version belongs to another resource",
			http.StatusNotFound:            "Resource not found",
			http.StatusConflict:            "A resource with identical content already exists; existingId names it",
			http.StatusInternalServerError: "Internal server error",
		},
	})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/resources/trim",
		OperationID:         "trimResourceVideo",
		Summary:             "Trim a video resource to a time range and save the result as a new version",
		Tags:                []string{"resources"},
		RequestType:         trimQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/resource/editName", "editResourceName", "Edit a resource's name", "resources").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/resource/editDescription", "editResourceDescription", "Edit a resource's description", "resources").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(registerMetaEditRoute("resource", "resources"))
}

func registerTagRoutes(r *openapi.Registry) {
	tagType := reflect.TypeOf(models.Tag{})
	tagQueryType := reflect.TypeOf(query_models.TagQuery{})
	tagCreatorType := reflect.TypeOf(query_models.TagCreator{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/tags",
		OperationID:          "listTags",
		Summary:              "List tags",
		Tags:                 []string{"tags"},
		QueryType:            tagQueryType,
		ResponseType:         reflect.SliceOf(tagType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/tags/suggest",
		OperationID:          "suggestTags",
		Summary:              "Tag typeahead (lean list without the total-count header)",
		Tags:                 []string{"tags"},
		QueryType:            tagQueryType,
		ResponseType:         reflect.SliceOf(tagType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/tag",
		OperationID:          "createOrUpdateTag",
		Summary:              "Create or update a tag",
		Tags:                 []string{"tags"},
		RequestType:          tagCreatorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         tagType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/tag/delete",
		OperationID:  "deleteTag",
		Summary:      "Delete a tag",
		Tags:         []string{"tags"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/tag/editName", "editTagName", "Edit a tag's name", "tags").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/tag/editDescription", "editTagDescription", "Edit a tag's description", "tags").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	mergeQueryType := reflect.TypeOf(query_models.MergeQuery{})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/tags/merge",
		OperationID:         "mergeTags",
		Summary:             "Merge tags",
		Tags:                []string{"tags"},
		RequestType:         mergeQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})

	bulkQueryType := reflect.TypeOf(query_models.BulkQuery{})

	r.Register(openapi.RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/tags/delete",
		OperationID:         "bulkDeleteTags",
		Summary:             "Bulk delete tags",
		Tags:                []string{"tags"},
		RequestType:         bulkQueryType,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
	})
}

func registerCategoryRoutes(r *openapi.Registry) {
	categoryType := reflect.TypeOf(models.Category{})
	categoryQueryType := reflect.TypeOf(query_models.CategoryQuery{})
	categoryEditorType := reflect.TypeOf(query_models.CategoryEditor{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/categories",
		OperationID:          "listCategories",
		Summary:              "List categories",
		Tags:                 []string{"categories"},
		QueryType:            categoryQueryType,
		ResponseType:         reflect.SliceOf(categoryType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/category",
		OperationID:          "createOrUpdateCategory",
		Summary:              "Create or update a category",
		Tags:                 []string{"categories"},
		RequestType:          categoryEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         categoryType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/category/delete",
		OperationID:  "deleteCategory",
		Summary:      "Delete a category",
		Tags:         []string{"categories"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/category/editName", "editCategoryName", "Edit a category's name", "categories").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/category/editDescription", "editCategoryDescription", "Edit a category's description", "categories").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))
}

func registerResourceCategoryRoutes(r *openapi.Registry) {
	resourceCategoryType := reflect.TypeOf(models.ResourceCategory{})
	resourceCategoryQueryType := reflect.TypeOf(query_models.ResourceCategoryQuery{})
	resourceCategoryEditorType := reflect.TypeOf(query_models.ResourceCategoryEditor{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resourceCategories",
		OperationID:          "listResourceCategories",
		Summary:              "List resource categories",
		Tags:                 []string{"resourceCategories"},
		QueryType:            resourceCategoryQueryType,
		ResponseType:         reflect.SliceOf(resourceCategoryType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/resourceCategory",
		OperationID:          "createOrUpdateResourceCategory",
		Summary:              "Create or update a resource category",
		Tags:                 []string{"resourceCategories"},
		RequestType:          resourceCategoryEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         resourceCategoryType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/resourceCategory/delete",
		OperationID:  "deleteResourceCategory",
		Summary:      "Delete a resource category",
		Tags:         []string{"resourceCategories"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/resourceCategory/editName", "editResourceCategoryName", "Edit a resource category's name", "resourceCategories").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/resourceCategory/editDescription", "editResourceCategoryDescription", "Edit a resource category's description", "resourceCategories").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))
}

func registerDescriptionPreviewRoutes(r *openapi.Registry) {
	description := `Render a Description the way the entity's detail page shows it, without
saving it: markdown, then @-mentions, then (for groups, notes, resources,
categories, resource categories and note types) shortcodes against the entity.

Request body fields:
  - text (string) — the Description to render

Query parameters:
  - id (integer, optional) — the entity being edited. Without it (a create form)
    shortcodes stay literal text, as they do on a page with no entity.

Response: {"html"}. Gated at the same capability as saving the entity's
Description, and confined to a group-limited principal's subtree. [mrql] result
limits are capped for responsiveness.`

	for _, p := range []struct{ entity, op, tag string }{
		{"note", "previewNoteDescription", "notes"},
		{"noteType", "previewNoteTypeDescription", "notes"},
		{"group", "previewGroupDescription", "groups"},
		{"relation", "previewRelationDescription", "relations"},
		{"relationType", "previewRelationTypeDescription", "relations"},
		{"resource", "previewResourceDescription", "resources"},
		{"tag", "previewTagDescription", "tags"},
		{"category", "previewCategoryDescription", "categories"},
		{"resourceCategory", "previewResourceCategoryDescription", "resourceCategories"},
		{"templatePartial", "previewTemplatePartialDescription", "templatePartials"},
		{"query", "previewQueryDescription", "queries"},
	} {
		r.Register(openapi.NewRoute(http.MethodPost, "/v1/"+p.entity+"/previewDescription", p.op, "Preview a description", p.tag).
			WithIDParam("id", false).
			WithDescription(description))
	}
}

func registerTemplatePartialRoutes(r *openapi.Registry) {
	templatePartialType := reflect.TypeOf(models.TemplatePartial{})
	templatePartialQueryType := reflect.TypeOf(query_models.TemplatePartialQuery{})
	templatePartialEditorType := reflect.TypeOf(query_models.TemplatePartialEditor{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/templatePartials",
		OperationID:          "listTemplatePartials",
		Summary:              "List template partials",
		Tags:                 []string{"templatePartials"},
		QueryType:            templatePartialQueryType,
		ResponseType:         reflect.SliceOf(templatePartialType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/templatePartial",
		OperationID:          "createOrUpdateTemplatePartial",
		Summary:              "Create or update a template partial (admin only)",
		Tags:                 []string{"templatePartials"},
		RequestType:          templatePartialEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         templatePartialType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	// /edit is a form-submission alias of the create/update route above.
	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/templatePartial/edit",
		OperationID:          "updateTemplatePartial",
		Summary:              "Update a template partial (admin only; form alias)",
		Tags:                 []string{"templatePartials"},
		RequestType:          templatePartialEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         templatePartialType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/templatePartial/delete",
		OperationID:  "deleteTemplatePartial",
		Summary:      "Delete a template partial (admin only)",
		Tags:         []string{"templatePartials"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	// No editName route: a partial's Name must stay kebab-case, which the
	// generic name editor does not enforce. Names change via create/update.
	r.Register(openapi.NewRoute(http.MethodPost, "/v1/templatePartial/editDescription", "editTemplatePartialDescription", "Edit a template partial's description (admin only)", "templatePartials").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/templatePresets",
		OperationID:          "listTemplatePresets",
		Summary:              "List starter template presets (static bundles)",
		Tags:                 []string{"templatePartials"},
		ResponseType:         reflect.SliceOf(reflect.TypeOf(template_presets.Preset{})),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

func registerQueryRoutes(r *openapi.Registry) {
	queryType := reflect.TypeOf(models.Query{})
	queryQueryType := reflect.TypeOf(query_models.QueryQuery{})
	queryEditorType := reflect.TypeOf(query_models.QueryEditor{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/queries",
		OperationID:          "listQueries",
		Summary:              "List queries",
		Tags:                 []string{"queries"},
		QueryType:            queryQueryType,
		ResponseType:         reflect.SliceOf(queryType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/query",
		OperationID:          "getQuery",
		Summary:              "Get a specific query",
		Tags:                 []string{"queries"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         queryType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/query",
		OperationID:          "createOrUpdateQuery",
		Summary:              "Create or update a query",
		Tags:                 []string{"queries"},
		RequestType:          queryEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         queryType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/query/delete",
		OperationID:  "deleteQuery",
		Summary:      "Delete a query",
		Tags:         []string{"queries"},
		IDQueryParam: "Id",
		IDRequired:   true,
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/query/run",
		OperationID: "runQuery",
		Summary:     "Run a saved query",
		Description: "Returns the result set as a column list plus one array of values per row, " +
			"index-aligned with it. Columns appear in the order the query's SELECT names them, " +
			"repeated column names are preserved, and the column list is populated even when no " +
			"rows matched.",
		Tags:         []string{"queries"},
		IDQueryParam: "id",
		IDRequired:   false,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Description: "Name of the query to run (alternative to id)"},
		},
		ResponseType:         reflect.TypeOf(contracts.SQLResultSet{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/query/schema",
		OperationID:          "getDatabaseSchema",
		Summary:              "Get database table and column names",
		Description:          "Returns a map of table names to their column names for autocompletion.",
		Tags:                 []string{"queries"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/query/editName", "editQueryName", "Edit a query's name", "queries").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))

	r.Register(openapi.NewRoute(http.MethodPost, "/v1/query/editDescription", "editQueryDescription", "Edit a query's description", "queries").
		WithIDParam("id", true).
		WithRequest(query_models.BasicEntityQuery{}))
}

func registerSearchRoutes(r *openapi.Registry) {
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/entity-picker", OperationID: "browseEntities",
		Summary: "Browse up to 50 eligible entities with rendered identifying content", Tags: []string{"search"},
		QueryType: reflect.TypeOf(query_models.EntityPickerQuery{}), ResponseType: reflect.TypeOf(api_handlers.EntityPickerResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/entity-picker/resolve", OperationID: "resolvePickerEntities",
		Summary: "Revalidate up to 50 selected identities against current scope and constraints", Tags: []string{"search"},
		QueryType: reflect.TypeOf(query_models.EntityPickerResolveQuery{}), ResponseType: reflect.TypeOf(api_handlers.EntityPickerResolveResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
	searchResponseType := reflect.TypeOf(query_models.GlobalSearchResponse{})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/search",
		OperationID: "globalSearch",
		Summary:     "Global search across all entities",
		Tags:        []string{"search"},
		// Spelled out rather than derived from GlobalSearchQuery: the handler
		// reads types as ONE comma-separated value, which the derived array
		// parameter (repeat the key) misdocumented.
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "q", Type: "string", Description: "Search text"},
			{Name: "limit", Type: "integer", Description: "Maximum results, capped at 200 (default 20)"},
			{Name: "types", Type: "string", Description: "Comma-separated entity types to search, e.g. note,group. Names are singular: resource, note, group, tag, category, query, relationType, noteType, resourceCategory, mrqlQuery."},
		},
		ResponseType:         searchResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})
}

// registerMetaEditRoute returns a RouteInfo describing the /v1/{entity}/editMeta
// endpoint. This handler is shared by notes, groups, and resources — each takes
// an `id` query param and a form body with `path` (JSON pointer-ish) and
// `value` (raw JSON).
//
// BH-022: registered for notes, groups, and resources. The handler itself lives
// at server/api_handlers/meta_edit_handler.go and is wired up in server/routes.go.
func registerMetaEditRoute(entity, tag string) openapi.RouteInfo {
	return openapi.RouteInfo{
		Method:       http.MethodPost,
		Path:         "/v1/" + entity + "/editMeta",
		OperationID:  "edit" + capitalizeFirst(entity) + "Meta",
		Summary:      "Edit a " + entity + "'s meta JSON at a given path",
		Description:  "Performs a deep-merge-by-path update of the entity's Meta JSON column. `path` is a dotted key path; `value` is raw JSON that replaces the node at that path.",
		Tags:         []string{tag},
		IDQueryParam: "id",
		IDRequired:   true,
		RequestContentTypes: []openapi.ContentType{
			openapi.ContentTypeForm,
			openapi.ContentTypeJSON,
		},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "path", Type: "string", Required: true, Description: "Dotted path inside Meta to update (also accepted as a form/JSON field)"},
			{Name: "value", Type: "string", Required: true, Description: "Raw JSON value to write at the path (also accepted as a form/JSON field)"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	}
}

// capitalizeFirst uppercases the first byte of a non-empty ASCII string.
func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	if s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-'a'+'A') + s[1:]
	}
	return s
}

// registerMRQLRoutes documents the /v1/mrql subsystem. The handlers live in
// server/api_handlers/mrql_api_handlers.go. BH-022: registered MRQL routes
// that were previously invisible to the OpenAPI spec.
func registerMRQLRoutes(r *openapi.Registry) {
	// Request body shapes are defined inline — the real request types in
	// mrql_api_handlers.go are package-private. We describe them as JSON
	// objects using ExtraQueryParams-style documentation in the summary.
	mrqlTag := []string{"mrql"}

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql",
		OperationID: "executeMRQL",
		Summary:     "Execute an MRQL query",
		Description: `Parses, validates, translates, and executes a Mahresources Query Language (MRQL) query.

Request body fields:
  - query   (string, required) — the MRQL source
  - limit   (integer)          — items per bucket (grouped) or total items
  - buckets (integer)          — buckets per page (grouped mode only)
  - page    (integer)          — 1-based page number
  - offset  (integer)          — explicit cursor offset (takes precedence over page)

  - displayPage (integer) — 1-based display page for render=list
  - displaySize (integer) — cards per display page, capped at 100
  - displayOffset (integer) — listPage.nextOffset from the preceding bucket page,
    relative to the authored bucket OFFSET
  - displayItemOffset (integer) — listPage.nextItemOffset from the preceding
    bucket page; resumes within a bucket without changing its authored LIMIT
  - snapshot (string) — signed random-sample token from a previous list response;
    preserves the bounded sample and order for subsequent display pages

Query parameter:
  - render (0, 1, or list) — 1 populates RenderedHTML from CustomMRQLResult.
    list returns bounded selectable cards using CustomMRQLResult when configured,
    otherwise the standard entity partial. Flat listPage.total counts within the
    query LIMIT/OFFSET. Bucketed pages bound cards across and within buckets;
    pass both continuation offsets back to reach every item. An inline query
    budget warning asks readers to reduce displaySize if card content is omitted.

"warnings" lists what the reader should know about a result: rows that a limit
or a timeout cut off, or a name in the query that does not exist.

An aggregated GROUP BY response carries "columns": the result's column names in
the order the query wrote them (group-by fields first, then aggregates), matching
the header /v1/mrql/export?format=csv emits. "rows" is unchanged — each row is
still an object keyed by column name — so "columns" is additive. Read it rather
than the key order of a row: JSON objects carry no order, and a JavaScript
consumer enumerating a row's keys will not see the order the query was written
in.

A bucketed GROUP BY response carries "keyColumns" for the same reason: the
group-by key names in the order the query wrote them, matching the leading
columns of the CSV export's bucketed header. Each bucket's "key" object is
unchanged, and may carry entries "keyColumns" does not name — a bucket keyed on
a relation field also gets "<field>_id", so two same-named groups stay
distinguishable.

An aggregated response (a GROUP BY with aggregates, or a summary: aggregates with
no GROUP BY) also carries "columnInfo", parallel to "columns", one entry per
column: name, role ("key" or "aggregate"), kind (category, date, bin, number,
datetime or text), and where they apply field, period (a date key), binWidth and
binDecimals (a bin key), unit ("bytes" or "percent"), measure ("count", "percent",
"percent_if" or "value") and label (the condition behind a COUNT_IF / PERCENT_IF). A noteType
or category key also carries "labels", an id-to-name map for the IDs in the
returned rows. "truncated" is true only when the LIMIT cut off at least one more
row; a summary never sets it.`,
		Tags:                mrqlTag,
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "render", Type: "string", Description: "0: entity JSON; 1: CustomMRQLResult HTML; list: paginated selectable cards with listPage metadata"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql/validate",
		OperationID: "validateMRQL",
		Summary:     "Validate MRQL syntax",
		Description: `Parses and validates an MRQL query without executing it.

Request body fields:
  - query (string, required)
  - filter (boolean) and entityType (string): check a list page's filter
    expression for that entity instead of a full query

Response: {"valid": bool, "errors": [...], "params": [...], "hints": [...]}

"hints" is advice about a valid query, such as a tag name that does not exist:
{"message", "pos", "length"}. A hint never makes a query invalid. "pos" and
"length" of an error or a hint are bytes in the query as it was sent.`,
		Tags:                 mrqlTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql/explain",
		OperationID: "explainMRQL",
		Summary:     "Explain the effective SQL and optimizer plans for MRQL",
		Description: `Parses, binds parameters, validates, and translates an MRQL query, then
returns the generated SQL statement(s) without executing the underlying query. The
explanation describes the Effective MRQL Query after default limits, safety bounds,
resolved SCOPE, and any RBAC-forced scope have been applied.

Request body fields (provide one of query / id / name):
  - query       (string) — inline MRQL source
  - id          (integer) — saved query id
  - name        (string) — saved query name
  - params      (object) — $name placeholder bindings
  - nativePlan  (boolean) — admin-only; ask the active database optimizer for a non-executing plan

Query parameters:
  - param.<name>=<value> — alternative to the params object (always strings)

The additive response includes queryFingerprint, executionShape, and statements.
Each statement retains label/sql/vars/interpolated and optionally includes nativePlan:
{"dialect","format","plan"}. SQLite uses EXPLAIN QUERY PLAN rows; PostgreSQL
uses EXPLAIN (FORMAT JSON). EXPLAIN ANALYZE is never used. All native statements
share one MRQL timeout and the request fails atomically if any plan fails.

Bucketed grouping reports key discovery plus data-dependent fan-out bounds rather
than executing discovery. A principal scoped to no groups receives statements: []
and zero-statement bounds. Non-admins retain generated-SQL explain access but receive
403 when nativePlan=true.`,
		Tags:                 mrqlTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/mrql/export",
		OperationID:          "exportMRQLGet",
		Summary:              "Export MRQL query results as CSV or JSON (GET)",
		Description:          "GET form of /v1/mrql/export: all inputs (query, id/name, format, param.<name>, pagination) are supplied as query parameters. See the POST form for the CSV/JSON shape details.",
		Tags:                 mrqlTag,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "query", Type: "string", Description: "Inline MRQL source (or use id/name)"},
			{Name: "id", Type: "integer", Description: "Saved query id"},
			{Name: "name", Type: "string", Description: "Saved query name"},
			{Name: "format", Type: "string", Description: "Export format: csv (default) or json"},
		},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql/export",
		OperationID: "exportMRQL",
		Summary:     "Export MRQL query results as CSV or JSON",
		Description: `Executes a query (inline or saved) and streams the result as a file download.

Accepts the same inputs as /v1/mrql (query or id/name, params / param.<name>, limit,
page, buckets, offset) plus:
  - format (csv|json) — default csv

CSV shapes: aggregated → GROUP BY keys + aggregate aliases; flat → fixed scalar
columns per entity (meta as a JSON string); bucketed → bucket-key columns then the
flat item columns. CSV requires a single entity type; use format=json for
cross-entity results. When no explicit LIMIT is present the default is applied and
reported via the X-MRQL-Default-Limit-Applied response header.`,
		Tags:                 mrqlTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "format", Type: "string", Description: "Export format: csv (default) or json"},
			{Name: "preflight", Type: "string", Enum: []string{"1"}, Description: "1 validates the query and its limits and answers 204 without exporting."},
		},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql/complete",
		OperationID: "completeMRQL",
		Summary:     "Get MRQL autocomplete suggestions",
		Description: `Returns completion suggestions for the MRQL token at the given cursor offset.

Request body fields:
  - query      (string, required)
  - cursor     (integer) — cursor position in the query, in UTF-16 units (a JavaScript string index)
  - entityType (string)  — resource, note or group, with filter
  - filter     (boolean) — the query is a bare filter for entityType, as in the list pages

Where a tag, group, category, note type, content type, Meta key or Meta value can stand,
the suggestions are the real names the caller may see, at most 20. Each of these carries
from and to, the UTF-16 range in the query that its value replaces. A suggestion without
them replaces the word before the cursor.`,
		Tags:                 mrqlTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql/generate",
		OperationID: "generateMRQL",
		Summary:     "Generate an MRQL draft from natural language",
		Description: `Generates, parses, validates, and lints an MRQL draft from a natural-language prompt.

Request body fields:
  - prompt (string, required) — user request to convert into MRQL

The endpoint does not execute MRQL. The server sends the prompt and syntax-only MRQL instructions to the configured AI provider.`,
		Tags:                 mrqlTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	// Saved MRQL queries
	savedMRQLType := reflect.TypeOf(models.SavedMRQLQuery{})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/mrql/saved",
		OperationID: "listSavedMRQLQueries",
		Summary:     "List or fetch saved MRQL queries",
		Description: "Without `id`: paginated list of saved queries (pass `all=1` for the full set). With `id`: returns a single saved query.",
		Tags:        mrqlTag,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "id", Type: "integer", Description: "Fetch a single saved query by ID"},
			{Name: "all", Type: "integer", Description: "Set to 1 to disable pagination"},
		},
		ResponseType:         reflect.SliceOf(savedMRQLType),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql/saved",
		OperationID: "createSavedMRQLQuery",
		Summary:     "Create a saved MRQL query",
		Description: `Request body fields:
  - name        (string, required)
  - query       (string, required) — MRQL source
  - description (string)`,
		Tags:                 mrqlTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         savedMRQLType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPut,
		Path:                 "/v1/mrql/saved",
		OperationID:          "updateSavedMRQLQuery",
		Summary:              "Update a saved MRQL query",
		Tags:                 mrqlTag,
		IDQueryParam:         "id",
		IDRequired:           true,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseType:         savedMRQLType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/mrql/saved/delete",
		OperationID:          "deleteSavedMRQLQuery",
		Summary:              "Delete a saved MRQL query",
		Tags:                 mrqlTag,
		IDQueryParam:         "id",
		IDRequired:           true,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/mrql/saved/run",
		OperationID: "runSavedMRQLQuery",
		Summary:     "Execute a saved MRQL query by id or name",
		Description: "Runs a previously saved MRQL query. Accepts either `id` or `name` to identify the saved query, plus the same pagination params as /v1/mrql. With render=list, accepts displayPage, displaySize, displayOffset, displayItemOffset and snapshot in the JSON body; returns the same bounded cards and continuation metadata.",
		Tags:        mrqlTag,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "id", Type: "integer", Description: "Saved query ID"},
			{Name: "name", Type: "string", Description: "Saved query name (fallback if id not found)"},
			{Name: "limit", Type: "integer"},
			{Name: "page", Type: "integer"},
			{Name: "buckets", Type: "integer"},
			{Name: "offset", Type: "integer"},
			{Name: "render", Type: "string", Description: "0: entity JSON; 1: CustomMRQLResult HTML; list: paginated selectable cards with listPage metadata"},
		},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	// Shortcode editor tooling
	shortcodesTag := []string{"shortcodes"}

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/shortcodes/docs",
		OperationID: "listShortcodeDocs",
		Summary:     "List shortcode documentation",
		Description: `Returns a machine-readable catalogue of the built-in shortcodes
(meta, property, mrql, conditional, link, each, item) plus every shortcode
registered by an enabled plugin. Powers editor lint, autocomplete, and hover docs.

Each item: {name, syntax, description, isBlock ("no"|"optional"|"required"),
source ("builtin"|"plugin"), attrs: [{name, type, required, default, description,
enum, valueModeEnum, wildcard}], examples: [{title, code, notes}]}. valueModeEnum,
when present, is the closed set for the attribute when the shortcode has a
non-empty value= ([mrql value=]'s format= takes a value format there instead of a
result layout).`,
		Tags:                 shortcodesTag,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/shortcodes/lint",
		OperationID: "lintShortcodes",
		Summary:     "Lint shortcode markup",
		Description: `Parses shortcode markup and returns diagnostics without executing any
shortcode, plugin code, or database query (only the MRQL parser runs, to
syntax-check query attributes).

Request body fields:
  - content (string) — the template text to lint
  - mode (string) — the language of the text: html or css
  - slot (string) — the template field it is for, e.g. CustomListHeader, which
    has no current entity for $this
  - entityType (string) — what the template renders for: group, resource or
    note; reports shortcodes that work only on another type

Response: {"issues": [{"start", "end", "severity" ("error"|"warning"|"info"),
"message"}]}. Offsets are byte positions into content.`,
		Tags:                 shortcodesTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/shortcodes/deferred",
		OperationID: "renderDeferredShortcode",
		Summary:     "Render a deferred [lazy]/[details] block, an [autorefresh] block or a [reload] region",
		Description: `Renders a template body on demand — invoked by the frontend when a [lazy] block
scrolls into view, a [details] disclosure is first opened, a [reload] button is
activated, an inline editor saves while an [autorefresh] block is on the page,
or a [calendar] month changes.

Request body fields:
  - token (string, required) — the sealed token emitted during the display-page
    render, either in a block's placeholder or host element, or on the region
    wrapper a slot containing a [reload] button is given. It authenticates the exact entity and
    template body the server itself produced; no client-supplied template text is
    trusted.

Response fields:
  - html (string) — the rendered body.
  - entity (object) — the entity the body was rendered against, for refreshing the
    page's Alpine "entity" scope. Custom templates bind to it directly, and those
    bindings resolve against the scope the page built at load, so the frontend
    installs this before hydrating the new markup. Notes are narrowed to the
    list-card projection (no shareToken, no blocks, hasShare set instead): a token
    identifies an entity but not the surface that minted it, so the endpoint
    cannot tell a card's token from a display page's and returns the shape that is
    safe for both. The frontend merges it into the existing scope rather than
    replacing it, so a detail page keeps the wider fields it started with, and it
    discards a response whose snapshot is older than the one already in scope —
    html and entity together, since the markup was expanded from that same
    snapshot.

The entity is reloaded through the request-scoped context, so an out-of-subtree id
returns 404. Semantically a read: gated at capRead (any authenticated principal)
and CSRF-exempt.`,
		Tags:                 shortcodesTag,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	previewDescription := `Renders a Custom* template slot against a real entity without saving, for a
live preview in the editor.

Request body fields:
  - entityId   (integer, required unless carrier) — the entity to render against
  - content    (string) — the template slot body to render. Markup for every
    slot but CustomCSS, whose body is a stylesheet.
  - css        (string) — CustomCSS to process alongside
  - slot       (string) — which Custom* field content came from. It decides how
    content is linted, because a stylesheet carries no <style> wrapper of its
    own to say it is one. "CustomCSS" lints content as a stylesheet, and a css
    that repeats it verbatim is then the same document, linted once. Any other
    slot makes content markup and css a second document, each linted its own
    way even when their text matches. Omitting slot lints content as markup,
    which is what this endpoint always did; if css repeats it verbatim the
    document is ambiguous, so the stylesheet reading is reported as well, minus
    the findings the two readings share.
  - categoryId (integer) — the category being edited (for a mismatch warning;
    required when carrier is set)
  - carrier    (boolean) — render against the category/type itself rather than a
    member entity (used for CustomListHeader, CustomListFooter, CustomListEmpty,
    CustomFormGuide and CustomCellHeader). entityId is then ignored and categoryId
    identifies the carrier.

Response: {"html", "css", "entity", "issues": [...], "cssIssues": [...]}.
"issues" holds the content buffer's lint findings and warnings about a category
mismatch or a title or preview replacement that would fall back to the default.
"html" retains the rendered draft. "cssIssues" holds the CSS buffer's findings.
Each list uses byte offsets into its own buffer. "entity" is
the carrier entity marshaled like the display pages' json filter, so the preview
frame can recreate the x-data="{ entity: ... }" Alpine scope those pages provide.
Executes MRQL and plugin shortcodes, so it is gated at the same capability as
saving the template (admin for category/resourceCategory, editor for noteType).
[mrql] result limits are capped for responsiveness.`

	for _, p := range []struct{ path, op, carrier string }{
		{"/v1/category/previewTemplate", "previewCategoryTemplate", "group"},
		{"/v1/resourceCategory/previewTemplate", "previewResourceCategoryTemplate", "resource"},
		{"/v1/noteType/previewTemplate", "previewNoteTypeTemplate", "note"},
	} {
		r.Register(openapi.RouteInfo{
			Method:               http.MethodPost,
			Path:                 p.path,
			OperationID:          p.op,
			Summary:              "Preview a custom template slot",
			Description:          previewDescription,
			Tags:                 shortcodesTag,
			RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
			ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		})
	}

	generateDescription := `Generate a custom template section from a natural-language prompt using the
configured AI provider. Returns 503 when its credential or model is not configured.

Request body fields:
  - target     (string) — "slot" (default), "metaschema", or "bundle" (whole template)
  - slot       (string) — the slot field for target=slot. Accepts any Custom* field the
    carrier declares, which is CustomHeader, CustomDetailFooter, CustomSidebar,
    CustomSummary, CustomPanelSummary, CustomAvatar, CustomHoverCard, CustomListHeader,
    CustomListFooter, CustomMRQLResult, CustomEntityPickerResult, CustomDetailTitle,
    CustomDetailDescription, CustomCardTitle, CustomCardDescription, CustomDetailBody,
    CustomRelatedEntities, CustomSidebarFooter, CustomCardFooter, CustomCalendarEntry, CustomListEmpty,
    CustomFormGuide and CustomCSS on all three carriers, plus CustomOwnEntities and CustomStatistics on a
    category, CustomPreview, CustomDetailPreview, CustomCardPreview, CustomLightbox,
    CustomCell and CustomCellHeader on a resource category, and CustomShareHeader and
    CustomShareFooter on a note type. Each HTML field also has a CSS companion, e.g. CustomCardTitleCSS.
    A slot the carrier does not declare is rejected with 400 "unknown template slot",
    so the accepted set differs per endpoint.
  - mode       (string) — "html", "css" or "json". Ignored wherever the target
    already settles the format, which is everywhere a public request can reach:
    a slot target takes CSS from slot == "CustomCSS" and HTML otherwise, and the
    metaschema and bundle targets have formats of their own. It is read only for
    a slot target naming no slot, which this endpoint rejects. Both the model's
    instructions and the lint of its reply follow the resolved format, so this
    field cannot put them at odds.
  - content    (string) — current slot content to refine/extend
  - metaSchema (string) — the (possibly unsaved) MetaSchema being authored
  - prompt     (string, required) — the natural-language request
  - categoryId (integer) — the carrier being edited (for schema + sample entity)
  - entityId   (integer) — a member to sample first; ignored unless it belongs to
    categoryId. Up to five members are sampled, the newest after it.
  - name, description (string) — the category's (possibly unsaved) name and
    description; empty falls back to the saved category
  - sectionConfig (string) — the (possibly unsaved) Section Config JSON; empty
    falls back to the saved one
  - siblingSlots (string) — a JSON object of the form's current slot values by
    field name, laid over the saved ones; a key that is present wins even when
    empty, and unknown keys are ignored. Malformed JSON is a 400.
  - slots      (array of strings) — target=bundle only: the sections to generate,
    each an HTML slot field such as CustomHeader (generated with its CSS companion,
    which is never named) or CustomCSS. Omitted lets the planner choose which of
    the carrier's sections to fill. A present list is forced: every named section
    is generated. Unknown names, a companion such as CustomHeaderCSS, a name the
    carrier does not declare, an empty list, and CustomCSS without any other
    section are each a 400, as is slots on any other target.
  - dryRun     (boolean) — return the disclosure instead of generating; calls no provider
  - groundingHash (string) — required unless dryRun: the groundingHash of the
    disclosure the user approved
  - previewMRQL, previewPlugins (boolean) — harness mode only, both off by default,
    both part of the disclosure and so of its groundingHash: previews run [mrql]
    queries; previews run plugin shortcodes read-only. Classic mode ignores them.
  - privacyOff (boolean) — Privacy mode is on unless this is true, in both modes. With
    it on, every Entity value read from the library (names, descriptions, Meta values,
    tags, owners, URLs, file names and hashes, locations, share tokens, note blocks,
    revision labels, dates) is replaced by a Placeholder such as "⟦ab·text 3 · 1 line
    · ~50 chars⟧" before anything is sent to the provider. Template source, field names,
    the MetaSchema, category and type names and the prompt stay readable. Part of the
    disclosure and so of its groundingHash: approving with it on and sending with it off
    is a 409. With the administrator setting ai_template_privacy_mode=always (default
    per-run), privacyOff is a 400 "Privacy mode is required on this server", a dry run
    included. With Privacy mode on, previewPlugins is a 400 "plugin previews are not
    available in Privacy mode". Both refusals come before any library read.

Generation takes two requests. A dry run returns the disclosure: {"mode", "sections":
[{"call", "role", "key", "label", "bytes", "text", "constant", "shared"}], "destination":
{"endpoint", "host", "profiles": [{"kind", "model", "thinking", "maxTokens", "maxCalls"}]},
"transport": {"stream", "responseFormat", "contentType", "authorization"},
"continuationRule": {"version", "text"}, "groundingHash"}, plus "privacy"
({"on", "locked"}, in both modes and part of the hash), "legend" (a list of
{"placeholder", "value"} entries, never hashed and present only with Privacy mode on, one
entry per spelling so a URL value has two: "⟦tag·url N⟧" and "https://placeholder.invalid/tag-url-N")
and, in harness mode only, "tools", "caps", "optIns" and "envelope" (described below). "mode" is
"classic" or "harness". "sections" are the system and user messages of the
provider calls, split into labelled parts. In classic mode the provider request
is built only from them. In harness mode they are the Seed and instructions
only: later requests also carry the Tool results the run produces, which cannot
be disclosed beforehand and are bounded by the disclosed "caps". A section with "shared" true belongs to
every call of a whole-template request and is listed once. "endpoint" is the URL the provider
posts to, with each query value shown as "…". "groundingHash" is the sha256 of
the exact URL (escaped path and query included), the destination, the
transport, the continuation rule, every section and the mode. In harness mode it
also covers the tools, the caps, the opt-ins, the envelope and the account
identity (user ID, role, scope Group and superuser flag, which the disclosure
never shows), so a change to any of them between approval and the real request
is a changed hash. The real request repeats
the same fields with "groundingHash"; the server rebuilds the disclosure and
answers 409 "the data to be sent changed; review it again" when the hash no
longer matches (for example a new member entity became the sample), and 400
when it is missing. Neither calls the provider.

Harness mode (ai_template_generation_mode, the default) runs the request as a
multi-Turn Generation run: the model reads through Tools, then submits a Draft.
Its disclosure adds {"tools": [{"name", "description", "parameters"}], "caps":
{"maxTurns", "deadline", "tokenBudget", "callsPerTurn", "toolTimeout",
"previewTimeout", "budgetNote", "resultCaps": [{"tool", "bytes", "entries"}]},
"optIns": {"previewMRQL", "previewPlugins"}, "envelope"}; "envelope" is the
sentence the user approves, saying what the Tools can reach and what each opt-in
adds. Its one profile's "maxCalls" is the Turn cap. The repair, planning and
per-section calls described below do not exist in harness mode: a whole
template is one run that submits all of its fields.
A group-limited account (confined to a Group's subtree, or a role that requires
one) is refused with 403 "Generation runs are not available to group-limited
accounts", a dry run included. An account has at most 2 live runs; a third is a
429. Access is re-checked around every Turn and again just before the Draft or
transcript is written; an account whose access changed gets a 403 (an "error"
event with status 403 on a stream) and nothing the run read.

A real harness request sent with "Accept: text/event-stream" is answered as a
stream of server-sent events once the run reaches its first Turn; any error
found earlier keeps its ordinary status code. Without that header the answer is
one JSON result at the end, and a failed run's JSON error body adds "stopReason",
"transcript" and, with Privacy mode on, "legend" when the run kept a transcript. Events (the data line of each is one JSON
object):
  - run: {"runId", "maxTurns", "deadline" (a duration such as "5m0s"), "tokenBudget"}, first. The
    caps are omitted when the generator does not report them.
  - turn: {"turn", "maxTurns", "finalReason"}; finalReason is empty or the stop
    reason that made this the final Turn (turn_cap, finish_now, deadline, budget).
  - tool: {"turn", "name", "args", "bytes", "isError", "durationMs"}; "name" is a
    Tool name or "unknown". "args" holds only field, type, kind, entityType,
    direction and carrierType from fixed sets, and id, entityId, number, from, to,
    offset, limit and buckets as decimal text.
  - submission: {"turn", "field", "errors", "warnings"}.
  - usage: {"turn", "budgetUsed", "budgetMax"}.
  - result: the full response described below, plus "stopReason" (done, turn_cap,
    finish_now, deadline, budget, length_repeated, no_tool_call, provider_error or
    privacy_guard), "submitted" (the fields the model submitted), "transcript" and,
    with Privacy mode on, "legend". Last.
  - error: {"error", "status", "stopReason", "transcript", "legend"}. "status" is the code
    the same failure has without a stream. "transcript" is every message sent and
    received so far, and "legend" (Privacy mode only) maps its Placeholders to their
    values; both are absent when access changed, and the legend is dropped exactly
    when the transcript is. Last.
Progress events (turn, tool, submission, usage) carry no free text: only Tool
names, values from fixed sets, IDs and counts. They can be dropped when the
client reads slowly; run, result and error are not. A comment line ": heartbeat"
is sent every 15 seconds. A write that blocks for 10 seconds ends the run.
Leaving the stream cancels the run.
POST .../generateTemplate/finish asks a live run to make its next Turn the final one.

Response: {"target", "content" | "slots", "explanation", "valid", "issues", "slotIssues", "repair", "failedSlots", "legend", "withheldFields"}; "repair" and "failedSlots" occur in classic mode only, "legend" and "withheldFields" only with Privacy mode on (see below).
"content" is set for slot/metaschema; "slots" (a field→markup map) for bundle.
"valid" is false with "issues" when the draft fails lint / JSON-Schema validation,
was cut off at the output limit, or exceeds 20,000 bytes; the draft is still
returned for review (HTTP 200). "slotIssues" groups a bundle's issues by slot.
In classic mode, when the first draft has error-severity issues (or half an HTML/CSS pair) the
server makes one more call, the disclosed repair call, and keeps its answer only
if it scores better and still holds the draft's content; "repair" then reports
{"attempted", "applied", "reason"}, with reason one of "budget", "disabled",
"provider_error", "timeout" or "not_better". A repair takes no rate-limit slot, and neither does a call of a whole-template request. A 502 for a pair that stayed broken after a repair attempt carries the same "repair" object beside "error".
A truncated draft is never repaired, and the field is absent when the first
draft needed none.
In classic mode a whole template (target=bundle) is generated in several calls. When it names
more than one section, or CustomCSS, a planning call first settles one shared
design (class prefix, palette, layout, which sections to fill and, if CustomCSS
was requested, new shared CSS rules); then one call per section fills an HTML
slot and its CSS companion, at most 5 at a time, under one deadline of 55
seconds for the whole request. The planning call is never repaired, and its
failure is a 502 (504 on timeout) with no section call made. Each section call
is repaired on its own as above. A section whose pair could not be generated
(a provider error, a timeout, a reply cut off at the output limit, or a pair
still broken after its repair) is left out of "slots", named in "failedSlots"
(its HTML slot field, for example "CustomSidebar") and warned about in "issues";
the other sections are returned whole. When every section fails the request is a
502 (504 when all timed out) and nothing is returned. A section that was not
chosen is absent from "slots", not empty. CustomCSS is append-only: when it is
requested and the plan adds shared rules, the returned CustomCSS is the current
CustomCSS, byte for byte, followed by the new rules, and it is absent when
there is nothing to add. A single pair (one section, no CustomCSS) is one call
and never returns CustomCSS.
Rate-limited per client IP: 10 generations and, separately, 30 dry runs a minute.
A whole-template request takes one generation slot however many calls it makes.
Privacy mode and the response. "legend" is [{"placeholder", "value"}], one entry per
spelling (a URL value has two), for the browser only: it is never stored or logged. A
Placeholder is never mapped back into a Draft. A harness "submit" containing one is
refused with an error result (other fields of the call still commit), and any field of
the final Draft that still carries a Placeholder this request issued (classic mode
after repair, planner CSS appended into CustomCSS included, or the harness backstop) is
returned as "" and named in "withheldFields", with an error issue; "content" stays a
string (an empty "content" for a standalone field is told apart from a legitimately
empty one by not being listed), and withholding either member of an HTML/CSS pair
withholds both. A request the privacy guard refuses to send because it carried an
Entity value is never sent: the answer is 500 "Privacy mode stopped a request that
contained an entity value. Nothing was sent" with no Draft. A harness run reports
stopReason "privacy_guard"; its transcript marks every record of the refused Turn
"sent": false (and reverts a stub first written in that Turn), and the JSON error
body and the stream's "error" event carry that transcript with the "legend". When the
Seed alone exceeds the masker's limits (20,000 distinct values, 4 MiB of values, or one
value over 256 KiB) the dry run and the request are a 400 "too much entity data for
Privacy mode" and no disclosure is published. If the account's access changed during
the run, both the transcript and the legend are dropped (403).
Gated at the same capability as saving the template (admin for
category/resourceCategory, editor for noteType).`

	for _, p := range []struct{ path, op string }{
		{"/v1/category/generateTemplate", "generateCategoryTemplate"},
		{"/v1/resourceCategory/generateTemplate", "generateResourceCategoryTemplate"},
		{"/v1/noteType/generateTemplate", "generateNoteTypeTemplate"},
	} {
		r.Register(openapi.RouteInfo{
			Method:               http.MethodPost,
			Path:                 p.path,
			OperationID:          p.op,
			Summary:              "Generate a custom template section from natural language",
			Description:          generateDescription,
			Tags:                 shortcodesTag,
			RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
			ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentType("text/event-stream")},
			ErrorResponses: map[int]string{
				http.StatusForbidden:       "Generation runs are not available to group-limited accounts, or the account's access changed during the run",
				http.StatusTooManyRequests: "A rate limit was exceeded, or the account already has 2 live generation runs",
			},
		})
	}

	toolDescription := `Runs one read Tool of a template generation run, the way a run's model calls it,
for clients that edit templates themselves (an agent over MCP, a script). The Tools
are lint, preview, check_mrql, get_entity, list_related, get_template, list_carriers,
list_members, list_revisions, get_revision, diff_revisions, get_partial and
get_shortcode_docs; templateGuide lists them with their argument schemas.

categoryId names the carrier being edited: lint and preview read its saved fields
when content is omitted, and revisions default to it. A preview renders against
entityId, else one of the carrier's members. previewMRQL runs [mrql] queries in
previews; previewPlugins runs plugin shortcodes, read-only.

The answer is {tool, result, isError}: result is the Tool's text, and isError marks
a result the caller should read and correct (an unknown field, a bad argument).
Refused for group-limited accounts, as generation runs are.`
	guideDescription := `Returns what a template generation run's model is given to work from, without the
parts about the run itself: the shortcode, plugin and MRQL references, the template
partials, the carrier's identity, detail-page layout and metadata schema, sample
values, the starting points and, with slot, that slot's current content. tools lists
the template tools (templateTool) with their argument schemas. slot=MetaSchema gives
the schema-authoring reference.`
	for _, p := range []struct{ carrier, tool, guide string }{
		{"category", "categoryTemplateTool", "categoryTemplateGuide"},
		{"resourceCategory", "resourceCategoryTemplateTool", "resourceCategoryTemplateGuide"},
		{"noteType", "noteTypeTemplateTool", "noteTypeTemplateGuide"},
	} {
		r.Register(openapi.RouteInfo{
			Method:               http.MethodPost,
			Path:                 "/v1/" + p.carrier + "/templateTool",
			OperationID:          p.tool,
			Summary:              "Run one template-authoring tool (lint, preview, reads)",
			Description:          toolDescription,
			Tags:                 shortcodesTag,
			RequestType:          reflect.TypeOf(templateToolRequestDoc{}),
			RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
			ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
			ErrorResponses:       map[int]string{http.StatusForbidden: "Not available to group-limited accounts"},
		})
		r.Register(openapi.RouteInfo{
			Method:               http.MethodPost,
			Path:                 "/v1/" + p.carrier + "/templateGuide",
			OperationID:          p.guide,
			Summary:              "Get the template-authoring reference a generation run is given",
			Description:          guideDescription,
			Tags:                 shortcodesTag,
			RequestType:          reflect.TypeOf(templateGuideRequestDoc{}),
			RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
			ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
			ErrorResponses:       map[int]string{http.StatusForbidden: "Not available to group-limited accounts"},
		})
	}

	for _, p := range []struct{ path, op string }{
		{"/v1/category/generateTemplate/finish", "finishCategoryTemplateRun"},
		{"/v1/resourceCategory/generateTemplate/finish", "finishResourceCategoryTemplateRun"},
		{"/v1/noteType/generateTemplate/finish", "finishNoteTypeTemplateRun"},
	} {
		r.Register(openapi.RouteInfo{
			Method:               http.MethodPost,
			Path:                 p.path,
			OperationID:          p.op,
			Summary:              "Make a live generation run's next Turn its final one",
			Description:          `Finish now: the run's next Turn is the final one, in which the model is asked to submit and no other Tool runs. Returns {"ok": true}. Only the account that started the run can finish it; an unknown run ID and another account's both answer 404. Gated like the carrier's generateTemplate route.`,
			Tags:                 shortcodesTag,
			RequestType:          reflect.TypeOf(api_handlers.TemplateRunFinishRequest{}),
			RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
			ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
			ErrorResponses: map[int]string{
				http.StatusNotFound: "No such live generation run for this account",
			},
		})
	}
}

func registerLogRoutes(r *openapi.Registry) {
	logEntryType := reflect.TypeOf(models.LogEntry{})
	logQueryType := reflect.TypeOf(query_models.LogEntryQuery{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/logs",
		OperationID:          "listLogs",
		Summary:              "List log entries",
		Description:          "Get all log entries, paginated, with optional filters.",
		Tags:                 []string{"logs"},
		QueryType:            logQueryType,
		ResponseType:         reflect.TypeOf(api_handlers.LogEntriesResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/log",
		OperationID:          "getLog",
		Summary:              "Get a specific log entry",
		Tags:                 []string{"logs"},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         logEntryType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/logs/entity",
		OperationID:          "getEntityHistory",
		Summary:              "Get history of a specific entity",
		Description:          "Get all log entries for a specific entity type and ID.",
		Tags:                 []string{"logs"},
		ResponseType:         reflect.TypeOf(api_handlers.LogEntriesResponse{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		Paginated:            true,
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "entityType", Type: "string", Required: true, Description: "Type of entity (e.g., tag, note, resource)"},
			{Name: "entityId", Type: "integer", Required: true, Description: "ID of the entity"},
		},
	})
}

func registerDownloadRoutes(r *openapi.Registry) {
	remoteCreatorType := reflect.TypeOf(query_models.ResourceFromRemoteCreator{})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/download/submit",
		OperationID:            "submitDownload",
		Summary:                "Submit a URL for background download",
		Description:            "Adds one or more URLs to the download queue. Multiple URLs can be submitted by separating them with newlines. `Headers` are extra request headers for this download, accepted on a JSON body only (a form post carries no header map); they are sent to the submitted URL's own origin and nowhere else, and connection-level headers, `Proxy-*`, `Keep-Alive` and `Range` are refused with HTTP 400.",
		Tags:                   []string{"downloads"},
		RequestType:            remoteCreatorType,
		SuccessStatus:          http.StatusAccepted,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodGet,
		Path:                   "/v1/download/queue",
		OperationID:            "getDownloadQueue",
		Summary:                "Get all download jobs",
		Description:            "Returns all download jobs in the queue, including pending, active, and completed jobs.",
		Tags:                   []string{"downloads"},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/download/cancel",
		OperationID:            "cancelDownload",
		Summary:                "Cancel an active download",
		Description:            "Cancels a pending or in-progress download job.",
		Tags:                   []string{"downloads"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraHeaderParams:      legacyJobIdempotencyHeader,
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/download/pause",
		OperationID:            "pauseDownload",
		Summary:                "Pause a download",
		Description:            "Pauses a pending or downloading job. The job can be resumed later.",
		Tags:                   []string{"downloads"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/download/resume",
		OperationID:            "resumeDownload",
		Summary:                "Resume a paused download",
		Description:            "Resumes a paused download job. The download will restart from the beginning.",
		Tags:                   []string{"downloads"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraHeaderParams:      legacyJobIdempotencyHeader,
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/download/retry",
		OperationID:            "retryDownload",
		Summary:                "Retry a failed or cancelled download",
		Description:            "Alias of /v1/jobs/retry. Runs the Retry the resolved Job advertises, which for a download, group export, group import parse or apply, Resource Reduction computation or similarity recompute is offered while the Job is failed, cancelled or interrupted and the Kind's own conditions hold. A download is re-checked against the caller's scope and refused with 409 while another download of its URL is running; any other Kind is dispatched to its own Retry with the Kind's own checks, so a group-limited account's retry of an import is refused with 409.",
		Tags:                   []string{"downloads"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraHeaderParams:      legacyJobIdempotencyHeader,
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodGet,
		Path:                   "/v1/download/events",
		OperationID:            "downloadEvents",
		Summary:                "Server-Sent Events stream for download updates",
		Description:            "Returns a Server-Sent Events stream with real-time updates about download job status changes.",
		Tags:                   []string{"downloads"},
		LegacyJobCompatibility: true,
	})

	// Download history — the durable record of finished downloads, which outlives
	// the in-memory queue.
	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/downloads",
		OperationID: "listDownloadHistory",
		Summary:     "List finished downloads",
		Description: "Returns the persisted history of downloads that reached a terminal state, filtered by status, URL or name, whether it was retried, when it was submitted, when it finished, and why it failed. Admins see every user's downloads; every other principal sees only their own.",
		Tags:        []string{"downloads"},
		// Spelled out rather than derived from DownloadHistoryQuery: that struct
		// also carries the two owner fields, which are the visibility decision and
		// are overwritten from the principal after decoding. Deriving the params
		// would document them as inputs a caller can set, which they are not.
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "status", Type: "string", Description: "Filter by terminal status (completed, failed, cancelled). Repeat for several."},
			{Name: "url", Type: "string", Description: "Substring match over the URL and the download name."},
			{Name: "retried", Type: "string", Description: "`yes` keeps only downloads that were run again (an in-place retry, or a resubmission from the stored payload); `no` keeps only those that were not. Omit for both."},
			{Name: "createdAfter", Type: "string", Description: "Only downloads submitted on or after this date (YYYY-MM-DD or RFC 3339)."},
			{Name: "createdBefore", Type: "string", Description: "Only downloads submitted at or before this instant. A bare YYYY-MM-DD is midnight at the start of that day, so it excludes the day itself; pass the next day, or an RFC 3339 instant, to include it."},
			{Name: "completedAfter", Type: "string", Description: "Only downloads that finished on or after this date (YYYY-MM-DD or RFC 3339). Bounds when the download ended, not when it was submitted; a download that never finished is outside every such window."},
			{Name: "completedBefore", Type: "string", Description: "Only downloads that finished at or before this instant. A bare YYYY-MM-DD is midnight at the start of that day, so it excludes the day itself; pass the next day, or an RFC 3339 instant, to include it. The two shapes ask different questions: a bare date names a calendar day in the database's own time zone, an RFC 3339 value names an instant, so use the second when the distinction matters."},
			{Name: "reason", Type: "string", Description: "Only downloads whose stored error falls in the named failure bucket: `http`, `timeout`, `blocked`, `unsupported`, `limit`, `storage`, `cancelled`, or `other` for a failure none of those claim. Best-effort matching on the error text, and the buckets overlap — an `HTTP 504: Gateway Timeout` is in both `http` and `timeout`. A download that carries no error is in no bucket, `other` included. Omit for all."},
			{Name: "error", Type: "string", Description: "Substring match over the stored error text, case-insensitive (ASCII-folded on SQLite). AND-ed with `reason`."},
			{Name: "sortBy", Type: "string", Description: "Sort column, e.g. `created_at desc`. Repeat for several."},
		},
		Paginated:              true,
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/downloads/retry",
		OperationID:            "retryDownloadHistory",
		Summary:                "Retry stored downloads",
		Description:            "Runs one or more failed or cancelled downloads again from their stored submission, whether or not the original job is still in the queue. Refused for a completed download, for one whose retry is still queued or running, and for a URL the queue is already fetching. Reports an outcome per id.",
		Tags:                   []string{"downloads"},
		RequestType:            downloadRetryIDListRequestType,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		ExtraHeaderParams:      legacyJobIdempotencyHeader,
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/downloads/delete",
		OperationID:            "deleteDownloadHistory",
		Summary:                "Delete stored downloads",
		Description:            "Removes one or more download history rows, and the matching queue entries. A download that is still running or paused is refused, as is one whose retry is still running; cancel it first. Reports an outcome per id.",
		Tags:                   []string{"downloads"},
		RequestType:            downloadIDListRequestType,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	// Resource Reductions — named, durable proposals to collapse Clusters of
	// Identical and Near-Identical Resources down to one Winner each.
	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/reductions",
		OperationID: "listResourceReductions",
		Summary:     "List Resource Reductions",
		Description: "Returns the Resource Reductions the caller may see. Administrators see every one; every other principal sees only the ones it created. The body is {reductions, count, page, progress}: progress maps each listed Reduction id to its Cluster counts, and a Reduction whose plan the background migration has not yet moved to tables has progress.upgrading true and no counts.",
		Tags:        []string{"reductions"},
		// Spelled out rather than derived from ResourceReductionQuery, which also
		// carries the two owner fields — those are the visibility decision and are
		// overwritten from the principal after decoding, so deriving them would
		// document inputs a caller cannot set.
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Description: "Substring match over the Reduction's name."},
			{Name: "status", Type: "string", Description: "Filter by status (draft, computing, ready, failed). Repeat for several."},
			{Name: "sortBy", Type: "string", Description: "Sort column, e.g. `created_at desc`. Repeat for several."},
		},
		Paginated:            true,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/reduction/members",
		OperationID: "listResourceReductionClusterMembers",
		Summary:     "List more members of a Resource Reduction Cluster",
		Description: "Returns up to 200 members of one Cluster after a cursor, for a review card the page cut short (the page's member budget, or a Cluster over 200 members). `after` is the `membersAfter` cursor the review gave; empty starts from the first member. A Cluster the caller may not fully see answers as an unknown one. A Reduction whose plan the background migration has not yet moved to tables answers 503 until it has.",
		Tags:        []string{"reductions"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "id", Type: "integer", Required: true, Description: "The Reduction's id."},
			{Name: "cluster", Type: "string", Required: true, Description: "The Cluster's key."},
			{Name: "after", Type: "string", Description: "The cursor to continue from; empty starts at the first member."},
			{Name: "version", Type: "integer", Description: "The Reduction version the card was rendered at. When sent, a different current version is refused with 409."},
			{Name: "winner", Type: "integer", Description: "The id of the copy the card showed as kept. When sent, a Cluster that keeps a different copy is refused with 409."},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/reduction",
		OperationID:            "createResourceReduction",
		Summary:                "Create a Resource Reduction, or widen an existing one",
		Description:            "Creates a Resource Reduction over a selection of Resources or Groups. Passing the id of an existing Reduction adds the selection to its Extent instead. Groups are expanded through their descendants at compute time, not here.",
		Tags:                   []string{"reductions"},
		RequestType:            reductionCreatorType,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/reduction/edit",
		OperationID:          "editResourceReduction",
		Summary:              "Change a Resource Reduction's settings",
		Description:          "Renames a Reduction or changes its matching mode, Winner Rule or keep-as-version flags. The request carries the version the caller last saw; a stale one is refused with 409 rather than merged.",
		Tags:                 []string{"reductions"},
		RequestType:          reductionEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/reduction/delete",
		OperationID:          "deleteResourceReduction",
		Summary:              "Delete a Resource Reduction",
		Description:          "Removes a Resource Reduction. Reductions never expire, so this is the only way one goes. The Resources it named are untouched.",
		Tags:                 []string{"reductions"},
		RequestType:          reductionEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/reduction/compute",
		OperationID:          "computeResourceReduction",
		Summary:              "Compute a Resource Reduction's Clusters",
		Description:          "Starts the background clustering job for a Resource Reduction and returns the row with its computing status. Clusters the reviewer has already acted on are carried forward untouched. Refused with 409 while a run is already in flight.",
		Tags:                 []string{"reductions"},
		RequestType:          reductionEditorType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/reduction/cluster",
		OperationID:          "overrideResourceReductionCluster",
		Summary:              "Record a review decision about one Cluster",
		Description:          "Promotes a member to Winner, ejects or restores a member, skips or reopens a Cluster, or checks and unchecks it. Promotion is refused when it would demote a Winner outside the Extent, and on the Near-Identical tier it ejects any Loser with no stored pair to the new Winner. Checking an unusually large Near-Identical Cluster needs `acknowledgeOversized`. A `membersSeen` that is sent, zero included, must equal the Cluster's copy count or the check is refused with 400; leaving it out lets the acknowledgement alone stand. A `winnerId` that is sent must be the copy the Cluster keeps, or the check is refused with 409. Carries the version the caller last saw; a stale one is refused with 409.",
		Tags:                 []string{"reductions"},
		RequestType:          reductionOverrideType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/reduction/clusters",
		OperationID:          "bulkCheckResourceReductionClusters",
		Summary:              "Check or uncheck many Clusters of a Resource Reduction at once",
		Description:          "Approves (check) or clears (uncheck) either the listed Cluster ids, any tier, or every open Identical Cluster (allIdentical, which needs the expectedCount the caller saw and never reaches the Near-Identical tier). A check leaves alone every Cluster that needs individual review (lossy, oversized, or keeping a lower-resolution copy) and counts them in needsReview. An unknown Cluster, or one the caller may not see, refuses the whole request like a single unknown Cluster; so does one that is not open. Carries the version the caller last saw; a stale one is refused with 409. Naming more than 500 Cluster ids is refused with 400. A Reduction whose plan the background migration has not yet moved to tables is refused with 503 until it has. Returns the new version, how many Clusters changed and how many need review.",
		Tags:                 []string{"reductions"},
		RequestType:          reductionBulkType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/reduction/apply",
		OperationID:          "applyResourceReduction",
		Summary:              "Apply a Resource Reduction's checked Clusters",
		Description:          "Merges every checked Cluster's Losers into its Winner and deletes them. This cannot be undone. Applying is partial and repeatable: unchecked Clusters stay open, and a Cluster whose Resources changed since it was reviewed is refused, marked stale and kept. The response lists each merged Cluster in `applied` and each refused one in `stale`, but each list stops at 200 entries: `appliedCount` and `staleCount` are the full totals, `destroyed` is the number of Resources merged away, and `more` is true when either list was cut short. `changed` counts Clusters that were approved when the batch began and that another decision (unchecked, skipped or changed) moved before their turn: they are left as that decision set them, so one that was unchecked is no longer approved. `errors` counts Clusters the batch could not read; those stay approved. Carries the version the caller last saw; a stale one is refused with 409 before anything is destroyed.",
		Tags:                 []string{"reductions"},
		RequestType:          reductionApplyType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	// Jobs routes (canonical paths — aliases for download routes above, plus action routes)
	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/jobs/download/submit",
		OperationID:            "jobsSubmitDownload",
		Summary:                "Submit a URL for background download (canonical path)",
		Tags:                   []string{"jobs"},
		RequestType:            remoteCreatorType,
		SuccessStatus:          http.StatusAccepted,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodGet,
		Path:                   "/v1/jobs/queue",
		OperationID:            "jobsGetQueue",
		Summary:                "Get all jobs in the queue (canonical path)",
		Tags:                   []string{"jobs"},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/jobs/cancel",
		OperationID:            "jobsCancel",
		Summary:                "Cancel a job (canonical path)",
		Tags:                   []string{"jobs"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraHeaderParams:      legacyJobIdempotencyHeader,
		LegacyJobCompatibility: true,
	})

	// UI bug hunt finding 40: the jobs panel had no way to dismiss a finished job.
	// Clears completed/failed/cancelled jobs the caller may see; active and paused
	// jobs are kept.
	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/jobs/clearCompleted",
		OperationID:            "jobsClearCompleted",
		Summary:                "Clear every finished job (completed, failed or cancelled) from the legacy queue",
		Description:            "Clears the legacy queue entries and plugin action handles the caller can see. It does not dismiss canonical Jobs, which the Jobs panel and /jobs keep listing until they are dismissed.",
		Tags:                   []string{"jobs"},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/jobs/pause",
		OperationID:            "jobsPause",
		Summary:                "Pause a job (canonical path)",
		Tags:                   []string{"jobs"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/jobs/resume",
		OperationID:            "jobsResume",
		Summary:                "Resume a paused job (canonical path)",
		Tags:                   []string{"jobs"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraHeaderParams:      legacyJobIdempotencyHeader,
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/jobs/retry",
		OperationID:            "jobsRetry",
		Summary:                "Retry a failed job (canonical path)",
		Description:            "Runs the Retry the resolved Job advertises, which for a download, group export, group import parse or apply, Resource Reduction computation or similarity recompute is offered while the Job is failed, cancelled or interrupted and the Kind's own conditions hold. A download is re-checked against the caller's scope and refused with 409 while another download of its URL is running; any other Kind is dispatched to its own Retry with the Kind's own checks, so a group-limited account's retry of an import is refused with 409.",
		Tags:                   []string{"jobs"},
		IDQueryParam:           "id",
		IDRequired:             true,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON, openapi.ContentTypeForm},
		ExtraHeaderParams:      legacyJobIdempotencyHeader,
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:                 http.MethodGet,
		Path:                   "/v1/jobs/get",
		OperationID:            "getJob",
		Summary:                "Get a single background job by ID",
		Description:            "Returns the current status of a job. Used by the CLI client's polling loop.",
		Tags:                   []string{"jobs"},
		IDQueryParam:           "id",
		IDRequired:             true,
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	// Plugin action routes via jobs
	r.Register(openapi.RouteInfo{
		Method:                 http.MethodPost,
		Path:                   "/v1/jobs/action/run",
		OperationID:            "runPluginAction",
		Summary:                "Run a plugin action as a background job",
		Tags:                   []string{"jobs", "plugins"},
		SuccessStatus:          http.StatusAccepted,
		RequestContentTypes:    []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/jobs/action/job",
		OperationID: "getActionJob",
		Summary:     "Get the status of a plugin action job",
		Tags:        []string{"jobs", "plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "id", Type: "string", Required: true, Description: "Legacy action-job handle"},
		},
		ResponseContentTypes:   []openapi.ContentType{openapi.ContentTypeJSON},
		LegacyJobCompatibility: true,
	})
}

func registerExportRoutes(r *openapi.Registry) {
	exportReqType := reflect.TypeOf(application_context.ExportRequest{})
	exportEstType := reflect.TypeOf(application_context.ExportEstimate{})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/groups/export/estimate",
		OperationID:          "estimateGroupExport",
		Summary:              "Estimate the size and shape of a proposed group export",
		Description:          "Walks the requested scope without writing a tar; returns counts, unique blob count, dangling reference summary.",
		Tags:                 []string{"exports"},
		RequestType:          exportReqType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType:         exportEstType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/groups/export",
		OperationID:          "submitGroupExport",
		Summary:              "Enqueue a group export job",
		Description:          "Schedules a background job that walks the requested scope and writes a tar to the export staging directory. Returns the job ID; poll /v1/jobs/events for progress and download via /v1/exports/{jobId}/download when status=completed.",
		Tags:                 []string{"exports"},
		RequestType:          exportReqType,
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/exports/{jobId}/download",
		OperationID: "downloadGroupExport",
		Summary:     "Download a completed group export tar",
		Description: "Streams the tar file produced by a completed group-export job. Returns 409 if the job isn't completed yet, 410 if the file has expired off disk, 404 if no such job.",
		Tags:        []string{"exports"},
		PathParams: []openapi.PathParam{
			{Name: "jobId", Type: "string", Description: "The job ID returned by submitGroupExport"},
		},
	})
}

func registerImportRoutes(r *openapi.Registry) {
	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/groups/import/parse",
		OperationID:          "parseGroupImport",
		Summary:              "Upload an import tar and start parsing",
		Description:          "Accepts a multipart file upload (field \"file\"), stages the tar, and enqueues a parse job.",
		Tags:                 []string{"imports"},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeMultipart},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		HasFileUpload:        true,
		FileFieldName:        "file",
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/imports/{jobId}/plan",
		OperationID: "getImportPlan",
		Summary:     "Get the parsed import plan",
		Description: "Returns the ImportPlan JSON for a completed parse job.",
		Tags:        []string{"imports"},
		PathParams: []openapi.PathParam{
			{Name: "jobId", Type: "string", Description: "The job ID returned by parseGroupImport"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodDelete,
		Path:        "/v1/imports/{jobId}",
		OperationID: "deleteGroupImport",
		Summary:     "Cancel and clean up an import",
		Description: "Cancels any running parse/apply job and deletes the staged tar and plan files.",
		Tags:        []string{"imports"},
		PathParams: []openapi.PathParam{
			{Name: "jobId", Type: "string", Description: "The job ID to clean up"},
		},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/imports/{jobId}/apply",
		OperationID: "applyGroupImport",
		Summary:     "Apply an import with user decisions",
		Description: "Validates decisions against the plan, consumes the plan file, and enqueues an apply job. Returns 409 if already applied.",
		Tags:        []string{"imports"},
		PathParams: []openapi.PathParam{
			{Name: "jobId", Type: "string", Description: "The parse job ID whose plan to apply"},
		},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/imports/{jobId}/result",
		OperationID: "getImportResult",
		Summary:     "Get the import apply result",
		Description: "Returns the flat ImportApplyResult and apply_outcome. The outcome is reported only when the report's producing Apply remains visible and verifiable to the current reader; otherwise it is unknown. Producer metadata is not returned.",
		Tags:        []string{"imports"},
		PathParams: []openapi.PathParam{
			{Name: "jobId", Type: "string", Description: "The import parse handle whose current result report to fetch"},
		},
		ExtraHeaderParams: []openapi.HeaderParam{{
			Name: "X-Expected-Import-Apply", Type: "string",
			Description: "Canonical Apply Job ID expected by a live result reader; a newer report from another Apply is returned with apply_outcome=unknown.",
		}},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

// registerPluginAgentOpenAPI documents the routes of a plugin's requests to an AI.
func registerPluginAgentOpenAPI(r *openapi.Registry) {
	jsonOnly := []openapi.ContentType{openapi.ContentTypeJSON}
	register := func(route openapi.RouteInfo) {
		route.Tags = []string{"plugins"}
		route.PathParams = []openapi.PathParam{{Name: "pluginName", Type: "string", Description: "The plugin name"}}
		if route.ResponseContentTypes == nil {
			route.ResponseContentTypes = jsonOnly
		}
		r.Register(route)
	}
	id := []openapi.QueryParam{{Name: "id", Type: "string", Required: true, Description: "The request's id, from prepare"}}
	const base = "/v1/plugins/{pluginName}/agent/"
	register(openapi.RouteInfo{
		Method: http.MethodPost, Path: base + "prepare", OperationID: "preparePluginAgentRequest",
		Summary:             "Prepare a plugin's request to an AI",
		Description:         "Runs the prepare function of one of the plugin's agent tasks and freezes what it wants to send. Nothing leaves the server. The multipart form holds task, or action with entity (type:id), and optionally conversation, params (a JSON object), resources (ids with commas), file_fields (a JSON list with the form field of each file) and file, repeated. Returns the request's id. Needs a browser session that may write.",
		RequestContentTypes: []openapi.ContentType{openapi.ContentTypeMultipart}, HasFileUpload: true, FileFieldName: "file", MultipleFiles: true,
	})
	register(openapi.RouteInfo{
		Method: http.MethodGet, Path: base + "review", OperationID: "reviewPluginAgentRequest",
		Summary:          "Show a prepared request in the review window",
		Description:      "Returns the sandboxed document in which a person reads what would be sent and presses Send. Answers a browser's frame of the same origin only: it alone carries the one-time tokens that send takes.",
		ExtraQueryParams: id, ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeHTML},
	})
	register(openapi.RouteInfo{
		Method: http.MethodGet, Path: base + "state", OperationID: "getPluginAgentRequestState",
		Summary:          "How a prepared request stands",
		Description:      "Returns state (ready, sending, answered, finished or gone) and the seconds since the call began.",
		ExtraQueryParams: id,
	})
	register(openapi.RouteInfo{
		Method: http.MethodPost, Path: base + "send", OperationID: "sendPluginAgentRequest",
		Summary:     "Send a prepared request to the AI",
		Description: "Takes id and the token that the review window showed for one destination. A token works once, and only in the session that prepared the request. The answer comes later: ask state.",
		RequestType: reflect.TypeFor[pluginAgentBody](), RequestContentTypes: jsonOnly,
	})
	register(openapi.RouteInfo{
		Method: http.MethodPost, Path: base + "stop", OperationID: "stopPluginAgentRequest",
		Summary: "Stop a running call to the AI", Description: "Takes id. The request stays and can be sent again.",
		RequestType: reflect.TypeFor[pluginAgentBody](), RequestContentTypes: jsonOnly,
	})
	register(openapi.RouteInfo{
		Method: http.MethodPost, Path: base + "finish", OperationID: "finishPluginAgentRequest",
		Summary:     "Hand the AI's answer to the plugin",
		Description: "Takes id. Runs the task's done function once and returns its result and the conversation's id, next where the plugin prepared another message for the person to approve, failed where it raised an error, or gone.",
		RequestType: reflect.TypeFor[pluginAgentBody](), RequestContentTypes: jsonOnly,
	})
	register(openapi.RouteInfo{
		Method: http.MethodPost, Path: base + "discard", OperationID: "discardPluginAgentRequest",
		Summary: "Discard a prepared request", Description: "Takes id. Stops a running call and forgets the request.",
		RequestType: reflect.TypeFor[pluginAgentBody](), RequestContentTypes: jsonOnly,
	})
}

func registerPluginRoutes(r *openapi.Registry) {
	r.Register(openapi.RouteInfo{
		Method: http.MethodPost, Path: "/v1/plugins/block/render-batch", OperationID: "renderPluginBlocks",
		Summary: "Render plugin blocks for one note", Description: "Accepts noteId, blockIds and mode (view or edit). Returns HTML keyed by block ID in renders, per-block errors in errors, and optional ordered plugin runtime asset URLs per block in scripts.",
		Tags: []string{"plugins", "blocks"}, RequestContentTypes: []openapi.ContentType{openapi.ContentTypeJSON}, ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/plugins/{pluginName}/block/render",
		OperationID: "renderPluginBlock",
		Summary:     "Render a plugin block",
		Description: "Renders a block using the plugin's block renderer, returning HTML content for the specified mode.",
		Tags:        []string{"plugins", "blocks"},
		PathParams: []openapi.PathParam{
			{Name: "pluginName", Type: "string", Description: "The plugin name"},
		},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "blockId", Type: "integer", Required: true, Description: "The ID of the block to render"},
			{Name: "mode", Type: "string", Required: true, Description: "Render mode: 'view' or 'edit'"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeHTML},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugins/{pluginName}/display/render",
		OperationID: "renderPluginDisplay",
		Summary:     "Render a plugin display fragment",
		Description: "Invokes the named plugin's display renderer (e.g. for CustomHeader/CustomSidebar/CustomAvatar extensions). The request body is a plugin-specific JSON object; the response is HTML.",
		Tags:        []string{"plugins"},
		PathParams: []openapi.PathParam{
			{Name: "pluginName", Type: "string", Description: "The plugin name"},
		},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeHTML},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugins/{pluginName}/meta-editor/render",
		OperationID: "renderPluginMetaEditor",
		Summary:     "Render a plugin metadata editor",
		Description: "Invokes the named plugin's metadata editor renderer and returns JSON with HTML markup, ordered plugin-scoped script/style URLs, and effective UI configuration.",
		Tags:        []string{"plugins"},
		PathParams: []openapi.PathParam{
			{Name: "pluginName", Type: "string", Description: "The plugin name"},
		},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	registerPluginAgentOpenAPI(r)

	// Plugin management routes
	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/plugin/actions",
		OperationID:          "getPluginActions",
		Summary:              "Get available plugin actions",
		Tags:                 []string{"plugins"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/plugin/displayTypes",
		OperationID:          "getPluginDisplayTypes",
		Summary:              "List plugin display types available for x-display",
		Tags:                 []string{"plugins"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/plugin/metaEditors",
		OperationID:          "getPluginMetaEditors",
		Summary:              "List plugin metadata editors available to the caller",
		Description:          "Returns registered plugin metadata editors with their match patterns and default UI options, filtered by the caller's per-plugin access.",
		Tags:                 []string{"plugins"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/plugins/manage",
		OperationID:          "getPluginsManage",
		Summary:              "Get plugin management information",
		Tags:                 []string{"plugins"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/plugin/command-runs",
		OperationID:          "listPluginCommandRuns",
		Summary:              "List durable plugin command runs",
		Description:          "Administrator-only newest-first paginated summaries. Output is omitted from the list and loaded only by the detail endpoint.",
		Tags:                 []string{"plugins"},
		ExtraQueryParams:     []openapi.QueryParam{{Name: "page", Type: "integer", Description: "One-based page"}},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/plugin/command-run",
		OperationID:          "getPluginCommandRun",
		Summary:              "Get durable plugin command run detail",
		Description:          "Administrator-only run detail including imports and the redacted output row when it has not been pruned.",
		Tags:                 []string{"plugins"},
		ExtraQueryParams:     []openapi.QueryParam{{Name: "id", Type: "string", Required: true, Description: "Command run id"}},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/plugin/command-run/cancel",
		OperationID:          "cancelPluginCommandRun",
		Summary:              "Cancel a queued or running plugin command",
		Description:          "Administrator-only cancellation through the durable dispatcher latch. Missing runs return 404 and terminal/state conflicts return 409.",
		Tags:                 []string{"plugins"},
		ExtraQueryParams:     []openapi.QueryParam{{Name: "id", Type: "string", Required: true, Description: "Command run id"}},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeForm},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/enable",
		OperationID: "enablePlugin",
		Summary:     "Enable a plugin",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name to enable"},
			{Name: "confirm_commands", Type: "boolean", Description: "Acknowledge the external commands a command-bearing plugin may run. Without it, enabling such a plugin is refused."},
			{Name: "grants_fingerprint", Type: "string", Description: "Optional. The fingerprint of the permissions the page offering the enable displayed. When it differs from what the plugin declares now, the enable is refused with 409."},
			{Name: "commands_fingerprint", Type: "string", Description: "Optional. The fingerprint of the commands the confirmation displayed. When it differs from the commands the plugin declares now, the enable is refused with 409."},
			{Name: "optional", Type: "array", ItemType: "string", Description: "Decides about the plugin's optional capabilities: those named are allowed and the others refused; empty values are ignored, so a single empty one refuses all. On a running plugin the decision is recorded and the plugin reloaded. Without the field, optional capabilities nobody decided about are allowed and refused ones stay refused."},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/install",
		OperationID: "installPluginFromGit",
		Summary:     "Install a plugin from a git repository",
		Description: "Administrator-only. Fetches the repository with the server's git, validates the plugin and adds it disabled; enabling it is a separate step. The URL scheme must be in -plugin-git-schemes (https by default) and may not carry credentials.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "url", Type: "string", Required: true, Description: "Repository URL"},
			{Name: "ref", Type: "string", Description: "Branch, tag or full commit id. Empty follows the default branch; a branch follows its head; a semver tag follows newer semver tags; a commit is pinned."},
			{Name: "subdir", Type: "string", Description: "Directory of plugin.lua inside the repository; empty for its root"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/check-updates",
		OperationID: "checkPluginUpdates",
		Summary:     "Check git-installed plugins for newer versions",
		Description: "Administrator-only. Fetches and stages newer versions so their permissions can be reviewed; applies nothing.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Description: "Check one plugin; empty checks every git-installed plugin"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/update",
		OperationID: "updatePlugin",
		Summary:     "Apply the available update of a git-installed plugin",
		Description: "Administrator-only. An enabled plugin is reloaded on the new version. An update that asks for more than was consented to returns 409 with the new permissions until it is resent with confirm_permissions (and confirm_commands for new or changed commands) and the reviewed commit. If the new version fails to load, the previous one is restored.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name"},
			{Name: "commit", Type: "string", Description: "Commit of the reviewed update; required with either confirmation"},
			{Name: "approval", Type: "string", Description: "The approval token the 409 response gave for what it listed; required with either confirmation. It no longer matches once what the update asks for changes."},
			{Name: "confirm_permissions", Type: "boolean", Description: "Approve the new permissions the update asks for"},
			{Name: "confirm_commands", Type: "boolean", Description: "Acknowledge new or changed commands the update declares"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/uninstall",
		OperationID: "uninstallPlugin",
		Summary:     "Uninstall a disabled git-installed plugin",
		Description: "Administrator-only. Removes the plugin's files and git source. Its settings and stored data stay unless purge is set.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name"},
			{Name: "purge", Type: "boolean", Description: "Also delete the plugin's settings, consent record and stored data"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/disable",
		OperationID: "disablePlugin",
		Summary:     "Disable a plugin",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name to disable"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/settings",
		OperationID: "updatePluginSettings",
		Summary:     "Update plugin settings",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name"},
		},
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/scopedAccess",
		OperationID: "setPluginScopedAccess",
		Summary:     "Allow or refuse group-limited users access to a plugin",
		Description: "Records whether group-limited users and guests may reach this plugin's own surfaces: its pages, endpoints, shortcodes, injected slots and rendered blocks. Off by default. It does not widen what the plugin may do on their behalf — a confined caller's plugin database calls stay bound to that caller's own subtree and role.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name"},
			{Name: "allowed", Type: "string", Required: false, Description: "1/true/on/yes to allow; anything else, including absence, refuses"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/plugin/schedules",
		OperationID: "listPluginSchedules",
		Summary:     "List a plugin's recurring schedules",
		Description: "The stored schedules for one plugin, as recorded when it was enabled. `registered` is false when the row exists but the plugin no longer declares that id -- a disabled plugin, a renamed schedule, or a removed mah.schedule call all look like this, and none of them run. `owned` is false when the operator who enabled the plugin has since been deleted, at which point the schedule has stopped rather than merely lost its attribution.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/schedule/run",
		OperationID: "runPluginScheduleNow",
		Summary:     "Run a plugin schedule now",
		Description: "Starts one schedule outside its own cadence, and returns as soon as the run has started rather than when it has finished -- a handler may run for the full async job allowance, and progress is reported through the same job events every other plugin job uses. Starting takes at most the 10-second dispatch wait. The run executes as the operator who enabled the plugin, exactly as a scheduled run does, and `nextDueAt` is not moved: this is an extra run, not a re-phasing of the cadence. Refused with 404 when no such schedule is stored, and with 409 when the plugin no longer declares it, when the row has no owner and has therefore stopped, when a run is already in flight -- `overlap = \"skip\"` doing what it promises -- when the run could not start within the dispatch wait because the plugin, the job slots or the deployment's job budget stayed busy, in which case nothing ran and nothing was recorded, or when the account the schedule runs as may no longer run it, in which case the message says why and the row records `refused` without counting a run. When the server cannot tell within 5 seconds past the dispatch wait whether the run started, the 409 says it had not started by then; it may still start, and its Job then reports it.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name"},
			{Name: "scheduleId", Type: "string", Required: true, Description: "The schedule's own id, as the plugin declared it"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodGet,
		Path:        "/v1/plugin/scheduled-downloads",
		OperationID: "listPluginScheduledDownloads",
		Summary:     "List a plugin's deferred downloads",
		Description: "The stored one-shot downloads a plugin deferred with mah.download.submit. Pending rows have not yet become queue jobs; submitted rows carry the produced jobId. Rows without an owner are inert rather than falling back to an administrator.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/scheduled-downloads/cancel",
		OperationID: "cancelPluginScheduledDownload",
		Summary:     "Cancel a pending deferred plugin download",
		Description: "Cancels one scheduled download before it is submitted to the in-memory queue. Already submitted, failed, cancelled, or actively claimed rows are refused with 409.",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "id", Type: "integer", Required: true, Description: "Scheduled download row id"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPost,
		Path:        "/v1/plugin/purge-data",
		OperationID: "purgePluginData",
		Summary:     "Purge all data for a plugin",
		Tags:        []string{"plugins"},
		ExtraQueryParams: []openapi.QueryParam{
			{Name: "name", Type: "string", Required: true, Description: "Plugin name to purge data for"},
		},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

// UpdateSettingsRequest documents non-null string values. The handler decodes
// pointers only to distinguish an explicit clear from an invalid null value.
type UpdateSettingsRequest struct {
	Values map[string]string `json:"values,omitempty"`
	Reset  []string          `json:"reset,omitempty"`
	Reason string            `json:"reason,omitempty"`
}

func registerAdminRoutes(r *openapi.Registry) {
	// A review candidate is flat, so its partial form is its whole wire shape.
	r.SetPartialFields("JobReviewCandidate", "ID", "Kind", "State", "AcceptedAt")
	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/admin/jobs/migration-readiness",
		OperationID: "getJobMigrationReadiness", Summary: "Inspect Job migration readiness",
		Description: "Administrator-only read-only status for the Job backfill and plaintext-retirement barrier. Reports readiness, the minimum writer epoch, current phase, per-source counts, blockers, and the unfinished Jobs an operator should review because they may belong to an account deleted before deletion marks existed (reviewCandidates, which do not make ready false). A restored pre-retirement backup must be checked again; a previous completion marker is not sufficient.",
		Tags:        []string{"admin", "jobs"}, ResponseType: reflect.TypeOf(application_context.JobMigrationReadiness{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       map[int]string{http.StatusForbidden: "Administrator role required"},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/admin/server-stats",
		OperationID:          "getServerStats",
		Summary:              "Get server statistics",
		Tags:                 []string{"admin"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/admin/data-stats",
		OperationID:          "getDataStats",
		Summary:              "Get data statistics",
		Tags:                 []string{"admin"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/admin/data-stats/expensive",
		OperationID:          "getExpensiveStats",
		Summary:              "Get expensive data statistics",
		Tags:                 []string{"admin"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/admin/similarity/recompute",
		OperationID:          "recomputeSimilarities",
		Summary:              "Recompute image similarity pairs",
		Description:          "Submits a background job that deletes all v2-v2 similarity pairs and rebuilds them from stored perceptual hashes (no image decoding). Returns the job ID. 409 if a recompute is already running.",
		Tags:                 []string{"admin"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/admin/similarity/retry-failed",
		OperationID:          "retryFailedHashes",
		Summary:              "Retry failed image hashes",
		Description:          "Resets image_hashes rows marked failed so the background backfill worker re-attempts them. Returns the number of rows reset.",
		Tags:                 []string{"admin"},
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/admin/settings/metadata-index-status",
		OperationID: "metadataIndexStatus", Summary: "Inspect metadata index builds",
		Description: "Reports background metadata index reconciliation status, the configuration being applied, and any build error. Admin only.",
		Tags:        []string{"admin"}, ResponseType: reflect.TypeOf(contracts.MetadataIndexStatus{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
	settingViewType := reflect.TypeOf(application_context.SettingView{})
	settingViewListType := reflect.TypeOf([]application_context.SettingView{})
	r.SetPartialFields("SettingView", "Key", "Label", "Description", "Group", "Type", "Current", "BootDefault", "Overridden", "UpdatedAt", "Reason", "MinNumeric", "MaxNumeric", "AllowZero", "Secret", "Configured", "BootConfigured")
	r.SetPartialFields("AIGenerationCallProfile", "Kind", "Model", "ReasoningMode", "MaxTokens", "Timeout")
	r.SetPartialFields("AIGenerationDestination", "Provider", "Label", "Model", "Host")
	settingsErrors := map[int]string{
		http.StatusBadRequest:          "Invalid settings request or value",
		http.StatusForbidden:           "Administrator role or valid CSRF token required",
		http.StatusNotFound:            "Unknown setting key",
		http.StatusInternalServerError: "Settings could not be persisted",
	}

	r.Register(openapi.RouteInfo{
		Method: http.MethodGet, Path: "/v1/admin/settings/ai-profiles", OperationID: "getAIGenerationProfiles",
		Summary:     "Inspect effective AI generation profiles",
		Description: "Administrator-only resolved provider, model, configured status, token budgets and timeouts for MRQL generation, template generation and plugins, including per-call template profiles and who plugins can send to. Credentials are never returned.",
		Tags:        []string{"admin"}, ResponseType: reflect.TypeOf(contracts.AIGenerationProfiles{}),
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       map[int]string{http.StatusForbidden: "Administrator role required"},
	})

	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/admin/settings",
		OperationID:          "listRuntimeSettings",
		Summary:              "List runtime-editable settings",
		Description:          "Administrator-only list of runtime-editable settings with current value, boot default, override metadata, and bounds. For secret settings, secret is true, current and bootDefault are null, and configured/bootConfigured report presence without exposing any credential bytes.",
		Tags:                 []string{"admin"},
		ResponseType:         settingViewListType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	r.Register(openapi.RouteInfo{
		Method: http.MethodPut, Path: "/v1/admin/settings", OperationID: "updateRuntimeSettings",
		Summary:     "Atomically save or reset runtime settings",
		Description: "Administrator-only atomic update. values maps setting keys to string values; reset lists overrides to remove. Omitted settings are preserved. An explicit empty string clears a secret, suppressing its environment fallback; resetting it restores that fallback. A key may occur only once across the two operations. Every value is validated before writing; a failed batch changes neither persisted nor active settings. New generation operations use one complete saved profile, while in-flight operations retain their original profile. Returns the full sanitized settings list. Requires a CSRF token for cookie-authenticated requests.",
		Tags:        []string{"admin"}, RequestType: reflect.TypeOf(UpdateSettingsRequest{}),
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType:         settingViewListType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       settingsErrors,
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodPut,
		Path:        "/v1/admin/settings/{key}",
		OperationID: "setRuntimeSetting",
		Summary:     "Override a runtime setting",
		Description: "Administrator-only override for one setting. Send value as a string and an optional reason. Changes take effect on the next use without a restart. Secret values are write-only; an explicit empty string clears the credential even when an environment fallback exists. Use the batch endpoint to change a generation profile atomically.",
		Tags:        []string{"admin"},
		PathParams: []openapi.PathParam{
			{Name: "key", Type: "string", Description: "Stable setting key; see GET /v1/admin/settings for the list."},
		},
		RequestType: reflect.TypeOf(struct {
			Value  string `json:"value" openapi:"required"`
			Reason string `json:"reason,omitempty"`
		}{}),
		RequestContentTypes:  []openapi.ContentType{openapi.ContentTypeJSON},
		ResponseType:         settingViewType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       settingsErrors,
	})

	r.Register(openapi.RouteInfo{
		Method:      http.MethodDelete,
		Path:        "/v1/admin/settings/{key}",
		OperationID: "resetRuntimeSetting",
		Summary:     "Reset a runtime setting to boot default",
		Description: "Administrator-only removal of one persisted override, restoring the boot-time flag/env value. A secret reset restores its environment credential fallback without returning its value. An optional JSON body may provide a reason string. Use the batch endpoint to reset a complete profile atomically.",
		Tags:        []string{"admin"},
		PathParams: []openapi.PathParam{
			{Name: "key", Type: "string", Description: "Stable setting key."},
		},
		ResponseType:         settingViewType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
		ErrorResponses:       settingsErrors,
	})
}

func registerTimelineRoutes(r *openapi.Registry) {
	timelineResponseType := reflect.TypeOf(models.TimelineResponse{})

	timelineQueryParams := []openapi.QueryParam{
		{Name: "granularity", Type: "string", Description: "Time granularity: yearly, monthly, or weekly (default: monthly)"},
		{Name: "anchor", Type: "string", Description: "Anchor date in YYYY-MM-DD format (default: today)"},
		{Name: "columns", Type: "integer", Description: "Number of time buckets to return (default: 15, max: 60)"},
	}

	resourceQueryType := reflect.TypeOf(query_models.ResourceSearchQuery{})
	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/resources/timeline",
		OperationID:          "getResourceTimeline",
		Summary:              "Get resource creation/update timeline",
		Description:          "Returns bucketed counts of created and updated resources over time, with optional filters.",
		Tags:                 []string{"resources", "timeline"},
		QueryType:            resourceQueryType,
		ExtraQueryParams:     timelineQueryParams,
		ResponseType:         timelineResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	noteQueryType := reflect.TypeOf(query_models.NoteQuery{})
	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/notes/timeline",
		OperationID:          "getNoteTimeline",
		Summary:              "Get note creation/update timeline",
		Description:          "Returns bucketed counts of created and updated notes over time, with optional filters.",
		Tags:                 []string{"notes", "timeline"},
		QueryType:            noteQueryType,
		ExtraQueryParams:     timelineQueryParams,
		ResponseType:         timelineResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	groupQueryType := reflect.TypeOf(query_models.GroupQuery{})
	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/groups/timeline",
		OperationID:          "getGroupTimeline",
		Summary:              "Get group creation/update timeline",
		Description:          "Returns bucketed counts of created and updated groups over time, with optional filters.",
		Tags:                 []string{"groups", "timeline"},
		QueryType:            groupQueryType,
		ExtraQueryParams:     timelineQueryParams,
		ResponseType:         timelineResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	tagQueryType := reflect.TypeOf(query_models.TagQuery{})
	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/tags/timeline",
		OperationID:          "getTagTimeline",
		Summary:              "Get tag creation/update timeline",
		Description:          "Returns bucketed counts of created and updated tags over time, with optional filters.",
		Tags:                 []string{"tags", "timeline"},
		QueryType:            tagQueryType,
		ExtraQueryParams:     timelineQueryParams,
		ResponseType:         timelineResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	categoryQueryType := reflect.TypeOf(query_models.CategoryQuery{})
	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/categories/timeline",
		OperationID:          "getCategoryTimeline",
		Summary:              "Get category creation/update timeline",
		Description:          "Returns bucketed counts of created and updated categories over time, with optional filters.",
		Tags:                 []string{"categories", "timeline"},
		QueryType:            categoryQueryType,
		ExtraQueryParams:     timelineQueryParams,
		ResponseType:         timelineResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})

	queryQueryType := reflect.TypeOf(query_models.QueryQuery{})
	r.Register(openapi.RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/queries/timeline",
		OperationID:          "getQueryTimeline",
		Summary:              "Get query creation/update timeline",
		Description:          "Returns bucketed counts of created and updated queries over time, with optional filters.",
		Tags:                 []string{"queries", "timeline"},
		QueryType:            queryQueryType,
		ExtraQueryParams:     timelineQueryParams,
		ResponseType:         timelineResponseType,
		ResponseContentTypes: []openapi.ContentType{openapi.ContentTypeJSON},
	})
}

// registerTemplateRevisionRoutes documents the revision routes of each Template
// Carrier type. They all take the carrier id as ?id= and need the carrier's
// edit capability (admin for categories and resource categories, editor for
// note types), including the reads.
func registerTemplateRevisionRoutes(r *openapi.Registry) {
	const access = " Needs the carrier's edit capability, not just read access."
	// Array items and nested DTOs are emitted as partial schemas; these are
	// complete wire shapes, so name every field.
	r.SetPartialFields("TemplateRevisionSummary", "ID", "Number", "CarrierType", "CarrierID", "CreatedAt",
		"CreatedByUserId", "Label", "Source", "Applied", "ChangedSlots", "RestoredFrom")
	r.SetPartialFields("SlotDiff", "Slot", "Fields")
	r.SetPartialFields("FieldDiff", "Field", "Hunks")
	r.SetPartialFields("DiffHunk", "Op", "Lines")
	withForbidden := func(route openapi.RouteInfo) openapi.RouteInfo {
		route.ErrorResponses[http.StatusForbidden] = "The caller's role lacks the carrier's edit capability"
		route.ErrorResponseTypes = map[int]reflect.Type{http.StatusForbidden: reflect.TypeOf(contracts.ErrorResponse{})}
		return route
	}
	numberParam := func(route openapi.RouteInfo) openapi.RouteInfo {
		return route.WithPathParam("number", "integer", "The revision's number within its carrier (#1, #2, ...).")
	}
	for _, c := range templateRevisionCarriers {
		base := c.apiPrefix + "/revisions"
		noun, tag, id := c.noun, c.tag, c.idPrefix

		register := func(route openapi.RouteInfo) { r.Register(withForbidden(route)) }

		register(openapi.NewRoute(http.MethodGet, base, "list"+id+"Revisions", "List a "+noun+"'s template revisions", tag).
			WithIDParam("id", true).
			WithResponse([]contracts.TemplateRevisionSummary{}).
			WithDescription("Newest first, without snapshot content." + access))

		diff := openapi.NewRoute(http.MethodGet, base+"/diff", "diff"+id+"Revisions", "Diff two template revisions of a "+noun, tag).
			WithIDParam("id", true).
			WithResponse(contracts.TemplateRevisionDiff{}).
			WithDescription("Slot-grouped line diff of revision `from` against revision `to`, or against the current state when `to` is omitted. Unchanged slots are left out." + access)
		diff.ExtraQueryParams = []openapi.QueryParam{
			{Name: "from", Type: "integer", Required: true, Description: "Revision number on the left side."},
			{Name: "to", Type: "integer", Description: "Revision number on the right side; omit for the carrier's current state."},
			{Name: "editors", Type: "string", Enum: []string{"1"}, Description: "`1` adds `fromEditor` and `toEditor`: both compared states in the `editor` form of a single revision."},
		}
		register(diff)

		register(numberParam(openapi.NewRoute(http.MethodGet, base+"/{number}", "get"+id+"Revision", "Get one template revision of a "+noun, tag).
			WithIDParam("id", true).
			WithResponse(contracts.TemplateRevisionDetail{}).
			WithDescription("The revision with its raw snapshot and the `editor` view to load into the edit form." + access)))

		register(numberParam(openapi.NewRoute(http.MethodPost, base+"/{number}/label", "label"+id+"Revision", "Set or clear a template revision's label", tag).
			WithIDParam("id", true).
			WithRequest(query_models.TemplateRevisionLabelRequest{}).
			WithResponse(contracts.TemplateRevisionSummary{}).
			WithDescription("The label is the only mutable part of a revision; at most 200 characters, empty clears it." + access)))

		register(numberParam(openapi.NewRoute(http.MethodPost, base+"/{number}/restore", "restore"+id+"Revision", "Restore a "+noun+"'s template revision", tag).
			WithIDParam("id", true).
			WithRequest(query_models.TemplateRevisionRestoreRequest{}).
			WithResponse(contracts.TemplateRevisionSummary{}).
			WithDescription("Saves the revision (or one slot of it) as the current templates and records a new revision with source `restore`; later revisions are kept. Runs the ordinary save validation and is refused with 400, writing nothing, when the revision no longer validates." + access)))
	}
}

type schemaConflictIDRequestDoc struct {
	ID uint `json:"id" openapi:"required"`
}

type entitySchemaConflictResponseDoc struct {
	HasConflict bool                            `json:"hasConflict"`
	EntityType  string                          `json:"entityType,omitempty"`
	EntityID    uint                            `json:"entityId,omitempty"`
	Conflict    *contracts.SchemaConflictRecord `json:"conflict,omitempty"`
	Violations  []contracts.SchemaViolation     `json:"violations,omitempty"`
}

// registerSchemaConflictRoutes documents the concrete schema conflict endpoints
// for the three Template Carriers and their three entity types.
func registerSchemaConflictRoutes(r *openapi.Registry) {
	r.SetPartialFields("SchemaViolation", "Path", "Keyword", "Message")
	r.SetPartialFields("SchemaConflictRecord", "CarrierType", "CarrierID", "EntityType", "EntityID",
		"EntityName", "Violations", "DetectedAt")
	r.SetPartialFields("SchemaCheckStateView", "CarrierType", "CarrierID", "HasConcrete", "Status",
		"JobID", "CanViewJob", "CheckedCount", "TotalCount", "LastCheckedAt", "LastError")

	for _, c := range templateRevisionCarriers {
		noun, tag, id := c.noun, c.tag, c.idPrefix

		listRoute := openapi.NewRoute(http.MethodGet, c.apiPrefix+"/schemaConflicts", "get"+id+"SchemaConflicts", "List concrete schema conflicts for a "+noun, tag).
			WithIDParam("id", true).
			WithResponse(contracts.SchemaConflictListResponse{}).
			WithDescription("Returns the concrete schema check status and a keyset-paginated list of conflicting records visible to the caller. For group-limited principals, global totals and background job IDs are redacted.")
		listRoute.ExtraQueryParams = []openapi.QueryParam{
			{Name: "afterId", Type: "integer", Description: "Return conflicts with entity ID strictly greater than this cursor (keyset pagination)."},
			{Name: "limit", Type: "integer", Description: "Maximum conflicts to return (default 50, max 200)."},
		}
		r.Register(listRoute)

		checkRoute := openapi.NewRoute(http.MethodPost, c.apiPrefix+"/checkSchemaConflicts", "check"+id+"SchemaConflicts", "Recheck concrete schema conflicts for a "+noun, tag).
			WithIDParam("id", false).
			WithRequest(schemaConflictIDRequestDoc{}).
			WithResponse(contracts.SchemaConflictCheckResponse{}).
			WithDescription("Runs or queues a concrete schema conflict scan for every existing record in this " + noun + ". Needs the carrier's edit capability.")
		checkRoute.ErrorResponses[http.StatusForbidden] = "The caller's role lacks the carrier's edit capability"
		checkRoute.ErrorResponseTypes = map[int]reflect.Type{http.StatusForbidden: reflect.TypeOf(contracts.ErrorResponse{})}
		r.Register(checkRoute)
	}

	for _, ent := range []struct {
		path string
		opID string
		noun string
		tag  string
	}{
		{"/v1/group/schemaConflict", "getGroupSchemaConflict", "group", "Groups"},
		{"/v1/resource/schemaConflict", "getResourceSchemaConflict", "resource", "Resources"},
		{"/v1/note/schemaConflict", "getNoteSchemaConflict", "note", "Notes"},
	} {
		r.Register(openapi.NewRoute(http.MethodGet, ent.path, ent.opID, "Get concrete schema conflict for a "+ent.noun, ent.tag).
			WithIDParam("id", true).
			WithResponse(entitySchemaConflictResponseDoc{}).
			WithDescription("Returns whether the " + ent.noun + " currently has a concrete schema conflict and its field-level violations."))
	}
}

// templateToolRequestDoc documents the templateTool request body.
type templateToolRequestDoc struct {
	Tool           string         `json:"tool"`
	Arguments      map[string]any `json:"arguments"`
	CategoryID     uint           `json:"categoryId"`
	EntityID       uint           `json:"entityId"`
	PreviewMRQL    bool           `json:"previewMRQL"`
	PreviewPlugins bool           `json:"previewPlugins"`
}

// templateGuideRequestDoc documents the templateGuide request body.
type templateGuideRequestDoc struct {
	CategoryID uint   `json:"categoryId"`
	EntityID   uint   `json:"entityId"`
	Slot       string `json:"slot"`
}

func registerNoteAppOwnerRoutesOpenAPI(r *openapi.Registry) {
	jsonReq := []openapi.ContentType{openapi.ContentTypeJSON}
	jsonRes := []openapi.ContentType{openapi.ContentTypeJSON}
	blockQuery := openapi.QueryParam{Name: "blockId", Type: "integer", Required: true, Description: "ID of the app block."}
	reg := func(method, path, id, summary, desc string, req any, extra ...openapi.QueryParam) {
		info := openapi.RouteInfo{
			Method: method, Path: path, OperationID: id, Summary: summary, Description: desc,
			Tags: []string{"note-apps"}, ExtraQueryParams: extra, ResponseContentTypes: jsonRes,
		}
		if req != nil {
			info.RequestType = reflect.TypeOf(req)
			info.RequestContentTypes = jsonReq
		}
		r.Register(info)
	}
	reg(http.MethodPost, "/v1/note/app", "createNoteApp", "Create a note app",
		"Creates the note when noteId is omitted and appends an app block, with any proposed grants (always pending), in one transaction. Needs permission to edit the note. Returns {noteId, blockId, contentHash, grants, lint, approveUrl}.",
		query_models.NoteAppCreateRequest{})
	reg(http.MethodGet, "/v1/note/app", "getNoteApp", "Read a note app",
		"The draft (html included), published and draft hashes, every grant with its summary, entry count and problem, the lint, the stored accessibility check, visitors' health report (untrusted), and the next steps. Add include=diff for the published code.",
		nil, blockQuery, openapi.QueryParam{Name: "include", Type: "string", Description: "Set to diff to include the published code."})
	reg(http.MethodPut, "/v1/note/app/content", "updateNoteAppContent", "Edit a note app's draft",
		"A partial update of title, html and lang. Send baseHash (the draftContentHash you read) to refuse the save with 409 when the draft changed since; without it the last write wins. Lint errors give 422 and an oversize app 413. Visitors keep the published version until a person publishes this one.",
		query_models.NoteAppContentRequest{})
	reg(http.MethodPut, "/v1/note/app/grants", "putNoteAppGrants", "Propose the grants of a note app",
		"Replaces the whole grant set. Every existing grant must appear in expectedVersions (name to the version read), or the call gives 409. A change that only narrows keeps an enabled grant enabled; any other change moves it to pending. With dryRun nothing is written and no group is created; the response reports willCreateGroup, takenOffline, summaries and, for query grants, a sample run as the caller. Removing a collection grant, turning it into a query grant, or dropping one of its private fields while its entry notes hold values for it gives 409 private_entries, because nothing would mark those keys private any more; send stripPrivateFields true to remove those keys from the entry notes in the same save. Removing a grant, or renaming one (a removal plus an addition), while it holds live entries gives 409 grant_has_entries, because the app_entries rows that link those entry notes to the app go with it (the notes stay, but leave the owner's entries view, visitors can no longer edit their own entry and they stop counting toward maxEntries); send dropEntries true to save anyway. A response lists them in drops when dropEntries is set. Grants accept only name, kind, label and config.",
		query_models.NoteAppGrantsRequest{})
	reg(http.MethodPost, "/v1/note/app/grant/enable", "enableNoteAppGrants", "Approve a note app: publish the draft and enable grants",
		"Publishes the draft at contentHash and enables each grant at the {id, version} shown, in one transaction; any stale hash or version gives 409. Needs a person: a cookie browser session, or an MCP call whose confirmation succeeded (refused in browser-approval mode). Refused calls answer 403 with approveUrl. Structural accessibility findings give 409 a11y_problems unless acknowledgeCheck is \"problems\". share: true also shares the note and returns the link.",
		query_models.NoteAppEnableRequest{})
	reg(http.MethodPost, "/v1/note/app/grant/disable", "disableNoteAppGrants", "Disable grants of a note app",
		"Turns the named grants off at once. Enabling them again needs approval.", query_models.NoteAppDisableRequest{})
	reg(http.MethodPost, "/v1/note/app/pause", "pauseNoteApp", "Pause a note app",
		"Visitors' calls are refused until the app is resumed. Grants and approvals are untouched.", query_models.NoteAppBlockRequest{})
	reg(http.MethodPost, "/v1/note/app/resume", "resumeNoteApp", "Resume a paused note app",
		"Restores exactly what was approved before the pause. Needs a person, like enableNoteAppGrants.", query_models.NoteAppBlockRequest{})
	reg(http.MethodGet, "/v1/note/app/entries", "listNoteAppEntries", "List a grant's entries",
		"The owner's view of a collection grant's live entries, with every field including private ones, newest first, 50 per page.",
		nil, blockQuery, openapi.QueryParam{Name: "grant", Type: "string", Required: true, Description: "Grant name."},
		openapi.QueryParam{Name: "page", Type: "integer", Description: "Page, from 1."},
		openapi.QueryParam{Name: "source", Type: "string", Description: "visitor or preview: only entries made by visitors, or only the test entries the owner's preview made."},
		openapi.QueryParam{Name: "idsOnly", Type: "boolean", Description: "Return the matching entries' note ids (noteIds) instead of a page of entries."})
	reg(http.MethodGet, "/v1/note/app/frame", "noteAppFrame", "The sandboxed app document for the owner's preview",
		"Returns HTML (not JSON) with Cache-Control: private, no-store. mode is published (default; never the draft) or draft.",
		nil, blockQuery, openapi.QueryParam{Name: "mode", Type: "string", Description: "published or draft."})
	reg(http.MethodPost, "/v1/note/app/call", "noteAppCall", "Call a note app's data bridge as the caller",
		"mode draft uses sample data and touches no database; mode published runs the real dispatcher as the caller, limited to enabled grants, and writes are real. op delete is refused there.",
		query_models.NoteAppCallRequest{})
	reg(http.MethodPost, "/v1/note/app/check", "recordNoteAppCheck", "Record a draft's accessibility check",
		"With sign-in on, browser sessions only (a bearer token or MCP call is refused); with sign-in off, open to any request. Stores the findings for the draft's hash; it changes no exposure.", query_models.NoteAppCheckRequest{})
	reg(http.MethodPost, "/v1/note/share/rotate", "rotateNoteShare", "Replace a note's share link",
		"Issues a new share token and kills the old one in one commit. The note must be shared. Returns {shareToken, shareUrl}.", query_models.NoteShareRotateRequest{})
}
