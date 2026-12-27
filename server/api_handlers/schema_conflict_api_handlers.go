package api_handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"gorm.io/gorm"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/server/http_utils"
)

const defaultSchemaConflictsLimit = 50
const maxSchemaConflictsLimit = 200

// GetCarrierSchemaConflictsHandler returns GET /v1/{category,resourceCategory,noteType}/schemaConflicts.
func GetCarrierSchemaConflictsHandler(carrierType string, reader contracts.SchemaConflictReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := http_utils.GetUIntQueryParameter(r, "id", 0)
		if id == 0 {
			http_utils.HandleError(errors.New("id is required"), w, r, http.StatusBadRequest)
			return
		}
		afterID := http_utils.GetUIntQueryParameter(r, "afterId", 0)
		limit := int(http_utils.GetIntQueryParameter(r, "limit", defaultSchemaConflictsLimit))
		if limit <= 0 {
			limit = defaultSchemaConflictsLimit
		}
		if limit > maxSchemaConflictsLimit {
			limit = maxSchemaConflictsLimit
		}

		res, err := reader.GetCarrierSchemaConflicts(carrierType, id, afterID, limit)
		if err != nil {
			status := statusCodeForError(err, http.StatusInternalServerError)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				status = http.StatusNotFound
			}
			http_utils.HandleError(err, w, r, status)
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(res)
	}
}

// GetCheckCarrierSchemaConflictsHandler returns POST /v1/{category,resourceCategory,noteType}/checkSchemaConflicts.
func GetCheckCarrierSchemaConflictsHandler(carrierType string, checker contracts.SchemaConflictChecker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := http_utils.GetUIntFormValue(r, "id", 0)
		if id == 0 {
			var body struct {
				ID uint `json:"id"`
			}
			if r.Body != nil {
				_ = json.NewDecoder(r.Body).Decode(&body)
				id = body.ID
			}
		}
		if id == 0 {
			http_utils.HandleError(errors.New("id is required"), w, r, http.StatusBadRequest)
			return
		}

		var res *contracts.SchemaConflictCheckResponse
		var err error
		switch carrierType {
		case models.TemplateCarrierCategory:
			res, err = checker.CheckCategorySchemaConflicts(id)
		case models.TemplateCarrierResourceCategory:
			res, err = checker.CheckResourceCategorySchemaConflicts(id)
		case models.TemplateCarrierNoteType:
			res, err = checker.CheckNoteTypeSchemaConflicts(id)
		default:
			http_utils.HandleError(errors.New("unknown carrier type"), w, r, http.StatusBadRequest)
			return
		}
		if err != nil {
			status := statusCodeForError(err, http.StatusInternalServerError)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				status = http.StatusNotFound
			}
			http_utils.HandleError(err, w, r, status)
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(w).Encode(res)
	}
}

// GetEntitySchemaConflictHandler returns GET /v1/{group,resource,note}/schemaConflict.
func GetEntitySchemaConflictHandler(entityType string, reader contracts.SchemaConflictReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := http_utils.GetUIntQueryParameter(r, "id", 0)
		if id == 0 {
			http_utils.HandleError(errors.New("id is required"), w, r, http.StatusBadRequest)
			return
		}

		rec, err := reader.GetEntitySchemaConflict(entityType, id)
		if err != nil {
			status := statusCodeForError(err, http.StatusInternalServerError)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				status = http.StatusNotFound
			}
			http_utils.HandleError(err, w, r, status)
			return
		}

		w.Header().Set("Content-Type", constants.JSON)
		if rec == nil {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"hasConflict": false,
				"entityType":  entityType,
				"entityId":    id,
				"violations":  []contracts.SchemaViolation{},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hasConflict": true,
			"conflict":    rec,
		})
	}
}
