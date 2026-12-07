package loves

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/spotify"
	"github.com/gabehf/koito/internal/trackmatch"
)

// Album loves sync both ways with Spotify's Saved Albums, by the rules the
// track loves follow with Liked Songs. Spotify often has several editions of
// one album (deluxe, remastered, anniversary, expanded and explicit),
// and so may Koito, so albums are matched by title without edition notes and
// by artist.

// editionWords are words that mark an edition note on an album title.
const editionWords = `(?:deluxe|remaster(?:ed)?|anniversary|expanded|explicit|edition|reissue|collector'?s)`

var (
	editionBracket = regexp.MustCompile(`(?i)\s*[\(\[][^\(\)\[\]]*\b` + editionWords + `\b[^\(\)\[\]]*[\)\]]\s*$`)
	editionDash    = regexp.MustCompile(`(?i)\s+[-–—]\s+[^-–—]*\b` + editionWords + `\b[^-–—]*$`)
)

// stripEdition drops edition notes at the end of an album title, in brackets
// or after a dash: "Abbey Road (Super Deluxe Edition)", "Blue - 2021
// Remaster", "Rumours (Remastered) [Expanded]". Other notes stay, so "Red
// (Taylor's Version)", "Live at Leeds (Live)" and "Vol. 2" aren't stripped.
func stripEdition(title string) string {
	for {
		s := editionBracket.ReplaceAllString(title, "")
		s = editionDash.ReplaceAllString(s, "")
		s = strings.TrimSpace(s)
		if s == title || s == "" {
			return title
		}
		title = s
	}
}

// albumKey is an album title normalized, edition notes and all.
func albumKey(title string) string {
	return trackmatch.Normalize(title)
}

// editionlessKey is an album title normalized without its edition notes.
func editionlessKey(title string) string {
	return trackmatch.Normalize(stripEdition(title))
}

// albumMatches reports whether a Spotify album is a Koito album, in any
// edition: the same title without edition notes and one of its artists.
func albumMatches(k db.AlbumForSync, spotTitle string, spotArtists []string) bool {
	key := editionlessKey(k.Title)
	return key != "" && key == editionlessKey(spotTitle) && spotifyArtistsMatch(k.Artists, spotArtists)
}

// matchAlbum picks the Koito album a Saved Album belongs to from albums the
// user has played: an exact title before one that matches only without
// edition notes, then the most played. nil when none match.
func matchAlbum(saved spotify.Album, albums []db.AlbumForSync) *db.AlbumForSync {
	exact := albumKey(saved.Title)
	var best *db.AlbumForSync
	bestExact := false
	for i := range albums {
		a := &albums[i]
		if a.Listens == 0 || !albumMatches(*a, saved.Title, saved.Artists) {
			continue
		}
		isExact := albumKey(a.Title) == exact
		switch {
		case best == nil,
			isExact && !bestExact,
			isExact == bestExact && a.Listens > best.Listens,
			isExact == bestExact && a.Listens == best.Listens && a.AlbumID < best.AlbumID:
			best, bestExact = a, isExact
		}
	}
	return best
}

// pickSpotifyAlbum picks the Spotify edition to save for a Koito album from
// search results: the exact title first, then the standard edition over
// deluxe or remastered ones, then the one with the most tracks, then
// Spotify's order. nil when none match.
func pickSpotifyAlbum(k db.AlbumForSync, results []spotify.Album) *spotify.Album {
	exact := albumKey(k.Title)
	rank := func(a spotify.Album) (int, int) {
		r := 0
		if albumKey(a.Title) == exact {
			r += 2
		}
		if editionlessKey(a.Title) == albumKey(a.Title) {
			r++
		}
		return r, a.TotalTracks
	}
	var best *spotify.Album
	for i := range results {
		r := &results[i]
		if r.ID == "" || !albumMatches(k, r.Title, r.Artists) {
			continue
		}
		if best == nil {
			best = r
			continue
		}
		rr, rt := rank(*r)
		br, bt := rank(*best)
		if cmp.Or(cmp.Compare(rr, br), cmp.Compare(rt, bt)) > 0 {
			best = r
		}
	}
	return best
}

func albumArtist(a *db.AlbumForSync) string {
	if a == nil || len(a.Artists) == 0 {
		return ""
	}
	return a.Artists[0]
}

