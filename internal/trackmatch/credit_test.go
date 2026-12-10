package trackmatch

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSplitCredit(t *testing.T) {
	artists := []string{
		"Courtney Barnett", "Kurt Vile", "Billy Bragg", "Wilco", "Neil Young",
		"Crazy Horse", "Oscar Peterson Trio", "Milt Jackson", "Albert King",
		"Stevie Ray Vaughan", "Jesu", "Sun Kil Moon", "Mike Bloomfield",
		"Al Kooper", "Steve Stills", "Iron and Wine", "Ben Bridwell", "Grimes",
		"Janelle Monáe", "Simon", "Death", "Stills", "Nash", "Earth", "Fire",
		"Iron", "Wine", "Neil Young + Promise", "Malcolm", "AC", "DC",
		"Tyler", "The Creator",
	}
	known := func(name string) bool {
		for _, a := range artists {
			if ArtistKey(a) == ArtistKey(name) {
				return true
			}
		}
		return false
	}
	cases := []struct {
		credit string
		want   []string
	}{
		{"Courtney Barnett & Kurt Vile", []string{"Courtney Barnett", "Kurt Vile"}},
		{"Billy Bragg and Wilco", []string{"Billy Bragg", "Wilco"}},
		{"Billy Bragg AND Wilco", []string{"Billy Bragg", "Wilco"}},
		{"Grimes, Janelle Monáe", []string{"Grimes", "Janelle Monáe"}},
		{"Jesu / Sun Kil Moon", []string{"Jesu", "Sun Kil Moon"}},
		{"Jesu; Sun Kil Moon", []string{"Jesu", "Sun Kil Moon"}},
		{"Oscar Peterson Trio With Milt Jackson", []string{"Oscar Peterson Trio", "Milt Jackson"}},
		{"Albert King with Stevie Ray Vaughan", []string{"Albert King", "Stevie Ray Vaughan"}},
		{"Courtney Barnett feat. Kurt Vile", []string{"Courtney Barnett", "Kurt Vile"}},
		{"Courtney Barnett ft Kurt Vile", []string{"Courtney Barnett", "Kurt Vile"}},
		{"Courtney Barnett featuring Kurt Vile", []string{"Courtney Barnett", "Kurt Vile"}},
		{"Courtney Barnett x Kurt Vile", []string{"Courtney Barnett", "Kurt Vile"}},
		{"Courtney Barnett vs. Kurt Vile", []string{"Courtney Barnett", "Kurt Vile"}},
		{"Mike Bloomfield / Al Kooper / Steve Stills", []string{"Mike Bloomfield", "Al Kooper", "Steve Stills"}},
		// spellings of known artists
		{"courtney barnett & The Kurt Vile", []string{"courtney barnett", "The Kurt Vile"}},
		// a part that itself contains a separator: fewest parts wins
		{"Iron and Wine & Ben Bridwell", []string{"Iron and Wine", "Ben Bridwell"}},
		{"Neil Young + Promise + Crazy Horse", []string{"Neil Young + Promise", "Crazy Horse"}},
		// not every part is an artist: one act
		{"Neil Young & the Promise of the Real", nil},
		{"Simon & Garfunkel", nil},
		{"Death and Vanilla", nil},
		{"Crosby, Stills & Nash", nil},
		{"Earth, Wind & Fire", nil},
		{"Malcolm X", nil},
		// separators that need spaces
		{"AC/DC", nil},
		{"Jesu/Sun Kil Moon", nil},
		{"Grimes,Janelle Monáe", nil},
		{"Tyler, The Creator", nil},
		{"Grimes, The Creator & Kurt Vile", nil},
		// no separator, or an empty part
		{"Courtney Barnett", nil},
		{"Courtney Barnett & ", nil},
		{"& Kurt Vile", nil},
		{"Courtney Barnett & & Kurt Vile", nil},
		{"", nil},
	}
	for _, c := range cases {
		t.Run(c.credit, func(t *testing.T) {
			assert.Equal(t, c.want, SplitCredit(c.credit, known))
		})
	}
}

func TestSplitCredit_LooksUpEachPartOnce(t *testing.T) {
	calls := map[string]int{}
	SplitCredit("A & B & C & D", func(name string) bool {
		calls[name]++
		return false
	})
	for name, n := range calls {
		assert.Equal(t, 1, n, name)
	}
	assert.Nil(t, SplitCredit("A & B & C & D & E & F & G & H & I", func(string) bool {
		t.Fatal("looked up a credit with too many parts")
		return true
	}))
}
