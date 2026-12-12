package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gabehf/koito/imagecache"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/images"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/gabehf/koito/internal/models"
	"github.com/gabehf/koito/internal/utils"
	"github.com/google/uuid"
)

type AssociateAlbumOpts struct {
	Artists []*models.Artist
	// koito-spin: the album's own artists, already in Koito, and whether
	// the album is a Various Artists compilation (see albumArtistsOf).
	AlbumArtists      []*models.Artist
	VariousArtists    bool
	ReleaseMbzID      uuid.UUID
	ReleaseGroupMbzID uuid.UUID
	ReleaseName       string
	TrackName         string // required
	Mbzc              mbz.MusicBrainzCaller
	SkipCacheImage    bool
}

func AssociateAlbum(ctx context.Context, d db.AlbumStore, opts AssociateAlbumOpts) (*models.Album, error) {
	l := logger.FromContext(ctx)
	if opts.TrackName == "" {
		return nil, errors.New("AssociateAlbum: required parameter TrackName missing")
	}
	releaseTitle := opts.ReleaseName
	if releaseTitle == "" {
		releaseTitle = opts.TrackName
	}
	if opts.ReleaseMbzID != uuid.Nil {
		l.Debug().Msgf("Associating album '%s' by MusicBrainz release ID", releaseTitle)
		return matchAlbumByMbzReleaseID(ctx, d, opts)
	} else {
		l.Debug().Msgf("Associating album '%s' by title and artist", releaseTitle)
		return matchAlbumByTitle(ctx, d, opts)
	}
}

func matchAlbumByMbzReleaseID(ctx context.Context, d db.AlbumStore, opts AssociateAlbumOpts) (*models.Album, error) {
	l := logger.FromContext(ctx)
	a, err := d.GetAlbum(ctx, db.GetAlbumOpts{MusicBrainzID: opts.ReleaseMbzID})
	if err == nil {
		l.Debug().Msgf("Found release '%s' by MusicBrainz Release ID", a.Title)
		return &models.Album{
			ID:             a.ID,
			MbzID:          &opts.ReleaseMbzID,
			Title:          a.Title,
			VariousArtists: a.VariousArtists,
			Image:          a.Image,
		}, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return nil, fmt.Errorf("matchAlbumByMbzReleaseID: %w", err)
	} else {
		l.Debug().Msgf("Album '%s' could not be found by MusicBrainz Release ID", opts.ReleaseName)
		rg, err := createOrUpdateAlbumWithMbzReleaseID(ctx, d, opts)
		if err != nil {
			return matchAlbumByTitle(ctx, d, opts)
		}
		return rg, nil
	}
}

