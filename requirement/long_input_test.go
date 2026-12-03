// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"errors"
	"fmt"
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
	markerAfterURL := "foo @ https://example.com/" + big + " ; python_version "

	tests := []struct {
		name  string
		input string
		// wantClause is true when the error comes from the marker clause.
		wantClause bool
		wantStart  int
		wantEnd    int
	}{
		{
			// The span is the whole 2 MB quoted string.
			name:       "long quoted string with a bad escape",
			input:      `foo; python_version == "` + big + `\q"`,
			wantClause: true,
			wantStart:  len(`foo; python_version == `),
			wantEnd:    len(`foo; python_version == "` + big + `\q"`),
		},
		{
			name:      "long name then a bad character",
			input:     big + "$",
			wantStart: hugeLen,
			wantEnd:   hugeLen,
		},
		{
			name:      "long extra then a bad character",
			input:     "foo[" + big + "$]",
			wantStart: len("foo[") + hugeLen,
			wantEnd:   len("foo[") + hugeLen,
		},
		{
			name:       "long URL then a bad marker operator",
			input:      markerAfterURL + `? "3"`,
			wantClause: true,
			wantStart:  len(markerAfterURL),
			wantEnd:    len(markerAfterURL),
		},
		{
			name:       "long word where a marker variable must be",
			input:      "foo; " + big,
			wantClause: true,
			wantStart:  len("foo; "),
			wantEnd:    len("foo; "),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input)
			require.Error(t, err)
			require.Less(t, len(err.Error()), 1000, "error text is short")
			assert.True(t, errors.Is(err, ErrInvalidRequirement), "want ErrInvalidRequirement")
			var clauseErr *pep508.MarkerClauseError
			assert.Equal(t, tt.wantClause, errors.As(err, &clauseErr), "error from the marker clause")
			var syntaxErr *pep508.SyntaxError
			require.True(t, errors.As(err, &syntaxErr), "want a *pep508.SyntaxError")
			assert.Equal(t, tt.wantStart, syntaxErr.Start, "error start")
			assert.Equal(t, tt.wantEnd, syntaxErr.End, "error end")
		})
	}
}

// A long version specifier gives a short error text. The specifier is quoted
// once by this package and once by the version package, and both are cut.
func TestParse_LongVersionSpecifierErrorText(t *testing.T) {
	// Any specifier over 200 bytes is cut. 100 KB keeps the test fast: the
	// version regexes take about 0.6 s on each 2 MB input.
	big := strings.Repeat("1", 100_000)
	manyConstraints := strings.Repeat(">=1.0,", 40_000) + "<x"

	// cutSpecErr returns the expected error text for a specifier that is cut:
	// shown is the part of the specifier that the error shows, and size is the
	// full length of the specifier.
	cutSpecErr := func(shown string, size int) string {
		cut := fmt.Sprintf("... (%d bytes)", size)
		return `invalid version specifier "` + shown + `"` + cut + `: improper constraint: ` + shown + cut
	}

	tests := []struct {
		name string
		// input builds the input when its case runs.
		input func() string
		// wantText is the error text after "invalid PEP 508 requirement: ".
		wantText string
	}{
		{
			name:     "long bad version",
			input:    func() string { return "foo==1." + big + "!" },
			wantText: cutSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "long bad version with extras",
			input:    func() string { return "foo[bar]>=" + big + "x" },
			wantText: cutSpecErr(">="+big[:198], 100_003),
		},
		{
			name:     "long bad version with dotted name and two extras",
			input:    func() string { return "Foo_Bar.baz[x,y]==1." + big + "!" },
			wantText: cutSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "space before the specifier",
			input:    func() string { return "foo ==1." + big + "!" },
			wantText: cutSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "specifier in parentheses",
			input:    func() string { return "foo (==1." + big + "!)" },
			wantText: cutSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "marker after the specifier",
			input:    func() string { return "foo==1." + big + "! ; python_version > '3'" },
			wantText: cutSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "bad second constraint",
			input:    func() string { return "foo>=1.0,<" + big + "x" },
			wantText: cutSpecErr(">=1.0,<"+big[:193], 100_008),
		},
		{
			// The spaces around the comma are not part of the quoted specifier.
			name:     "spaces around the comma",
			input:    func() string { return "foo==1.0 , >=" + big + "x" },
			wantText: cutSpecErr("==1.0,>="+big[:192], 100_009),
		},
		{
			name:     "many valid constraints then a bad one",
			input:    func() string { return "foo" + manyConstraints },
			wantText: cutSpecErr(manyConstraints[:200], 240_002),
		},
		{
			name:     "compatible release operator",
			input:    func() string { return "foo~=" + big + "!" },
			wantText: cutSpecErr("~="+big[:198], 100_003),
		},
		{
			name:     "not equal operator",
			input:    func() string { return "foo!=1." + big + "x" },
			wantText: cutSpecErr("!=1."+big[:196], 100_005),
		},
		{
			name:     "empty local version",
			input:    func() string { return "foo<=1." + big + "+" },
			wantText: cutSpecErr("<=1."+big[:196], 100_005),
		},
		{
			name:     "digits after a wildcard",
			input:    func() string { return "foo==1.0.*" + big },
			wantText: cutSpecErr("==1.0.*"+big[:193], 100_007),
		},
		{
			name:     "wildcard with a local version",
			input:    func() string { return "foo==1." + big + ".*+local" },
			wantText: cutSpecErr("==1."+big[:196], 100_012),
		},
		{
			name:     "long epoch with no release",
			input:    func() string { return "foo==" + big + "!" },
			wantText: cutSpecErr("=="+big[:198], 100_003),
		},
		{
			name:     "non-ASCII character after the version",
			input:    func() string { return "foo==1." + big + "é" },
			wantText: cutSpecErr("==1."+big[:196], 100_006),
		},
		{
			// "é" is 2 bytes at bytes 199 and 200, so the cut moves back to 199.
			name:     "cut inside a multi-byte character",
			input:    func() string { return "foo==1." + big[:195] + "é" + big },
			wantText: cutSpecErr("==1."+big[:195], 100_201),
		},

		// The size limit is 200 bytes.
		{
			name:     "specifier of 200 bytes is not cut",
			input:    func() string { return "foo==1." + big[:195] + "!" },
			wantText: `invalid version specifier "==1.` + big[:195] + `!": improper constraint: ==1.` + big[:195] + `!`,
		},
		{
			name:     "specifier of 201 bytes is cut",
			input:    func() string { return "foo==1." + big[:196] + "!" },
			wantText: cutSpecErr("==1."+big[:196], 201),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input())
			require.Error(t, err)
			text := err.Error()
			require.Less(t, len(text), 1000, "error text is short")
			assert.True(t, errors.Is(err, ErrInvalidRequirement), "want ErrInvalidRequirement")
			var syntaxErr *pep508.SyntaxError
			assert.False(t, errors.As(err, &syntaxErr), "not a syntax error")
			assert.Equal(t, "invalid PEP 508 requirement: "+tt.wantText, text)
		})
	}
}
