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

func TestAlbumKey(t *testing.T) {
	// Pairs of album titles found twice under one artist in a real library.
	same := [][2]string{
		{"Power corruption and lies", "Power, Corruption & Lies"},
		{"Songs for Beginners", "Songs For Beginners"},
		{"Deja Vu", "Déjà Vu"},
		{"If You Can Believe Your Eyes & Ears", "If You Can Believe Your Eyes and Ears"},
		{"To Where the Wild Things Are", "To Where The Wild Things Are..."},
		{"Brotherhood (Collector's Edition)", "Brotherhood [Collector's Edition]"},
		{"White Light / White Heat", "White Light/White Heat"},
		{"…And Star Power", "...And Star Power"},
		{"OK Computer", "O.K. Computer"},
		{"Is This It", "Is This It?"},
		{"Nino Rojo", "Niño Rojo"},
		{"Some Things Just Stick In Your Mind (Singles And Demos 1964 To 1967)", "Some Things Just Stick in Your Mind – Singles and Demos 1964 to 1967"},
	}
	for _, p := range same {
		assert.NotEmpty(t, AlbumKey(p[0]), p[0])
		assert.Equal(t, AlbumKey(p[0]), AlbumKey(p[1]), "%q vs %q", p[0], p[1])
	}
	different := [][2]string{
		{"The Beatles", "Beatles"}, // unlike artists, a leading "The" counts
		{"Brotherhood", "Brotherhood (Collector's Edition)"},
		{"Live at Leeds", "Live at Leeds (Deluxe Edition)"},
		{"Volume 1", "Volume 2"},
		// Marks that make another word outside Latin, Greek and Cyrillic.
		{"カード", "ガード"}, // Japanese dakuten
		{"ไม่", "ไม้"}, // Thai tone marks
		{"कुल", "कल"},  // Devanagari vowel sign
	}
	for _, p := range different {
		assert.NotEqual(t, AlbumKey(p[0]), AlbumKey(p[1]), "%q vs %q", p[0], p[1])
	}
	for _, s := range []string{">>", ">>>", ">>>>", "..."} {
		assert.Empty(t, AlbumKey(s), s)
	}
	assert.Equal(t, AlbumKey("Ёлка"), AlbumKey("Елка"), "Cyrillic accents still fold")
	assert.Equal(t, AlbumKey("Αθήνα"), AlbumKey("Αθηνα"), "Greek accents still fold")
}

func TestTrackKey(t *testing.T) {
	// Pairs of track titles found twice on one album in a real library.
	same := [][2]string{
		{"My Sweet Lord - 2014 Remaster", "My Sweet Lord (2014 Remaster)"},
		{"Blackman's Word - aka Black Man's Pride", "Blackman's Word (aka Black Man's Pride)"},
		{"Meepy Morp - Reprise", "Meepy Morp (Reprise)"},
		{"Oxygen / Aux Send", "Oxygen/Auxsend"},
		// Remaster notes fold into the title: a remaster is the same recording.
		{"Ripple - 2001 Remaster", "Ripple"},
		{"Close to Me - 2006 Remaster", "Close To Me - Remastered"},
		{"On Some Faraway Beach - 2004 Digital Remaster", "On Some Faraway Beach"},
		{"Paris 1919 - Remastered 2024", "Paris 1919"},
		{"Bang a Gong (Get It On) - 2003 Remaster", "Bang a Gong (Get It On) - Remastered Version"},
		{"West End Girls - 2018 Remaster", "West End Girls - 2001 Remaster"},
		{"God Only Knows (Remastered 1996)", "God Only Knows"},
	}
	for _, p := range same {
		assert.NotEmpty(t, TrackKey(p[0]), p[0])
		assert.Equal(t, TrackKey(p[0]), TrackKey(p[1]), "%q vs %q", p[0], p[1])
	}
	// Other versions and other songs, several of them on one album in the
	// same library: mono and stereo, a new mix, an earlier take.
	different := [][2]string{
		{"Song", "Song (Live)"},
		{"Song (Live)", "Song (Demo)"},
		{"Song - Part 1", "Song - Part 2"},
		{"Old Man", "Old Man Blues"},
		{"Time of the Season - Mono Version", "Time of the Season"},
		{"Walk, Don't Run - Stereo", "Walk, Don't Run"},
		{"She's Not There - Mono Remastered", "She's Not There"},
		{"Nivram - Stereo; 1999 Remaster", "Nivram"},
		{"What Is Life - 2014 Mix", "What Is Life"},
		{"Night Lights - 1965 Version", "Night Lights"},
		{"Whole Lot Of Bs - 1972 Version", "Whole Lot of BS"},
	}
	for _, p := range different {
		assert.NotEqual(t, TrackKey(p[0]), TrackKey(p[1]), "%q vs %q", p[0], p[1])
	}
	assert.Empty(t, TrackKey(">>"))
	assert.Equal(t, "remastered", TrackKey("Remastered"), "a title that is only a note keeps it")
	assert.Equal(t, "remastered", TrackKey("(Remastered)"))
}
