package openapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"
)

// Registry stores route information and generates OpenAPI specs.
type Registry struct {
	routes    []RouteInfo
	generator *SchemaGenerator

	// API metadata
	Title       string
	Version     string
	Description string
	ServerURL   string
}

// NewRegistry creates a new OpenAPI registry.
func NewRegistry() *Registry {
	return &Registry{
		routes:    make([]RouteInfo, 0),
		generator: NewSchemaGenerator(),
		Title:     "mahresources",
		Version:   "1.0",
		// Every path key already carries its /v1 prefix, so the server URL is
		// the root; "/v1" here would resolve every operation to /v1/v1/...
		ServerURL: "/",
	}
}

// Register adds a route to the registry.
func (r *Registry) Register(info RouteInfo) {
	r.routes = append(r.routes, info)

	// Pre-generate schemas for types
	if info.QueryType != nil {
		r.generator.GenerateSchema(info.QueryType)
	}
	if info.RequestType != nil {
		r.generator.GenerateSchema(info.RequestType)
	}
	if info.ResponseType != nil {
		r.generator.GenerateSchema(info.ResponseType)
	}
	for _, errorType := range info.ErrorResponseTypes {
		if errorType != nil {
			r.generator.GenerateSchema(errorType)
		}
	}
}

// SetPartialFields configures the fields emitted when a type is used as an
// array item. Array items use partial schemas to avoid recursively expanding
// model associations; response DTOs can use this to describe their complete
// stable wire shape.
func (r *Registry) SetPartialFields(typeName string, fields ...string) {
	r.generator.PartialFields[typeName] = append([]string(nil), fields...)
}

// RegisterSchemaType adds a named DTO schema even when a route only uses it in
// an error response or as a nested optional field. This lets route registrars
// publish the complete component graph without inventing a fake endpoint.
func (r *Registry) RegisterSchemaType(typ reflect.Type) {
	if typ == nil {
		return
	}
	r.generator.GenerateSchema(typ)
}

// GenerateSpec generates the complete OpenAPI 3.0 specification.
func (r *Registry) GenerateSpec() *openapi3.T {
	spec := &openapi3.T{
		OpenAPI: "3.0.0",
		Info: &openapi3.Info{
			Title:   r.Title,
			Version: r.Version,
		},
		Servers: openapi3.Servers{
			&openapi3.Server{URL: r.ServerURL, Description: "API Version 1"},
		},
		Paths: &openapi3.Paths{
			Extensions: make(map[string]interface{}),
		},
		Components: &openapi3.Components{
			Schemas:         make(openapi3.Schemas),
			SecuritySchemes: securitySchemes(),
			Responses:       sharedAuthResponses(),
		},
		Security: openapi3.SecurityRequirements{
			{bearerAuthScheme: []string{}},
			{cookieAuthScheme: []string{}},
		},
	}

	// Collect unique tags
	tagSet := make(map[string]bool)
	for _, route := range r.routes {
		for _, tag := range route.Tags {
			tagSet[tag] = true
		}
	}

	// Add tags with descriptions
	tagDescriptions := map[string]string{
		"notes":      "Operations related to notes",
		"groups":     "Operations related to groups",
		"resources":  "Operations related to resources",
		"tags":       "Operations related to tags",
		"categories": "Operations related to categories",
		"queries":    "Operations related to queries",
		"relations":  "Operations related to relations",
		"plugins":    "Operations related to plugins",
		"search":     "Search operations",
	}

	var tags []string
	for tag := range tagSet {
		tags = append(tags, tag)
	}
	sort.Strings(tags)

	for _, tag := range tags {
		desc := tagDescriptions[tag]
		if desc == "" {
			desc = "Operations related to " + tag
		}
		spec.Tags = append(spec.Tags, &openapi3.Tag{Name: tag, Description: desc})
	}

	// Add component schemas
	for name, schema := range r.generator.Schemas {
		spec.Components.Schemas[name] = schema
	}

	// Group routes by path
	pathOps := make(map[string]map[string]*openapi3.Operation)
	for _, route := range r.routes {
		if _, exists := pathOps[route.Path]; !exists {
			pathOps[route.Path] = make(map[string]*openapi3.Operation)
		}
		pathOps[route.Path][route.Method] = r.generateOperation(route)
	}

	// Add paths
	for path, ops := range pathOps {
		pathItem := &openapi3.PathItem{}

		for method, op := range ops {
			switch method {
			case http.MethodGet:
				pathItem.Get = op
			case http.MethodPost:
				pathItem.Post = op
			case http.MethodPut:
				pathItem.Put = op
			case http.MethodDelete:
				pathItem.Delete = op
			case http.MethodPatch:
				pathItem.Patch = op
			}
		}

		spec.Paths.Set(path, pathItem)
	}

	return spec
}