func createOrUpdateAlbumWithMbzReleaseID(ctx context.Context, d db.AlbumStore, opts AssociateAlbumOpts) (*models.Album, error) {
	l := logger.FromContext(ctx)

	release, err := opts.Mbzc.GetRelease(ctx, opts.ReleaseMbzID)
	if err != nil {
		l.Warn().Msg("createOrUpdateAlbumWithMbzReleaseID: MusicBrainz unreachable, falling back to release title matching")
		return matchAlbumByTitle(ctx, d, opts)
	}

	var album *models.Album
	titles := []string{release.Title, opts.ReleaseName}
	utils.Unique(&titles)

	l.Debug().Msgf("Searching for albums '%v' with no associated MusicBrainz ID in DB", titles)
	album, err = findAlbumWithNoMbzID(ctx, d, opts, titles)
	if err == nil {
		l.Debug().Msgf("Found album %s, updating with MusicBrainz Release ID...", album.Title)
		rememberTitle(ctx, album.ID, album.Title, opts.ReleaseName, d.SaveAlbumAliases)
		setAlbumArtistsPrimary(ctx, d, album.ID, opts)
		err := d.UpdateAlbum(ctx, db.UpdateAlbumOpts{
			ID:            album.ID,
			MusicBrainzID: opts.ReleaseMbzID,
		})
		if err != nil {
			l.Err(err).Msg("createOrUpdateAlbumWithMbzReleaseID: failed to update album with MusicBrainz Release ID")
			return nil, fmt.Errorf("createOrUpdateAlbumWithMbzReleaseID: %w", err)
		}
		l.Debug().Msgf("Updated album '%s' with MusicBrainz Release ID", album.Title)

		if opts.ReleaseGroupMbzID != uuid.Nil {
			aliases, err := opts.Mbzc.GetReleaseTitles(ctx, opts.ReleaseGroupMbzID)
			if err == nil {
				l.Debug().Msgf("Associating aliases '%s' with Release '%s'", aliases, album.Title)
				err = d.SaveAlbumAliases(ctx, album.ID, aliases, "MusicBrainz")
				if err != nil {
					l.Err(err).Msg("createOrUpdateAlbumWithMbzReleaseID: failed to save aliases")
				}
			} else {
				l.Info().AnErr("err", err).Msg("createOrUpdateAlbumWithMbzReleaseID: failed to get release group from MusicBrainz")
			}
		}
	} else if !errors.Is(err, db.ErrNotFound) {
		l.Err(err).Msg("createOrUpdateAlbumWithMbzReleaseID: error while searching for album by MusicBrainz Release ID")
		return nil, fmt.Errorf("createOrUpdateAlbumWithMbzReleaseID: %w", err)
	} else {
		l.Debug().Msgf("Album %s could not be found. Creating...", release.Title)

		variousArtists := opts.VariousArtists
		for _, artistCredit := range release.ArtistCredit {
			if artistCredit.Name == "Various Artists" {
				l.Debug().Msgf("MusicBrainz release group '%s' detected as being a Various Artists compilation release", release.Title)
				variousArtists = true
			}
		}

		l.Debug().Msg("Searching for album images...")
		var imgid uuid.UUID
		imgUrl, err := images.GetAlbumImage(ctx, images.AlbumImageOpts{
			Artists:      utils.UniqueIgnoringCase(slices.Concat(utils.FlattenMbzArtistCreditNames(release.ArtistCredit), utils.FlattenArtistNames(opts.Artists))),
			Album:        release.Title,
			ReleaseMbzID: &opts.ReleaseMbzID,
		})

		if err == nil && imgUrl != "" {
			imgid = uuid.New()
			if !opts.SkipCacheImage {
				l.Debug().Msg("Downloading album image from source...")
				err = imagecache.DownloadImage(imgid, imgUrl)
				if err != nil {
					l.Err(err).Msg("createOrUpdateAlbumWithMbzReleaseID: failed to cache image")
				}
			}
		}

		if err != nil {
			l.Debug().Msgf("createOrUpdateAlbumWithMbzReleaseID: failed to get album images for %s: %s", release.Title, err.Error())
		}

		album, err = d.SaveAlbum(ctx, db.SaveAlbumOpts{
			Title:          release.Title,
			MusicBrainzID:  opts.ReleaseMbzID,
			ArtistIDs:      albumArtistIDs(opts),
			VariousArtists: variousArtists,
			Image:          imgid,
			ImageSrc:       imgUrl,
		})
		if err != nil {
			return nil, fmt.Errorf("createOrUpdateAlbumWithMbzReleaseID: %w", err)
		}

		if opts.ReleaseGroupMbzID != uuid.Nil {
			aliases, err := opts.Mbzc.GetReleaseTitles(ctx, opts.ReleaseGroupMbzID)
			if err == nil {
				l.Debug().Msgf("Associating aliases '%s' with Release '%s'", aliases, album.Title)
				err = d.SaveAlbumAliases(ctx, album.ID, aliases, "MusicBrainz")
				if err != nil {
					l.Err(err).Msg("createOrUpdateAlbumWithMbzReleaseID: failed to save aliases")
				}
			} else {
				l.Info().AnErr("err", err).Msg("createOrUpdateAlbumWithMbzReleaseID: failed to get release group from MusicBrainz")
			}
		}

		l.Info().Msgf("Created album '%s' with MusicBrainz Release ID", album.Title)
	}

	return &models.Album{
		ID:             album.ID,
		MbzID:          &opts.ReleaseMbzID,
		Title:          album.Title,
		VariousArtists: album.VariousArtists,
	}, nil
}

