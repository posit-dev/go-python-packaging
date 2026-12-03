// SPDX-License-Identifier: Apache-2.0 OR MIT

package errtext

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestCutAndQuote(t *testing.T) {
	atMax := strings.Repeat("a", MaxLen)
	// "€" is 3 bytes. Byte 200 is inside a character, so the cut moves back to 199.
	multiByte := "a" + strings.Repeat("€", 100)

	tests := []struct {
		name      string
		input     string
		wantCut   string
		wantQuote string
	}{
		{
			name:      "empty",
			input:     "",
			wantCut:   "",
			wantQuote: `""`,
		},
		{
			name:      "short",
			input:     "abc",
			wantCut:   "abc",
			wantQuote: `"abc"`,
		},
		{
			name:      "escapes",
			input:     "a\"b\n",
			wantCut:   "a\"b\n",
			wantQuote: `"a\"b\n"`,
		},
		{
			name:      "at limit",
			input:     atMax,
			wantCut:   atMax,
			wantQuote: strconv.Quote(atMax),
		},
		{
			name:      "one byte over limit",
			input:     atMax + "b",
			wantCut:   atMax + "... (201 bytes)",
			wantQuote: strconv.Quote(atMax) + "... (201 bytes)",
		},
		{
			name:      "2 MB",
			input:     strings.Repeat("a", 2_000_000),
			wantCut:   atMax + "... (2000000 bytes)",
			wantQuote: strconv.Quote(atMax) + "... (2000000 bytes)",
		},
		{
			name:      "cut inside a multi-byte character",
			input:     multiByte,
			wantCut:   multiByte[:199] + "... (301 bytes)",
			wantQuote: strconv.Quote(multiByte[:199]) + "... (301 bytes)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCut := Cut(tt.input)
			assert.Equal(t, tt.wantCut, gotCut, "Cut")
			assert.True(t, utf8.ValidString(gotCut), "Cut result is valid UTF-8")
			assert.Equal(t, tt.wantQuote, Quote(tt.input), "Quote")
		})
	}
}
