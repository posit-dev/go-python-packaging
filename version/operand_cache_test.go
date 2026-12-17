// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"reflect"
	"sync"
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
		// For "~=", operands that are not canonical, so that the prefix that
		// compatibleLen finds is checked against the prefix that Check makes.
		"1.0.c1", "1.0.r1", "01.02.03", "1.0-rc1", "1.0RC1", "1!2.0rc1", "2.2.post1.dev3",
	}
	operators := []string{"", "=", "==", "!=", "<", "<=", ">", ">=", "~=", "==="}
	versions := sampledGrid(t, 499)

	built := 0
	for _, op := range operators {
		for _, oprd := range operands {
			s, err := NewSpecifier(op + oprd)
			if err != nil {
				continue // not a valid specifier, so there is nothing to cache
			}
			built++
			if op == "===" {
				require.Zero(t, s.key, "=== has no version to cache")
				require.Empty(t, s.norm, "=== has no version to cache")
			} else {
				require.True(t, s.key.has(operandParsed), "%s%s must cache its operand", op, oprd)
				require.NotEmpty(t, s.norm, "%s%s must cache its canonical operand", op, oprd)
			}
			uncached := s
			uncached.key = operandKey{}
			uncached.norm = ""
			uncached.cache = nil
			require.Equal(t, uncached.PreReleases(), s.PreReleases(), "%s%s: PreReleases", op, oprd)
			gotOp, gotOperand := s.canonicalSpec()
			wantOp, wantOperand := uncached.canonicalSpec()
			require.Equal(t, wantOp+wantOperand, gotOp+gotOperand, "%s%s: canonicalSpec", op, oprd)
			for _, v := range versions {
				if got, want := s.Check(v), uncached.Check(v); got != want {
					t.Fatalf("(%s%s).Check(%q) is %v with the cached operand, %v without", op, oprd, v.Original(), got, want)
				}
			}
		}
	}
	// Most pairs are valid. A low count means the table stopped testing.
	require.Greater(t, built, 200)
}

// For "~=", newSpecifier finds the prefix one time, so that Check does not
// parse it on each call. canonicalCompatibleLen finds it with no allocation
// for a canonical operand, and must agree with parsedCompatibleLen, which
// finds it as Check did before. TestSpecifierCachedOperandMatchesParse shows
// that Check gives the same results with the prefix and without it.
func TestCompatibleLen(t *testing.T) {
	for _, tc := range []struct{ operand, prefix string }{
		{"2.2", "2"},
		{"2.2.0", "2.2"},
		{"1.2.3.4.5.6.7", "1.2.3.4.5.6"},
		{"1.0a1", "1"},
		{"1.0rc1", "1"},
		{"2.2.post1", "2"},
		{"2.2.post1.dev3", "2"},
		{"2.2.dev3", "2"},
		{"1!2.0", "1!2"},
		{"1!2.0rc1", "1!2"},
		{"4294967296.1", "4294967296"},
	} {
		s, err := NewSpecifier("~=" + tc.operand)
		require.NoError(t, err, tc.operand)
		require.Equal(t, tc.operand, s.norm, "the operand is canonical")
		assert.Equal(t, tc.prefix, s.norm[:s.key.compatLen], tc.operand)
		assert.Equal(t, parsedCompatibleLen(tc.operand, s.norm), canonicalCompatibleLen(s.norm), tc.operand)
	}

	// Operands that are not canonical use parsedCompatibleLen.
	for _, tc := range []struct{ operand, prefix string }{
		{"01.02.03", "1.2"},
		{"1.0-1", "1"},
		// packaging's _is_not_suffix does not know "c1", so only "c1" is
		// removed, and the prefix keeps the "0".
		{"1.0.c1", "1.0"},
		// The prefix "0!v1" does not parse, so Check makes it on each call.
		{"v1.0", ""},
	} {
		s, err := NewSpecifier("~=" + tc.operand)
		require.NoError(t, err, tc.operand)
		assert.Equal(t, tc.prefix, s.norm[:s.key.compatLen], tc.operand)
	}

	// The operator functions use compatLen only for "~=".
	for _, op := range []string{"==", ">=", "!="} {
		s, err := NewSpecifier(op + "2.2")
		require.NoError(t, err)
		assert.Zero(t, s.key.compatLen, op)
	}
}

// Copies of a Specifier share its operand cache, also through And, so
// goroutines that Check one new set fill it at the same time. The operands
// cannot be packed, so Check uses the cache. Run it with -race.
func TestSpecifierOperandCacheConcurrent(t *testing.T) {
	versions := []string{"1!1.1", "1!1.0+abc", "1!1.0+abd", "1!1.2.3.4.5.6.7.9", "1.5"}
	want := []bool{true, false, true, false, false}
	for range 20 {
		ss, err := NewSpecifiers(">=1!1.0,!=1!1.0+abc,<1!1.2.3.4.5.6.7.8")
		require.NoError(t, err)
		and, err := ss.And(ss)
		require.NoError(t, err)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for g := range 16 {
			set := ss
			if g%2 == 1 {
				set = and
			}
			v := MustParse(versions[g%len(versions)])
			wg.Go(func() {
				<-start
				assert.Equal(t, want[g%len(versions)], set.Check(v), v.Original())
			})
		}
		close(start)
		wg.Wait()
	}
}