func matchAlbumByTitle(ctx context.Context, d db.AlbumStore, opts AssociateAlbumOpts) (*models.Album, error) {
	l := logger.FromContext(ctx)

	var releaseName string
	if opts.ReleaseName != "" {
		releaseName = opts.ReleaseName
	} else {
		releaseName = opts.TrackName
	}

	a, err := findAlbumByTitle(ctx, d, opts, releaseName)
	if err == nil {
		l.Debug().Msgf("Found album '%s' by artist and title", a.Title)
		rememberTitle(ctx, a.ID, a.Title, releaseName, d.SaveAlbumAliases)
		setAlbumArtistsPrimary(ctx, d, a.ID, opts)
		if a.MbzID == nil && opts.ReleaseMbzID != uuid.Nil {
			l.Debug().Msgf("Updating album with id %d with MusicBrainz ID %s", a.ID, opts.ReleaseMbzID)
			err = d.UpdateAlbum(ctx, db.UpdateAlbumOpts{
				ID:            a.ID,
				MusicBrainzID: opts.ReleaseMbzID,
			})
			if err != nil {
				l.Err(err).Msg("matchAlbumByTitle: failed to associate existing release with MusicBrainz ID")
			}
		}
	} else if !errors.Is(err, db.ErrNotFound) {
		return nil, fmt.Errorf("matchAlbumByTitle: %w", err)
	} else {
		var imgid uuid.UUID
		imgArtists := opts.Artists
		if len(opts.AlbumArtists) > 0 && !opts.VariousArtists {
			imgArtists = opts.AlbumArtists
		}
		imgUrl, err := images.GetAlbumImage(ctx, images.AlbumImageOpts{
			Artists:      utils.FlattenArtistNames(imgArtists),
			Album:        opts.ReleaseName,
			ReleaseMbzID: &opts.ReleaseMbzID,
		})
		if err == nil && imgUrl != "" {
			imgid = uuid.New()
			if !opts.SkipCacheImage {
				l.Debug().Msg("Downloading album image from source...")
				err = imagecache.DownloadImage(imgid, imgUrl)
				if err != nil {
					l.Err(err).Msg("createOrUpdateAlbumWithMbzReleaseID: failed to cache image")
				}
			}
		}
		if err != nil {
			l.Debug().AnErr("error", err).Msgf("matchAlbumByTitle: failed to get album images for %s", opts.ReleaseName)
		}

		a, err = d.SaveAlbum(ctx, db.SaveAlbumOpts{
			Title:          releaseName,
			ArtistIDs:      albumArtistIDs(opts),
			Image:          imgid,
			MusicBrainzID:  opts.ReleaseMbzID,
			ImageSrc:       imgUrl,
			VariousArtists: opts.VariousArtists,
		})
		if err != nil {
			return nil, fmt.Errorf("matchAlbumByTitle: %w", err)
		}
		l.Info().Msgf("Created album '%s' with artist and title", a.Title)
	}

	return &models.Album{
		ID:    a.ID,
		Title: a.Title,
	}, nil
}

// findAlbumByTitle looks for the album titled releaseName (koito-spin): for a
// Various Artists compilation, among albums marked so; for named album
// artists, under each of them, leaving out compilations they only have a
// track on; otherwise, as upstream, under the track's
// first artist. Without the first two, each artist on a compilation got an
// album of their own. When the scrobble names album artists it never falls
// back to the track's artist: an album found there is that artist's own
// (Low's "Christmas" is not the "Christmas" compilation Low is on), or a copy
// left from before album artists were read, which a merge cleans up.
func findAlbumByTitle(ctx context.Context, d db.AlbumStore, opts AssociateAlbumOpts, releaseName string) (*models.Album, error) {
	if opts.VariousArtists {
		return d.GetAlbum(ctx, db.GetAlbumOpts{Title: releaseName, VariousArtists: true})
	}
	if len(opts.AlbumArtists) > 0 {
		for _, artist := range opts.AlbumArtists {
			a, err := d.GetAlbum(ctx, db.GetAlbumOpts{Title: releaseName, ArtistID: artist.ID, MatchSpelling: true})
			if err == nil && a.VariousArtists {
				continue // a compilation the album artist has a track on
			}
			if !errors.Is(err, db.ErrNotFound) {
				return a, err
			}
		}
		return nil, fmt.Errorf("findAlbumByTitle: %w", db.ErrNotFound)
	}
	return d.GetAlbum(ctx, db.GetAlbumOpts{Title: releaseName, ArtistID: opts.Artists[0].ID, MatchSpelling: true})
}

