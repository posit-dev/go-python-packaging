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

const (
	nestItem  = `python_version >= "3.8"`
	nestItem2 = `os_name == "posix"`
	depthMsg  = "nested parentheses"
)

// nested returns nestItem inside depth pairs of parentheses, with sep after
// each "(" and before each ")".
func nested(depth int, sep string) string {
	return wrapDepth("", depth, "("+sep, nestItem, sep+")")
}

// nestedAnd returns depth levels of `(nestItem2 and <inner>)`, so each level
// holds a comparison and a deeper group.
func nestedAnd(depth int) string {
	return wrapDepth("", depth, "("+nestItem2+" and ", nestItem, ")")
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

func TestParse_Nesting(t *testing.T) {
	const limit = pep508.MaxMarkerDepth
	atLimit := nested(limit, "")
	andPrefix := len("(" + nestItem2 + " and ")

	tests := []struct {
		name string
		// input builds the input when its case runs, so large inputs are not
		// all in memory at the same time.
		input func() string
		// wantString is the expected String() on success. Empty means do not check.
		wantString string
		// wantErr is a substring of the error message. Empty means no error.
		wantErr string
		// wantStart is the expected error start for a depth error.
		wantStart int
	}{
		// Inputs at or under the limit parse.
		{
			name:       "depth 0",
			input:      func() string { return nested(0, "") },
			wantString: nestItem,
		},
		{
			name:       "depth 1",
			input:      func() string { return nested(1, "") },
			wantString: nestItem,
		},
		{
			name:       "depth 2",
			input:      func() string { return nested(2, "") },
			wantString: nestItem,
		},
		{
			name:       "depth 10",
			input:      func() string { return nested(10, "") },
			wantString: nestItem,
		},
		{
			name:       "depth limit-1",
			input:      func() string { return nested(limit-1, "") },
			wantString: nestItem,
		},
		{
			name:       "depth limit",
			input:      func() string { return atLimit },
			wantString: nestItem,
		},
		{
			name:       "depth limit with spaces",
			input:      func() string { return nested(limit, " ") },
			wantString: nestItem,
		},
		{
			name:       "depth limit with tabs",
			input:      func() string { return nested(limit, "\t") },
			wantString: nestItem,
		},
		{
			name:  "depth limit with and at each level",
			input: func() string { return nestedAnd(limit) },
		},
		{
			name:  "two groups at limit joined by and",
			input: func() string { return atLimit + " and " + atLimit },
		},
		{
			name:  "two groups at limit joined by or",
			input: func() string { return atLimit + " or " + atLimit },
		},
		{
			name:  "ten groups at limit",
			input: func() string { return strings.Repeat(atLimit+" and ", 9) + atLimit },
		},
		{
			name:  "group at limit then shallow group",
			input: func() string { return atLimit + " or " + nested(1, "") },
		},
		{
			name: "two inner groups at limit",
			input: func() string {
				return strings.Repeat("(", limit-1) + "(" + nestItem + ") and (" + nestItem2 + ")" + strings.Repeat(")", limit-1)
			},
		},

		// Inputs over the limit return the depth error at the first "(" over it.
		{
			name:      "depth limit+1",
			input:     func() string { return nested(limit+1, "") },
			wantErr:   depthMsg,
			wantStart: limit,
		},
		{
			name:      "depth limit+2",
			input:     func() string { return nested(limit+2, "") },
			wantErr:   depthMsg,
			wantStart: limit,
		},
		{
			name:      "depth 2*limit",
			input:     func() string { return nested(2*limit, "") },
			wantErr:   depthMsg,
			wantStart: limit,
		},
		{
			name:      "depth 1000",
			input:     func() string { return nested(1000, "") },
			wantErr:   depthMsg,
			wantStart: limit,
		},
		{
			name:      "depth limit+1 with spaces",
			input:     func() string { return nested(limit+1, " ") },
			wantErr:   depthMsg,
			wantStart: 2 * limit,
		},
		{
			name:      "depth limit+1 with and at each level",
			input:     func() string { return nestedAnd(limit + 1) },
			wantErr:   depthMsg,
			wantStart: limit * andPrefix,
		},
		{
			name:      "group at limit then group at limit+1",
			input:     func() string { return atLimit + " and " + nested(limit+1, "") },
			wantErr:   depthMsg,
			wantStart: len(atLimit+" and ") + limit,
		},
		{
			name:      "limit+1 open only",
			input:     func() string { return strings.Repeat("(", limit+1) },
			wantErr:   depthMsg,
			wantStart: limit,
		},
		{
			name:      "limit+1 open then item",
			input:     func() string { return strings.Repeat("(", limit+1) + nestItem },
			wantErr:   depthMsg,
			wantStart: limit,
		},

		// Before the limit, about 1.3M "(" overflowed the Go stack. That is a
		// fatal crash that recover cannot catch.
		{
			name:      "2M open only",
			input:     func() string { return strings.Repeat("(", 2_000_000) },
			wantErr:   depthMsg,
			wantStart: limit,
		},
		{
			name:      "2M open with spaces",
			input:     func() string { return strings.Repeat("( ", 2_000_000) },
			wantErr:   depthMsg,
			wantStart: 2 * limit,
		},
		{
			name:      "2M closed",
			input:     func() string { return nested(2_000_000, "") },
			wantErr:   depthMsg,
			wantStart: limit,
		},
		{
			name:      "2M with and at each level",
			input:     func() string { return nestedAnd(2_000_000) },
			wantErr:   depthMsg,
			wantStart: limit * andPrefix,
		},

		// Other errors at or under the limit are not changed into depth errors.
		{
			name:    "depth limit unclosed",
			input:   func() string { return strings.Repeat("(", limit) + nestItem },
			wantErr: "Expected ')'",
		},
		{
			name:    "depth limit open only",
			input:   func() string { return strings.Repeat("(", limit) },
			wantErr: "Expected a marker variable",
		},
		{
			name:    "depth limit empty group",
			input:   func() string { return strings.Repeat("(", limit) + ")" },
			wantErr: "Expected a marker variable",
		},
		{
			name:    "depth limit extra close",
			input:   func() string { return atLimit + ")" },
			wantErr: "Expected end of marker expression",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.input()
			m, err := Parse(input)
			if tt.wantErr == "" {
				require.NoError(t, err)
				if tt.wantString != "" {
					assert.Equal(t, tt.wantString, m.String())
				}
				return
			}

			require.Error(t, err)
			assert.Less(t, len(err.Error()), 1000, "error text is short")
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

// alternatingAndOr returns depth levels where "and" and "or" take turns:
// `(nestItem2 and (nestItem2 or (... nestItem)))`.
func alternatingAndOr(depth int) string {
	var b strings.Builder
	for i := range depth {
		op := " and "
		if i%2 == 1 {
			op = " or "
		}
		b.WriteString("(" + nestItem2 + op)
	}
	b.WriteString(nestItem)
	b.WriteString(strings.Repeat(")", depth))
	return b.String()
}

// A marker at the limit works after it parses: String() parses again to the
// same marker, and Evaluate, EvaluateUndecidable and Variables work.
func TestParse_NestingAtLimitAfterParse(t *testing.T) {
	const limit = pep508.MaxMarkerDepth
	posix39 := Environment{OsName: "posix", PythonVersion: "3.9"}
	nt39 := Environment{OsName: "nt", PythonVersion: "3.9"}
	posix37 := Environment{OsName: "posix", PythonVersion: "3.7"}

	tests := []struct {
		name     string
		input    string
		wantVars []string
		// wantParens is the number of "(" in String().
		wantParens int
		// The expected Evaluate result for each environment.
		wantPosix39 bool
		wantNt39    bool
		wantPosix37 bool
	}{
		{
			name:        "plain nesting",
			input:       nested(limit, ""),
			wantVars:    []string{"python_version"},
			wantParens:  0,
			wantPosix39: true,
			wantNt39:    true,
			wantPosix37: false,
		},
		{
			name:        "and at each level",
			input:       nestedAnd(limit),
			wantVars:    []string{"os_name", "python_version"},
			wantParens:  0,
			wantPosix39: true,
			wantNt39:    false,
			wantPosix37: false,
		},
		{
			// String() adds parentheses only for each "or" inside an "and".
			name:        "and and or take turns",
			input:       alternatingAndOr(limit),
			wantVars:    []string{"os_name", "python_version"},
			wantParens:  limit / 2,
			wantPosix39: true,
			wantNt39:    false,
			wantPosix37: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := Parse(tt.input)
			require.NoError(t, err)

			text := m.String()
			assert.Equal(t, tt.wantParens, strings.Count(text, "("), "parentheses in String()")
			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, text, again.String(), "String() is stable")

			assert.ElementsMatch(t, tt.wantVars, m.Variables())

			for _, c := range []struct {
				name string
				env  Environment
				want bool
			}{
				{name: "posix 3.9", env: posix39, want: tt.wantPosix39},
				{name: "nt 3.9", env: nt39, want: tt.wantNt39},
				{name: "posix 3.7", env: posix37, want: tt.wantPosix37},
			} {
				assert.Equal(t, c.want, m.Evaluate(c.env, nil), "Evaluate, %s", c.name)
				assert.Equal(t, c.want, again.Evaluate(c.env, nil), "Evaluate after String(), %s", c.name)
				got, _ := m.EvaluateUndecidable(c.env, nil)
				assert.Equal(t, c.want, got, "EvaluateUndecidable, %s", c.name)
			}
		})
	}
}
