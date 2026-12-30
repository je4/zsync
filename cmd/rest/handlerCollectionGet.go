package main

import (
	"fmt"
	"net/http"

	"github.com/gorilla/mux"
)

func (handlers *Handlers) makeCollectionGetHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		vars := mux.Vars(r)
		// get groups object from cache
		group, err := handlers.groupFromVars(ctx, vars)
		if err != nil {
			handlers.logger.Error().Msgf("no group: %v", err)
			respondWithError(w, http.StatusInternalServerError, fmt.Sprintf("no group: %v", err))
			return
		}
		parentKey, ok := vars["key"]
		if !ok {
			parentKey = ""
		}
		name, ok := vars["name"]
		if !ok {
			handlers.logger.Error().Msgf("no name: %v", err)
			respondWithError(w, http.StatusInternalServerError, fmt.Sprintf("no name: %v", err))
			return
		}

		coll, err := handlers.storage.GetCollectionByName(ctx, group.Id, name, parentKey)
		if err != nil {
			handlers.logger.Error().Msgf("cannot get collection: %v", err)
			respondWithError(w, http.StatusInternalServerError, fmt.Sprintf("cannot get collection: %v", err))
			return
		}
		if coll == nil {
			respondWithJSON(w, http.StatusNotFound, fmt.Sprintf("collection %v.%v <- %v not found", group.Id, name, parentKey))
			return
		}

		respondWithJSON(w, http.StatusOK, coll)
	}
}
