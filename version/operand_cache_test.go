// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Check uses two shortcuts that save a parse on each call: the operandKey and
// canonical operand that newSpecifier computed, and publicVersion, which returns a version with no
// local segment as it is. These tests hold each shortcut to the parse it
// replaces.

// sampledGrid is every step-th version of the packed grid, which has 338,688.
// The steps used here, 37 and 499, still reach every epoch, release, pre,
// post, dev and local value of the grid.
func sampledGrid(tb testing.TB, step int) []Version {
	tb.Helper()
	grid := gridVersions(tb)
	out := make([]Version, 0, len(grid)/step+1)
	for i := 0; i < len(grid); i += step {
		out = append(out, grid[i])
	}
	return out
}

func TestPublicVersionMatchesReparse(t *testing.T) {
	for _, v := range sampledGrid(t, 37) {
		got, ok := v.publicVersion()
		want, wantOK := parseOperand(v.Public())
		require.Equal(t, wantOK, ok, v.Original())
		// original is the text that was parsed, which is all that may differ.
		got.original, want.original = "", ""
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("publicVersion of %q is %q, but Parse(Public()) is %q", v.Original(), got, want)
		}
	}

	_, ok := Version{}.publicVersion()
	assert.False(t, ok, "a zero-value Version has no public version")
}

func TestSpecifierCachedOperandMatchesParse(t *testing.T) {
	operands := []string{
		"0", "1", "1.0", "1.0.0", "01.0", "v1.0", "1.0.*", "1.*", "0!1.0", "1!1.0", "1!1.*",
		"1.0a1", "1.0A1", "1.0b2", "1.0rc1", "1.0c1", "1.0pre1", "1.0.dev1", "1.0dev", "1.0.post1",
		"1.0-1", "1.0.post1.dev2", "1.0a1.post1.dev1", "1.0+abc", "1.0+abc.1", "1.0+1", "2.31.0.20240406",
		"1.2.3.4.5.6.7", "4294967296.1", "1.0a1048576",
	}
	operators := []string{"", "=", "==", "!=", "<", "<=", ">", ">=", "~=", "==="}
	versions := sampledGrid(t, 499)

	built := 0
	for _, op := range operators {
		for _, operand := range operands {
			s, err := NewSpecifier(op + operand)
			if err != nil {
				continue // not a valid specifier, so there is nothing to cache
			}
			built++
			if op == "===" {
				require.Zero(t, s.key, "=== has no version to cache")
				require.Empty(t, s.norm, "=== has no version to cache")
			} else {
				require.True(t, s.key.has(operandParsed), "%s%s must cache its operand", op, operand)
				require.NotEmpty(t, s.norm, "%s%s must cache its canonical operand", op, operand)
			}
			uncached := s
			uncached.key = operandKey{}
			uncached.norm = ""
			uncached.cache = nil
			require.Equal(t, uncached.PreReleases(), s.PreReleases(), "%s%s: PreReleases", op, operand)
			gotOp, gotOperand := s.canonicalSpec()
			wantOp, wantOperand := uncached.canonicalSpec()
			require.Equal(t, wantOp+wantOperand, gotOp+gotOperand, "%s%s: canonicalSpec", op, operand)
			for _, v := range versions {
				if got, want := s.Check(v), uncached.Check(v); got != want {
					t.Fatalf("(%s%s).Check(%q) is %v with the cached operand, %v without", op, operand, v.Original(), got, want)
				}
			}
		}
	}
	// Most pairs are valid. A low count means the table stopped testing.
	require.Greater(t, built, 200)
}