func (r *Registry) generateOperation(route RouteInfo) *openapi3.Operation {
	op := &openapi3.Operation{
		OperationID: route.OperationID,
		Summary:     route.Summary,
		Description: route.Description,
		Tags:        route.Tags,
		Responses:   &openapi3.Responses{},
		Deprecated:  route.LegacyJobCompatibility,
	}
	if route.LegacyJobCompatibility {
		deprecation := "@1790121600"
		sunset := "Wed, 24 Mar 2027 00:00:00 GMT"
		link := `</v1/jobs>; rel="successor-version"`
		if op.Description != "" {
			op.Description += " "
		}
		op.Description += "This compatibility endpoint is deprecated. Responses include Deprecation (" + deprecation + "), Sunset (" + sunset + ") and Link (" + link + ") headers."
	}

	// Add path parameters
	for _, param := range route.PathParams {
		p := &openapi3.Parameter{
			Name:        param.Name,
			In:          "path",
			Required:    true,
			Description: param.Description,
		}
		switch param.Type {
		case "integer":
			p.Schema = openapi3.NewSchemaRef("", openapi3.NewIntegerSchema())
		default:
			p.Schema = openapi3.NewSchemaRef("", openapi3.NewStringSchema())
		}
		op.Parameters = append(op.Parameters, &openapi3.ParameterRef{Value: p})
	}

	// Add query parameters
	if route.QueryType != nil {
		params := r.generator.GenerateQueryParams(route.QueryType)
		op.Parameters = append(op.Parameters, params...)
	}

	// Add ID query parameter if specified
	if route.IDQueryParam != "" {
		idParam := &openapi3.ParameterRef{
			Value: &openapi3.Parameter{
				Name:     route.IDQueryParam,
				In:       "query",
				Required: route.IDRequired,
				Schema:   openapi3.NewSchemaRef("", openapi3.NewIntegerSchema()),
			},
		}
		op.Parameters = append(op.Parameters, idParam)
	}

	// Add extra query parameters
	for _, param := range route.ExtraQueryParams {
		p := &openapi3.Parameter{
			Name:        param.Name,
			In:          "query",
			Required:    param.Required,
			Description: param.Description,
		}

		switch param.Type {
		case "string":
			schema := openapi3.NewStringSchema()
			for _, value := range param.Enum {
				schema.Enum = append(schema.Enum, value)
			}
			p.Schema = openapi3.NewSchemaRef("", schema)
		case "integer":
			p.Schema = openapi3.NewSchemaRef("", openapi3.NewIntegerSchema())
		case "boolean":
			p.Schema = openapi3.NewSchemaRef("", openapi3.NewBoolSchema())
		case "array":
			arrSchema := openapi3.NewArraySchema()
			switch param.ItemType {
			case "integer":
				arrSchema.Items = openapi3.NewSchemaRef("", openapi3.NewIntegerSchema())
			default:
				arrSchema.Items = openapi3.NewSchemaRef("", openapi3.NewStringSchema())
			}
			p.Schema = openapi3.NewSchemaRef("", arrSchema)
			p.Style = "form"
			p.Explode = openapi3.Ptr(true)
		}

		op.Parameters = append(op.Parameters, &openapi3.ParameterRef{Value: p})
	}

	// Add explicit request headers after query parameters so callers can use
	// compatibility idempotency without pretending the key is a URL filter.
	for _, param := range route.ExtraHeaderParams {
		p := &openapi3.Parameter{
			Name:        param.Name,
			In:          "header",
			Required:    param.Required,
			Description: param.Description,
		}
		switch param.Type {
		case "integer":
			p.Schema = openapi3.NewSchemaRef("", openapi3.NewIntegerSchema())
		case "boolean":
			p.Schema = openapi3.NewSchemaRef("", openapi3.NewBoolSchema())
		default:
			p.Schema = openapi3.NewSchemaRef("", openapi3.NewStringSchema())
		}
		op.Parameters = append(op.Parameters, &openapi3.ParameterRef{Value: p})
	}

	// Add pagination parameter for paginated endpoints
	if route.Paginated {
		pageParam := &openapi3.ParameterRef{
			Value: &openapi3.Parameter{
				Name:        "page",
				In:          "query",
				Description: "Page number for pagination",
				Schema:      openapi3.NewSchemaRef("", openapi3.NewIntegerSchema().WithDefault(1)),
			},
		}
		op.Parameters = append(op.Parameters, pageParam)
	}

	// Add request body
	if route.RequestType != nil || route.HasFileUpload {
		op.RequestBody = r.generateRequestBody(route)
	}

	// Add responses
	successStatus := route.SuccessStatus
	if successStatus == 0 {
		successStatus = http.StatusOK
	}
	successResponse := r.generateSuccessResponse(route)
	if route.LegacyJobCompatibility && successResponse.Value != nil {
		addLegacyJobResponseHeaders(successResponse.Value)
	}
	op.Responses.Set(statusCodeToString(successStatus), successResponse)

	// Add error responses
	for code, desc := range route.ErrorResponses {
		response := &openapi3.Response{Description: strPtr(desc)}
		if route.LegacyJobCompatibility {
			addLegacyJobResponseHeaders(response)
		}
		if errorType := route.ErrorResponseTypes[code]; errorType != nil {
			response.Content = openapi3.Content{
				string(ContentTypeJSON): &openapi3.MediaType{Schema: r.generator.GenerateSchema(errorType)},
			}
		}
		op.Responses.Set(statusCodeToString(code), &openapi3.ResponseRef{Value: response})
	}
	for code, headers := range route.ErrorResponseHeaders {
		ref := op.Responses.Value(statusCodeToString(code))
		if ref == nil || ref.Value == nil {
			continue
		}
		if ref.Value.Headers == nil {
			ref.Value.Headers = openapi3.Headers{}
		}
		for name, description := range headers {
			ref.Value.Headers[name] = &openapi3.HeaderRef{Value: &openapi3.Header{Parameter: openapi3.Parameter{
				Description: description,
				Schema:      openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
			}}}
		}
	}
	if route.LegacyJobCompatibility {
		// Compatibility handlers can fail before they reach their route body
		// (authentication, visibility and stale-command checks included). Keep
		// those observable statuses in the public contract with the retirement
		// headers even when an older registration omitted explicit error metadata.
		for code, description := range map[int]string{
			http.StatusBadRequest:          "Invalid input",
			http.StatusUnauthorized:        "Authentication required",
			http.StatusForbidden:           "Forbidden",
			http.StatusNotFound:            "Not found",
			http.StatusConflict:            "Conflict",
			http.StatusInternalServerError: "Internal server error",
		} {
			key := statusCodeToString(code)
			if op.Responses.Value(key) != nil {
				continue
			}
			response := &openapi3.Response{Description: strPtr(description)}
			addLegacyJobResponseHeaders(response)
			op.Responses.Set(key, &openapi3.ResponseRef{Value: response})
		}
	}

	if route.Public {
		op.Security = &openapi3.SecurityRequirements{}
	} else {
		// With -auth every non-public route can answer 401 (no or a bad
		// credential) and 403 (a role below the route's, a confined principal on
		// a plugin path, or a cookie request without its CSRF token) before its
		// handler runs. A route that documents its own wins.
		for code, name := range map[int]string{http.StatusUnauthorized: unauthorizedResponse, http.StatusForbidden: forbiddenResponse} {
			key := statusCodeToString(code)
			if op.Responses.Value(key) == nil {
				op.Responses.Set(key, &openapi3.ResponseRef{Ref: "#/components/responses/" + name})
			}
		}
	}
	return op
}

