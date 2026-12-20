package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gabehf/koito/imagecache"
	"github.com/gabehf/koito/internal/cfg"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/images"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/gabehf/koito/internal/models"
	"github.com/gabehf/koito/internal/trackmatch"
	"github.com/google/uuid"
)

type AssociateArtistsOpts struct {
	ArtistMbzIDs  []uuid.UUID
	ArtistNames   []string
	ArtistMbidMap []ArtistMbidMap
	ArtistName    string
	TrackTitle    string
	Mbzc          mbz.MusicBrainzCaller

	SkipCacheImage bool

	// noCreditSplit keeps names whole (koito-spin): set when the names came
	// with MusicBrainz IDs, which say each name is one artist, and for the
	// names given to SplitArtist.
	noCreditSplit bool
}

func AssociateArtists(ctx context.Context, d db.ArtistStore, opts AssociateArtistsOpts) ([]*models.Artist, error) {
	l := logger.FromContext(ctx)

	var result []*models.Artist

	// use mbid map first, as it is the most reliable way to get mbid for artists
	if len(opts.ArtistMbidMap) > 0 {
		l.Debug().Msg("Associating artists by MusicBrainz ID(s) mappings")
		mbzMatches, err := matchArtistsByMBIDMappings(ctx, d, opts)
		if err != nil {
			return nil, fmt.Errorf("AssociateArtists: %w", err)
		}
		result = append(result, mbzMatches...)
	}

	if len(opts.ArtistMbzIDs) > len(result) {
		l.Debug().Msg("Associating artists by list of MusicBrainz ID(s)")
		mbzMatches, err := matchArtistsByMBID(ctx, d, opts, result)
		if err != nil {
			return nil, fmt.Errorf("AssociateArtists: %w", err)
		}
		result = append(result, mbzMatches...)
	}

	if len(opts.ArtistNames) > len(result) {
		l.Debug().Msg("Associating artists by list of artist names")
		nameMatches, err := matchArtistsByNames(ctx, opts.ArtistNames, result, d, opts)
		if err != nil {
			return nil, fmt.Errorf("AssociateArtists: %w", err)
		}
		result = append(result, nameMatches...)
	}

	if len(result) < 1 {
		allArtists := slices.Concat(opts.ArtistNames, ParseArtists(opts.ArtistName, opts.TrackTitle, cfg.ArtistSeparators()))
		l.Debug().Msgf("Associating artists by artist name(s) %v and track title '%s'", allArtists, opts.TrackTitle)
		fallbackMatches, err := matchArtistsByNames(ctx, allArtists, nil, d, opts)
		if err != nil {
			return nil, fmt.Errorf("AssociateArtists: %w", err)
		}
		result = append(result, fallbackMatches...)
	}

	return result, nil
}

