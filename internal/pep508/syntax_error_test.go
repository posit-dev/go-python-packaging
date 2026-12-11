// SPDX-License-Identifier: Apache-2.0 OR MIT

package pep508

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSyntaxError_ErrorText(t *testing.T) {
	long := strings.Repeat("a", 2000)
	atMax := strings.Repeat("a", maxErrorSource)
	// "€" is 3 bytes, so the window edges fall inside a character.
	multiByte := strings.Repeat("€", 700)
	// "😀" is 4 bytes, the longest UTF-8 character.
	fourByte := strings.Repeat("😀", 500)
	// Continuation bytes only: not valid UTF-8, and no byte starts a character.
	continuation := strings.Repeat("\x80", 2000)
	dots := "..."

	tests := []struct {
		name       string
		err        SyntaxError
		wantSource string
		wantMarker string
	}{
		// A source of at most maxErrorSource bytes is shown in full.
		{
			name:       "short source",
			err:        SyntaxError{Source: "and banana", Start: 4, End: 10},
			wantSource: "and banana",
			wantMarker: "    ~~~~~~^",
		},
		{
			name:       "source at maxErrorSource",
			err:        SyntaxError{Source: atMax, Start: 1000, End: 1001},
			wantSource: atMax,
			wantMarker: strings.Repeat(" ", 1000) + "~^",
		},

		// A longer source is cut around the error span.
		{
			name:       "error at start",
			err:        SyntaxError{Source: long, Start: 0, End: 0},
			wantSource: strings.Repeat("a", errorContext) + dots,
			wantMarker: "^",
		},
		{
			name:       "error in middle",
			err:        SyntaxError{Source: long, Start: 1000, End: 1001},
			wantSource: dots + strings.Repeat("a", 2*errorContext+1) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "~^",
		},
		{
			name:       "error at end",
			err:        SyntaxError{Source: long, Start: 2000, End: 2000},
			wantSource: dots + strings.Repeat("a", errorContext),
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "^",
		},
		{
			name:       "long span is cut",
			err:        SyntaxError{Source: long, Start: 100, End: 1900},
			wantSource: dots + strings.Repeat("a", 2*errorContext+maxErrorSpan) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + strings.Repeat("~", maxErrorSpan) + "^",
		},
		{
			name:       "start after end of source",
			err:        SyntaxError{Source: long, Start: 5000, End: 5000},
			wantSource: dots + strings.Repeat("a", errorContext),
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "^",
		},
		{
			name:       "negative start",
			err:        SyntaxError{Source: long, Start: -5, End: 1},
			wantSource: strings.Repeat("a", 1+errorContext) + dots,
			wantMarker: "~^",
		},
		{
			// The window grows to whole characters: 1120 becomes 1122, 1283 becomes 1284.
			name:       "multi-byte characters at window edges",
			err:        SyntaxError{Source: multiByte, Start: 1200, End: 1203},
			wantSource: dots + multiByte[1122:1284] + dots,
			wantMarker: strings.Repeat(" ", len(dots)+1200-1122) + "~~~^",
		},
		{
			// Each edge moves 3 bytes, the most that a valid character needs:
			// 921 becomes 924, 1081 becomes 1084.
			name:       "4-byte characters at window edges",
			err:        SyntaxError{Source: fourByte, Start: 1001, End: 1001},
			wantSource: dots + fourByte[924:1084] + dots,
			wantMarker: strings.Repeat(" ", len(dots)+1001-924) + "^",
		},
		{
			// Each edge moves at most 3 bytes, so a long run of continuation
			// bytes does not move it to the end of the source: 920 becomes 923,
			// 1081 becomes 1084. Each byte is not valid UTF-8, so it shows as
			// the 4 bytes \x80, and the marker moves with it.
			name:       "continuation bytes at window edges",
			err:        SyntaxError{Source: continuation, Start: 1000, End: 1001},
			wantSource: dots + strings.Repeat(`\x80`, 1084-923) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+4*(1000-923)) + "~~~~^",
		},

		// Control characters are escaped, and the marker moves with them.
		{
			name:       "newline and ESC before the span",
			err:        SyntaxError{Source: "a\n\x1b[31m and b", Start: 10, End: 13},
			wantSource: `a\n\x1b[31m and b`,
			wantMarker: strings.Repeat(" ", 14) + "~~~^",
		},
		{
			name:       "control character in the span",
			err:        SyntaxError{Source: "ab\r\tcd", Start: 2, End: 4},
			wantSource: `ab\r\tcd`,
			wantMarker: "  ~~~~^",
		},
		{
			name:       "span after a control character at end of source",
			err:        SyntaxError{Source: "ab\n", Start: 3, End: 3},
			wantSource: `ab\n`,
			wantMarker: "    ^",
		},
		{
			name:       "printable non-ASCII is not escaped",
			err:        SyntaxError{Source: "é\x7f x", Start: 4, End: 5},
			wantSource: `é\x7f x`,
			wantMarker: strings.Repeat(" ", 7) + "~^",
		},
		{
			// Start is inside "€", so the marker moves to the end of it.
			name:       "start inside a character before a control character",
			err:        SyntaxError{Source: "€\n", Start: 1, End: 1},
			wantSource: `€\n`,
			wantMarker: "   ^",
		},
		{
			name:       "long source with a control character",
			err:        SyntaxError{Source: long[:1000] + "\x1b" + long[:1000], Start: 1000, End: 1001},
			wantSource: dots + strings.Repeat("a", errorContext) + `\x1b` + strings.Repeat("a", errorContext) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "~~~~^",
		},

		// The size limit: one byte over maxErrorSource is cut.
		{
			name:       "source at maxErrorSource+1",
			err:        SyntaxError{Source: atMax + "a", Start: 1000, End: 1001},
			wantSource: dots + (atMax + "a")[1000-errorContext:],
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "~^",
		},

		// The edges where "..." starts and stops.
		{
			name:       "error errorContext bytes from start has no leading dots",
			err:        SyntaxError{Source: long, Start: errorContext, End: errorContext + 1},
			wantSource: strings.Repeat("a", 2*errorContext+1) + dots,
			wantMarker: strings.Repeat(" ", errorContext) + "~^",
		},
		{
			name:       "error errorContext+1 bytes from start has leading dots",
			err:        SyntaxError{Source: long, Start: errorContext + 1, End: errorContext + 2},
			wantSource: dots + strings.Repeat("a", 2*errorContext+1) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "~^",
		},
		{
			name:       "error errorContext bytes from end has no trailing dots",
			err:        SyntaxError{Source: long, Start: len(long) - errorContext - 1, End: len(long) - errorContext},
			wantSource: dots + strings.Repeat("a", 2*errorContext+1),
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "~^",
		},
		{
			name:       "error errorContext+1 bytes from end has trailing dots",
			err:        SyntaxError{Source: long, Start: len(long) - errorContext - 2, End: len(long) - errorContext - 1},
			wantSource: dots + strings.Repeat("a", 2*errorContext+1) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "~^",
		},

		// The span cut.
		{
			name:       "span of maxErrorSpan is not cut",
			err:        SyntaxError{Source: long, Start: 1000, End: 1000 + maxErrorSpan},
			wantSource: dots + strings.Repeat("a", 2*errorContext+maxErrorSpan) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + strings.Repeat("~", maxErrorSpan) + "^",
		},
		{
			name:       "span of maxErrorSpan+1 is cut",
			err:        SyntaxError{Source: long, Start: 1000, End: 1000 + maxErrorSpan + 1},
			wantSource: dots + strings.Repeat("a", 2*errorContext+maxErrorSpan) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + strings.Repeat("~", maxErrorSpan) + "^",
		},
		{
			// The span cut at 1280 is inside a character. The window end grows
			// from 1360 to 1362, so the source line stays valid UTF-8.
			name:       "span cut inside a multi-byte character",
			err:        SyntaxError{Source: multiByte, Start: 1200, End: 1500},
			wantSource: dots + multiByte[1122:1362] + dots,
			wantMarker: strings.Repeat(" ", len(dots)+1200-1122) + strings.Repeat("~", maxErrorSpan) + "^",
		},

		// End before Start marks only Start, and does not panic.
		{
			name:       "end before start, short source",
			err:        SyntaxError{Source: "and banana", Start: 6, End: 2},
			wantSource: "and banana",
			wantMarker: "      ^",
		},
		{
			name:       "end before start, long source",
			err:        SyntaxError{Source: long, Start: 1000, End: 900},
			wantSource: dots + strings.Repeat("a", 2*errorContext) + dots,
			wantMarker: strings.Repeat(" ", len(dots)+errorContext) + "^",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.err.Msg = "Expected something"
			text := tt.err.Error()
			if utf8.ValidString(tt.err.Source) {
				assert.True(t, utf8.ValidString(text), "error text is valid UTF-8")
			}

			lines := strings.Split(text, "\n")
			require.Len(t, lines, 3, "Msg + source + marker line")
			assert.Equal(t, tt.err.Msg, lines[0])
			assert.Equal(t, tt.wantSource, lines[1], "source line")
			assert.Equal(t, tt.wantMarker, lines[2], "marker line")
		})
	}
}