const (
	bearerAuthScheme     = "bearerAuth"
	cookieAuthScheme     = "cookieAuth"
	unauthorizedResponse = "Unauthorized"
	forbiddenResponse    = "Forbidden"
	// sessionCookieName is the session cookie name the server sets.
	sessionCookieName = "mr_session"
)

// securitySchemes describes the two credentials the server accepts when
// authentication is on.
func securitySchemes() openapi3.SecuritySchemes {
	optIn := " Authentication is opt-in (-auth); with it off every request runs as an administrator and no credential is needed."
	return openapi3.SecuritySchemes{
		bearerAuthScheme: &openapi3.SecuritySchemeRef{Value: &openapi3.SecurityScheme{
			Type:        "http",
			Scheme:      "bearer",
			Description: "A per-user API token (Authorization: Bearer <token>), minted at POST /v1/account/tokens or by mr auth login. Bearer requests need no CSRF token." + optIn,
		}},
		cookieAuthScheme: &openapi3.SecuritySchemeRef{Value: &openapi3.SecurityScheme{
			Type:        "apiKey",
			In:          "cookie",
			Name:        sessionCookieName,
			Description: "The browser session cookie (mr_session) set by POST /v1/auth/login. A cookie-authenticated state-changing request must send the session's CSRF token in the X-CSRF-Token header; GET /v1/auth/me returns it as csrfToken." + optIn,
		}},
	}
}