func matchArtistsByMBIDMappings(ctx context.Context, d db.ArtistStore, opts AssociateArtistsOpts) ([]*models.Artist, error) {
	l := logger.FromContext(ctx)
	var result []*models.Artist

	for _, a := range opts.ArtistMbidMap {
		artist, err := d.GetArtist(ctx, db.GetArtistOpts{
			MusicBrainzID: a.Mbid,
		})
		if err == nil {
			l.Debug().Msgf("Artist '%s' found by MusicBrainz ID", artist.Name)
			result = append(result, artist)
			continue
		}
		if !errors.Is(err, db.ErrNotFound) {
			return nil, fmt.Errorf("matchArtistsByMBIDMappings: %w", err)
		}
		// koito-spin: an artist with this ID that was split into its artists.
		parts, err := savedCreditSplit(ctx, d, db.CreditByMbid(a.Mbid))
		if err != nil {
			return nil, fmt.Errorf("matchArtistsByMBIDMappings: %w", err)
		}
		if parts != nil {
			l.Debug().Msgf("MusicBrainz ID of '%s' was split into %d artists", a.Artist, len(parts))
			result = appendNewArtists(result, nil, parts)
			continue
		}

		artist, err = d.GetArtist(ctx, db.GetArtistOpts{
			Name: a.Artist,
		})
		if err == nil {
			l.Debug().Msgf("Artist '%s' found by Name", a.Artist)
			if artist.MbzID == nil || *artist.MbzID == uuid.Nil {
				err := d.UpdateArtist(ctx, db.UpdateArtistOpts{
					ID:            artist.ID,
					MusicBrainzID: a.Mbid,
				})
				if err != nil {
					l.Err(err).Msg("matchArtistsByMBIDMappings: failed to update artist with MusicBrainz ID")
					return nil, fmt.Errorf("matchArtistsByMBIDMappings: %w", err)
				}
				artist.MbzID = &a.Mbid
				l.Debug().Msgf("Updated artist '%s' with MusicBrainz ID", artist.Name)
			} else {
				// koito-spin: keep the artist's own ID. Upstream overwrote it
				// here, so the old ID then found nothing. Nor is the new ID
				// saved as a pointer to this artist: a name match is weak
				// evidence when MusicBrainz gives the two names different
				// IDs (two acts with one name), and a pointer would tie
				// the ID to this artist for good. The listen still goes to
				// the artist found by name, as before.
				l.Debug().Msgf("Artist '%s' already has MusicBrainz ID %s; not replacing it with %s", artist.Name, *artist.MbzID, a.Mbid)
			}
			result = append(result, artist)
			continue
		}
		if !errors.Is(err, db.ErrNotFound) {
			return nil, fmt.Errorf("matchArtistsByMBIDMappings: %w", err)
		}

		artist, err = resolveAliasOrCreateArtist(ctx, a.Mbid, opts.ArtistNames, d, opts)
		if err != nil {
			l.Warn().AnErr("error", err).Msg("matchArtistsByMBIDMappings: MusicBrainz unreachable, creating new artist with provided MusicBrainz ID mapping")

			var imgid uuid.UUID
			imgUrl, imgErr := images.GetArtistImage(ctx, images.ArtistImageOpts{
				Aliases: []string{a.Artist},
			})
			if imgErr == nil && imgUrl != "" {
				imgid = uuid.New()
				if !opts.SkipCacheImage {
					l.Debug().Msg("Downloading artist image from source...")
					err = imagecache.DownloadImage(imgid, imgUrl)
					if err != nil {
						l.Err(err).Msg("Failed to cache image")
					}
				}
			} else {
				l.Err(imgErr).Msgf("matchArtistsByMBIDMappings: Failed to get artist image for artist '%s'", a.Artist)
			}

			artist, err = d.SaveArtist(ctx, db.SaveArtistOpts{
				Name:          a.Artist,
				MusicBrainzID: a.Mbid,
				Image:         imgid,
				ImageSrc:      imgUrl,
			})
			if err != nil {
				l.Err(err).Msgf("matchArtistsByMBIDMappings: Failed to create artist '%s' in database", a.Artist)
				return nil, fmt.Errorf("matchArtistsByMBIDMappings: %w", err)
			}
		}

		result = append(result, artist)
	}

	return result, nil
}

