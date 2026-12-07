// Package trackmatch decides whether a track found on another service is the
// same as one in Koito, by comparing artist names and titles after normalizing.
package trackmatch

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var creditSeparators = regexp.MustCompile(`(?i)\s*,\s*|\s+(?:with|feat\.?|ft\.?|featuring)\s+`)

// ExpandArtists returns the artists followed by the parts of combined credits,
// so "Albert King with Stevie Ray Vaughan" also matches "Albert King". It does
// not split on "&" or "and", which are usually part of one name ("Simon &
// Garfunkel"). The first added part is the lead artist of the first credit.
func ExpandArtists(artists []string) []string {
	out := append([]string{}, artists...)
	for _, a := range artists {
		parts := creditSeparators.Split(a, -1)
		if len(parts) < 2 {
			continue
		}
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// ArtistMatches reports whether candidate is one of the track's artists,
// ignoring a leading "The" ("Beatles" matches "The Beatles").
func ArtistMatches(artists []string, candidate string) bool {
	c := strings.TrimPrefix(Normalize(candidate), "the ")
	if c == "" {
		return false
	}
	for _, a := range artists {
		if strings.TrimPrefix(Normalize(a), "the ") == c {
			return true
		}
	}
	return false
}

// TitlesMatch compares titles after normalizing, ignoring remaster, mono,
// stereo and year notes on either side ("Apache - Remastered" matches
// "Apache (2004 Remaster)"). It then lets one side carry any other version
// note the other lacks ("(Live)", "- Edit", "[feat. X]"). So "Old Man"
// matches "Old Man - Live", but "Song - Part 1" doesn't match "Song - Part 2",
// "Song (Live)" doesn't match "Song (Demo)", and "Old Man" doesn't match
// "Old Man Blues".
func TitlesMatch(a, b string) bool {
	na, nb := Normalize(StripReissueNotes(a)), Normalize(StripReissueNotes(b))
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	ba, bb := Normalize(BaseTitle(a)), Normalize(BaseTitle(b))
	return ba != "" && ba == bb && (na == ba || nb == bb)
}

var (
	bracketed  = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)
	dashSuffix = regexp.MustCompile(`\s+[-–—]\s+.*$`)
	featSuffix = regexp.MustCompile(`(?i)\s+(feat\.?|ft\.?|featuring)\s+.*$`)

	// A note that only says the recording was reissued: remaster, mono,
	// stereo, a year, or a mix of those ("Mono/Remastered 2001").
	reissueWords   = `(?:\d{4}|remaster(?:ed)?|digital(?:ly)?|mono|stereo|version|mix|and|/|;|\s)+`
	reissueBracket = regexp.MustCompile(`(?i)\s*[\(\[]` + reissueWords + `[\)\]]`)
	reissueDash    = regexp.MustCompile(`(?i)\s+[-–—]\s+` + reissueWords + `$`)
)

// StripReissueNotes drops notes that only say a recording was reissued.
func StripReissueNotes(s string) string {
	s = reissueBracket.ReplaceAllString(s, "")
	return reissueDash.ReplaceAllString(s, "")
}

// BaseTitle drops bracketed notes, dash suffixes and "feat." credits.
func BaseTitle(s string) string {
	s = bracketed.ReplaceAllString(s, "")
	s = dashSuffix.ReplaceAllString(s, "")
	s = featSuffix.ReplaceAllString(s, "")
	return s
}

// foldAccents removes accents from Latin, Greek and Cyrillic letters
// ("Déjà" becomes "Deja"). Marks on letters of other scripts are kept, as
// they often make another word there (Japanese dakuten: "カード" and "ガード";
// Thai tone marks; Devanagari vowel signs).
func foldAccents(s string) string {
	var b strings.Builder
	fold := false
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			if !fold {
				b.WriteRune(r)
			}
			continue
		}
		fold = unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic)
		b.WriteRune(r)
	}
	return norm.NFC.String(b.String())
}

