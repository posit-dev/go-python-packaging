// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/race"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preprocess turns the content of a file into logical lines, as pip's
// req_file.preprocess does: it joins backslash continuations, removes
// comments, drops blank lines, trims each line and keeps the line number of
// the first physical line.
func TestPreprocess(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []logicalLine
	}{
		// Continuations.
		{
			name:    "no-space continuation joins with no separator",
			content: "foo==\\\n1.0",
			want:    []logicalLine{{text: "foo==1.0", line: 1}},
		},
		{
			name:    "space-before-backslash continuation preserves the space",
			content: "foo \\\n1.0",
			want:    []logicalLine{{text: "foo 1.0", line: 1}},
		},
		{
			name:    "CRLF continuation",
			content: "foo==\\\r\n1.0",
			want:    []logicalLine{{text: "foo==1.0", line: 1}},
		},

		// pip's join_lines guard (req_file.py:501): "if not line.endswith('\\')
		// or COMMENT_RE.match(line)". A physical line that ends in "\" is not a
		// continuation when it is a whole-line comment, that is, when its first
		// non-whitespace character is "#". Without this guard, the comment
		// "# TODO: pin this \" joins the next line "django", and the comment is
		// then removed with the "django" requirement that pip still installs.
		{
			name:    "whole-line comment ending in backslash does not swallow the next line",
			content: "# TODO: pin this \\\ndjango",
			want:    []logicalLine{{text: "django", line: 2}},
		},
		{
			name:    "indented whole-line comment ending in backslash does not swallow the next line",
			content: "  # c \\\nbar",
			want:    []logicalLine{{text: "bar", line: 2}},
		},
		{
			// Python's "\s" also matches a form feed and a vertical tab, but
			// Go's RE2 "\s" does not. Both also end a line, as in pip, so
			// "bar" is on line 3.
			name:    "form-feed-led whole-line comment ending in backslash does not swallow the next line",
			content: "\f# c \\\nbar",
			want:    []logicalLine{{text: "bar", line: 3}},
		},
		{
			name:    "vertical-tab-led whole-line comment ending in backslash does not swallow the next line",
			content: "\v# c \\\nbar",
			want:    []logicalLine{{text: "bar", line: 3}},
		},
		{
			name:    "regression: an inline comment ending in backslash still joins (not a whole-line comment)",
			content: "django # c \\\nfoo",
			want:    []logicalLine{{text: "django", line: 1}},
		},

		// Comments.
		{
			name:    "full-line comment is dropped entirely",
			content: "# a comment",
			want:    nil,
		},
		{
			name:    "inline comment preceded by whitespace is stripped",
			content: "foo # a comment",
			want:    []logicalLine{{text: "foo", line: 1}},
		},
		{
			name:    "bare hash not preceded by whitespace is content, not a comment",
			content: "git+https://h/p#egg=n",
			want:    []logicalLine{{text: "git+https://h/p#egg=n", line: 1}},
		},
		{
			name:    "inline comment preceded by a non-breaking space is stripped",
			content: "foo\u00a0# a comment",
			want:    []logicalLine{{text: "foo", line: 1}},
		},

		// Blank lines and whitespace.
		{
			name:    "blank lines are dropped",
			content: "foo\n\nbar",
			want: []logicalLine{
				{text: "foo", line: 1},
				{text: "bar", line: 3},
			},
		},
		{
			name:    "whitespace-only line is dropped",
			content: "foo\n   \nbar",
			want: []logicalLine{
				{text: "foo", line: 1},
				{text: "bar", line: 3},
			},
		},
		{
			name:    "leading whitespace is trimmed",
			content: "  foo",
			want:    []logicalLine{{text: "foo", line: 1}},
		},

		// Line numbers.
		{
			// Line 1 is a comment and line 2 is blank, so both are dropped.
			name:    "line number after dropped lines",
			content: "# c\n\nfoo",
			want:    []logicalLine{{text: "foo", line: 3}},
		},
		{
			// Lines 3 and 4 join, so the joined line has the number of line 3.
			// The next line keeps its own number, 5.
			name:    "line numbers after a continuation join",
			content: "# c\n\nfoo==\\\n1.0\nbar",
			want: []logicalLine{
				{text: "foo==1.0", line: 3},
				{text: "bar", line: 5},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := preprocess(tt.content, parseConfig{})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// preprocess expands "${NAME}" references after it joins lines and removes
// comments, as pip's expand_env_variables does. The expected values were
// checked with pip 21.2.4's req_file.preprocess, with the same environment.
func TestPreprocess_Env(t *testing.T) {
	env := map[string]string{
		"TOKEN":     "t",
		"EMPTY":     "",
		"USER_NAME": "u",
		"MY_VAR_1":  "v1",
		"1ABC":      "d",
		"HASH":      "a #b",
		"PAD":       " v ",
		"NESTED":    "${TOKEN}",
		"NL":        "a\nb",
		"SELF":      "${SELF}x",
		"DOLLAR":    "$",
		"SUFFIX":    "EN",
	}
	lookup := func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}

	cases := []struct {
		name    string
		content string
		cfg     parseConfig
		want    []logicalLine
	}{
		{
			name:    "set-nonempty var is substituted",
			content: "--index-url https://${TOKEN}@h/s",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "--index-url https://t@h/s", line: 1}},
		},
		{
			name:    "unset var is left literal",
			content: "${MISSING}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${MISSING}", line: 1}},
		},
		{
			name:    "set-but-empty var is left literal",
			content: "${EMPTY}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${EMPTY}", line: 1}},
		},
		{
			name:    "lowercase name is never expanded",
			content: "${token}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${token}", line: 1}},
		},
		{
			name:    "no env configured leaves everything literal",
			content: "${TOKEN}",
			cfg:     parseConfig{},
			want:    []logicalLine{{text: "${TOKEN}", line: 1}},
		},

		// More than one reference in a line.
		{
			name:    "two different vars in one line",
			content: "--index-url https://${USER_NAME}:${TOKEN}@h/s",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "--index-url https://u:t@h/s", line: 1}},
		},
		{
			name:    "same var two times",
			content: "${TOKEN}/${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t/t", line: 1}},
		},
		{
			name:    "set, unset and empty vars in one line",
			content: "${TOKEN} ${MISSING} ${EMPTY}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t ${MISSING} ${EMPTY}", line: 1}},
		},

		// The name.
		{
			name:    "digits and underscores in the name",
			content: "${MY_VAR_1}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "v1", line: 1}},
		},
		{
			name:    "name that starts with a digit",
			content: "${1ABC}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "d", line: 1}},
		},
		{
			name:    "mixed-case name is never expanded",
			content: "${Token}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${Token}", line: 1}},
		},
		{
			name:    "name with a space is not a reference",
			content: "${TOK EN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${TOK EN}", line: 1}},
		},
		{
			name:    "name with a dash is not a reference",
			content: "${TOKEN-x}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${TOKEN-x}", line: 1}},
		},
		{
			name:    "empty name is not a reference",
			content: "${}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${}", line: 1}},
		},

		// The "${" and "}" around the name.
		{
			name:    "var without braces is not a reference",
			content: "$TOKEN",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "$TOKEN", line: 1}},
		},
		{
			name:    "var without a closing brace is not a reference",
			content: "${TOKEN",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${TOKEN", line: 1}},
		},
		{
			name:    "dollar sign before a reference is kept",
			content: "$${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "$t", line: 1}},
		},
		{
			name:    "only the inner reference of nested braces is expanded",
			content: "${${TOKEN}}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${t}", line: 1}},
		},

		// The value.
		{
			// pip finds the references in the line before it replaces any, so
			// a reference that a value adds is not expanded.
			name:    "reference in a value is not expanded",
			content: "${NESTED}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${TOKEN}", line: 1}},
		},

		// pip replaces each reference of the line in order, and each replace
		// changes all copies in the line as it is then.
		{
			// After NESTED adds "${TOKEN}", the replace for TOKEN also
			// changes that copy.
			name:    "reference in a value that comes later in the line is expanded",
			content: "${NESTED} ${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t t", line: 1}},
		},
		{
			name:    "reference in a value that came earlier in the line is not expanded",
			content: "${TOKEN} ${NESTED}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t ${TOKEN}", line: 1}},
		},
		{
			// The second match of TOKEN replaces the copy that NESTED added.
			name:    "second match of a reference expands a copy from a value",
			content: "${TOKEN} ${NESTED} ${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t t t", line: 1}},
		},
		{
			name:    "unset vars around a value with a reference",
			content: "${MISSING} ${NESTED} ${MISSING}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${MISSING} ${TOKEN} ${MISSING}", line: 1}},
		},
		{
			name:    "value that holds its own reference",
			content: "${SELF}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${SELF}x", line: 1}},
		},
		{
			// Each match of SELF replaces every copy again.
			name:    "two matches of a value that holds its own reference",
			content: "${SELF} ${SELF}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${SELF}xx ${SELF}xx", line: 1}},
		},
		{
			// A value can make a reference with the text next to it, with no
			// "${" in the value.
			name:    "dollar value makes a reference with the text after it",
			content: "${DOLLAR}{TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${TOKEN}", line: 1}},
		},
		{
			name:    "reference made by a dollar value is expanded by a later match",
			content: "${TOKEN} ${DOLLAR}{TOKEN} ${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t t t", line: 1}},
		},
		{
			name:    "value of name characters completes a reference",
			content: "${TOK${SUFFIX}}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "${TOKEN}", line: 1}},
		},
		{
			name:    "reference completed by a value is expanded by a later match",
			content: "${TOK${SUFFIX}} ${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t t", line: 1}},
		},
		{
			// Whitespace is trimmed before the expansion.
			name:    "whitespace in a value is kept",
			content: "foo ${PAD}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "foo  v ", line: 1}},
		},
		{
			// Lines are split before the expansion.
			name:    "line break in a value does not split the line",
			content: "${NL}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "a\nb", line: 1}},
		},

		// The order of the preprocess steps.
		{
			// Comments are removed before the expansion.
			name:    "hash in a value does not start a comment",
			content: "foo ${HASH}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "foo a #b", line: 1}},
		},
		{
			name:    "reference in an inline comment is removed",
			content: "foo # ${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "foo", line: 1}},
		},
		{
			name:    "reference in a whole-line comment is removed",
			content: "# ${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    nil,
		},
		{
			// Lines are joined before the expansion.
			name:    "reference split by a continuation is expanded",
			content: "${TO\\\nKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "t", line: 1}},
		},
		{
			name:    "references on joined lines are expanded",
			content: "${TOKEN}\\\n${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want:    []logicalLine{{text: "tt", line: 1}},
		},
		{
			name:    "reference on line 2 keeps its line number",
			content: "foo\n${TOKEN}",
			cfg:     parseConfig{env: lookup},
			want: []logicalLine{
				{text: "foo", line: 1},
				{text: "t", line: 2},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := preprocess(c.content, c.cfg)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

// expandEnv replaces references in one pass when pip's order gives the same
// result, so a long line of references takes linear time. Only when a value
// makes a new reference does it follow pip's order step by step, and then
// over maxOrderedEnvRefs references, or over maxEnvGrowth bytes of growth, is
// an error.
func TestPreprocess_EnvLimits(t *testing.T) {
	env := map[string]string{
		"TOKEN":  "t",
		"NESTED": "${TOKEN}",
		"DOUBLE": "${DOUBLE}${DOUBLE}",
	}
	cfg := parseConfig{env: func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}}

	tests := []struct {
		name    string
		content string
		want    []logicalLine
		// wantErr is a part of the error text. A row with wantErr expects an
		// error.
		wantErr string
	}{
		{
			// This is far over maxOrderedEnvRefs, so it must take the
			// one-pass path.
			name:    "many references with plain values",
			content: strings.Repeat("${TOKEN}", 100_000),
			want:    []logicalLine{{text: strings.Repeat("t", 100_000), line: 1}},
		},
		{
			name:    "pip's order at the reference limit",
			content: "${NESTED}" + strings.Repeat(" ${TOKEN}", maxOrderedEnvRefs-1),
			want:    []logicalLine{{text: "t" + strings.Repeat(" t", maxOrderedEnvRefs-1), line: 1}},
		},
		{
			name:    "pip's order over the reference limit",
			content: "foo\n${NESTED}" + strings.Repeat(" ${TOKEN}", maxOrderedEnvRefs),
			wantErr: "line 2: an environment variable value makes a new ${NAME} reference, and the line has more than 100 references",
		},
		{
			// The joined line starts on line 2, so the error names line 2.
			name: "pip's order over the reference limit, in a line joined from two lines",
			content: "foo\n${NESTED}\\\n" +
				strings.Repeat(" ${TOKEN}", maxOrderedEnvRefs) + "\nbar\n",
			wantErr: "line 2: an environment variable value makes a new ${NAME} reference",
		},
		{
			// A last line that ends with "\" is expanded after the loop over
			// the lines, so its error has its own return.
			name:    "pip's order over the reference limit, on a last line that ends with a backslash",
			content: "foo\n${NESTED}" + strings.Repeat(" ${TOKEN}", maxOrderedEnvRefs) + "\\",
			wantErr: "line 2: an environment variable value makes a new ${NAME} reference",
		},
		{
			name:    "pip's order at the reference limit, on a last line that ends with a backslash",
			content: "foo\n${NESTED}" + strings.Repeat(" ${TOKEN}", maxOrderedEnvRefs-1) + "\\",
			want: []logicalLine{
				{text: "foo", line: 1},
				{text: "t" + strings.Repeat(" t", maxOrderedEnvRefs-1), line: 2},
			},
		},
		{
			// "${NESTED} ${TOKEN}" is 18 bytes, and the replace of NESTED
			// makes the line 1 byte shorter. So the two passes read
			// 2*maxOrderedEnvWork/2 - 1 bytes.
			name:    "pip's order just under the work limit",
			content: "${NESTED} ${TOKEN}" + strings.Repeat("x", maxOrderedEnvWork/2-18),
			want:    []logicalLine{{text: "t t" + strings.Repeat("x", maxOrderedEnvWork/2-18), line: 1}},
		},
		{
			// The two passes read maxOrderedEnvWork + 1 bytes.
			name:    "pip's order just over the work limit",
			content: "foo\n${NESTED} ${TOKEN}" + strings.Repeat("x", maxOrderedEnvWork/2-17),
			wantErr: "line 2: an environment variable value makes a new ${NAME} reference, and the line is too long: " +
				"pip's order reads more than 16777216 bytes",
		},
		{
			// Checked with pip 21.2.4.
			name:    "value that doubles its own reference, two times",
			content: "${DOUBLE} ${DOUBLE}",
			want: []logicalLine{{
				text: "${DOUBLE}${DOUBLE}${DOUBLE}${DOUBLE} ${DOUBLE}${DOUBLE}${DOUBLE}${DOUBLE}",
				line: 1,
			}},
		},
		{
			// Each match doubles all copies, so 30 matches would make 2^30
			// copies. pip does not stop.
			name:    "value that doubles its own reference, many times",
			content: "foo\n" + strings.Repeat("${DOUBLE}", 30),
			wantErr: "line 2: expanding environment variables makes the line longer than",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := preprocess(tt.content, cfg)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// pip's order reads the whole line once for each reference, so a long line
// needs maxOrderedEnvWork. Found by review: 100 references on a 16 MiB line
// allocated 1.6 GB, and on a 64 MiB line about 6.5 GB.
func TestExpandEnv_LongLineInPipsOrder(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	// A has the value "${V0}", which makes a new reference, so expandEnv must
	// use pip's order. Each of the other references has a different name, so
	// each pass copies the line.
	var b strings.Builder
	b.WriteString("${A}")
	for i := range maxOrderedEnvRefs - 1 {
		b.WriteString("${V" + strconv.Itoa(i) + "}")
	}
	b.WriteString(strings.Repeat("x", 16<<20))
	line := b.String()
	lookup := func(name string) (string, bool) {
		if name == "A" {
			return "${V0}", true
		}
		return "v", true
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := expandEnv(line, lookup, maxEnvExpansion)
	runtime.ReadMemStats(&after)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "pip's order reads more than 16777216 bytes")
	// The one-pass expansion copies the line once, before expandEnv knows
	// that it needs pip's order.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(100<<20), "bytes allocated")
}

func TestWithEnv(t *testing.T) {
	lookup := func(name string) (string, bool) {
		return "v", true
	}

	var cfg parseConfig
	opt := WithEnv(lookup)
	opt(&cfg)

	require.NotNil(t, cfg.env)
	v, ok := cfg.env("ANYTHING")
	assert.True(t, ok)
	assert.Equal(t, "v", v)

	got, err := preprocess("${X}", cfg)
	require.NoError(t, err)
	assert.Equal(t, []logicalLine{{text: "v", line: 1}}, got)
}

// ${NAME} expansion may add at most maxEnvExpansion bytes to one file, in all
// its lines. The one-pass expansion had no limit: found by review, a 256 KB
// line of "${A}" with a 4 KB value made a 256 MB line.
func TestParse_EnvExpansionLimit(t *testing.T) {
	const valueLen = 4096
	value := strings.Repeat("x", valueLen)
	lookup := func(string) (string, bool) { return value, true }
	// Each "${A}" (4 bytes) adds valueLen-4 bytes.
	perRef := valueLen - len("${A}")
	atLimit := maxEnvExpansion / perRef

	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "one line at the limit", content: strings.Repeat("${A}", atLimit)},
		{
			name:    "one line over the limit",
			content: strings.Repeat("${A}", atLimit+1),
			wantErr: "line 1: expanding environment variables adds too many bytes: the file would grow by more than 16777216 bytes",
		},
		{
			// The limit counts all the lines of the file.
			name:    "many lines over the limit",
			content: strings.Repeat("${A}\n", atLimit+1),
			wantErr: fmt.Sprintf("line %d: expanding environment variables adds too many bytes", atLimit+1),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.content, WithEnv(lookup))
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// expandEnv checks the length of the one-pass result before it builds it, so a
// line over the limit does not allocate the result first.
func TestExpandEnv_OverLimitDoesNotBuildTheResult(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	value := strings.Repeat("x", 4096)
	lookup := func(string) (string, bool) { return value, true }
	line := strings.Repeat("${A}", 65_536) // 256 KB; the result would be 256 MB

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := expandEnv(line, lookup, maxEnvExpansion)
	runtime.ReadMemStats(&after)

	assert.ErrorIs(t, err, errEnvExpansion)
	// The match indexes of the 65,536 references take about 10 MB, before the
	// check. The result would take 256 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20), "bytes allocated")
}

// pip's order also stays within maxGrowth.
func TestExpandEnv_PipsOrderWithinMaxGrowth(t *testing.T) {
	env := map[string]string{"NESTED": "${TOKEN}", "TOKEN": "ttttttttt"}
	lookup := func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
	// The line and the one-pass result "${TOKEN} ttttttttt" are both 18 bytes,
	// but pip's order gives "ttttttttt ttttttttt", 19 bytes.
	line := "${NESTED} ${TOKEN}"

	got, err := expandEnv(line, lookup, 1)
	require.NoError(t, err)
	assert.Equal(t, "ttttttttt ttttttttt", got)

	_, err = expandEnv(line, lookup, 0)
	assert.ErrorIs(t, err, errEnvExpansion)
}

// A lookup can give a different result each time, as os.LookupEnv can when
// another goroutine calls os.Setenv. Parse uses one value for every
// reference to a name, so the 16 MiB budget counts the growth of the line
// that it writes. Each row has 100 references to A, and a value of 1 MiB
// for A from the call given by setAt.
func TestParse_EnvLookupThatChangesStaysWithinBudget(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	refs := strings.Repeat("${A}", 100)

	// fullUnset is maxUnsetEnvNames unset names. After them, expandEnv keeps
	// no more unset names for the line, so it looks A up at each reference.
	var b strings.Builder
	for i := range maxUnsetEnvNames {
		fmt.Fprintf(&b, "${N%d}", i)
	}
	fullUnset := b.String()

	tests := []struct {
		name   string
		prefix string // text before the references to A
		setAt  int    // the first call for A that gives the value
		// wantCalls is the number of lookups of A.
		wantCalls int
		wantErr   bool
	}{
		{
			// A is kept as unset after the first call, so the later value is
			// never used, and the line does not change.
			name:      "unset at the first lookup",
			setAt:     100,
			wantCalls: 1,
		},
		{
			// The one value is used for all 100 references: 100 MiB.
			name:      "set at the first lookup",
			setAt:     1,
			wantCalls: 1,
			wantErr:   true,
		},
		{
			// A is looked up at each reference, and the 100th call gives the
			// value. The value is then used for all 100 references, and their
			// growth is counted: 100 MiB.
			name:      "set at a later lookup",
			prefix:    fullUnset,
			setAt:     100,
			wantCalls: 100,
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			lookup := func(name string) (string, bool) {
				if name != "A" {
					return "", false
				}
				calls++
				if calls < tt.setAt {
					return "", false
				}
				return big, true
			}
			value := tt.prefix + refs
			f, err := Parse("foo==1 --config-settings=k="+value, WithEnv(lookup))
			assert.Equal(t, tt.wantCalls, calls, "lookups of A")
			if tt.wantErr {
				require.ErrorIs(t, err, ErrInvalidRequirementsFile)
				assert.ErrorIs(t, err, errEnvExpansion)
				return
			}
			require.NoError(t, err)
			reqs := f.Requirements()
			require.Len(t, reqs, 1)
			require.Len(t, reqs[0].Options, 1)
			assert.Equal(t, "k="+value, reqs[0].Options[0].Value, "pip keeps a reference to an unset name")
		})
	}
}

// When there are more unset names than expandEnv keeps, it looks a name up
// again at each reference, and a later lookup can give a value. The growth
// check must then count every reference to that name, not only the
// references after the lookup that gave the value.
func TestExpandEnv_LookupThatChangesAfterTheUnsetNamesAreFull(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	xCalls := 0
	lookup := func(name string) (string, bool) {
		if name != "X" {
			return "", false
		}
		xCalls++
		if xCalls < 100 {
			return "", false
		}
		return big, true
	}
	var b strings.Builder
	for i := range maxUnsetEnvNames + 10 {
		fmt.Fprintf(&b, "${N%d}", i)
	}
	b.WriteString(strings.Repeat("${X}", 100))

	_, err := expandEnv(b.String(), lookup, maxEnvExpansion)
	assert.ErrorIs(t, err, errEnvExpansion)
	assert.Equal(t, 100, xCalls, "X is not kept as unset, so it is looked up at each reference")
}

// expandEnv looks up each name once per line, also a name that is unset or
// empty, so a line of many references to one name calls lookup once.
func TestExpandEnv_LooksUpEachNameOnce(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value string
		set   bool
	}{
		{"unset", "", false},
		{"empty", "", true},
		{"set", "v", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			lookup := func(string) (string, bool) {
				calls++
				return tt.value, tt.set
			}
			line := strings.Repeat("${A}", 100_000) + "${B}"
			_, err := expandEnv(line, lookup, maxEnvExpansion)
			require.NoError(t, err)
			assert.Equal(t, 2, calls, "one lookup for A and one for B")
		})
	}
}
