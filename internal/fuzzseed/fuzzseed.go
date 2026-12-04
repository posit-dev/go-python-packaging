// SPDX-License-Identifier: Apache-2.0 OR MIT

// Package fuzzseed holds the hostile seed inputs and checks that the
// module's fuzz tests share. Only _test.go files import it.
package fuzzseed

import (
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/race"
)

// MaxDuration is the longest one parser call may take on one input. It is
// generous so that a busy fuzz worker does not fail by chance.
const MaxDuration = 2 * time.Second

// fragments are short hostile strings. Strings puts each one before, inside,
// and after every valid seed.
var fragments = []string{
	"\x00",         // NUL
	"\xff",         // never valid UTF-8
	"\xc3",         // truncated 2-byte sequence
	"\xc3\x28",     // bad continuation byte
	"\xed\xa0\x80", // encoded UTF-16 surrogate
	"\ufeff",       // byte order mark
	"\u202e",       // right-to-left override
	"\u2066",       // left-to-right isolate
	"\u200b",       // zero width space
	"\u2028",       // line separator
	"\u0085",       // next line (NEL)
	"\u00a0",       // no-break space
	"\r\n", "\r", "\n", "\t", "\v", "\f",
	"\x1b", "\x7f", "\x01",
	"\\", "\"", "'", "#", ";", "@", ",", "[", "]", "(", ")", "==", "${A}",
	"\uff11",     // fullwidth digit one
	"\u0661",     // Arabic-Indic digit one
	"\u0130",     // Latin capital I with dot above (lowercases to 2 runes)
	"\u212a",     // Kelvin sign (lowercases to ASCII k)
	"\U0001F600", // 4-byte rune
}

// long are large hostile inputs. Strings adds each one alone and appended to
// the first valid seed.
var long = []string{
	strings.Repeat("a", 1<<14),
	strings.Repeat(" ", 1<<14),
	strings.Repeat("(", 5000),
	strings.Repeat(")", 5000),
	strings.Repeat("[", 5000),
	strings.Repeat("9", 5000),
	strings.Repeat("0", 5000) + "1",
	strings.Repeat("1.", 5000) + "1",
	strings.Repeat("-", 5000),
	strings.Repeat(".", 5000),
	strings.Repeat("_", 5000),
	strings.Repeat("\\\n", 2000),
	strings.Repeat("\xff", 4096),
	strings.Repeat("\u202e", 1000),
	strings.Repeat("\x00", 4096),
	"18446744073709551616", // 2^64
	"9223372036854775808",  // 2^63
	"99999999999999999999999999999999999999999999999999",
}

// Strings returns the valid seeds, the hostile seeds, and each valid seed
// mixed with each short hostile fragment.
func Strings(valid ...string) []string {
	out := append([]string{""}, valid...)
	out = append(out, fragments...)
	out = append(out, long...)
	for _, v := range valid {
		mid := len(v) / 2
		for _, frag := range fragments {
			out = append(out, frag+v, v[:mid]+frag+v[mid:], v+frag)
		}
	}
	if len(valid) > 0 {
		for _, l := range long {
			out = append(out, valid[0]+l)
		}
	}
	return out
}

// Add adds every string from Strings(valid...) to f's seed corpus.
func Add(f *testing.F, valid ...string) {
	for _, s := range Strings(valid...) {
		f.Add(s)
	}
}

// AddBytes is Add for a fuzz target that takes []byte.
func AddBytes(f *testing.F, valid ...string) {
	for _, s := range Strings(valid...) {
		f.Add([]byte(s))
	}
}

// Within fails t if a call that began at start ran longer than MaxDuration.
// It does not check the time when the race detector is on (see package race).
func Within(t testing.TB, start time.Time, in string) {
	t.Helper()
	if race.Enabled {
		return
	}
	if d := time.Since(start); d > MaxDuration {
		t.Fatalf("took %v (limit %v) on a %d-byte input: %.200q", d, MaxDuration, len(in), in)
	}
}
