// Package loves loves and unloves tracks and albums and keeps loves in step
// with ListenBrainz (track loves, Koito → ListenBrainz) and Spotify's Liked
// Songs and Saved Albums (both ways), when those are configured.
package loves

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/lbzfeedback"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/spotify"
	"github.com/gabehf/koito/internal/trackmatch"
	"github.com/google/uuid"
)

// SyncUserID is the Koito user whose loves are synced: the first user, the
// admin Koito creates at its first start. The ListenBrainz token and the
// Spotify refresh token are that user's; other users' loves stay in Koito.
const SyncUserID int32 = 1

// Sources of a love.
const (
	SourceWeb     = "web"
	SourceLastFM  = "lastfm"
	SourceSpotify = "spotify"
)

// ListenBrainz is what the service needs from a ListenBrainz client.
type ListenBrainz interface {
	Loves(ctx context.Context) ([]lbzfeedback.Love, error)
	LookupRecording(ctx context.Context, artist, title string) (string, error)
	SetLoved(ctx context.Context, mbid, msid string, loved bool) error
}

// SpotifyLibrary is what the service needs from a Spotify client: Liked
// Songs for track loves and Saved Albums for album loves.
type SpotifyLibrary interface {
	SavedTracks(ctx context.Context) ([]spotify.SavedTrack, error)
	SearchTracks(ctx context.Context, artist, title string) ([]spotify.Track, error)
	SaveTracks(ctx context.Context, ids ...string) error
	RemoveTracks(ctx context.Context, ids ...string) error
	SavedAlbums(ctx context.Context) ([]spotify.SavedAlbum, error)
	SearchAlbums(ctx context.Context, artist, title string) ([]spotify.Album, error)
	SaveAlbums(ctx context.Context, ids ...string) error
	RemoveAlbums(ctx context.Context, ids ...string) error
}

type Service struct {
	store db.DB
	lbz   ListenBrainz   // nil: don't sync to ListenBrainz
	spot  SpotifyLibrary // nil: don't sync with Spotify

	// One ListenBrainz sync or push at a time, so two pushes can't race on
	// the same recording.
	mu sync.Mutex
	// One Spotify sync or push at a time, tracks and albums alike, so a sync
	// can't bring back a song or album an unlove is about to remove. Guards
	// spotTried and spotAlbumTried.
	spotMu sync.Mutex
	// Koito track loves already added to Liked Songs, or not found on
	// Spotify, in this run of Koito; the sync doesn't try them again.
	spotTried map[int32]bool
	// The same for album loves and Saved Albums.
	spotAlbumTried map[int32]bool
	// Set when Spotify refuses a change to the library (no
	// user-library-modify scope); writes stop until Koito restarts.
	spotReadOnly atomic.Bool
	// Background pushes in flight.
	pushes sync.WaitGroup
}

func NewService(store db.DB, lbz ListenBrainz, spot SpotifyLibrary) *Service {
	return &Service{store: store, lbz: lbz, spot: spot, spotTried: map[int32]bool{}, spotAlbumTried: map[int32]bool{}}
}

// Love loves a track from the web UI or API and, for the sync user
// (SyncUserID), in the background on ListenBrainz and in Spotify's Liked
// Songs.
func (s *Service) Love(ctx context.Context, userID, trackID int32) error {
	if err := s.store.LoveTrack(ctx, userID, trackID, time.Now(), SourceWeb); err != nil {
		return err
	}
	if userID == SyncUserID {
		s.push(ctx, trackID)
	}
	return nil
}

// Unlove removes a love and, for the sync user, in the background the love
// on ListenBrainz and the song from Spotify's Liked Songs, wherever the love
// came from. The
// unlove is remembered, so the Spotify sync doesn't love the track again from
// a Liked Song added before it (if removing that song failed, the sync
// retries).
func (s *Service) Unlove(ctx context.Context, userID, trackID int32) error {
	if err := s.store.UnloveTrack(ctx, userID, trackID); err != nil {
		return err
	}
	if err := s.store.MarkUnloved(ctx, userID, trackID, time.Now()); err != nil {
		return err
	}
	if userID == SyncUserID {
		s.push(ctx, trackID)
	}
	return nil
}

