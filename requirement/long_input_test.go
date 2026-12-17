// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/posit-dev/go-python-packaging/internal/pep508"
	"github.com/posit-dev/go-python-packaging/version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A long input with a syntax error gives a short error text, and the error
// still points at the correct place.
func TestParse_LongInputErrorText(t *testing.T) {
	const hugeLen = 2_000_000
	big := strings.Repeat("a", hugeLen)
	// A specifier set may be at most version.MaxSpecifiersLen bytes, so
	// that a syntax error after a long specifier is the error.
	bigSpec := big[:version.MaxSpecifiersLen/2]
	markerAfterURL := "foo @ https://example.com/" + big + " ; python_version "
	urlThenSpace := "foo @ https://example.com/" + big + " "
	// "€" is 3 bytes, so the error window can cut inside a character.
	euro := strings.Repeat("€", hugeLen/3)
	// Fewer clauses than version.MaxSpecifiers, so that the bad character
	// is the error. The input is still longer than the error shows.
	manySpecs := "foo>=1.0" + strings.Repeat(",<2", 900) + ","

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
		{
			name:      "long whitespace then a bad character",
			input:     strings.Repeat(" ", hugeLen) + "$",
			wantStart: hugeLen,
			wantEnd:   hugeLen,
		},
		{
			name:      "long multi-byte name",
			input:     euro,
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "long extra with no ']'",
			input:     "foo[" + big,
			wantStart: len("foo[" + big),
			wantEnd:   len("foo[" + big),
		},
		{
			name:      "long extra then a comma with no extra after it",
			input:     "foo[" + big + ",]",
			wantStart: len("foo[" + big + ","),
			wantEnd:   len("foo[" + big + ","),
		},
		{
			name:      "long specifier in parentheses with no ')'",
			input:     "foo (>=" + bigSpec,
			wantStart: len("foo (>=" + bigSpec),
			wantEnd:   len("foo (>=" + bigSpec),
		},
		{
			name:      "many specifiers then a bad character",
			input:     manySpecs + "$",
			wantStart: len(manySpecs),
			wantEnd:   len(manySpecs),
		},
		{
			name:      "long whitespace after '@' with no URL",
			input:     "foo @" + strings.Repeat(" ", hugeLen),
			wantStart: len("foo @") + hugeLen,
			wantEnd:   len("foo @") + hugeLen,
		},
		{
			// Text after the URL must start with ";".
			name:      "long URL then text that is not a marker",
			input:     urlThenSpace + "bar",
			wantStart: len(urlThenSpace),
			wantEnd:   len(urlThenSpace),
		},
		{
			// Parse reads the marker before it checks the version, so the
			// marker error comes first.
			name:       "long bad specifier then a bad marker",
			input:      "foo>=" + bigSpec + "; ?",
			wantClause: true,
			wantStart:  len("foo>=" + bigSpec + "; "),
			wantEnd:    len("foo>=" + bigSpec + "; "),
		},
		{
			name:       "long extra then a bad marker operator",
			input:      "foo[" + big + "]; python_version ? '3'",
			wantClause: true,
			wantStart:  len("foo[" + big + "]; python_version "),
			wantEnd:    len("foo[" + big + "]; python_version "),
		},
		{
			name:       "long marker literal then 'and' at the end",
			input:      `foo; python_version == "` + big + `" and `,
			wantClause: true,
			wantStart:  len(`foo; python_version == "` + big + `" and `),
			wantEnd:    len(`foo; python_version == "` + big + `" and `),
		},
		{
			name:       "long marker in parentheses with no ')'",
			input:      `foo; (python_version == "` + big + `"`,
			wantClause: true,
			wantStart:  len(`foo; (python_version == "` + big + `"`),
			wantEnd:    len(`foo; (python_version == "` + big + `"`),
		},
		{
			name:       "long multi-byte word where a marker variable must be",
			input:      "foo; " + euro,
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
			assert.True(t, utf8.ValidString(err.Error()), "error text is valid UTF-8")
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
	// Fewer than version.MaxSpecifiers constraints, so that the bad one is
	// the error.
	manyConstraints := strings.Repeat(">=1.0,", 900) + "<x"
	tooManyConstraints := strings.Repeat(">=1.0,", 40_000) + "<x"

	// cutSpecErr returns the expected error text for a specifier that is cut:
	// shown is the part of the specifier that the error shows, and size is the
	// full length of the specifier.
	cutSpecErr := func(shown string, size int) string {
		cut := fmt.Sprintf("... (%d bytes)", size)
		return `invalid version specifier "` + shown + `"` + cut + `: improper constraint: ` + shown + cut
	}
	// longSpecErr is cutSpecErr for a specifier with one item over the
	// length limit of package version. The limit stops it before the
	// version regexes read it.
	longSpecErr := func(shown string, size int) string {
		return cutSpecErr(shown, size) + ": a specifier is longer than 66560 bytes"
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
			wantText: longSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "long bad version with extras",
			input:    func() string { return "foo[bar]>=" + big + "x" },
			wantText: longSpecErr(">="+big[:198], 100_003),
		},
		{
			name:     "long bad version with dotted name and two extras",
			input:    func() string { return "Foo_Bar.baz[x,y]==1." + big + "!" },
			wantText: longSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "space before the specifier",
			input:    func() string { return "foo ==1." + big + "!" },
			wantText: longSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "specifier in parentheses",
			input:    func() string { return "foo (==1." + big + "!)" },
			wantText: longSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "marker after the specifier",
			input:    func() string { return "foo==1." + big + "! ; python_version > '3'" },
			wantText: longSpecErr("==1."+big[:196], 100_005),
		},
		{
			name:     "bad second constraint",
			input:    func() string { return "foo>=1.0,<" + big + "x" },
			wantText: longSpecErr(">=1.0,<"+big[:193], 100_008),
		},
		{
			// The spaces around the comma are not part of the quoted specifier.
			name:     "spaces around the comma",
			input:    func() string { return "foo==1.0 , >=" + big + "x" },
			wantText: longSpecErr("==1.0,>="+big[:192], 100_009),
		},
		{
			name:     "many valid constraints then a bad one",
			input:    func() string { return "foo" + manyConstraints },
			wantText: cutSpecErr(manyConstraints[:200], 5_402),
		},
		{
			name:  "more constraints than the limit",
			input: func() string { return "foo" + tooManyConstraints },
			// The tokenizer stops at the limit, before the specifier is built.
			wantText: "specifier set would have too many specifiers: more than 1000",
		},
		{
			name:     "compatible release operator",
			input:    func() string { return "foo~=" + big + "!" },
			wantText: longSpecErr("~="+big[:198], 100_003),
		},
		{
			name:     "not equal operator",
			input:    func() string { return "foo!=1." + big + "x" },
			wantText: longSpecErr("!=1."+big[:196], 100_005),
		},
		{
			name:     "empty local version",
			input:    func() string { return "foo<=1." + big + "+" },
			wantText: longSpecErr("<=1."+big[:196], 100_005),
		},
		{
			name:     "digits after a wildcard",
			input:    func() string { return "foo==1.0.*" + big },
			wantText: longSpecErr("==1.0.*"+big[:193], 100_007),
		},
		{
			name:     "wildcard with a local version",
			input:    func() string { return "foo==1." + big + ".*+local" },
			wantText: longSpecErr("==1."+big[:196], 100_012),
		},
		{
			name:     "long epoch with no release",
			input:    func() string { return "foo==" + big + "!" },
			wantText: longSpecErr("=="+big[:198], 100_003),
		},
		{
			name:     "non-ASCII character after the version",
			input:    func() string { return "foo==1." + big + "é" },
			wantText: longSpecErr("==1."+big[:196], 100_006),
		},
		{
			// "é" is 2 bytes at bytes 199 and 200, so the cut moves back to 199.
			name:     "cut inside a multi-byte character",
			input:    func() string { return "foo==1." + big[:195] + "é" + big },
			wantText: longSpecErr("==1."+big[:195], 100_201),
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

// longSpecs returns specifiers "==1+aaa..." of 65,000 bytes, and a shorter
// specifier at the end, joined with ",". The result is exactly n bytes.
func longSpecs(n int) string {
	const clauseLen = 65_000
	full := n / (clauseLen + 1)
	last := n - full*(clauseLen+1)
	clause := func(size int) string { return "==1+" + strings.Repeat("a", size-len("==1+")) }
	return strings.Repeat(clause(clauseLen)+",", full) + clause(last)
}

// The specifiers of a requirement may be at most version.MaxSpecifiersLen
// bytes, also when they have "||" and each clause is parsed alone. Before,
// 1,000 specifiers of 65 KB each (61 MiB) parsed with no error.
func TestParse_SpecifierLengthLimit(t *testing.T) {
	const orPrefix = "===a||b,"
	for name, tt := range map[string]struct {
		in      string
		wantLen int
	}{
		"at the limit":             {in: "foo" + longSpecs(version.MaxSpecifiersLen), wantLen: 17},
		"over the limit":           {in: "foo" + longSpecs(version.MaxSpecifiersLen+1)},
		"at the limit with ||":     {in: "foo" + orPrefix + longSpecs(version.MaxSpecifiersLen-len(orPrefix)), wantLen: 18},
		"over the limit with ||":   {in: "foo" + orPrefix + longSpecs(version.MaxSpecifiersLen-len(orPrefix)+1)},
		"65 MB stops at the limit": {in: "foo" + longSpecs(1000*65_001-1)},
	} {
		t.Run(name, func(t *testing.T) {
			var req Requirement
			var err error
			allocbudget.CheckMaxBytes(t, 16<<20, func() { req, err = Parse(tt.in) })
			if tt.wantLen == 0 {
				require.ErrorIs(t, err, version.ErrTooManySpecifiers)
				assert.Contains(t, err.Error(), "longer than 1048576 bytes")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantLen, req.Specifiers.Len())
		})
	}
}

// A requirement may have at most version.MaxSpecifiers specifiers, also when
// it has "||" and each clause is parsed alone.
func TestParse_SpecifierLimit(t *testing.T) {
	clauses := func(n int) string { return strings.TrimSuffix(strings.Repeat("!=1,", n), ",") }
	for name, tt := range map[string]struct {
		in      string
		wantErr bool
	}{
		"at the limit":             {in: "foo" + clauses(version.MaxSpecifiers)},
		"over the limit":           {in: "foo" + clauses(version.MaxSpecifiers+1), wantErr: true},
		"at the limit with ||":     {in: "foo===a||b," + clauses(version.MaxSpecifiers-1)},
		"over the limit with ||":   {in: "foo===a||b," + clauses(version.MaxSpecifiers), wantErr: true},
		"10 MB stops at the limit": {in: "foo" + strings.Repeat("<1,", 3_500_000) + "<1", wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			var req Requirement
			var err error
			// At v0.14.0, 10 MB allocated 9.9 GB and kept 1.84 GB.
			allocbudget.CheckMaxBytes(t, 256<<20, func() { req, err = Parse(tt.in) })
			if tt.wantErr {
				require.ErrorIs(t, err, version.ErrTooManySpecifiers)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, version.MaxSpecifiers, req.Specifiers.Len())
		})
	}
}