func matchArtistsByMBID(ctx context.Context, d db.ArtistStore, opts AssociateArtistsOpts, existing []*models.Artist) ([]*models.Artist, error) {
	l := logger.FromContext(ctx)
	var result []*models.Artist

	for _, id := range opts.ArtistMbzIDs {
		if artistExistsByMbzID(id, existing) || artistExistsByMbzID(id, result) {
			l.Debug().Msgf("Artist with MusicBrainz ID %s already found, skipping...", id)
			continue
		}
		// koito-spin: an ID a mapping already handled. Its artist may not
		// carry it: one found by name keeps its own ID, and a split credit's
		// artists have theirs.
		if id != uuid.Nil && slices.ContainsFunc(opts.ArtistMbidMap, func(m ArtistMbidMap) bool { return m.Mbid == id }) {
			l.Debug().Msgf("MusicBrainz ID %s already handled by its name mapping, skipping...", id)
			continue
		}
		if id == uuid.Nil {
			l.Warn().Msg("Provided artist has uuid.Nil MusicBrainzID")
			return matchArtistsByNames(ctx, opts.ArtistNames, result, d, opts)
		}
		a, err := d.GetArtist(ctx, db.GetArtistOpts{
			MusicBrainzID: id,
		})
		if err == nil {
			l.Debug().Msgf("Artist '%s' found by MusicBrainz ID", a.Name)
			result = append(result, a)
			continue
		}
		if !errors.Is(err, db.ErrNotFound) {
			return nil, err
		}
		// koito-spin: an artist with this ID that was split into its artists.
		parts, err := savedCreditSplit(ctx, d, db.CreditByMbid(id))
		if err != nil {
			return nil, fmt.Errorf("matchArtistsByMBID: %w", err)
		}
		if parts != nil {
			l.Debug().Msgf("MusicBrainz ID %s was split into %d artists", id, len(parts))
			result = appendNewArtists(result, existing, parts)
			continue
		}

		if len(opts.ArtistNames) < 1 {
			opts.ArtistNames = slices.Concat(opts.ArtistNames, ParseArtists(opts.ArtistName, opts.TrackTitle, cfg.ArtistSeparators()))
		}

		a, err = resolveAliasOrCreateArtist(ctx, id, opts.ArtistNames, d, opts)
		if err != nil {
			l.Warn().Msg("MusicBrainz unreachable, falling back to artist name matching")
			// koito-spin: the names came with IDs, so each is one artist.
			opts.noCreditSplit = true
			return matchArtistsByNames(ctx, opts.ArtistNames, result, d, opts)
		}

		result = append(result, a)
	}

	return result, nil
}

func resolveAliasOrCreateArtist(ctx context.Context, mbzID uuid.UUID, names []string, d db.ArtistStore, opts AssociateArtistsOpts) (*models.Artist, error) {
	l := logger.FromContext(ctx)

	aliases, err := opts.Mbzc.GetArtistPrimaryAliases(ctx, mbzID)
	if err != nil {
		return nil, fmt.Errorf("resolveAliasOrCreateArtist: %w", err)
	}
	l.Debug().Msgf("Got aliases %v from MusicBrainz", aliases)

	for _, alias := range aliases {
		a, err := d.GetArtist(ctx, db.GetArtistOpts{
			Name: alias,
		})
		if err == nil && (a.MbzID == nil || *a.MbzID == uuid.Nil) {
			a.MbzID = &mbzID
			l.Debug().Msgf("Alias '%s' found in DB. Associating with MusicBrainz ID...", alias)
			if updateErr := d.UpdateArtist(ctx, db.UpdateArtistOpts{ID: a.ID, MusicBrainzID: mbzID}); updateErr != nil {
				return nil, fmt.Errorf("resolveAliasOrCreateArtist: %w", updateErr)
			}
			if saveAliasErr := d.SaveArtistAliases(ctx, a.ID, aliases, "MusicBrainz"); saveAliasErr != nil {
				return nil, fmt.Errorf("resolveAliasOrCreateArtist: %w", saveAliasErr)
			}
			return a, nil
		}
	}

	canonical := aliases[0]
	for _, alias := range aliases {
		for _, name := range names {
			if strings.EqualFold(alias, name) {
				l.Debug().Msgf("Canonical name for artist is '%s'", alias)
				canonical = alias
				break
			}
		}
	}

	var imgid uuid.UUID
	imgUrl, err := images.GetArtistImage(ctx, images.ArtistImageOpts{
		Aliases: aliases,
	})
	if err == nil && imgUrl != "" {
		imgid = uuid.New()
		if !opts.SkipCacheImage {
			l.Debug().Msg("Downloading artist image from source...")
			err = imagecache.DownloadImage(imgid, imgUrl)
			if err != nil {
				l.Err(err).Msg("Failed to cache image")
			}
		}
	} else if err != nil {
		l.Warn().AnErr("error", err).Msg("Failed to get artist image from ImageSrc")
	}

	u, err := d.SaveArtist(ctx, db.SaveArtistOpts{
		MusicBrainzID: mbzID,
		Name:          canonical,
		Aliases:       aliases,
		Image:         imgid,
		ImageSrc:      imgUrl,
	})
	if err != nil {
		return nil, fmt.Errorf("resolveAliasOrCreateArtist: %w", err)
	}
	l.Info().Msgf("Created artist '%s' with MusicBrainz Artist ID", canonical)
	return u, nil
}