// Normalize lowercases, folds accents, treats "&" as "and", and keeps only
// letters, digits and the marks left on them, separated by single spaces.
func Normalize(s string) string {
	s = foldAccents(s)
	s = strings.ToLower(strings.ReplaceAll(s, "&", " and "))
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return b.String()
}

// ArtistKey is the key two spellings of one artist share: Normalize, then
// drop a leading "The" and the spaces, so "Belle & Sebastian" and "Belle and
// Sebastian", "The Allman Brothers Band" and "Allman Brothers Band", and
// "Booker T. & the MG's" and "Booker T. and the M.G.s" each get one key.
// It is empty when the name has no letters or digits ("!!!"), and such names
// only match exactly. "The" stays when nothing or only "the" follows it, so
// "The" and "The The" keep keys of their own.
// koito-spin: keys are stored in artist_aliases.spelling_key; after changing
// this, set them back to NULL so they are recomputed.
func ArtistKey(name string) string {
	n := Normalize(name)
	if rest := strings.TrimPrefix(n, "the "); rest != n && rest != "the" {
		n = rest
	}
	return strings.ReplaceAll(n, " ", "")
}

// AlbumKey is the key two spellings of one album title share: Normalize
// without the spaces, so "Power, Corruption & Lies" and "Power corruption and
// lies", "Déjà Vu" and "Deja Vu", or "To Where the Wild Things Are" and "To
// Where The Wild Things Are..." each get one key. Unlike ArtistKey it keeps a
// leading "The". It is empty when the title has no letters or digits (">>"),
// and such titles only match exactly.
// koito-spin: keys are stored in release_aliases.spelling_key; after changing
// this, set them back to NULL so they are recomputed.
func AlbumKey(title string) string {
	return strings.ReplaceAll(Normalize(title), " ", "")
}

// TrackKey is the key two spellings of one track title share: AlbumKey after
// dropping a note that only says the recording was remastered ("- 2014
// Remaster", "(Remastered 2009)", "- 2004 Digital Remaster"). A remaster is
// the same recording, so "My Sweet Lord - 2014 Remaster", "My Sweet Lord (2014
// Remaster)" and "My Sweet Lord" get one key. Every other note stays part of
// the key, punctuation aside: "Song (Live)", "Song - Mono Version", "Song -
// 2014 Mix" and "Song - 1965 Version" are other recordings, and "Part 1" and
// "Part 2" or "Old Man" and "Old Man Blues" are other songs. Every note it
// drops, TitlesMatch ignores too (TitlesMatch also ignores mono, stereo, mix
// and year notes, which is right for finding a song elsewhere but not for
// telling two tracks on one album apart).
// It is empty when the title has no letters or digits.
// koito-spin: keys are stored in track_aliases.spelling_key; after changing
// this, set them back to NULL so they are recomputed.
func TrackKey(title string) string {
	if k := AlbumKey(StripRemasterNotes(title)); k != "" {
		return k
	}
	return AlbumKey(title)
}

var (
	// A note that says nothing but "remastered", with a year, "digital" or
	// "version" around it. Narrower than reissueWords: "mono", "stereo",
	// "mix" or a year alone can mean a different recording.
	remasterWords   = `(?:(?:\d{4}|digital(?:ly)?)\s+)*remaster(?:ed)?(?:\s+(?:\d{4}|version))*`
	remasterBracket = regexp.MustCompile(`(?i)\s*[\(\[]\s*` + remasterWords + `\s*[\)\]]`)
	remasterDash    = regexp.MustCompile(`(?i)\s+[-–—]\s+` + remasterWords + `\s*$`)
)

// StripRemasterNotes drops notes that only say a recording was remastered.
func StripRemasterNotes(s string) string {
	s = remasterBracket.ReplaceAllString(s, "")
	return remasterDash.ReplaceAllString(s, "")
}
