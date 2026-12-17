// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/packagename"
)

// nameEndRef is the loop that checkDistInfo used before
// nameEnd: it tries each "-" of dir. It returns every match, so the
// tests can show that there is at most one.
func nameEndRef(dir, normName string) []int {
	var out []int
	for i := range len(dir) {
		if dir[i] == '-' && packagename.Normalize(dir[:i]) == normName {
			out = append(out, i)
		}
	}
	return out
}

// sameAsRef fails t when nameEnd does not find the one match of
// nameEndRef, or finds a match when there is none.
func sameAsRef(t *testing.T, dir, normName string) {
	t.Helper()
	ref := nameEndRef(dir, normName)
	require.LessOrEqual(t, len(ref), 1, "dir %q, name %q: more than one match", dir, normName)
	want := -1
	if len(ref) == 1 {
		want = ref[0]
	}
	require.Equal(t, want, nameEnd(dir, normName), "dir %q, name %q", dir, normName)
}

// distInfoAlphabet has the bytes and runes that Normalize treats in a special
// way: the three separators, upper and lower case, digits, runes that
// lowercase to ASCII or to more than one rune, a context-dependent sigma, and
// an invalid byte.
var distInfoAlphabet = []string{"a", "A", "b", "1", "-", "_", ".", "K", "İ", "Σ", "\xff"}

// distInfoNames are normalized names that wheelname.Parse can give.
var distInfoNames = []string{"a", "ab", "a-b", "a-a", "a1", "k", "i", "a-b-a"}

// TestDistInfoNameEnd_SameAsRef compares nameEnd with the old loop on
// every string of up to 5 symbols from distInfoAlphabet.
func TestDistInfoNameEnd_SameAsRef(t *testing.T) {
	var walk func(prefix string, depth int)
	walk = func(prefix string, depth int) {
		for _, name := range distInfoNames {
			sameAsRef(t, prefix, name)
		}
		if depth == 0 {
			return
		}
		for _, s := range distInfoAlphabet {
			walk(prefix+s, depth-1)
		}
	}
	walk("", 5)
}
