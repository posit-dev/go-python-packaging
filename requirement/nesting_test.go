// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"errors"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/pep508"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	nestItem  = `python_version >= "3.8"`
	nestItem2 = `os_name == "posix"`
	depthMsg  = "nested parentheses"
)

// Requirement text before the marker, one for each requirement form.
const (
	plainPrefix   = "foo; "
	specPrefix    = "foo>=1.0; "
	extrasPrefix  = "foo[bar,baz]>=1.0,<2.0; "
	urlPrefix     = "foo @ https://example.com/foo-1.0-py3-none-any.whl ; "
	noSpacePrefix = "foo;"
	wsPrefix      = "  foo  ;  "
)

// nested returns nestItem inside depth pairs of parentheses, with sep after
// each "(" and before each ")".
func nested(depth int, sep string) string {
	return wrapDepth("", depth, "("+sep, nestItem, sep+")")
}

// nestedAnd returns prefix, then depth levels of `(nestItem2 and <inner>)`, so
// each level holds a comparison and a deeper group.
func nestedAnd(prefix string, depth int) string {
	return wrapDepth(prefix, depth, "("+nestItem2+" and ", nestItem, ")")
}

// wrapDepth returns prefix, then depth copies of open, then inner, then depth
// copies of closing. It makes one allocation, which keeps the memory use of
// the large test inputs low.
func wrapDepth(prefix string, depth int, open, inner, closing string) string {
	var b strings.Builder
	b.Grow(len(prefix) + depth*(len(open)+len(closing)) + len(inner))
	b.WriteString(prefix)
	for range depth {
		b.WriteString(open)
	}
	b.WriteString(inner)
	for range depth {
		b.WriteString(closing)
	}
	return b.String()
}

