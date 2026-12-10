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
// Each name is one artist, never split again: an existing artist with exactly
// that name, else one it spells differently, else a new artist. Two names
// that find one artist are refused, as is a name that finds id itself; so two
// existing artists whose names differ only by spelling ("Beat" and "The
// Beat") are told apart by their exact names. Nothing is created until every
// name has been checked. The first name becomes the primary artist where id
// was. Returns the artists split into, in order.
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

	to := make([]*models.Artist, len(clean))
	take := func(i int, a *models.Artist) error {
		if a.ID == from.ID {
			return fmt.Errorf("SplitArtist: %w: '%s' is the artist being split", ErrInvalidSplit, clean[i])
		}
		for j, b := range to {
			if b != nil && b.ID == a.ID {
				return fmt.Errorf("SplitArtist: %w: '%s' and '%s' are one artist", ErrInvalidSplit, clean[j], clean[i])
			}
		}
		to[i] = a
		return nil
	}
	lookup := func(i int, matchSpelling bool) error {
		a, err := d.GetArtist(ctx, db.GetArtistOpts{Name: clean[i], MatchSpelling: matchSpelling})
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("SplitArtist: %w", err)
		}
		return take(i, a)
	}
	// Exact names first, so a spelling match can't take an artist another
	// name names exactly.
	for i := range clean {
		if err := lookup(i, false); err != nil {
			return nil, err
		}
	}
	for i := range clean {
		if to[i] == nil {
			if err := lookup(i, true); err != nil {
				return nil, err
			}
		}
	}
	// New artists: two names with one spelling would be one artist.
	newKeys := map[string]string{}
	for i, n := range clean {
		if to[i] != nil {
			continue
		}
		k := trackmatch.ArtistKey(n)
		if k == "" {
			k = n
		}
		if prev, ok := newKeys[k]; ok {
			return nil, fmt.Errorf("SplitArtist: %w: '%s' and '%s' are one artist", ErrInvalidSplit, prev, n)
		}
		newKeys[k] = n
	}

	for i, n := range clean {
		if to[i] != nil {
			rememberSpelling(ctx, d, to[i], n)
			continue
		}
		a, err := createArtistNamed(ctx, d, n, AssociateArtistsOpts{noCreditSplit: true})
		if err != nil {
			return nil, fmt.Errorf("SplitArtist: %w", err)
		}
		to[i] = a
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