// sharedAuthResponses are the 401 and 403 every non-public operation can
// answer, referenced rather than repeated on each.
func sharedAuthResponses() openapi3.ResponseBodies {
	errorBody := func(description string) *openapi3.ResponseRef {
		schema := openapi3.NewObjectSchema().WithProperty("error", openapi3.NewStringSchema())
		return &openapi3.ResponseRef{Value: &openapi3.Response{
			Description: strPtr(description),
			Content: openapi3.Content{
				string(ContentTypeJSON): &openapi3.MediaType{Schema: openapi3.NewSchemaRef("", schema)},
			},
		}}
	}
	return openapi3.ResponseBodies{
		unauthorizedResponse: errorBody("Authentication required: no credential, or one that is invalid, expired, or belongs to a disabled or deleted account (only with -auth)."),
		forbiddenResponse:    errorBody("The account's role does not allow this operation, its group scope excludes the target, its account changed while the request was in flight, or a cookie-authenticated state-changing request sent no valid X-CSRF-Token (only with -auth)."),
	}
}

func addLegacyJobResponseHeaders(response *openapi3.Response) {
	if response.Headers == nil {
		response.Headers = openapi3.Headers{}
	}
	for name, description := range map[string]string{
		"Deprecation": "Deprecation date in RFC 9745 structured date form.",
		"Sunset":      "Planned retirement date in HTTP-date form.",
		"Link":        "Successor-version link to the canonical Job API.",
	} {
		response.Headers[name] = &openapi3.HeaderRef{Value: &openapi3.Header{Parameter: openapi3.Parameter{
			Description: description,
			Schema:      openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
		}}}
	}
}

func (r *Registry) generateRequestBody(route RouteInfo) *openapi3.RequestBodyRef {
	content := openapi3.Content{}

	if route.HasFileUpload {
		// Multipart form with file
		schema := openapi3.NewObjectSchema()

		// Add file field
		fileSchema := openapi3.NewStringSchema()
		fileSchema.Format = "binary"
		if route.MultipleFiles {
			arrSchema := openapi3.NewArraySchema()
			arrSchema.Items = openapi3.NewSchemaRef("", fileSchema)
			schema.Properties[route.FileFieldName] = openapi3.NewSchemaRef("", arrSchema)
		} else {
			schema.Properties[route.FileFieldName] = openapi3.NewSchemaRef("", fileSchema)
		}

		// Add other fields from RequestType
		if route.RequestType != nil {
			reqSchema := r.generator.GenerateSchema(route.RequestType)
			if reqSchema != nil && reqSchema.Value != nil {
				for name, prop := range reqSchema.Value.Properties {
					schema.Properties[name] = prop
				}
			}
		}

		content[string(ContentTypeMultipart)] = &openapi3.MediaType{
			Schema: openapi3.NewSchemaRef("", schema),
		}
	} else if route.RequestType != nil {
		schema := r.generator.GenerateSchema(route.RequestType)

		for _, ct := range route.RequestContentTypes {
			content[string(ct)] = &openapi3.MediaType{Schema: schema}
		}
	}

	return &openapi3.RequestBodyRef{
		Value: &openapi3.RequestBody{
			Required: true,
			Content:  content,
		},
	}
}

