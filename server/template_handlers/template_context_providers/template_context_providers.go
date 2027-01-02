package template_context_providers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/flosch/pongo2/v8"
	"github.com/gorilla/schema"
	"mahresources/application_context"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"reflect"
)

// strictSchemaDecoder wraps gorilla/schema.Decoder to reject conflicting
// duplicate query parameters (including case-fold variant spellings across
// scalars, slices, and nested paths) before decoding, eliminating Go
// map-iteration nondeterminism.
type strictSchemaDecoder struct {
	*schema.Decoder
}

func (d *strictSchemaDecoder) Decode(dst any, src map[string][]string) error {
	if err := query_models.RejectConflictingQueryParams(dst, url.Values(src)); err != nil {
		return err
	}
	return d.Decoder.Decode(dst, src)
}

var decoder = &strictSchemaDecoder{Decoder: schema.NewDecoder()}

func init() {
	decoder.IgnoreUnknownKeys(true)
	decoder.RegisterConverter(query_models.ColumnMeta{}, func(s string) reflect.Value {
		return reflect.ValueOf(query_models.ParseMeta(s))
	})
}

// addErrContext turns an error raised while building a page into the error page
// the reader sees. It maps the driver's vocabulary to a message about the thing
// the reader asked for, and attaches somewhere to go — findings 119/132/135/111,
// where "record not found" was the entire page body and nothing linked anywhere.
//
// The entity is derived from the request path, which StaticTemplateCtx already
// puts in the context under "url". That keeps the signature — and its 157 call
// sites — unchanged; a provider that builds its context by hand simply falls
// back to the generic message and the dashboard link.
func addErrContext(err error, ctx pongo2.Context) pongo2.Context {
	statusCode := http.StatusInternalServerError
	errMsg := err.Error()
	surface, hasSurface := surfaceForPath(requestPathFromContext(ctx))

	if http_utils.IsScopeUnavailable(err) {
		// A group-limited principal's subtree that could not be read: the
		// server's failure, not a missing row or a bad sort column, and its
		// cause is not the reader's to see.
		log.Printf("[ERROR]: %v", err)
		errMsg = http_utils.ScopeUnavailableMessage
	} else if errors.Is(err, application_context.ErrReductionUpgrading) {
		// A Reduction whose plan the background migration has not moved to tables
		// yet: the deployment's state, and it lifts by itself.
		statusCode = http.StatusServiceUnavailable
	} else if strings.Contains(errMsg, "record not found") {
		statusCode = http.StatusNotFound
		if hasSurface {
			errMsg = surface.notFoundMessage()
		} else {
			errMsg = "That page doesn't exist, or it has been deleted."
		}
	} else if errors.Is(err, query_models.ErrConflictingQueryParam) ||
		errors.Is(err, query_models.ErrInvalidQueryString) ||
		errors.Is(err, http_utils.ErrInvalidSortColumn) ||
		http_utils.IsDateFilterError(err) {
		statusCode = http.StatusBadRequest
	} else if strings.Contains(errMsg, "schema: error converting value") ||
		strings.Contains(errMsg, "schema: invalid path") {
		statusCode = http.StatusBadRequest
		errMsg = http_utils.SanitizeSchemaError(err).Error()
	} else if strings.Contains(errMsg, "no such column") ||
		strings.Contains(errMsg, "does not exist") {
		statusCode = http.StatusBadRequest
		errMsg = "invalid sort column"
	}

	recovery := []RecoveryLink{DashboardRecovery}
	if hasSurface {
		recovery = surface.recoveryLinks()
	}

	return ctx.Update(pongo2.Context{
		"errorMessage":  errMsg,
		"_statusCode":   statusCode,
		"pageTitle":     fmt.Sprintf("Error %d", statusCode),
		"errorRecovery": recovery,
	})
}

// addMessageErrContext is addErrContext for a failure the provider can describe
// itself, where the driver has no error worth translating — a missing required
// query parameter, say. The status code is chosen by the caller.
func addMessageErrContext(message string, statusCode int, ctx pongo2.Context) pongo2.Context {
	recovery := []RecoveryLink{DashboardRecovery}
	if surface, ok := surfaceForPath(requestPathFromContext(ctx)); ok {
		recovery = surface.recoveryLinks()
	}
	return ctx.Update(pongo2.Context{
		"errorMessage":  message,
		"_statusCode":   statusCode,
		"pageTitle":     fmt.Sprintf("Error %d", statusCode),
		"errorRecovery": recovery,
	})
}

type SortColumn struct {
	Name  string
	Value string
}

type SelectOption struct {
	Link   string
	Title  string
	Active bool
}