// A huge input gives a short error text.
func TestSyntaxError_ErrorTextIsSmallForHugeInput(t *testing.T) {
	continuation := strings.Repeat("\x80", 2_000_000)
	tests := []struct {
		name  string
		parse func(*Tokenizer) error
		input string
	}{
		{
			name:  "marker",
			parse: func(t *Tokenizer) error { _, err := ParseFullMarker(t); return err },
			input: strings.Repeat("(", 2_000_000),
		},
		{
			name:  "requirement, continuation bytes after the error",
			parse: func(t *Tokenizer) error { _, err := ParseRequirement(t); return err },
			input: "foo[" + continuation,
		},
		{
			name:  "requirement, continuation bytes before the error",
			parse: func(t *Tokenizer) error { _, err := ParseRequirement(t); return err },
			input: continuation + "foo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.parse(NewTokenizer(tt.input))
			require.Error(t, err)
			assert.Less(t, len(err.Error()), 1000)
		})
	}
}

// A source with control characters gives an error text with no raw control
// characters: only the two line breaks between Msg, source, and marker.
func TestSyntaxError_ErrorTextEscapesControlCharacters(t *testing.T) {
	inputs := []string{
		"foo\n\x1b[31mbar",
		"foo[\r\nbar",
		"foo ; os_name == 'a' and\x00",
		"foo @ http://x\x85 ; os_name",
	}
	for _, input := range inputs {
		_, err := ParseRequirement(NewTokenizer(input))
		require.Error(t, err, "%q", input)
		text := err.Error()
		assert.Equal(t, 2, strings.Count(text, "\n"), "%q: %q", input, text)
		assert.NotContains(t, text, "\r")
		assert.NotContains(t, text, "\x1b")
		assert.NotContains(t, text, "\x00")
		assert.NotContains(t, text, "\u0085")
	}
}
