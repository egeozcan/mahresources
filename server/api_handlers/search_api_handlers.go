package api_handlers

import (
	"encoding/json"
	"errors"
	"log"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models/query_models"
	"mahresources/server/http_utils"
	"net/http"
	"strings"
)

// errGlobalSearchFailed is what a caller sees when a search query fails.
var errGlobalSearchFailed = errors.New("search failed")

func GetGlobalSearchHandler(ctx contracts.GlobalSearcher) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		searchQuery := &query_models.GlobalSearchQuery{
			Query: http_utils.GetQueryParameter(request, "q", ""),
			Limit: min(int(http_utils.GetIntQueryParameter(request, "limit", 20)), 200),
		}

		typesParam := http_utils.GetQueryParameter(request, "types", "")
		if typesParam != "" {
			searchQuery.Types = strings.Split(typesParam, ",")
		}

		results, err := ctx.GlobalSearch(searchQuery)
		if err != nil {
			// A failed type query now surfaces instead of reading as "no
			// results", and its text names tables and indexes: log it and
			// answer the caller generically.
			log.Printf("global search failed: %v", err)
			http_utils.HandleError(errGlobalSearchFailed, writer, request, http.StatusInternalServerError)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		writer.Header().Set("Cache-Control", "private, max-age=10")
		_ = json.NewEncoder(writer).Encode(results)
	}
}