// LoveAlbum loves an album from the web UI or API and, for the sync user
// (SyncUserID), in the background in Spotify's Saved Albums.
func (s *Service) LoveAlbum(ctx context.Context, userID, albumID int32) error {
	if err := s.store.LoveAlbum(ctx, userID, albumID, time.Now(), SourceWeb); err != nil {
		return err
	}
	if userID == SyncUserID {
		s.pushAlbum(ctx, albumID)
	}
	return nil
}

// UnloveAlbum removes an album love and, for the sync user, in the background
// the album from Spotify's Saved Albums, wherever the love came from. The
// unlove is remembered, so the Spotify sync doesn't love the album again from
// a Saved Album added before it (if removing that album failed, the sync
// retries).
func (s *Service) UnloveAlbum(ctx context.Context, userID, albumID int32) error {
	if err := s.store.UnloveAlbum(ctx, userID, albumID); err != nil {
		return err
	}
	// The love is gone, so push the removal even if the tombstone can't be
	// written; the error is still returned.
	markErr := s.store.MarkAlbumUnloved(ctx, userID, albumID, time.Now())
	if userID == SyncUserID {
		s.pushAlbum(ctx, albumID)
	}
	return markErr
}

// pushAlbum sends an album's love or unlove to Spotify in the background,
// with the album's state when the push runs (see push).
func (s *Service) pushAlbum(ctx context.Context, albumID int32) {
	if s.spot != nil && !s.spotReadOnly.Load() {
		s.pushes.Go(func() { s.pushSpotifyAlbumInBackground(ctx, albumID) })
	}
}

func (s *Service) pushSpotifyAlbumInBackground(reqCtx context.Context, albumID int32) {
	l := logger.FromContext(reqCtx)
	ctx, cancel := context.WithTimeout(logger.NewContext(l), 5*time.Minute)
	defer cancel()
	s.spotMu.Lock()
	defer s.spotMu.Unlock()
	if s.spotReadOnly.Load() {
		return
	}
	album, err := s.store.GetAlbumForSync(ctx, SyncUserID, albumID)
	if err != nil {
		l.Err(err).Msgf("Loves: Could not read album %d to update Spotify", albumID)
		return
	}
	saved, err := s.spot.SavedAlbums(ctx)
	if err == nil {
		if album.Loved {
			err = s.pushSpotifyAlbumLove(ctx, *album, saved)
			// A love that failed for another reason is retried by the sync.
			if err == nil || errors.Is(err, errNotOnSpotify) {
				s.spotAlbumTried[albumID] = true
			}
		} else {
			err = s.pushSpotifyAlbumUnlove(ctx, *album, saved)
		}
	}
	s.logSpotifyAlbumErr(ctx, err, album, album.Loved)
}

func (s *Service) logSpotifyAlbumErr(ctx context.Context, err error, album *db.AlbumForSync, loved bool) {
	if err == nil || s.noteNoModifyScope(ctx, err) {
		return
	}
	verb := "add"
	if !loved {
		verb = "remove"
	}
	logger.FromContext(ctx).Warn().Err(err).Msgf("Loves: Could not %s %s - %s in Spotify Saved Albums", verb, albumArtist(album), album.Title)
}

// pushSpotifyAlbumLove adds the album to Saved Albums, unless an edition of it
// is saved already. The sync matches that Saved Album back to this love, so
// the love is marked as from Spotify and removing the album on Spotify
// unloves it here too. Callers hold s.spotMu.
func (s *Service) pushSpotifyAlbumLove(ctx context.Context, album db.AlbumForSync, saved []spotify.SavedAlbum) error {
	if !slices.ContainsFunc(saved, func(sa spotify.SavedAlbum) bool { return albumMatches(album, sa.Title, sa.Artists) }) {
		found, err := s.findAlbumOnSpotify(ctx, album)
		if err != nil {
			return err
		}
		if err := s.spot.SaveAlbums(ctx, found.ID); err != nil {
			return err
		}
		logger.FromContext(ctx).Info().Msgf("Loves: Added %s - %s to Spotify Saved Albums", albumArtist(&album), found.Title)
	}
	return s.store.SetAlbumLoveSource(ctx, SyncUserID, album.AlbumID, SourceSpotify)
}

