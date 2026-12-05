package models

import "github.com/google/uuid"

type Track struct {
	ID           int32          `json:"id"`
	Title        string         `json:"title"`
	Artists      []SimpleArtist `json:"artists"`
	MbzID        *uuid.UUID     `json:"musicbrainz_id"`
	ListenCount  int64          `json:"listen_count"`
	Duration     int32          `json:"duration"`
	Image        ImageList      `json:"image"`
	AlbumID      int32          `json:"album_id"`
	TimeListened int64          `json:"time_listened"`
	FirstListen  int64          `json:"first_listen"`
	AllTimeRank  int64          `json:"all_time_rank"`
	// LovedAt is when the track was loved (unix seconds), or 0 if it isn't.
	LovedAt int64 `json:"loved_at"`
}

type SimpleTrack struct {
	ID      int32          `json:"id"`
	Title   string         `json:"title"`
	Artists []SimpleArtist `json:"artists"`
	Image   ImageList      `json:"image"`
	// LovedAt is when the track was loved (unix seconds), or 0 if it isn't.
	LovedAt int64 `json:"loved_at"`
}

// LovedTrack is one entry in the loved tracks list.
type LovedTrack struct {
	Track       SimpleTrack `json:"track"`
	LovedAt     int64       `json:"loved_at"`
	ListenCount int64       `json:"listen_count"`
}