// findAlbumWithNoMbzID is findAlbumByTitle for a scrobble with a release ID
// Koito doesn't know yet: an album without a MusicBrainz ID with one of
// titles, looked for the same way (koito-spin).
func findAlbumWithNoMbzID(ctx context.Context, d db.AlbumStore, opts AssociateAlbumOpts, titles []string) (*models.Album, error) {
	if opts.VariousArtists {
		return d.GetAlbum(ctx, db.GetAlbumOpts{Titles: titles, VariousArtists: true, NoMbzID: true})
	}
	if len(opts.AlbumArtists) > 0 {
		for _, artist := range opts.AlbumArtists {
			a, err := d.GetAlbumWithNoMbzIDByTitles(ctx, artist.ID, titles)
			if err == nil && a.VariousArtists {
				continue
			}
			if !errors.Is(err, db.ErrNotFound) {
				return a, err
			}
		}
		return nil, fmt.Errorf("findAlbumWithNoMbzID: %w", db.ErrNotFound)
	}
	return d.GetAlbumWithNoMbzIDByTitles(ctx, opts.Artists[0].ID, titles)
}

// albumArtistIDs lists a new album's artists: the album artists first, so
// they are its primary artists, then the track's (koito-spin).
func albumArtistIDs(opts AssociateAlbumOpts) []int32 {
	var ids []int32
	for _, id := range utils.FlattenArtistIDs(append(slices.Clone(opts.AlbumArtists), opts.Artists...)) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// setAlbumArtistsPrimary makes the scrobble's album artists the primary
// artists of the album it was matched to (koito-spin), so an album made
// before album artists were read shows its album artist, not the artist of
// the first track heard.
func setAlbumArtistsPrimary(ctx context.Context, d db.AlbumStore, id int32, opts AssociateAlbumOpts) {
	if len(opts.AlbumArtists) == 0 {
		return
	}
	if err := d.SetPrimaryAlbumArtists(ctx, id, utils.FlattenArtistIDs(opts.AlbumArtists)); err != nil {
		logger.FromContext(ctx).Err(err).Msg("failed to set the album artists as primary")
	}
}

// albumArtistsOf finds the scrobble's album artists in Koito (koito-spin).
// "Various Artists" isn't looked up: it marks the album a compilation. Album
// artists not in Koito are left out (no artist is created for them), so such
// an album is matched by its track artists, as before.
func albumArtistsOf(ctx context.Context, d db.ArtistStore, names []string) ([]*models.Artist, bool) {
	var artists []*models.Artist
	various := false
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if strings.EqualFold(name, "Various Artists") {
			various = true
			continue
		}
		a, err := d.GetArtist(ctx, db.GetArtistOpts{Name: name, MatchSpelling: true})
		if err != nil {
			continue
		}
		if !slices.ContainsFunc(artists, func(x *models.Artist) bool { return x.ID == a.ID }) {
			artists = append(artists, a)
		}
	}
	if various {
		return nil, true
	}
	return artists, false
}

// rememberTitle saves title as an alias of the album or track found for it,
// when it was found by another title (koito-spin): an alias, or a
// spelling-insensitive match. The album or track page then lists the
// spelling. Saving an alias it already has changes nothing.
func rememberTitle(ctx context.Context, id int32, found, title string,
	save func(ctx context.Context, id int32, aliases []string, source string) error) {
	title = strings.TrimSpace(title)
	if title == "" || title == found {
		return
	}
	if err := save(ctx, id, []string{title}, "Spelling"); err != nil {
		logger.FromContext(ctx).Warn().AnErr("error", err).Msgf("Failed to save '%s' as an alias of '%s'", title, found)
	}
}