// push sends a track's love or unlove to ListenBrainz and Spotify in the
// background. Each push sends the track's state when it runs, not when it was
// started, so quickly loving and unloving can't leave the other services in
// the wrong state, whichever push runs first.
func (s *Service) push(ctx context.Context, trackID int32) {
	if s.lbz != nil {
		s.pushes.Go(func() { s.pushInBackground(ctx, trackID) })
	}
	if s.spot != nil && !s.spotReadOnly.Load() {
		s.pushes.Go(func() { s.pushSpotifyInBackground(ctx, trackID) })
	}
}

// Wait waits for the background pushes started so far.
func (s *Service) Wait() {
	s.pushes.Wait()
}

func (s *Service) pushInBackground(reqCtx context.Context, trackID int32) {
	l := logger.FromContext(reqCtx)
	ctx, cancel := context.WithTimeout(logger.NewContext(l), 2*time.Minute)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	track, err := s.store.GetTrackForSync(ctx, SyncUserID, trackID)
	if err != nil {
		l.Err(err).Msgf("Loves: Could not read track %d to update ListenBrainz", trackID)
		return
	}
	lbLoves, err := s.lbz.Loves(ctx)
	if err != nil {
		l.Err(err).Msg("Loves: Could not read loves from ListenBrainz; the hourly sync will retry loves")
		return
	}
	if track.Loved {
		err = s.pushLove(ctx, *track, lbLoves)
	} else {
		err = s.pushUnlove(ctx, *track, lbLoves)
	}
	if err != nil {
		l.Err(err).Msgf("Loves: Could not update ListenBrainz for %s - %s", firstArtist(track), track.Title)
	}
}

