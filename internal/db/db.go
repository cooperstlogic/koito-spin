// package db defines the database interface
package db

import (
	"context"
	"time"

	"github.com/gabehf/koito/internal/models"
	"github.com/google/uuid"
)

type ArtistStore interface {
	GetArtist(ctx context.Context, opts GetArtistOpts) (*models.Artist, error)
	GetArtistsForAlbum(ctx context.Context, id int32) ([]*models.Artist, error)
	GetArtistsForTrack(ctx context.Context, id int32) ([]*models.Artist, error)
	GetTopArtistsPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[RankedItem[*models.Artist]], error)
	GetAllArtistAliases(ctx context.Context, id int32) ([]models.Alias, error)
	SaveArtist(ctx context.Context, opts SaveArtistOpts) (*models.Artist, error)
	SaveArtistAliases(ctx context.Context, id int32, aliases []string, source string) error
	UpdateArtist(ctx context.Context, opts UpdateArtistOpts) error
	SetPrimaryArtistAlias(ctx context.Context, id int32, alias string) error
	SetPrimaryAlbumArtist(ctx context.Context, id int32, artistId int32, value bool) error
	SetPrimaryTrackArtist(ctx context.Context, id int32, artistId int32, value bool) error
	DeleteArtist(ctx context.Context, id int32) error
	DeleteArtistAlias(ctx context.Context, id int32, alias string) error
	MergeArtists(ctx context.Context, fromId, toId int32, replaceImage bool) error
	// koito-spin
	SplitArtist(ctx context.Context, fromId int32, toIds []int32) error
	// koito-spin: collaboration credits split into artists (see CreditByMbid
	// and CreditByName). GetArtistCreditSplit returns the artists' IDs in
	// order, or ErrNotFound when the credit isn't saved or one of its
	// artists is gone.
	GetArtistCreditSplit(ctx context.Context, credit string) ([]int32, error)
	SaveArtistCreditSplit(ctx context.Context, credit string, artistIds []int32) error
	SearchArtists(ctx context.Context, q string) ([]*models.Artist, error)
	CountArtists(ctx context.Context, timeframe Timeframe) (int64, error)
	CountNewArtists(ctx context.Context, timeframe Timeframe) (int64, error)
	ArtistsWithoutImages(ctx context.Context, from int32) ([]*models.Artist, error)
}

type AlbumStore interface {
	GetAlbum(ctx context.Context, opts GetAlbumOpts) (*models.Album, error)
	GetAlbumWithNoMbzIDByTitles(ctx context.Context, artistId int32, titles []string) (*models.Album, error)
	GetTopAlbumsPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[RankedItem[*models.Album]], error)
	GetAllAlbumAliases(ctx context.Context, id int32) ([]models.Alias, error)
	SaveAlbum(ctx context.Context, opts SaveAlbumOpts) (*models.Album, error)
	SaveAlbumAliases(ctx context.Context, id int32, aliases []string, source string) error
	UpdateAlbum(ctx context.Context, opts UpdateAlbumOpts) error
	SetPrimaryAlbumAlias(ctx context.Context, id int32, alias string) error
	AddArtistsToAlbum(ctx context.Context, opts AddArtistsToAlbumOpts) error
	// koito-spin: make exactly these artists the album's primary artists,
	// adding them to the album if needed.
	SetPrimaryAlbumArtists(ctx context.Context, id int32, artistIds []int32) error
	DeleteAlbum(ctx context.Context, id int32) error
	DeleteAlbumAlias(ctx context.Context, id int32, alias string) error
	MergeAlbums(ctx context.Context, fromId, toId int32, replaceImage bool) error
	SearchAlbums(ctx context.Context, q string) ([]*models.Album, error)
	CountAlbums(ctx context.Context, timeframe Timeframe) (int64, error)
	CountNewAlbums(ctx context.Context, timeframe Timeframe) (int64, error)
	AlbumsWithoutImages(ctx context.Context, from int32) ([]*models.Album, error)
}