// findAlbumOnSpotify searches Spotify for the album by each of its artists
// and picks the edition to save (pickSpotifyAlbum).
func (s *Service) findAlbumOnSpotify(ctx context.Context, album db.AlbumForSync) (*spotify.Album, error) {
	query := stripEdition(album.Title)
	searched := map[string]bool{}
	// The primary name goes first and the other names only if it finds
	// nothing, at most maxAlbumSearches in all, to stay clear of rate limits.
	const maxAlbumSearches = 3
	for _, artist := range album.Artists {
		n := trackmatch.Normalize(artist)
		if n == "" || searched[n] {
			continue
		}
		if len(searched) >= maxAlbumSearches {
			break
		}
		searched[n] = true
		results, err := s.spot.SearchAlbums(ctx, artist, query)
		if err != nil {
			return nil, err
		}
		if found := pickSpotifyAlbum(album, results); found != nil {
			return found, nil
		}
	}
	return nil, errNotOnSpotify
}

// pushSpotifyAlbumUnlove removes every Saved Album that is an edition of the
// album, unless it's also an edition of another album the user loves.
// Callers hold s.spotMu.
func (s *Service) pushSpotifyAlbumUnlove(ctx context.Context, album db.AlbumForSync, saved []spotify.SavedAlbum) error {
	var matching []spotify.SavedAlbum
	for _, sa := range saved {
		if sa.ID != "" && albumMatches(album, sa.Title, sa.Artists) {
			matching = append(matching, sa)
		}
	}
	if len(matching) == 0 {
		return nil
	}
	albums, err := s.store.GetAlbumsForSync(ctx, SyncUserID)
	if err != nil {
		return err
	}
	var ids []string
	for _, sa := range matching {
		keep := slices.ContainsFunc(albums, func(a db.AlbumForSync) bool {
			return a.Loved && a.AlbumID != album.AlbumID && albumMatches(a, sa.Title, sa.Artists)
		})
		if !keep {
			ids = append(ids, sa.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := s.removeSavedAlbums(ctx, ids); err != nil {
		return err
	}
	logger.FromContext(ctx).Info().Msgf("Loves: Removed %s - %s from Spotify Saved Albums", albumArtist(&album), album.Title)
	return nil
}

// removeSavedAlbums removes albums from Saved Albums, 50 at a time.
func (s *Service) removeSavedAlbums(ctx context.Context, ids []string) error {
	for len(ids) > 0 {
		n := min(len(ids), 50)
		if err := s.spot.RemoveAlbums(ctx, ids[:n]...); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}

// SpotifyAlbumResult counts what one Saved Albums sync did.
type SpotifyAlbumResult struct {
	Saved, Matched, NotFound, Loved, Unloved int
	// Koito loves added to Saved Albums.
	Added int
	// Saved Albums removed because their album was unloved in Koito after
	// they were saved.
	Removed int
}

// SyncSpotifyAlbums loves every Saved Album that matches an album played in
// Koito, dated when it was saved, and unloves Spotify-sourced album loves
// whose album is no longer saved. A Saved Album that is an edition of a loved
// album belongs to that love, so a love stays on the edition it was made on;
// otherwise it goes to the exact title, then the most-played edition. Saved
// Albums never played in Koito are skipped (Koito doesn't create albums from
// them) and retried next time. A Saved Album whose album was unloved in Koito
// after it was saved isn't loved again; it's removed from Saved Albums
// instead. Then it saves on Spotify any album love made in Koito that isn't
// there yet (each is tried once per run of Koito).
func (s *Service) SyncSpotifyAlbums(ctx context.Context) (*SpotifyAlbumResult, error) {
	if s.spot == nil {
		return nil, nil
	}
	l := logger.FromContext(ctx)
	s.spotMu.Lock()
	defer s.spotMu.Unlock()
	saved, err := s.spot.SavedAlbums(ctx)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotifyAlbums: %w", err)
	}
	res := &SpotifyAlbumResult{Saved: len(saved)}
	albums, err := s.store.GetAlbumsForSync(ctx, SyncUserID)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotifyAlbums: %w", err)
	}
	unloved, err := s.store.GetUnlovedAlbums(ctx, SyncUserID)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotifyAlbums: %w", err)
	}
	byKey := map[string][]db.AlbumForSync{}
	for _, a := range albums {
		k := editionlessKey(a.Title)
		byKey[k] = append(byKey[k], a)
	}

	matched := map[int32]bool{}
	stale := map[int32][]string{} // unloved in Koito after saving: album -> Saved Albums
	for _, sa := range saved {
		candidates := byKey[editionlessKey(sa.Title)]
		isLoved := false
		for _, a := range candidates {
			if a.Loved && albumMatches(a, sa.Title, sa.Artists) {
				matched[a.AlbumID] = true
				isLoved = true
			}
		}
		if isLoved {
			res.Matched++
			continue
		}
		best := matchAlbum(sa.Album, candidates)
		if best == nil {
			l.Debug().Msgf("Loves: No album in Koito for Spotify Saved Album %s - %s", sa.Artists[0], sa.Title)
			res.NotFound++
			continue
		}
		res.Matched++
		if at, ok := unloved[best.AlbumID]; ok && !sa.AddedAt.After(at) {
			if sa.ID != "" {
				stale[best.AlbumID] = append(stale[best.AlbumID], sa.ID)
			}
			continue
		}
		if matched[best.AlbumID] {
			continue
		}
		// Read the tombstones again: the album may have been unloved since
		// they were read, and the unlove must stick.
		if now, err := s.store.GetUnlovedAlbums(ctx, SyncUserID); err != nil {
			return nil, fmt.Errorf("SyncSpotifyAlbums: %w", err)
		} else if at, ok := now[best.AlbumID]; ok && !sa.AddedAt.After(at) {
			unloved[best.AlbumID] = at
			if sa.ID != "" {
				stale[best.AlbumID] = append(stale[best.AlbumID], sa.ID)
			}
			continue
		}
		matched[best.AlbumID] = true
		if err := s.store.LoveAlbum(ctx, SyncUserID, best.AlbumID, sa.AddedAt, SourceSpotify); err != nil {
			return nil, fmt.Errorf("SyncSpotifyAlbums: %w", err)
		}
		res.Loved++
		l.Info().Msgf("Loves: Loved album %s - %s (a Spotify Saved Album)", albumArtist(best), best.Title)
	}

	// Saved Albums whose album was unloved in Koito after they were saved
	// (removing them at the time failed or was skipped), unless the album is
	// loved again from a newer Saved Album.
	if !s.spotReadOnly.Load() {
		var ids []string
		for albumID, savedIDs := range stale {
			if !matched[albumID] {
				ids = append(ids, savedIDs...)
			}
		}
		slices.Sort(ids)
		ids = slices.Compact(ids)
		if len(ids) > 0 {
			if err := s.removeSavedAlbums(ctx, ids); err != nil {
				if !s.noteNoModifyScope(ctx, err) {
					l.Warn().Err(err).Msg("Loves: Could not remove albums unloved in Koito from Spotify Saved Albums")
				}
			} else {
				res.Removed = len(ids)
				l.Info().Msgf("Loves: Removed %d albums unloved in Koito from Spotify Saved Albums", len(ids))
			}
		}
	}

	// Albums removed from Saved Albums. An empty list most likely means
	// something went wrong, so don't treat it as "everything was removed".
	if len(saved) > 0 {
		for _, a := range albums {
			if !a.Loved || a.Source != SourceSpotify || matched[a.AlbumID] {
				continue
			}
			if err := s.store.UnloveAlbum(ctx, SyncUserID, a.AlbumID); err != nil {
				return nil, fmt.Errorf("SyncSpotifyAlbums: %w", err)
			}
			res.Unloved++
			l.Info().Msgf("Loves: Unloved album %s - %s (no longer a Spotify Saved Album)", albumArtist(&a), a.Title)
		}
	}

	// Koito loves not in Saved Albums yet.
	if len(saved) > 0 && !s.spotReadOnly.Load() {
		for _, a := range albums {
			if !a.Loved || a.Source != SourceWeb || matched[a.AlbumID] || s.spotAlbumTried[a.AlbumID] || s.spotReadOnly.Load() {
				continue
			}
			// Read it again: it may have been unloved since the list was read.
			album, err := s.store.GetAlbumForSync(ctx, SyncUserID, a.AlbumID)
			if err != nil {
				return nil, fmt.Errorf("SyncSpotifyAlbums: %w", err)
			}
			if !album.Loved || album.Source != SourceWeb {
				continue
			}
			err = s.pushSpotifyAlbumLove(ctx, *album, saved)
			if err == nil {
				res.Added++
			}
			if err == nil || errors.Is(err, errNotOnSpotify) {
				s.spotAlbumTried[a.AlbumID] = true
			}
			s.logSpotifyAlbumErr(ctx, err, album, true)
		}
	}

	l.Info().Msgf("Loves: Spotify album sync: %d Saved Albums, %d found in Koito, %d not played yet, %d newly loved, %d unloved, %d Koito loves added, %d removed",
		res.Saved, res.Matched, res.NotFound, res.Loved, res.Unloved, res.Added, res.Removed)
	return res, nil
}
