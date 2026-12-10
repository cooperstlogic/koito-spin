package db

import (
	"github.com/gabehf/koito/internal/trackmatch"
	"github.com/google/uuid"
)

// koito-spin: keys of artist_credit_splits, the collaboration credits and the
// artists they go to.

// CreditByMbid is the credit key of an artist with this MusicBrainz ID that
// was split into its artists.
func CreditByMbid(id uuid.UUID) string {
	return "mbid:" + id.String()
}

// CreditByName is the credit key of a credit spelled this way, or "" when
// the name has no spelling key (no letters or digits).
func CreditByName(name string) string {
	if k := trackmatch.ArtistKey(name); k != "" {
		return "name:" + k
	}
	return ""
}
