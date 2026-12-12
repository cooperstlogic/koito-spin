package db

import (
	"time"

	"github.com/gabehf/koito/internal/models"
	"github.com/google/uuid"
)

type GetAlbumOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	ArtistID      int32
	Title         string
	Titles        []string
	Image         uuid.UUID
	// koito-spin: with ArtistID and Title, when no album of that artist has
	// Title as its title, also match any of its albums' aliases exactly or by
	// spelling (trackmatch.AlbumKey: case, accents, "&"/"and", punctuation).
	MatchSpelling bool
	// koito-spin: with Title (or Titles) and no ArtistID, find an album
	// marked Various Artists with that title (exactly or by spelling),
	// whoever its artists are: the tracks of a compilation have different
	// artists. With NoMbzID, only albums without a MusicBrainz ID count.
	VariousArtists bool
	NoMbzID        bool
}

type GetArtistOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Name          string
	Image         uuid.UUID
	// koito-spin: when no alias matches Name exactly, also match it ignoring
	// case, accents, "&"/"and", a leading "The" and punctuation. Only for
	// names with no MusicBrainz ID to check against (a plain scrobble).
	MatchSpelling bool
}

type GetTrackOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Title         string
	ReleaseID     int32
	ArtistIDs     []int32
	// koito-spin: with ReleaseID and ArtistIDs, when no track on that album
	// has Title as its title, also match any of its tracks' aliases exactly or
	// by spelling (trackmatch.TrackKey: AlbumKey, ignoring remaster notes).
	MatchSpelling bool
}

type SaveTrackOpts struct {
	Title          string
	AlbumID        int32
	ArtistIDs      []int32
	RecordingMbzID uuid.UUID
	Duration       int32
}

type SaveAlbumOpts struct {
	Title          string
	MusicBrainzID  uuid.UUID
	Type           string
	ArtistIDs      []int32
	VariousArtists bool
	Image          uuid.UUID
	ImageSrc       string
	Aliases        []string
}

type SaveArtistOpts struct {
	Name          string
	MusicBrainzID uuid.UUID
	Aliases       []string
	Image         uuid.UUID
	ImageSrc      string
}

type UpdateApiKeyLabelOpts struct {
	UserID int32
	ID     int32
	Label  string
}

type SaveUserOpts struct {
	Username string
	Password string
	Role     models.UserRole
}

type SaveApiKeyOpts struct {
	Key    string
	UserID int32
	Label  string
}

type SaveListenOpts struct {
	TrackID int32
	Time    time.Time
	UserID  int32
	Client  string
}

type UpdateTrackOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Duration      int32
	AddArtists    []int32
	RemoveArtists []int32
}

type UpdateArtistOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Image         uuid.UUID
	ImageSrc      string
}

type UpdateAlbumOpts struct {
	ID                   int32
	MusicBrainzID        uuid.UUID
	Image                uuid.UUID
	ImageSrc             string
	VariousArtistsUpdate bool
	VariousArtistsValue  bool
}

type UpdateUserOpts struct {
	ID       int32
	Username string
	Password string
}

type AddArtistsToAlbumOpts struct {
	AlbumID   int32
	ArtistIDs []int32
}

type AddArtistsToTrackOpts struct {
	TrackID   int32
	ArtistIDs []int32
}

type GetItemsOpts struct {
	Limit     int
	Page      int
	Timeframe Timeframe

	// Used only for getting top tracks
	ArtistID int
	AlbumID  int

	// Used for getting listens
	TrackID int
}

type ListenActivityOpts struct {
	Step     StepInterval
	Range    int
	Month    int
	Year     int
	Timezone *time.Location
	AlbumID  int32
	ArtistID int32
	TrackID  int32
}

type TimeListenedOpts struct {
	Timeframe Timeframe
	AlbumID   int32
	ArtistID  int32
	TrackID   int32
}

type GetExportPageOpts struct {
	UserID     int32
	ListenedAt time.Time
	TrackID    int32
	Limit      int32
}

type GetInterestOpts struct {
	Buckets  int
	AlbumID  int32
	ArtistID int32
	TrackID  int32
}
