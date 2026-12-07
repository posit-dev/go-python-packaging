// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/internal/pep508"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A long input with a syntax error gives a short error text, and the error
// still points at the correct place.
func TestParse_LongInputErrorText(t *testing.T) {
	const hugeLen = 2_000_000
	big := strings.Repeat("a", hugeLen)
	longLiteral := `python_version == "` + big + `" `
	// "€" is 3 bytes, so the error window can cut inside a character.
	euro := strings.Repeat("€", hugeLen/3)
	manyItems := strings.Repeat(`python_version == "3" and `, 80_000)

	tests := []struct {
		name      string
		input     string
		wantStart int
		wantEnd   int
	}{
		{
			// The span is the whole 2 MB quoted string.
			name:      "long quoted string with a bad escape",
			input:     `python_version == "` + big + `\q"`,
			wantStart: len(`python_version == `),
			wantEnd:   len(`python_version == "` + big + `\q"`),
		},
		{
			name:      "long word where a marker variable must be",
			input:     big,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "long literal then a bad operator",
			input:     longLiteral + `? "x"`,
			wantStart: len(longLiteral),
			wantEnd:   len(longLiteral),
		},
		{
			name:      "long literal then text after the marker",
			input:     longLiteral + big,
			wantStart: len(longLiteral),
			wantEnd:   len(longLiteral),
		},
		{
			name:      "long whitespace then a bad character",
			input:     strings.Repeat(" ", hugeLen) + "?",
			wantStart: hugeLen,
			wantEnd:   hugeLen,
		},
		{
			// A quoted string with no closing quote is not a quoted string.
			name:      "long quoted string with no closing quote",
			input:     `python_version == "` + big,
			wantStart: len(`python_version == `),
			wantEnd:   len(`python_version == `),
		},
		{
			// The span is only the short quoted string, not the long one.
			name:      "short quoted string with a bad escape after a long literal",
			input:     `"` + big + `" == "\q"`,
			wantStart: len(`"` + big + `" == `),
			wantEnd:   len(`"` + big + `" == "\q"`),
		},
		{
			name:      "long literal then 'not' with no 'in'",
			input:     `"` + big + `" not "x"`,
			wantStart: len(`"` + big + `" not `),
			wantEnd:   len(`"` + big + `" not `),
		},
		{
			name:      "long literal then 'and' at the end",
			input:     longLiteral + "and ",
			wantStart: len(longLiteral + "and "),
			wantEnd:   len(longLiteral + "and "),
		},
		{
			name:      "many comparisons then a bad character",
			input:     manyItems + "?",
			wantStart: len(manyItems),
			wantEnd:   len(manyItems),
		},
		{
			name:      "long literal in parentheses with no ')'",
			input:     "(" + longLiteral,
			wantStart: len("(" + longLiteral),
			wantEnd:   len("(" + longLiteral),
		},
		{
			name:      "long multi-byte word where a marker variable must be",
			input:     euro,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "long multi-byte literal then a bad operator",
			input:     `"` + euro + `" ? "x"`,
			wantStart: len(`"` + euro + `" `),
			wantEnd:   len(`"` + euro + `" `),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input)
			require.Error(t, err)
			require.Less(t, len(err.Error()), 1000, "error text is short")
			assert.True(t, utf8.ValidString(err.Error()), "error text is valid UTF-8")
			var syntaxErr *pep508.SyntaxError
			require.True(t, errors.As(err, &syntaxErr), "want a *pep508.SyntaxError")
			assert.Equal(t, tt.wantStart, syntaxErr.Start, "error start")
			assert.Equal(t, tt.wantEnd, syntaxErr.End, "error end")
		})
	}
}
