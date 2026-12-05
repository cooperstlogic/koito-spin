package handlers

import (
	"errors"
	"net/http"
	"time"

	"github.com/gabehf/koito/engine/middleware"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/utils"
)

// GetLovedTracksHandler lists loved tracks, most recently loved first.
// Accepts page and limit.
func GetLovedTracksHandler(store db.LovedTrackStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := logger.FromContext(ctx)

		opts := OptsFromRequest(r)
		loved, err := store.GetLovedTracksPaginated(ctx, opts)
		if err != nil {
			l.Err(err).Msg("GetLovedTracksHandler: Failed to retrieve loved tracks")
			utils.WriteError(w, "failed to get loved tracks", http.StatusInternalServerError)
			return
		}
		utils.WriteJSON(w, http.StatusOK, loved)
	}
}

// LoveTrackHandler loves a track (PUT /track/{id}/love).
func LoveTrackHandler(store db.LovedTrackStore) http.HandlerFunc {
	return setLoved(store, true)
}

// UnloveTrackHandler removes a love (DELETE /track/{id}/love).
func UnloveTrackHandler(store db.LovedTrackStore) http.HandlerFunc {
	return setLoved(store, false)
}

func setLoved(store db.LovedTrackStore, love bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := logger.FromContext(ctx)

		user := middleware.GetUserFromContext(ctx)
		if user == nil {
			utils.WriteError(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		trackID, err := utils.ParseIDParam(r, "id")
		if err != nil {
			utils.WriteError(w, "invalid track id", http.StatusBadRequest)
			return
		}

		if love {
			err = store.LoveTrack(ctx, user.ID, int32(trackID), time.Now())
		} else {
			err = store.UnloveTrack(ctx, user.ID, int32(trackID))
		}
		if errors.Is(err, db.ErrNotFound) {
			utils.WriteError(w, "track not found", http.StatusNotFound)
			return
		}
		if err != nil {
			l.Err(err).Msgf("setLoved: Failed to update love for track %d", trackID)
			utils.WriteError(w, "failed to update loved track", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
