// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strconv"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shlexSplit stops at the word over its limit. Every word counts, also a
// word that is not an option.
func TestShlexSplit_WordLimit(t *testing.T) {
	words, err := shlexSplitMax("a 'b c' d", 3)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b c", "d"}, words)

	_, err = shlexSplitMax("a 'b c' d e", 3)
	require.ErrorIs(t, err, ErrInvalidRequirementsFile)
	assert.Contains(t, err.Error(), "the line has more than 3 words")

	// Whitespace is not a word.
	_, err = shlexSplitMax("a b c        ", 3)
	require.NoError(t, err)
}

// An option line or the options of a requirement may have at most
// maxLineWords words. Before, words that are not options were never counted:
// 64 MB of "-a x x x ..." used 1.83 GB, and "foo -- x x x ..." did the same.
func TestParse_LineWordLimit(t *testing.T) {
	atLimit := strings.Repeat(" x", maxLineWords-1)
	tests := []struct {
		name    string
		line    string
		wantErr bool
	}{
		{name: "option line at the limit", line: "-a" + atLimit},
		{name: "option line over the limit", line: "-a" + atLimit + " x", wantErr: true},
		{name: "options of a requirement at the limit", line: "foo --" + atLimit},
		{name: "options of a requirement over the limit", line: "foo --" + atLimit + " x", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.line)
			if tt.wantErr {
				require.ErrorIs(t, err, ErrInvalidRequirementsFile)
				assert.Contains(t, err.Error(), "line 1: ")
				assert.Contains(t, err.Error(), "more than 400000 words")
				return
			}
			require.NoError(t, err)
		})
	}

	// A line within both option limits fits: the options of an option line
	// with "-e", and the options of its target. Each option has a value.
	full := strings.Repeat("--index-url x ", maxLineOptions-1) + "-e ./pkg" +
		strings.Repeat(" --hash sha256:abababababababababababababababababababababababababababababababab", maxLineOptions)
	f, err := Parse(full)
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	// A 32 MB line stops at the limit. It allocates about 70 MB: the line is
	// copied a few times, and 400,000 words are split. Without the limit, it
	// allocated more than 900 MB.
	long := "-a" + strings.Repeat(" x", 16<<20)
	allocbudget.CheckMaxBytes(t, 128<<20, func() {
		_, err := Parse(long)
		require.Error(t, err)
	})
}

// eggName reads the fragment up to the first "egg=". Before, it split the
// whole fragment: 32 MB of "&" used 558 MB.
func TestEggName_LongFragment(t *testing.T) {
	assert.Equal(t, "foo", eggName("https://h/a#egg=foo&"+strings.Repeat("&", 1000)))
	raw := "https://h/a#" + strings.Repeat("&", 32<<20)
	// The bound is loose because CheckMaxBytes also counts the allocations of
	// other goroutines. Before, this allocated more than 500 MB.
	allocbudget.CheckMaxBytes(t, 1<<20, func() { assert.Empty(t, eggName(raw)) })
}

// WithEnv does not keep the names of unset variables. Before, it kept a map
// entry for each distinct name before it saw that no name was set: 32 MB of
// distinct unset names used 430 MB.
func TestWithEnv_UnsetNamesNotKept(t *testing.T) {
	var b strings.Builder
	for i := range 1_000_000 {
		b.WriteString("${N" + strconv.Itoa(i) + "}")
	}
	line := "foo --x=" + b.String()
	lookups := 0
	env := WithEnv(func(string) (string, bool) { lookups++; return "", false })
	// The line is about 10 MB. Parse copies it a few times.
	allocbudget.CheckMaxBytes(t, 96<<20, func() {
		_, err := Parse(line, env)
		require.NoError(t, err)
	})
	assert.Equal(t, 1_000_000, lookups)
}

// The ${NAME} budget counts the bytes that lines grow by. A line that gets
// shorter does not give bytes back to the lines after it. The error names
// the budget that was in force.
func TestWithEnv_BudgetCountsGrowthOnly(t *testing.T) {
	env := WithEnv(func(name string) (string, bool) {
		switch name {
		case "LONG_NAME_THAT_IS_REPLACED_BY_ONE_BYTE":
			return "a", true
		case "B":
			return strings.Repeat("b", 20), true
		}
		return "", false
	})
	limits := withFlattenLimits(flattenLimits{entries: 1 << 30, includes: 1 << 30, envBudget: 10, bytesLeft: 1 << 30})

	// The first line shrinks by 40 bytes, and the second grows by 16. Before,
	// the 40 bytes went back to the budget, so the file passed.
	content := "${LONG_NAME_THAT_IS_REPLACED_BY_ONE_BYTE}\n${B}\n"
	_, err := Parse(content, env, limits)
	require.ErrorIs(t, err, errEnvExpansion)
	assert.Contains(t, err.Error(), "the file would grow by more than 10 bytes")

	// A file whose lines only shrink is not over the budget.
	_, err = Parse(strings.Repeat("${LONG_NAME_THAT_IS_REPLACED_BY_ONE_BYTE}\n", 10), env, limits)
	require.NoError(t, err)
}

// The bytes left under the byte limit of Flatten count the net change: a line
// that gets shorter gives bytes back to the lines after it, because Flatten
// counts the expanded size of the files. When bytesLeft is smaller than the
// expansion budget, an expansion over it is errIncludedBytes.
func TestWithEnv_BytesLeftCountsNetChange(t *testing.T) {
	env := WithEnv(func(name string) (string, bool) {
		switch name {
		case "LONG_NAME_THAT_IS_REPLACED_BY_ONE_BYTE":
			return "a", true
		case "B":
			return strings.Repeat("b", 20), true
		}
		return "", false
	})
	limits := withFlattenLimits(flattenLimits{entries: 1 << 30, includes: 1 << 30, envBudget: 1 << 20, bytesLeft: 10})

	// The first line shrinks by 40 bytes, and the second grows by 16. The net
	// change is -24 bytes, which is under the 10 bytes left.
	_, err := Parse("${LONG_NAME_THAT_IS_REPLACED_BY_ONE_BYTE}\n${B}\n", env, limits)
	require.NoError(t, err)

	// With no line before it that gets shorter, 16 bytes are over the 10.
	_, err = Parse("${B}\n", env, limits)
	require.ErrorIs(t, err, errIncludedBytes)
	require.NotErrorIs(t, err, errEnvExpansion)

	// When the expansion budget is the smaller one, it gives the error.
	limits = withFlattenLimits(flattenLimits{entries: 1 << 30, includes: 1 << 30, envBudget: 10, bytesLeft: 100})
	_, err = Parse("${B}\n", env, limits)
	require.ErrorIs(t, err, errEnvExpansion)
	require.NotErrorIs(t, err, errIncludedBytes)
}