func (r *Registry) generateSuccessResponse(route RouteInfo) *openapi3.ResponseRef {
	resp := &openapi3.Response{
		Description: strPtr("Successful response"),
	}

	if route.ResponseType != nil {
		schema := r.generator.GenerateSchema(route.ResponseType)
		resp.Content = openapi3.Content{
			string(ContentTypeJSON): &openapi3.MediaType{Schema: schema},
		}
	} else if len(route.ResponseContentTypes) > 0 {
		// Handle explicit response content types without a typed schema (e.g., text/html)
		resp.Content = openapi3.Content{}
		for _, ct := range route.ResponseContentTypes {
			if ct == ContentTypeJSON {
				// JSON without a schema - empty response
				resp.Content[string(ct)] = &openapi3.MediaType{}
			} else if strings.HasPrefix(string(ct), "image/") {
				// Image bytes, not text.
				resp.Content[string(ct)] = &openapi3.MediaType{
					Schema: openapi3.NewSchemaRef("", openapi3.NewStringSchema().WithFormat("binary")),
				}
			} else {
				// Non-JSON (e.g., HTML) - string schema
				resp.Content[string(ct)] = &openapi3.MediaType{
					Schema: openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
				}
			}
		}
	}

	if len(route.SuccessResponseHeaders) > 0 {
		resp.Headers = openapi3.Headers{}
		for name, description := range route.SuccessResponseHeaders {
			resp.Headers[name] = &openapi3.HeaderRef{Value: &openapi3.Header{Parameter: openapi3.Parameter{
				Description: description,
				Schema:      openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
			}}}
		}
	}

	return &openapi3.ResponseRef{Value: resp}
}

func strPtr(s string) *string {
	return &s
}

func statusCodeToString(code int) string {
	if code >= 100 && code <= 599 {
		return strconv.Itoa(code)
	}
	return "default"
}

// MarshalYAML generates YAML output from the spec.
func (r *Registry) MarshalYAML() ([]byte, error) {
	spec := r.GenerateSpec()
	return yaml.Marshal(spec)
}

// MarshalJSON generates JSON output from the spec.
func (r *Registry) MarshalJSON() ([]byte, error) {
	spec := r.GenerateSpec()
	return json.MarshalIndent(spec, "", "  ")
}

// RegisterCRUDRoutes is a helper to register standard CRUD routes for an entity.
func (r *Registry) RegisterCRUDRoutes(
	entityName string,
	entityNamePlural string,
	tag string,
	entityType reflect.Type,
	queryType reflect.Type,
	creatorType reflect.Type,
) {
	// List endpoint
	r.Register(RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/" + entityNamePlural,
		OperationID:          "list" + capitalize(entityNamePlural),
		Summary:              "List " + entityNamePlural,
		Tags:                 []string{tag},
		QueryType:            queryType,
		ResponseType:         reflect.SliceOf(entityType),
		ResponseContentTypes: []ContentType{ContentTypeJSON},
		Paginated:            true,
	})

	// Get endpoint
	r.Register(RouteInfo{
		Method:               http.MethodGet,
		Path:                 "/v1/" + entityName,
		OperationID:          "get" + capitalize(entityName),
		Summary:              "Get a specific " + entityName,
		Tags:                 []string{tag},
		IDQueryParam:         "id",
		IDRequired:           true,
		ResponseType:         entityType,
		ResponseContentTypes: []ContentType{ContentTypeJSON},
	})

	// Create endpoint
	r.Register(RouteInfo{
		Method:               http.MethodPost,
		Path:                 "/v1/" + entityName,
		OperationID:          "createOrUpdate" + capitalize(entityName),
		Summary:              "Create or update a " + entityName,
		Tags:                 []string{tag},
		RequestType:          creatorType,
		RequestContentTypes:  []ContentType{ContentTypeJSON, ContentTypeForm},
		ResponseType:         entityType,
		ResponseContentTypes: []ContentType{ContentTypeJSON},
	})

	// Delete endpoint
	r.Register(RouteInfo{
		Method:              http.MethodPost,
		Path:                "/v1/" + entityName + "/delete",
		OperationID:         "delete" + capitalize(entityName),
		Summary:             "Delete a " + entityName,
		Tags:                []string{tag},
		IDQueryParam:        "Id",
		IDRequired:          true,
		RequestContentTypes: []ContentType{ContentTypeJSON, ContentTypeForm},
	})

	// EditName endpoint
	r.Register(NewRoute(
		http.MethodPost,
		"/v1/"+entityName+"/editName",
		"edit"+capitalize(entityName)+"Name",
		"Edit a "+entityName+"'s name",
		tag,
	).WithIDParam("id", true))

	// EditDescription endpoint
	r.Register(NewRoute(
		http.MethodPost,
		"/v1/"+entityName+"/editDescription",
		"edit"+capitalize(entityName)+"Description",
		"Edit a "+entityName+"'s description",
		tag,
	).WithIDParam("id", true))
}

func capitalize(s string) string {
	if len(s) == 0 {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
