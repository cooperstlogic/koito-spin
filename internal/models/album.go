package models

import "github.com/google/uuid"

type Album struct {
	ID             int32          `json:"id"`
	MbzID          *uuid.UUID     `json:"musicbrainz_id"`
	Title          string         `json:"title"`
	Image          ImageList      `json:"image"`
	Artists        []SimpleArtist `json:"artists"`
	VariousArtists bool           `json:"is_various_artists"`
	ListenCount    int64          `json:"listen_count"`
	TimeListened   int64          `json:"time_listened"`
	FirstListen    int64          `json:"first_listen"`
	AllTimeRank    int64          `json:"all_time_rank"`
	// LovedAt is when the album was loved (unix seconds), or 0 if it isn't.
	LovedAt int64 `json:"loved_at"`
}

// LovedAlbum is one entry in the loved albums list.
type LovedAlbum struct {
	Album       Album `json:"album"`
	LovedAt     int64 `json:"loved_at"`
	ListenCount int64 `json:"listen_count"`
}
