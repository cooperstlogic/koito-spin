package handlers

import (
	"errors"
	"net/http"
	"time"

	"github.com/gabehf/koito/engine/middleware"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/loves"
	"github.com/gabehf/koito/internal/utils"
)

// GetLovedAlbumsHandler lists loved albums, most recently loved first.
// Accepts page and limit.
func GetLovedAlbumsHandler(store db.LovedAlbumStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := logger.FromContext(ctx)

		loved, err := store.GetLovedAlbumsPaginated(ctx, OptsFromRequest(r))
		if err != nil {
			l.Err(err).Msg("GetLovedAlbumsHandler: Failed to retrieve loved albums")
			utils.WriteError(w, "failed to get loved albums", http.StatusInternalServerError)
			return
		}
		utils.WriteJSON(w, http.StatusOK, loved)
	}
}

// LoveAlbumHandler loves an album (PUT /album/{id}/love).
func LoveAlbumHandler(store db.LovedAlbumStore) http.HandlerFunc {
	return setAlbumLoved(store, true)
}

// UnloveAlbumHandler removes an album's love (DELETE /album/{id}/love).
func UnloveAlbumHandler(store db.LovedAlbumStore) http.HandlerFunc {
	return setAlbumLoved(store, false)
}

func setAlbumLoved(store db.LovedAlbumStore, love bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := logger.FromContext(ctx)

		user := middleware.GetUserFromContext(ctx)
		if user == nil {
			utils.WriteError(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		albumID, err := utils.ParseIDParam(r, "id")
		if err != nil {
			utils.WriteError(w, "invalid album id", http.StatusBadRequest)
			return
		}

		if love {
			err = store.LoveAlbum(ctx, user.ID, int32(albumID), time.Now(), loves.SourceWeb)
		} else {
			err = store.UnloveAlbum(ctx, user.ID, int32(albumID))
			if err == nil {
				err = store.MarkAlbumUnloved(ctx, user.ID, int32(albumID), time.Now())
			}
		}
		if errors.Is(err, db.ErrNotFound) {
			utils.WriteError(w, "album not found", http.StatusNotFound)
			return
		}
		if err != nil {
			l.Err(err).Msgf("setAlbumLoved: Failed to update love for album %d", albumID)
			utils.WriteError(w, "failed to update loved album", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
