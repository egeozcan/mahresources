package api_tests

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"

	"mahresources/server"
	"mahresources/server/openapi"
)

func generatedSpec(t *testing.T) *openapi3.T {
	t.Helper()
	registry := openapi.NewRegistry()
	server.RegisterAPIRoutesWithOpenAPI(registry)
	return registry.GenerateSpec()
}

// The spec describes how to authenticate, documents the auth endpoints'
// responses, and resolves its paths without doubling /v1 (#132).
func TestOpenAPISpecDescribesAuthentication(t *testing.T) {
	spec := generatedSpec(t)

	bearer := spec.Components.SecuritySchemes["bearerAuth"]
	require.NotNil(t, bearer, "bearerAuth scheme")
	require.Equal(t, "http", bearer.Value.Type)
	require.Equal(t, "bearer", bearer.Value.Scheme)
	cookie := spec.Components.SecuritySchemes["cookieAuth"]
	require.NotNil(t, cookie, "cookieAuth scheme")
	require.Equal(t, "apiKey", cookie.Value.Type)
	require.Equal(t, "cookie", cookie.Value.In)
	require.Equal(t, "mr_session", cookie.Value.Name)
	require.Contains(t, cookie.Value.Description, "X-CSRF-Token")
	require.Len(t, spec.Security, 2, "document-level security lists bearer and cookie as alternatives")

	login := spec.Paths.Find("/v1/auth/login").Post
	require.NotNil(t, login.Security, "login overrides the document security")
	require.Empty(t, *login.Security, "login needs no credential")
	for _, code := range []string{"200", "401", "429", "500", "503"} {
		require.NotNil(t, login.Responses.Value(code), "login %s", code)
	}
	require.NotNil(t, login.Responses.Value("200").Value.Content.Get("application/json").Schema, "login 200 schema")
	require.NotNil(t, login.Responses.Value("503").Value.Headers["Retry-After"], "login 503 Retry-After")

	me := spec.Paths.Find("/v1/auth/me").Get
	require.NotNil(t, me.Responses.Value("401"))
	meSchema := me.Responses.Value("200").Value.Content.Get("application/json").Schema
	require.NotNil(t, meSchema)
	props := schemaProperties(spec, meSchema)
	require.Contains(t, props, "csrfToken")

	logout := spec.Paths.Find("/v1/auth/logout").Post
	require.NotNil(t, logout.Responses.Value("403"), "logout 403 (cookie session without CSRF token)")

	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if path == "/v1/auth/login" {
				continue
			}
			require.NotNil(t, op.Responses.Value("401"), "%s %s declares no 401", method, path)
			require.NotNil(t, op.Responses.Value("403"), "%s %s declares no 403", method, path)
		}
		for _, srv := range spec.Servers {
			joined := strings.TrimSuffix(srv.URL, "/") + path
			require.NotContains(t, joined, "/v1/v1/", "server %q + path %q", srv.URL, path)
		}
	}

	registry := openapi.NewRegistry()
	server.RegisterAPIRoutesWithOpenAPI(registry)
	raw, err := registry.MarshalYAML()
	require.NoError(t, err)
	loader := openapi3.NewLoader()
	loaded, err := loader.LoadFromData(raw)
	require.NoError(t, err)
	require.NoError(t, loaded.Validate(loader.Context))
}

// The documented /v1/auth/me schema names every key the handler sends.
func TestAuthMeResponseMatchesItsSchema(t *testing.T) {
	tc := setupAuthEnv(t)
	login := doReq(tc, http.MethodPost, "/v1/auth/login",
		map[string]string{"Content-Type": "application/json"}, nil,
		strings.NewReader(`{"username":"admin","password":"adminpw1"}`))
	require.Equal(t, http.StatusOK, login.Code)
	me := doReq(tc, http.MethodGet, "/v1/auth/me", nil, []*http.Cookie{sessionCookie(t, login)}, nil)
	require.Equal(t, http.StatusOK, me.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(me.Body.Bytes(), &body))

	spec := generatedSpec(t)
	schema := spec.Paths.Find("/v1/auth/me").Get.Responses.Value("200").Value.Content.Get("application/json").Schema
	props := schemaProperties(spec, schema)
	for key := range body {
		require.Contains(t, props, key, "the handler sends %q, which the schema does not name", key)
	}
	for key := range props {
		require.Contains(t, body, key, "the schema names %q, which the handler does not send", key)
	}
}

func schemaProperties(spec *openapi3.T, ref *openapi3.SchemaRef) openapi3.Schemas {
	if ref.Ref != "" {
		return spec.Components.Schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")].Value.Properties
	}
	return ref.Value.Properties
}

// The log list routes answer with a wrapper (logs, totalCount, page, perPage), not a
// bare array, and logout answers {"ok": bool}.
func TestOpenAPILogRoutesDescribeTheWrapper(t *testing.T) {
	spec := generatedSpec(t)

	for _, path := range []string{"/v1/logs", "/v1/logs/entity"} {
		schema := spec.Paths.Find(path).Get.Responses.Value("200").Value.Content.Get("application/json").Schema
		require.NotNil(t, schema, path)
		props := schemaProperties(spec, schema)
		for _, name := range []string{"logs", "totalCount", "page", "perPage"} {
			require.Contains(t, props, name, "%s 200 schema", path)
		}
	}

	logoutSchema := spec.Paths.Find("/v1/auth/logout").Post.Responses.Value("200").Value.Content.Get("application/json").Schema
	require.NotNil(t, logoutSchema)
	require.Contains(t, schemaProperties(spec, logoutSchema), "ok")
}

// The log list routes return whole entries, so their item schema must carry the
// account fields generated clients need (#110).
func TestOpenAPILogListItemsAreFullEntries(t *testing.T) {
	raw, err := os.ReadFile("../../openapi.yaml")
	require.NoError(t, err)
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(raw)
	require.NoError(t, err)
	for _, path := range []string{"/v1/logs", "/v1/logs/entity"} {
		item := doc.Paths.Find(path)
		require.NotNil(t, item, path)
		schema := item.Get.Responses.Status(200).Value.Content.Get("application/json").Schema.Value
		logs := schema.Properties["logs"]
		require.NotNil(t, logs, path)
		props := logs.Value.Items.Value.Properties
		for _, field := range []string{"id", "level", "action", "userId", "username", "message"} {
			require.Contains(t, props, field, "%s item schema", path)
		}
	}
}
