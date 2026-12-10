package trackmatch

import (
	"regexp"
	"strings"
)

// koito-spin: collaboration credits ("Courtney Barnett & Kurt Vile").

// splitCreditSeparators are the joins a credit of several artists uses:
// "&", "and", ",", "/", ";", "+", "x", "with", "vs." and "feat.". All but ";"
// need a space after them, and all but "," and ";" a space before, so
// "AC/DC" and "Ke$ha,Too" stay whole; a comma before "The" doesn't count
// either ("Tyler, The Creator"; see SplitCredit).
var splitCreditSeparators = regexp.MustCompile(
	`(?i)\s*;\s*|\s*,\s+|\s+(?:/|&|and|\+|x|with|vs\.?|feat\.?|ft\.?|featuring)\s+`)

// maxCreditWords bounds the lookups SplitCredit makes (one per run of
// words), so a long name with many separators stays cheap.
const maxCreditWords = 8

// SplitCredit splits a credit into artists that already exist, or returns nil.
// known reports whether a name is an existing artist. Every part must be
// known, so a band whose name only looks like a credit ("Simon & Garfunkel",
// "Death and Vanilla" when there's no artist "Vanilla") isn't split, and a
// name that is itself known isn't split either: callers look the whole name
// up first. Names may contain a separator themselves ("Iron and Wine & Ben
// Bridwell" gives "Iron and Wine" and "Ben Bridwell"); of the ways to split,
// the one with the fewest parts wins, then the one with the longest first
// parts. known is called at most once per candidate part.
func SplitCredit(credit string, known func(string) bool) []string {
	credit = strings.TrimSpace(credit)
	var seps [][]int
	for _, s := range splitCreditSeparators.FindAllStringIndex(credit, -1) {
		if strings.Contains(credit[s[0]:s[1]], ",") &&
			strings.HasPrefix(strings.ToLower(credit[s[1]:]), "the ") {
			continue // "Tyler, The Creator"
		}
		seps = append(seps, s)
	}
	if len(seps) == 0 || len(seps)+1 > maxCreditWords {
		return nil
	}
	// Word i runs from starts[i] to ends[i].
	starts := []int{0}
	ends := []int{}
	for _, s := range seps {
		ends = append(ends, s[0])
		starts = append(starts, s[1])
	}
	ends = append(ends, len(credit))
	n := len(starts)
	for i := range n {
		if strings.TrimSpace(credit[starts[i]:ends[i]]) == "" {
			return nil // "A & & B", a leading or trailing separator
		}
	}

	cache := map[string]bool{}
	isKnown := func(name string) bool {
		v, ok := cache[name]
		if !ok {
			v = known(name)
			cache[name] = v
		}
		return v
	}

	// best[i] is the shortest split of words i..n-1 into known names.
	best := make([][]string, n+1)
	best[n] = []string{}
	for i := n - 1; i >= 0; i-- {
		for j := n; j > i; j-- { // longest part first
			if i == 0 && j == n {
				continue // the whole credit
			}
			if best[j] == nil {
				continue
			}
			part := credit[starts[i]:ends[j-1]]
			if !isKnown(part) {
				continue
			}
			if best[i] == nil || len(best[j])+1 < len(best[i]) {
				best[i] = append([]string{part}, best[j]...)
			}
		}
	}
	if len(best[0]) < 2 {
		return nil
	}
	return best[0]
}