func TestParse_MarkerNesting(t *testing.T) {
	const limit = pep508.MaxMarkerDepth
	atLimit := nested(limit, "")
	overLimit := nested(limit+1, "")
	andPrefix := len("(" + nestItem2 + " and ")

	tests := []struct {
		name string
		// input builds the input when its case runs, so large inputs are not
		// all in memory at the same time.
		input func() string
		// wantMarker is the expected Marker.String() on success. Empty means do not check.
		wantMarker string
		// wantErr is a substring of the error message. Empty means no error.
		wantErr string
		// wantClause is true when the error comes from the marker clause.
		wantClause bool
		// wantStart is the expected error start for a depth error.
		wantStart int
	}{
		// Inputs at or under the limit parse.
		{
			name:       "depth 0",
			input:      func() string { return plainPrefix + nested(0, "") },
			wantMarker: nestItem,
		},
		{
			name:       "depth 1",
			input:      func() string { return plainPrefix + nested(1, "") },
			wantMarker: nestItem,
		},
		{
			name:       "depth 10",
			input:      func() string { return plainPrefix + nested(10, "") },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit-1",
			input:      func() string { return plainPrefix + nested(limit-1, "") },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit",
			input:      func() string { return plainPrefix + atLimit },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit with version specifier",
			input:      func() string { return specPrefix + atLimit },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit with extras and specifiers",
			input:      func() string { return extrasPrefix + atLimit },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit with URL",
			input:      func() string { return urlPrefix + atLimit },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit with no space after semicolon",
			input:      func() string { return noSpacePrefix + atLimit },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit with extra whitespace",
			input:      func() string { return wsPrefix + atLimit + "  " },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit with spaces",
			input:      func() string { return plainPrefix + nested(limit, " ") },
			wantMarker: nestItem,
		},
		{
			name:       "depth limit with tabs",
			input:      func() string { return plainPrefix + nested(limit, "\t") },
			wantMarker: nestItem,
		},
		{
			name:  "depth limit with and at each level",
			input: func() string { return nestedAnd(plainPrefix, limit) },
		},
		{
			name:  "two groups at limit joined by and",
			input: func() string { return specPrefix + atLimit + " and " + atLimit },
		},
		{
			name:  "two groups at limit joined by or",
			input: func() string { return specPrefix + atLimit + " or " + atLimit },
		},

		// Inputs over the limit return the depth error at the first "(" over it.
		{
			name:       "depth limit+1",
			input:      func() string { return plainPrefix + overLimit },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix) + limit,
		},
		{
			name:       "depth limit+2",
			input:      func() string { return plainPrefix + nested(limit+2, "") },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix) + limit,
		},
		{
			name:       "depth 1000",
			input:      func() string { return plainPrefix + nested(1000, "") },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix) + limit,
		},
		{
			name:       "depth limit+1 with version specifier",
			input:      func() string { return specPrefix + overLimit },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(specPrefix) + limit,
		},
		{
			name:       "depth limit+1 with extras and specifiers",
			input:      func() string { return extrasPrefix + overLimit },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(extrasPrefix) + limit,
		},
		{
			name:       "depth limit+1 with URL",
			input:      func() string { return urlPrefix + overLimit },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(urlPrefix) + limit,
		},
		{
			name:       "depth limit+1 with no space after semicolon",
			input:      func() string { return noSpacePrefix + overLimit },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(noSpacePrefix) + limit,
		},
		{
			name:       "depth limit+1 with extra whitespace",
			input:      func() string { return wsPrefix + overLimit },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(wsPrefix) + limit,
		},
		{
			name:       "depth limit+1 with spaces",
			input:      func() string { return plainPrefix + nested(limit+1, " ") },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix) + 2*limit,
		},
		{
			name:       "depth limit+1 with and at each level",
			input:      func() string { return nestedAnd(plainPrefix, limit+1) },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix) + limit*andPrefix,
		},
		{
			name:       "group at limit then group at limit+1",
			input:      func() string { return plainPrefix + atLimit + " and " + overLimit },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix+atLimit+" and ") + limit,
		},
		{
			name:       "limit+1 open only",
			input:      func() string { return plainPrefix + strings.Repeat("(", limit+1) },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix) + limit,
		},

		// Before the limit, about 1.3M "(" overflowed the Go stack. That is a
		// fatal crash that recover cannot catch.
		{
			name:       "2M open only",
			input:      func() string { return plainPrefix + strings.Repeat("(", 2_000_000) },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(plainPrefix) + limit,
		},
		{
			name:       "2M closed with version specifier",
			input:      func() string { return specPrefix + nested(2_000_000, "") },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(specPrefix) + limit,
		},
		{
			name:       "2M open with spaces and URL",
			input:      func() string { return urlPrefix + strings.Repeat("( ", 2_000_000) },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(urlPrefix) + 2*limit,
		},
		{
			name:       "2M with and at each level and extras",
			input:      func() string { return nestedAnd(extrasPrefix, 2_000_000) },
			wantErr:    depthMsg,
			wantClause: true,
			wantStart:  len(extrasPrefix) + limit*andPrefix,
		},

		// Other errors at or under the limit are not changed into depth errors.
		{
			name:       "depth limit unclosed",
			input:      func() string { return plainPrefix + strings.Repeat("(", limit) + nestItem },
			wantErr:    "Expected ')'",
			wantClause: true,
		},
		{
			name:       "depth limit open only",
			input:      func() string { return plainPrefix + strings.Repeat("(", limit) },
			wantErr:    "Expected a marker variable",
			wantClause: true,
		},
		{
			name:       "depth limit empty group",
			input:      func() string { return plainPrefix + strings.Repeat("(", limit) + ")" },
			wantErr:    "Expected a marker variable",
			wantClause: true,
		},
		{
			name:    "depth limit extra close",
			input:   func() string { return plainPrefix + atLimit + ")" },
			wantErr: "Expected end of requirement string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.input()
			r, err := Parse(input)
			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.Equal(t, "foo", r.Name)
				if tt.wantMarker != "" {
					assert.Equal(t, tt.wantMarker, r.Marker.String())
				}
				return
			}

			require.True(t, errors.Is(err, ErrInvalidRequirement), "want ErrInvalidRequirement")
			assert.Less(t, len(err.Error()), 1000, "error text is short")
			var clauseErr *pep508.MarkerClauseError
			assert.Equal(t, tt.wantClause, errors.As(err, &clauseErr), "error from the marker clause")
			var syntaxErr *pep508.SyntaxError
			require.True(t, errors.As(err, &syntaxErr), "want a *pep508.SyntaxError")
			assert.Contains(t, syntaxErr.Msg, tt.wantErr)
			if tt.wantErr == depthMsg {
				assert.Equal(t, "Marker has more than 100 nested parentheses", syntaxErr.Msg)
				assert.Equal(t, tt.wantStart, syntaxErr.Start, "error start")
				assert.Equal(t, tt.wantStart+1, syntaxErr.End, "error end")
				assert.Equal(t, "(", input[syntaxErr.Start:syntaxErr.End])
			} else {
				assert.NotContains(t, syntaxErr.Msg, depthMsg)
			}
		})
	}
}