func matchArtistsByNames(ctx context.Context, names []string, existing []*models.Artist, d db.ArtistStore, opts AssociateArtistsOpts) ([]*models.Artist, error) {
	l := logger.FromContext(ctx)
	var result []*models.Artist

	for _, name := range names {
		if artistExists(name, existing) || artistExists(name, result) {
			l.Debug().Msgf("Artist '%s' already found, skipping...", name)
			continue
		}
		a, err := d.GetArtist(ctx, db.GetArtistOpts{
			Name:          name,
			MatchSpelling: true,
		})
		if err == nil {
			l.Debug().Msgf("Artist '%s' found in DB", name)
			rememberSpelling(ctx, d, a, name)
			// koito-spin: two spellings of one artist in the same scrobble
			// find the same artist; credit it once.
			if artistExistsByID(a.ID, existing) || artistExistsByID(a.ID, result) {
				continue
			}
			result = append(result, a)
			continue
		}
		if errors.Is(err, db.ErrNotFound) {
			// koito-spin: a credit of artists that already exist ("Courtney
			// Barnett & Kurt Vile") goes to each of them.
			if !opts.noCreditSplit {
				parts, err := creditArtists(ctx, d, name)
				if err != nil {
					return nil, fmt.Errorf("matchArtistsByNames: %w", err)
				}
				if parts != nil {
					l.Debug().Msgf("Artist credit '%s' split into %d existing artists", name, len(parts))
					result = appendNewArtists(result, existing, parts)
					continue
				}
			}
			a, err = createArtistNamed(ctx, d, name, opts)
			if err != nil {
				return nil, fmt.Errorf("matchArtistsByNames: %w", err)
			}
			result = append(result, a)
		} else {
			return nil, fmt.Errorf("matchArtistsByNames: %w", err)
		}
	}
	return result, nil
}

// createArtistNamed creates an artist from a name alone, with an image from
// the image sources when one is found.
func createArtistNamed(ctx context.Context, d db.ArtistStore, name string, opts AssociateArtistsOpts) (*models.Artist, error) {
	l := logger.FromContext(ctx)
	var imgid uuid.UUID
	imgUrl, err := images.GetArtistImage(ctx, images.ArtistImageOpts{
		Aliases: []string{name},
	})
	if err == nil && imgUrl != "" {
		imgid = uuid.New()
		if !opts.SkipCacheImage {
			l.Debug().Msg("Downloading artist image from source...")
			err = imagecache.DownloadImage(imgid, imgUrl)
			if err != nil {
				l.Err(err).Msg("Failed to cache image")
			}
		}
	} else if err != nil {
		l.Debug().AnErr("error", err).Msgf("Failed to get artist images for %s", name)
	}
	a, err := d.SaveArtist(ctx, db.SaveArtistOpts{Name: name, Image: imgid, ImageSrc: imgUrl})
	if err != nil {
		return nil, fmt.Errorf("createArtistNamed: %w", err)
	}
	l.Info().Msgf("Created artist '%s' with artist name", name)
	return a, nil
}

// rememberSpelling saves name as an alias of a when the lookup found a by a
// spelling-insensitive match (koito-spin), so the artist page lists the
// spelling and the next lookup matches it exactly.
func rememberSpelling(ctx context.Context, d db.ArtistStore, a *models.Artist, name string) {
	name = strings.TrimSpace(name)
	if name == "" || slices.Contains(a.Aliases, name) || a.Name == name {
		return
	}
	if err := d.SaveArtistAliases(ctx, a.ID, []string{name}, "Spelling"); err != nil {
		logger.FromContext(ctx).Warn().AnErr("error", err).Msgf("Failed to save '%s' as an alias of artist '%s'", name, a.Name)
		return
	}
	a.Aliases = append(a.Aliases, name)
}

