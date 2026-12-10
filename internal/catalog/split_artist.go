package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/models"
	"github.com/gabehf/koito/internal/trackmatch"
)

// ErrInvalidSplit is returned by SplitArtist for names it can't split into.
var ErrInvalidSplit = errors.New("invalid split")

// SplitArtist gives artist id's tracks and albums to the named artists and
// deletes it (koito-spin), for a collaboration credit stored as one artist.
// Each name goes to an existing artist when one matches (exactly or by
// spelling) and is created otherwise. The first name becomes the primary
// artist where id was. Returns the artists split into.
func SplitArtist(ctx context.Context, d db.ArtistStore, id int32, names []string) ([]*models.Artist, error) {
	var clean []string
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			clean = append(clean, n)
		}
	}
	if len(clean) < 2 {
		return nil, fmt.Errorf("SplitArtist: %w: need at least two names", ErrInvalidSplit)
	}
	from, err := d.GetArtist(ctx, db.GetArtistOpts{ID: id})
	if err != nil {
		return nil, fmt.Errorf("SplitArtist: %w", err)
	}
	// Check every name before creating any artist.
	keys := map[string]bool{}
	for _, n := range clean {
		k := trackmatch.ArtistKey(n)
		if k == "" {
			k = n
		}
		if keys[k] {
			return nil, fmt.Errorf("SplitArtist: %w: '%s' is named twice", ErrInvalidSplit, n)
		}
		keys[k] = true
		a, err := d.GetArtist(ctx, db.GetArtistOpts{Name: n, MatchSpelling: true})
		if err == nil && a.ID == from.ID {
			return nil, fmt.Errorf("SplitArtist: %w: '%s' is the artist being split", ErrInvalidSplit, n)
		}
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, fmt.Errorf("SplitArtist: %w", err)
		}
	}
	to, err := matchArtistsByNames(ctx, clean, nil, d, AssociateArtistsOpts{})
	if err != nil {
		return nil, fmt.Errorf("SplitArtist: %w", err)
	}
	if len(to) < 2 {
		return nil, fmt.Errorf("SplitArtist: %w: the names are one artist", ErrInvalidSplit)
	}
	ids := make([]int32, len(to))
	for i, a := range to {
		ids[i] = a.ID
	}
	if err := d.SplitArtist(ctx, from.ID, ids); err != nil {
		return nil, fmt.Errorf("SplitArtist: %w", err)
	}
	return to, nil
}