type TrackStore interface {
	GetTrack(ctx context.Context, opts GetTrackOpts) (*models.Track, error)
	GetTracksWithNoDurationButHaveMbzID(ctx context.Context, from int32) ([]*models.Track, error)
	// Returns up to 50 tracks with no duration and id > from, with their artist
	// names, ordered by id. withMbzID picks tracks with or without a MusicBrainz ID.
	GetTracksWithNoDuration(ctx context.Context, from int32, withMbzID bool) ([]*models.Track, error)
	GetTopTracksPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[RankedItem[*models.Track]], error)
	GetAllTrackAliases(ctx context.Context, id int32) ([]models.Alias, error)
	SaveTrack(ctx context.Context, opts SaveTrackOpts) (*models.Track, error)
	SaveTrackAliases(ctx context.Context, id int32, aliases []string, source string) error
	UpdateTrack(ctx context.Context, opts UpdateTrackOpts) error
	SetPrimaryTrackAlias(ctx context.Context, id int32, alias string) error
	DeleteTrack(ctx context.Context, id int32) error
	DeleteTrackAlias(ctx context.Context, id int32, alias string) error
	MergeTracks(ctx context.Context, fromId, toId int32) error
	SearchTracks(ctx context.Context, q string) ([]*models.Track, error)
	CountTracks(ctx context.Context, timeframe Timeframe) (int64, error)
	CountNewTracks(ctx context.Context, timeframe Timeframe) (int64, error)
	AddArtistsToAlbum(ctx context.Context, opts AddArtistsToAlbumOpts) error
}

type ListenStore interface {
	GetListensPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[*models.Listen], error)
	GetListenActivity(ctx context.Context, opts ListenActivityOpts) ([]ListenActivityItem, error)
	GetInterest(ctx context.Context, opts GetInterestOpts) ([]InterestBucket, error)
	SaveListen(ctx context.Context, opts SaveListenOpts) error
	DeleteListen(ctx context.Context, trackId int32, listenedAt time.Time) error
	CountListens(ctx context.Context, timeframe Timeframe) (int64, error)
	CountListensToItem(ctx context.Context, opts TimeListenedOpts) (int64, error)
	CountTimeListened(ctx context.Context, timeframe Timeframe) (int64, error)
	CountTimeListenedToItem(ctx context.Context, opts TimeListenedOpts) (int64, error)
	GetFirstListenUnix(ctx context.Context) (int64, error)
	GetActiveDays(ctx context.Context, tz *time.Location) (int, error)
	GetListenStreak(ctx context.Context, opts ListenActivityOpts) (int, error)
	GetLongestListenStreak(ctx context.Context, opts ListenActivityOpts) (int, error)
}

type UserStore interface {
	GetUserBySession(ctx context.Context, sessionId uuid.UUID) (*models.User, error)
	GetUserByUsername(ctx context.Context, username string) (*models.User, error)
	GetUserByApiKey(ctx context.Context, key string) (*models.User, error)
	GetAdminUser(ctx context.Context) (*models.User, error)
	GetApiKeysByUserID(ctx context.Context, id int32) ([]models.ApiKey, error)
	SaveUser(ctx context.Context, opts SaveUserOpts) (*models.User, error)
	SaveApiKey(ctx context.Context, opts SaveApiKeyOpts) (*models.ApiKey, error)
	SaveSession(ctx context.Context, userId int32, expiresAt time.Time, persistent bool) (*models.Session, error)
	UpdateUser(ctx context.Context, opts UpdateUserOpts) error
	UpdateApiKeyLabel(ctx context.Context, opts UpdateApiKeyLabelOpts) error
	RefreshSession(ctx context.Context, sessionId uuid.UUID, expiresAt time.Time) error
	DeleteSession(ctx context.Context, sessionId uuid.UUID) error
	DeleteApiKey(ctx context.Context, id int32) error
	CountUsers(ctx context.Context) (int64, error)
}

type ImageStore interface {
	ImageHasAssociation(ctx context.Context, image uuid.UUID) (bool, error)
	GetImageSource(ctx context.Context, image uuid.UUID) (string, error)
	GetUserUploadedImageIDs(ctx context.Context) ([]uuid.UUID, error)
}