func artistExistsByID(id int32, artists []*models.Artist) bool {
	return slices.ContainsFunc(artists, func(a *models.Artist) bool { return a.ID == id })
}

func artistExists(name string, artists []*models.Artist) bool {
	for _, a := range artists {
		allAliases := append(a.Aliases, a.Name)
		for _, alias := range allAliases {
			if strings.EqualFold(name, alias) {
				return true
			}
		}
	}
	return false
}
func artistExistsByMbzID(id uuid.UUID, artists []*models.Artist) bool {
	for _, a := range artists {
		if a.MbzID != nil && *a.MbzID == id {
			return true
		}
	}
	return false
}

// creditArtists returns the artists of a collaboration credit (koito-spin):
// the ones it was split into before, else, when every part of it is an
// existing artist (see trackmatch.SplitCredit), those, saving the split so
// the next scrobble with the credit needn't look up each part. Each part
// found by another spelling keeps that spelling as an alias. It returns nil
// when the credit isn't one.
func creditArtists(ctx context.Context, d db.ArtistStore, credit string) ([]*models.Artist, error) {
	key := db.CreditByName(credit)
	if key == "" {
		return nil, nil
	}
	if parts, err := savedCreditSplit(ctx, d, key); err != nil || parts != nil {
		return parts, err
	}
	parts, err := splitKnownCredit(ctx, d, credit)
	if err != nil || parts == nil {
		return nil, err
	}
	if len(parts) > 1 {
		ids := make([]int32, len(parts))
		for i, a := range parts {
			ids[i] = a.ID
		}
		if err := d.SaveArtistCreditSplit(ctx, key, ids); err != nil {
			logger.FromContext(ctx).Warn().AnErr("error", err).Msgf("Failed to save the split of credit '%s'", credit)
		}
	}
	return parts, nil
}

// savedCreditSplit returns the artists a credit was split into before, or
// nil when it wasn't (or one of them is gone).
func savedCreditSplit(ctx context.Context, d db.ArtistStore, credit string) ([]*models.Artist, error) {
	ids, err := d.GetArtistCreditSplit(ctx, credit)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("savedCreditSplit: %w", err)
	}
	out := make([]*models.Artist, 0, len(ids))
	for _, id := range ids {
		a, err := d.GetArtist(ctx, db.GetArtistOpts{ID: id})
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("savedCreditSplit: %w", err)
		}
		out = append(out, a)
	}
	return out, nil
}

// appendNewArtists appends the artists of add that are in neither result nor
// existing.
func appendNewArtists(result, existing, add []*models.Artist) []*models.Artist {
	for _, a := range add {
		if !artistExistsByID(a.ID, existing) && !artistExistsByID(a.ID, result) {
			result = append(result, a)
		}
	}
	return result
}

// splitKnownCredit returns the artists of a collaboration credit when every
// part of it is an existing artist (koito-spin; see trackmatch.SplitCredit),
// else nil. Each part found by another spelling keeps that spelling as an
// alias.
func splitKnownCredit(ctx context.Context, d db.ArtistStore, credit string) ([]*models.Artist, error) {
	found := map[string]*models.Artist{}
	var lookupErr error
	parts := trackmatch.SplitCredit(credit, func(part string) bool {
		if lookupErr != nil {
			return false
		}
		a, err := d.GetArtist(ctx, db.GetArtistOpts{Name: part, MatchSpelling: true})
		if err != nil {
			if !errors.Is(err, db.ErrNotFound) {
				lookupErr = err
			}
			return false
		}
		found[part] = a
		return true
	})
	if lookupErr != nil {
		return nil, fmt.Errorf("splitKnownCredit: %w", lookupErr)
	}
	if parts == nil {
		return nil, nil
	}
	out := make([]*models.Artist, 0, len(parts))
	for _, p := range parts {
		a := found[p]
		rememberSpelling(ctx, d, a, p)
		if !artistExistsByID(a.ID, out) {
			out = append(out, a)
		}
	}
	return out, nil
}
