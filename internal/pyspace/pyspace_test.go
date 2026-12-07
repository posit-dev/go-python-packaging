// SPDX-License-Identifier: Apache-2.0 OR MIT

package pyspace

import (
	"regexp"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

// pythonSpace is every code point for which str.isspace() is true, from
// Python 3.9.6 (Unicode 13.0.0):
//
//	[c for c in range(0x110000) if chr(c).isspace()]
//
// In that Python, re's "\s" matches the same list, and str.strip() removes
// each one.
var pythonSpace = []rune{
	0x0009, 0x000A, 0x000B, 0x000C, 0x000D, 0x001C, 0x001D, 0x001E, 0x001F,
	0x0020, 0x0085, 0x00A0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004,
	0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200A, 0x2028, 0x2029, 0x202F,
	0x205F, 0x3000,
}

// Every code point is checked, so a change in Go's unicode tables, or a
// mistake in Chars, shows up here.
func TestIsSpaceAndClassMatchPython(t *testing.T) {
	want := make(map[rune]bool, len(pythonSpace))
	for _, r := range pythonSpace {
		want[r] = true
	}
	class := regexp.MustCompile(`\A` + Class + `\z`)

	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue // a surrogate, which a Go string cannot hold
		}
		if got := IsSpace(r); got != want[r] {
			t.Errorf("IsSpace(%U) = %v, want %v", r, got, want[r])
		}
		if got := class.MatchString(string(r)); got != want[r] {
			t.Errorf("Class matches %U: %v, want %v", r, got, want[r])
		}
	}
}

func TestTrim(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"ASCII whitespace", " \t\n\v\f\r1.0 \t\n\v\f\r", "1.0"},
		{"unit separators", "\x1c\x1d1.0\x1e\x1f", "1.0"},
		{"Unicode whitespace", "\u00a0\u20281.0\u3000\u0085", "1.0"},
		{"whitespace inside is kept", "a\u00a0b", "a\u00a0b"},
		{"other control characters are kept", "\x00\x1b1.0\x7f", "\x00\x1b1.0\x7f"},
		{"zero width space is not whitespace", "\u200b1.0", "\u200b1.0"},
		{"invalid UTF-8 is kept", "\xff1.0", "\xff1.0"},
		{"only whitespace", " \x1f\u00a0", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Trim(tt.in))
		})
	}
}