// LovedTrackStore holds loved tracks. A love belongs to one track (one
// version of a song on one release); merging tracks moves it.
type LovedTrackStore interface {
	// LoveTrack loves a track. source says where the love came from
	// ("lastfm", "web", "spotify"). Loving an already-loved track keeps the
	// earlier time and the original source.
	LoveTrack(ctx context.Context, userID, trackID int32, lovedAt time.Time, source string) error
	UnloveTrack(ctx context.Context, userID, trackID int32) error
	// MarkUnloved records that the user unloved a track in Koito at a given
	// time. Loving the track again clears it.
	MarkUnloved(ctx context.Context, userID, trackID int32, at time.Time) error
	// GetUnlovedTracks returns when the user last unloved each track in Koito.
	GetUnlovedTracks(ctx context.Context, userID int32) (map[int32]time.Time, error)
	// SetLoveSource changes where a love is recorded as coming from. It does
	// nothing if the track isn't loved.
	SetLoveSource(ctx context.Context, userID, trackID int32, source string) error
	// GetLovedTracksPaginated lists loved tracks, most recently loved first.
	GetLovedTracksPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[*models.LovedTrack], error)
	// MatchTrackForLove finds the track a love by artist and title (and
	// optionally a recording MBID) refers to. When several tracks match, for
	// example the same song on an album and a compilation, it returns the
	// most-played one, unless one of them is already loved. Returns
	// ErrNotFound when nothing matches.
	MatchTrackForLove(ctx context.Context, artist, title string, recordingMbzID uuid.UUID) (int32, error)
	// GetLovedTrackIDsBySource returns the IDs of the user's tracks loved
	// from source.
	GetLovedTrackIDsBySource(ctx context.Context, userID int32, source string) ([]int32, error)
	// GetLovedTracksForSync returns every track the user loved, with what's
	// needed to find it on another service.
	GetLovedTracksForSync(ctx context.Context, userID int32) ([]LovedTrackForSync, error)
	// GetTrackForSync returns one track's sync details, loved by the user or
	// not (Loved says which).
	GetTrackForSync(ctx context.Context, userID, trackID int32) (*LovedTrackForSync, error)
}

// LovedAlbumStore holds loved albums (releases); merging albums moves them.
type LovedAlbumStore interface {
	// LoveAlbum loves an album. Loving an already-loved album keeps the
	// earlier time and the original source.
	LoveAlbum(ctx context.Context, userID, albumID int32, lovedAt time.Time, source string) error
	UnloveAlbum(ctx context.Context, userID, albumID int32) error
	// MarkAlbumUnloved records that the user unloved an album in Koito at a
	// given time; loving the album again clears it.
	MarkAlbumUnloved(ctx context.Context, userID, albumID int32, at time.Time) error
	// GetLovedAlbumsPaginated lists loved albums, most recently loved first.
	GetLovedAlbumsPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[*models.LovedAlbum], error)
	// GetUnlovedAlbums returns when the user last unloved each album in Koito.
	GetUnlovedAlbums(ctx context.Context, userID int32) (map[int32]time.Time, error)
	// SetAlbumLoveSource changes where an album love is recorded as coming
	// from. It does nothing if the user hasn't loved the album.
	SetAlbumLoveSource(ctx context.Context, userID, albumID int32, source string) error
	// GetAlbumsForSync returns every album the user has played or loved, with
	// the user's plays and love.
	GetAlbumsForSync(ctx context.Context, userID int32) ([]AlbumForSync, error)
	// GetAlbumForSync returns one album's sync details for the user.
	GetAlbumForSync(ctx context.Context, userID, albumID int32) (*AlbumForSync, error)
}

type ExportStore interface {
	GetExportPage(ctx context.Context, opts GetExportPageOpts) ([]*ExportItem, error)
}

type DB interface {
	ArtistStore
	AlbumStore
	TrackStore
	ListenStore
	UserStore
	ImageStore
	ExportStore
	LovedTrackStore
	LovedAlbumStore
	Ping(ctx context.Context) error
	Close(ctx context.Context)
	PurgeAllData(ctx context.Context) error
}
