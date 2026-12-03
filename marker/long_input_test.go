// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"errors"
	"strings"
	"testing"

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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input)
			require.Error(t, err)
			require.Less(t, len(err.Error()), 1000, "error text is short")
			var syntaxErr *pep508.SyntaxError
			require.True(t, errors.As(err, &syntaxErr), "want a *pep508.SyntaxError")
			assert.Equal(t, tt.wantStart, syntaxErr.Start, "error start")
			assert.Equal(t, tt.wantEnd, syntaxErr.End, "error end")
		})
	}
}
