package trackmatch

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTitlesMatch(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"Old Man", "Old Man", true},
		{"Old Man", "old man", true},
		{"Old Man", "Old Man - 2009 Remaster", true},
		{"Old Man (Remastered)", "Old Man", true},
		{"Kiss Me", "Kiss Me [feat. Someone]", true},
		{"Café", "Cafe", true},
		{"Rock & Roll", "Rock and Roll", true},
		{"Don't Stop", "Dont Stop", false}, // apostrophe splits the word
		{"Old Man", "Old Man Blues", false},
		{"Song - Part 1", "Song - Part 2", false},
		{"Song (Live)", "Song (Demo)", false},
		{"", "Old Man", false},
		{"Apache - Remastered", "Apache (2004 Remaster)", true},
		{"Chug-A-Lug - Mono/Remastered 2001", "Chug-A-Lug (Mono)", true},
		{"Scarecrow (2011)", "Scarecrow", true},
		{"Maria Elena - Remastered", "Maria Elena (Stereo; 1999 Remaster)", true},
		{"Song (Live) - Remastered", "Song (Live)", true},
		{"Song (Live) - Remastered", "Song (Demo)", false},
		{"Bizarre Love Triangle - Shep Pettibone 12\" Remix", "Bizarre Love Triangle - Extended Mix", false},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, TitlesMatch(c.a, c.b), "%q vs %q", c.a, c.b)
	}
}

func TestArtistMatches(t *testing.T) {
	assert.True(t, ArtistMatches([]string{"Neil Young"}, "Neil Young"))
	assert.True(t, ArtistMatches([]string{"Beatles"}, "The Beatles"))
	assert.True(t, ArtistMatches([]string{"Simon & Garfunkel"}, "Simon and Garfunkel"))
	assert.True(t, ArtistMatches([]string{"Wilco", "Billy Bragg"}, "Billy Bragg"))
	assert.False(t, ArtistMatches([]string{"Neil Young"}, "Neil Young & Crazy Horse"))
	assert.False(t, ArtistMatches(nil, "Neil Young"))
	assert.True(t, ArtistMatches(ExpandArtists([]string{"Albert King with Stevie Ray Vaughan"}), "Albert King"))
	assert.True(t, ArtistMatches(ExpandArtists([]string{"Dean Wareham, Cheval Sombre"}), "Cheval Sombre"))
	assert.Equal(t, []string{"Booker T. & the MG's"}, ExpandArtists([]string{"Booker T. & the MG's"}))
}

// Pairs of spellings found as separate artists in a real library.
var sameArtistSpellings = [][2]string{
	{"Belle and Sebastian", "Belle & Sebastian"},
	{"The Allman Brothers Band", "Allman Brothers Band"},
	{"Revolutionary Army of the Infant Jesus", "The Revolutionary Army of the Infant Jesus"},
	{"Sharon Jones and the Dap-Kings", "Sharon Jones & The Dap-Kings"},
	{"Lollipops", "The Lollipops"},
	{"Derek and the Dominos", "Derek & The Dominos"},
	{"Booker T. & the MG's", "Booker T. & The MG's"},
	{"Booker T. & the MG's", "Booker T. and the M.G.s"},
	{"Pretenders", "The Pretenders"},
	{"Rubén González", "Ruben Gonzalez"},
	{"Mario Bauzá", "MARIO BAUZÁ"},
	{"Cisse Häkkinen", "Cisse Hakkinen"},
	{`Alexander "Skip" Spence`, "Alexander 'Skip' Spence"},
	{"Courtney Barnett & Kurt Vile", "courtney barnett and kurt vile"},
	{"Lloyd Cole and The Commotions", "Lloyd Cole and the Commotions"},
	{"Lukas Nelson & Promise of the Real", "Lukas Nelson And Promise Of The Real"},
	{"St. Paul & The Broken Bones", "St Paul and the Broken Bones"},
	{"The War on Drugs", "The War On Drugs"},
	{"This is Lorelei", "This Is Lorelei"},
}

func TestArtistKey(t *testing.T) {
	for _, p := range sameArtistSpellings {
		assert.NotEmpty(t, ArtistKey(p[0]), p[0])
		assert.Equal(t, ArtistKey(p[0]), ArtistKey(p[1]), "%q vs %q", p[0], p[1])
	}
	different := [][2]string{
		{"Neil Young", "Neil Young & Crazy Horse"},
		{"Wilco", "Wilco Johnson"},
		{"The Band", "The Bands"},
		{"Courtney Barnett", "Courtney Barnett & Kurt Vile"},
	}
	for _, p := range different {
		assert.NotEqual(t, ArtistKey(p[0]), ArtistKey(p[1]), "%q vs %q", p[0], p[1])
	}
	assert.Empty(t, ArtistKey("!!!"))
	assert.Equal(t, "thethe", ArtistKey("The The"))
	assert.Equal(t, "the", ArtistKey("The"))
	assert.NotEqual(t, ArtistKey("The"), ArtistKey("The The"))
}