// SyncListenBrainz loves on ListenBrainz every love made in Koito or from
// Spotify that isn't there yet. Loves imported from Last.fm (and older ones
// with no source) are left alone: ListenBrainz gets those from Last.fm itself,
// often under another credit ("The Pink Room" by David Lynch rather than
// Angelo Badalamenti), so sending them would make duplicates. It never removes
// loves from ListenBrainz: only an unlove in Koito or on Spotify does.
func (s *Service) SyncListenBrainz(ctx context.Context) error {
	if s.lbz == nil {
		return nil
	}
	l := logger.FromContext(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	koito, err := s.store.GetLovedTracksForSync(ctx, SyncUserID)
	if err != nil {
		return fmt.Errorf("SyncListenBrainz: %w", err)
	}
	lbLoves, err := s.lbz.Loves(ctx)
	if err != nil {
		return fmt.Errorf("SyncListenBrainz: %w", err)
	}
	sent, failed, toSync := 0, 0, 0
	for _, track := range koito {
		if track.Source != SourceWeb && track.Source != SourceSpotify {
			continue
		}
		toSync++
		if findLove(track, "", lbLoves) >= 0 {
			continue
		}
		if err := s.pushLove(ctx, track, lbLoves); err != nil {
			l.Warn().Err(err).Msgf("Loves: Could not love %s - %s on ListenBrainz", firstArtist(&track), track.Title)
			failed++
			continue
		}
		sent++
	}
	l.Info().Msgf("Loves: ListenBrainz sync: %d loves in Koito (%d made in Koito or from Spotify), %d on ListenBrainz, %d sent, %d could not be sent",
		len(koito), toSync, len(lbLoves), sent, failed)
	return nil
}

// pushLove loves a track on ListenBrainz unless it's already loved there.
// Callers hold s.mu.
func (s *Service) pushLove(ctx context.Context, track db.LovedTrackForSync, lbLoves []lbzfeedback.Love) error {
	if findLove(track, "", lbLoves) >= 0 {
		return nil
	}
	mbid, err := s.recordingMBID(ctx, track)
	if err != nil {
		return err
	}
	if mbid == "" {
		return errors.New("no MusicBrainz recording found, so ListenBrainz can't store the love")
	}
	if findLove(track, mbid, lbLoves) >= 0 {
		return nil
	}
	return s.lbz.SetLoved(ctx, mbid, "", true)
}

// pushUnlove clears the track's love on ListenBrainz, if it has one there.
// Callers hold s.mu.
func (s *Service) pushUnlove(ctx context.Context, track db.LovedTrackForSync, lbLoves []lbzfeedback.Love) error {
	i := findLove(track, "", lbLoves)
	if i < 0 {
		mbid, err := s.recordingMBID(ctx, track)
		if err != nil {
			return err
		}
		if i = findLove(track, mbid, lbLoves); i < 0 {
			return nil
		}
	}
	return s.lbz.SetLoved(ctx, lbLoves[i].MBID(), lbLoves[i].RecordingMSID, false)
}

// recordingMBID asks ListenBrainz which recording the track is, falling back
// to the track's own MBID (which, from Last.fm, is sometimes a release track
// ID rather than a recording).
func (s *Service) recordingMBID(ctx context.Context, track db.LovedTrackForSync) (string, error) {
	for _, artist := range track.Artists {
		mbid, err := s.lbz.LookupRecording(ctx, artist, track.Title)
		if err != nil {
			return "", err
		}
		if mbid != "" {
			return mbid, nil
		}
	}
	if track.MbzID != nil && *track.MbzID != uuid.Nil {
		return track.MbzID.String(), nil
	}
	return "", nil
}

// findLove returns the index of the ListenBrainz love for track, matching by
// recording MBID (the track's own, or mbid if given) or by artist and title.
func findLove(track db.LovedTrackForSync, mbid string, lbLoves []lbzfeedback.Love) int {
	mbids := map[string]bool{}
	if mbid != "" {
		mbids[strings.ToLower(mbid)] = true
	}
	if track.MbzID != nil && *track.MbzID != uuid.Nil {
		mbids[track.MbzID.String()] = true
	}
	title := normTitle(track.Title)
	for i, love := range lbLoves {
		if m := strings.ToLower(love.MBID()); m != "" && mbids[m] {
			return i
		}
		md := love.TrackMetadata
		if md == nil || normTitle(md.TrackName) != title {
			continue
		}
		if artistMatches(track.Artists, md.ArtistName) {
			return i
		}
	}
	return -1
}

// normTitle normalizes a title, ignoring remaster and year notes.
func normTitle(s string) string {
	return trackmatch.Normalize(trackmatch.StripReissueNotes(s))
}

// artistMatches compares a ListenBrainz artist credit ("A & B", "A feat. B")
// with a Koito track's artists.
func artistMatches(artists []string, credit string) bool {
	if trackmatch.ArtistMatches(artists, credit) {
		return true
	}
	for _, part := range trackmatch.ExpandArtists([]string{credit})[1:] {
		if trackmatch.ArtistMatches(artists, part) {
			return true
		}
	}
	// Koito splits collaborations into their artists; ListenBrainz keeps the
	// credit whole ("Kenny Barron & Dave Holland"). One of the artists must be
	// a whole part of the credit, so "Prince" doesn't match "Prince Buster".
	c := trackmatch.Normalize(credit)
	for _, a := range artists {
		n := trackmatch.Normalize(a)
		if n == "" {
			continue
		}
		if strings.HasPrefix(c, n+" and ") || strings.HasSuffix(c, " and "+n) || strings.Contains(c, " and "+n+" and ") {
			return true
		}
	}
	return false
}

func firstArtist(t *db.LovedTrackForSync) string {
	if len(t.Artists) == 0 {
		return ""
	}
	return t.Artists[0]
}

func (s *Service) pushSpotifyInBackground(reqCtx context.Context, trackID int32) {
	l := logger.FromContext(reqCtx)
	ctx, cancel := context.WithTimeout(logger.NewContext(l), 5*time.Minute)
	defer cancel()
	s.spotMu.Lock()
	defer s.spotMu.Unlock()
	if s.spotReadOnly.Load() {
		return
	}
	track, err := s.store.GetTrackForSync(ctx, SyncUserID, trackID)
	if err != nil {
		l.Err(err).Msgf("Loves: Could not read track %d to update Spotify", trackID)
		return
	}
	if track.Loved {
		err = s.pushSpotifyLove(ctx, *track)
		// A love that failed for another reason is retried by the sync.
		if err == nil || errors.Is(err, errNotOnSpotify) {
			s.spotTried[trackID] = true
		}
	} else {
		err = s.pushSpotifyUnlove(ctx, *track)
	}
	s.logSpotifyErr(ctx, err, track, track.Loved)
}

func (s *Service) logSpotifyErr(ctx context.Context, err error, track *db.LovedTrackForSync, loved bool) {
	if err == nil || s.noteNoModifyScope(ctx, err) {
		return
	}
	verb := "add"
	if !loved {
		verb = "remove"
	}
	logger.FromContext(ctx).Warn().Err(err).Msgf("Loves: Could not %s %s - %s in Spotify Liked Songs", verb, firstArtist(track), track.Title)
}

// noteNoModifyScope reports whether err is Spotify refusing a library change
// for want of the user-library-modify scope and, the first time, turns
// Spotify writes off (tracks and albums) and says so. Only that error does:
// a refused search, for one, leaves writes on.
func (s *Service) noteNoModifyScope(ctx context.Context, err error) bool {
	if !errors.Is(err, spotify.ErrNoModifyScope) {
		return false
	}
	if !s.spotReadOnly.Swap(true) {
		logger.FromContext(ctx).Warn().Err(err).Msg("Loves: Spotify refused to change the library, probably because the refresh token wasn't granted user-library-modify. " +
			"Koito will only read Liked Songs and Saved Albums until it restarts with a token that has that scope.")
	}
	return true
}

// errNotOnSpotify means no Spotify track matched a Koito track.
var errNotOnSpotify = errors.New("not found on Spotify")

// pushSpotifyLove adds the track to Liked Songs. The sync matches that Liked
// Song back to this love (same title and artist rule, loved tracks first), so
// the love is marked as from Spotify and unliking it on Spotify unloves it
// here too. Callers hold s.spotMu.
func (s *Service) pushSpotifyLove(ctx context.Context, track db.LovedTrackForSync) error {
	found, err := s.findOnSpotify(ctx, track)
	if err != nil {
		return err
	}
	if err := s.spot.SaveTracks(ctx, found.ID); err != nil {
		return err
	}
	logger.FromContext(ctx).Info().Msgf("Loves: Added %s - %s to Spotify Liked Songs", firstArtist(&track), track.Title)
	return s.store.SetLoveSource(ctx, SyncUserID, track.TrackID, SourceSpotify)
}

// matchesLoved reports whether a Liked Song is the song of a loved track, by
// the rule used to add and remove Liked Songs: the same title (ignoring
// remaster notes) and one of the track's artists.
func matchesLoved(t db.LovedTrackForSync, st spotify.SavedTrack) bool {
	return normTitle(t.Title) == normTitle(st.Title) && spotifyArtistsMatch(t.Artists, st.Artists)
}

// findOnSpotify searches Spotify for the track, by each of its artists.
func (s *Service) findOnSpotify(ctx context.Context, track db.LovedTrackForSync) (*spotify.Track, error) {
	title := normTitle(track.Title)
	query := trackmatch.StripReissueNotes(track.Title)
	for _, artist := range track.Artists {
		results, err := s.spot.SearchTracks(ctx, artist, query)
		if err != nil {
			return nil, err
		}
		for i, r := range results {
			if normTitle(r.Title) == title && spotifyArtistsMatch(track.Artists, r.Artists) {
				return &results[i], nil
			}
		}
	}
	return nil, errNotOnSpotify
}

// pushSpotifyUnlove removes every Liked Song with the track's title and one
// of its artists. Callers hold s.spotMu.
func (s *Service) pushSpotifyUnlove(ctx context.Context, track db.LovedTrackForSync) error {
	saved, err := s.spot.SavedTracks(ctx)
	if err != nil {
		return err
	}
	title := normTitle(track.Title)
	var ids []string
	for _, st := range saved {
		if st.ID != "" && normTitle(st.Title) == title && spotifyArtistsMatch(track.Artists, st.Artists) {
			ids = append(ids, st.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := s.removeLiked(ctx, ids); err != nil {
		return err
	}
	logger.FromContext(ctx).Info().Msgf("Loves: Removed %s - %s from Spotify Liked Songs", firstArtist(&track), track.Title)
	return nil
}

// removeLiked removes songs from Liked Songs, 50 at a time.
func (s *Service) removeLiked(ctx context.Context, ids []string) error {
	for len(ids) > 0 {
		n := min(len(ids), 50)
		if err := s.spot.RemoveTracks(ctx, ids[:n]...); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}

func spotifyArtistsMatch(koito, spot []string) bool {
	for _, a := range spot {
		if trackmatch.ArtistMatches(koito, a) {
			return true
		}
	}
	return false
}

// SpotifyResult counts what one Spotify sync did.
type SpotifyResult struct {
	Liked, Matched, Loved, Unloved, NotFound int
	// Koito loves added to Liked Songs.
	Added int
	// Liked Songs removed because their track was unloved in Koito after
	// they were liked.
	Removed int
}

// SyncSpotify loves every Liked Song that matches a track in Koito, dated
// when it was liked, and unloves Spotify-sourced loves whose song is no
// longer liked. Loves from elsewhere are never removed. A Liked Song that
// matches a loved track belongs to that love, so a love doesn't spread to
// other versions of the song. Liked Songs that match no track (never played)
// are skipped and retried on the next sync. A Liked Song whose track was
// unloved in Koito after it was liked isn't loved again; it's removed from
// Liked Songs instead. Then it adds to Liked Songs any love made in Koito that
// isn't there yet (each is tried once per run of Koito).
func (s *Service) SyncSpotify(ctx context.Context) (*SpotifyResult, error) {
	if s.spot == nil {
		return nil, nil
	}
	l := logger.FromContext(ctx)
	s.spotMu.Lock()
	defer s.spotMu.Unlock()
	saved, err := s.spot.SavedTracks(ctx)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotify: %w", err)
	}
	res := &SpotifyResult{Liked: len(saved)}
	alreadyLoved := map[int32]bool{}
	loved, err := s.store.GetLovedTracksForSync(ctx, SyncUserID)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotify: %w", err)
	}
	unloved, err := s.store.GetUnlovedTracks(ctx, SyncUserID)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotify: %w", err)
	}
	lovedByTitle := map[string][]db.LovedTrackForSync{}
	for _, t := range loved {
		alreadyLoved[t.TrackID] = true
		lovedByTitle[normTitle(t.Title)] = append(lovedByTitle[normTitle(t.Title)], t)
	}
	matched := map[int32]bool{}
	var newLoves []int32
	stale := map[int32][]string{} // unloved in Koito after liking: track -> Liked Songs
	for _, st := range saved {
		isLoved := false
		for _, t := range lovedByTitle[normTitle(st.Title)] {
			if matchesLoved(t, st) {
				matched[t.TrackID] = true
				isLoved = true
			}
		}
		if isLoved {
			res.Matched++
			continue
		}
		trackID, err := s.matchSaved(ctx, st)
		if errors.Is(err, db.ErrNotFound) {
			l.Debug().Msgf("Loves: No track in Koito for Spotify Liked Song %s - %s", st.Artists[0], st.Title)
			res.NotFound++
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("SyncSpotify: %w", err)
		}
		res.Matched++
		if alreadyLoved[trackID] {
			matched[trackID] = true
			continue
		}
		if at, ok := unloved[trackID]; ok && !st.AddedAt.After(at) {
			if st.ID != "" {
				stale[trackID] = append(stale[trackID], st.ID)
			}
			continue
		}
		if matched[trackID] {
			continue
		}
		matched[trackID] = true
		if err := s.store.LoveTrack(ctx, SyncUserID, trackID, st.AddedAt, SourceSpotify); err != nil {
			return nil, fmt.Errorf("SyncSpotify: %w", err)
		}
		newLoves = append(newLoves, trackID)
		res.Loved++
	}

	// Liked Songs whose track was unloved in Koito after they were liked
	// (removing them at the time failed or was skipped), unless the track is
	// loved again from a newer Liked Song.
	if !s.spotReadOnly.Load() {
		var ids []string
		for trackID, songIDs := range stale {
			if !matched[trackID] {
				ids = append(ids, songIDs...)
			}
		}
		slices.Sort(ids)
		if len(ids) > 0 {
			if err := s.removeLiked(ctx, ids); err != nil {
				if !s.noteNoModifyScope(ctx, err) {
					l.Warn().Err(err).Msg("Loves: Could not remove songs unloved in Koito from Spotify Liked Songs")
				}
			} else {
				res.Removed = len(ids)
				l.Info().Msgf("Loves: Removed %d songs unloved in Koito from Spotify Liked Songs", len(ids))
			}
		}
	}

	// Unlikes. An empty list most likely means something went wrong, so
	// don't treat it as "everything was unliked".
	if len(saved) > 0 {
		fromSpotify, err := s.store.GetLovedTrackIDsBySource(ctx, SyncUserID, SourceSpotify)
		if err != nil {
			return nil, fmt.Errorf("SyncSpotify: %w", err)
		}
		for _, id := range fromSpotify {
			if matched[id] {
				continue
			}
			track, err := s.store.GetTrackForSync(ctx, SyncUserID, id)
			if err != nil {
				return nil, fmt.Errorf("SyncSpotify: %w", err)
			}
			if err := s.store.UnloveTrack(ctx, SyncUserID, id); err != nil {
				return nil, fmt.Errorf("SyncSpotify: %w", err)
			}
			res.Unloved++
			l.Info().Msgf("Loves: Unloved %s - %s (no longer a Spotify Liked Song)", firstArtist(track), track.Title)
			if s.lbz != nil {
				s.mu.Lock()
				lbLoves, err := s.lbz.Loves(ctx)
				if err == nil {
					err = s.pushUnlove(ctx, *track, lbLoves)
				}
				s.mu.Unlock()
				if err != nil {
					l.Warn().Err(err).Msgf("Loves: Could not unlove %s - %s on ListenBrainz", firstArtist(track), track.Title)
				}
			}
		}
	}

	// Koito loves not in Liked Songs yet.
	if len(saved) > 0 && !s.spotReadOnly.Load() {
		fromWeb, err := s.store.GetLovedTrackIDsBySource(ctx, SyncUserID, SourceWeb)
		if err != nil {
			return nil, fmt.Errorf("SyncSpotify: %w", err)
		}
		for _, id := range fromWeb {
			if matched[id] || s.spotTried[id] || s.spotReadOnly.Load() {
				continue
			}
			track, err := s.store.GetTrackForSync(ctx, SyncUserID, id)
			if err != nil {
				return nil, fmt.Errorf("SyncSpotify: %w", err)
			}
			err = s.pushSpotifyLove(ctx, *track)
			if err == nil {
				res.Added++
			}
			if err == nil || errors.Is(err, errNotOnSpotify) {
				s.spotTried[id] = true
			}
			s.logSpotifyErr(ctx, err, track, true)
		}
	}

	l.Info().Msgf("Loves: Spotify sync: %d Liked Songs, %d found in Koito, %d not played yet, %d newly loved, %d unloved, %d Koito loves added to Liked Songs, %d removed",
		res.Liked, res.Matched, res.NotFound, res.Loved, res.Unloved, res.Added, res.Removed)
	if len(newLoves) > 0 {
		if err := s.SyncListenBrainz(ctx); err != nil {
			l.Err(err).Msg("Loves: ListenBrainz sync after Spotify sync failed")
		}
	}
	return res, nil
}

// matchSaved finds the Koito track for a Liked Song, trying each credited
// artist (Koito may file a collaboration under any of them).
func (s *Service) matchSaved(ctx context.Context, st spotify.SavedTrack) (int32, error) {
	for _, artist := range st.Artists {
		id, err := s.store.MatchTrackForLove(ctx, artist, st.Title, uuid.Nil)
		if err == nil || !errors.Is(err, db.ErrNotFound) {
			return id, err
		}
	}
	return 0, db.ErrNotFound
}

// Run syncs Spotify Liked Songs and Saved Albums (every spotifyEvery) and
// ListenBrainz (every lbzEvery) until ctx is done, starting with both right
// away.
func (s *Service) Run(ctx context.Context, spotifyEvery, lbzEvery time.Duration) {
	l := logger.FromContext(ctx)
	run := func(name string, f func(context.Context) error) {
		if err := f(ctx); err != nil && ctx.Err() == nil {
			l.Err(err).Msgf("Loves: %s sync failed; retrying later", name)
		}
	}
	syncSpotify := func(ctx context.Context) error {
		_, err := s.SyncSpotify(ctx)
		_, albumErr := s.SyncSpotifyAlbums(ctx)
		return errors.Join(err, albumErr)
	}
	if s.spot != nil {
		run("Spotify", syncSpotify)
	}
	if s.lbz != nil {
		run("ListenBrainz", s.SyncListenBrainz)
	}
	spotTick := time.NewTicker(spotifyEvery)
	lbzTick := time.NewTicker(lbzEvery)
	defer spotTick.Stop()
	defer lbzTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-spotTick.C:
			if s.spot != nil {
				run("Spotify", syncSpotify)
			}
		case <-lbzTick.C:
			if s.lbz != nil {
				run("ListenBrainz", s.SyncListenBrainz)
			}
		}
	}
}
