// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/packagename"
)

// distInfoNameEndRef is the loop that checkDistInfo used before
// distInfoNameEnd: it tries each "-" of dir. It returns every match, so the
// tests can show that there is at most one.
func distInfoNameEndRef(dir, normName string) []int {
	var out []int
	for i := range len(dir) {
		if dir[i] == '-' && packagename.Normalize(dir[:i]) == normName {
			out = append(out, i)
		}
	}
	return out
}

// sameAsRef fails t when distInfoNameEnd does not find the one match of
// distInfoNameEndRef, or finds a match when there is none.
func sameAsRef(t *testing.T, dir, normName string) {
	t.Helper()
	ref := distInfoNameEndRef(dir, normName)
	require.LessOrEqual(t, len(ref), 1, "dir %q, name %q: more than one match", dir, normName)
	want := -1
	if len(ref) == 1 {
		want = ref[0]
	}
	require.Equal(t, want, distInfoNameEnd(dir, normName), "dir %q, name %q", dir, normName)
}

func TestDistInfoNameEnd(t *testing.T) {
	tests := []struct {
		dir, normName string
		want          int
	}{
		{"foo-1.0", "foo", 3},
		{"Foo_Bar-1.0", "foo-bar", 7},
		{"foo.bar-1.0", "foo-bar", 7},
		{"foo__bar-1.0", "foo-bar", 8},
		// An old wheel with a "-" in the name part.
		{"foo-bar-1.0", "foo-bar", 7},
		// The version part can hold a "-": only the name decides the "-".
		{"foo-1.0-1", "foo", 3},
		// A run of separators after the name: the first one must be a "-".
		{"foo--1.0", "foo", 3},
		{"foo-_-1.0", "foo", 3},
		{"foo_-1.0", "foo", -1},
		{"foo.-1.0", "foo", -1},
		// U+212A KELVIN SIGN lowercases to an ASCII "k".
		{"Kiwi-1.0", "kiwi", 6},
		// U+0130 lowercases to two runes, one of them not ASCII.
		{"İ-1.0", "i", -1},
		// An invalid byte stays as it is, so it never matches.
		{"fo\xffo-1.0", "foo", -1},
		{"bar-1.0", "foo", -1},
		{"fo-1.0", "foo", -1},
		{"fooo-1.0", "foo", -1},
		{"foo", "foo", -1},
		{"", "foo", -1},
		{"-1.0", "foo", -1},
	}
	for _, tt := range tests {
		t.Run(tt.dir, func(t *testing.T) {
			assert.Equal(t, tt.want, distInfoNameEnd(tt.dir, tt.normName))
			sameAsRef(t, tt.dir, tt.normName)
		})
	}
}

// distInfoAlphabet has the bytes and runes that Normalize treats in a special
// way: the three separators, upper and lower case, digits, runes that
// lowercase to ASCII or to more than one rune, a context-dependent sigma, and
// an invalid byte.
var distInfoAlphabet = []string{"a", "A", "b", "1", "-", "_", ".", "K", "İ", "Σ", "\xff"}

// distInfoNames are normalized names that wheelname.Parse can give.
var distInfoNames = []string{"a", "ab", "a-b", "a-a", "a1", "k", "i", "a-b-a"}

// TestDistInfoNameEnd_SameAsRef compares distInfoNameEnd with the old loop on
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

// TestDistInfoNameEnd_SameAsRefRandom compares distInfoNameEnd with the old
// loop on longer random strings. The seed is fixed so that a failure repeats.
func TestDistInfoNameEnd_SameAsRefRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for range 20_000 {
		var b strings.Builder
		for range r.Intn(24) {
			b.WriteString(distInfoAlphabet[r.Intn(len(distInfoAlphabet))])
		}
		sameAsRef(t, b.String(), distInfoNames[r.Intn(len(distInfoNames))])
	}
}

// TestCheckDistInfo_LongName checks long .dist-info directory names, of the
// size that made the old loop take quadratic time. BenchmarkCheckDistInfo
// measures the time.
func TestCheckDistInfo_LongName(t *testing.T) {
	whl := &Wheel{BaseFilename: "foo-1.0-py3-none-any.whl"}
	for name, dir := range longDistInfoDirs() {
		t.Run(name, func(t *testing.T) {
			err := whl.checkDistInfo([]metadataCandidate{{name: dir + ".dist-info/METADATA"}}, DefaultLimits())
			require.ErrorIs(t, err, ErrInvalidMetadata)
			assert.Contains(t, err.Error(), "does not match the file name")
		})
	}
}

// longDistInfoDirs returns .dist-info directory names of about 64 KiB, the
// longest name of a zip entry.
func longDistInfoDirs() map[string]string {
	return map[string]string{
		// Each "-" ends a name part that the old loop normalized.
		"many dashes": strings.Repeat("a-", 32_000) + "1.0",
		// The name matches, and a long run of separators follows it.
		"long separator run": "foo" + strings.Repeat("-", 64_000) + "1.0",
		// The name matches, and the version part is long.
		"long version": "foo-" + strings.Repeat("1.", 32_000) + "0",
	}
}

func BenchmarkCheckDistInfo(b *testing.B) {
	whl := &Wheel{BaseFilename: "foo-1.0-py3-none-any.whl"}
	for name, dir := range longDistInfoDirs() {
		candidates := []metadataCandidate{{name: dir + ".dist-info/METADATA"}}
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				_ = whl.checkDistInfo(candidates, DefaultLimits())
			}
		})
	}
}
