// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A number in a version may have at most maxNumberDigits digits, the same
// default limit as Python's int().
func TestParse_NumberDigitLimit(t *testing.T) {
	atLimit := "1" + strings.Repeat("0", maxNumberDigits-1)
	overLimit := atLimit + "0"
	// zerosThenOne has maxNumberDigits+1 digits, but its value is 1.
	zerosThenOne := strings.Repeat("0", maxNumberDigits) + "1"

	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "release part at the limit", input: atLimit},
		{name: "release part over the limit", input: overLimit, wantErr: true},
		{name: "second release part over the limit", input: "1." + overLimit, wantErr: true},
		{name: "epoch at the limit", input: atLimit + "!1.0"},
		{name: "epoch over the limit", input: overLimit + "!1.0", wantErr: true},
		{name: "pre-release number over the limit", input: "1.0a" + overLimit, wantErr: true},
		{name: "post-release number over the limit", input: "1.0.post" + overLimit, wantErr: true},
		{name: "implicit post-release number over the limit", input: "1.0-" + overLimit, wantErr: true},
		{name: "dev number over the limit", input: "1.0.dev" + overLimit, wantErr: true},
		{name: "numeric local segment at the limit", input: "1.0+" + atLimit},
		{name: "numeric local segment over the limit", input: "1.0+abc." + overLimit, wantErr: true},
		{name: "numeric local segment after a dash over the limit", input: "1.0+abc-" + overLimit, wantErr: true},
		{
			// packaging keeps a local segment that is not all digits as a
			// string, so it has no digit limit.
			name:  "alphanumeric local segment is not limited",
			input: "1.0+a" + overLimit,
		},
		{
			// The digits are counted as written, as Python's int() counts them.
			name:    "leading zeros count",
			input:   strings.Repeat("0", maxNumberDigits) + "1",
			wantErr: true,
		},

		// The results of the rows below were checked with packaging 24.1 on
		// Python 3.13, where int() has the same limit.

		// At the limit, for the numbers above that have only a row over it.
		{
			name:  "pre-release number at the limit",
			input: "1.0a" + atLimit,
		},
		{
			name:  "post-release number at the limit",
			input: "1.0.post" + atLimit,
		},
		{
			name:  "implicit post-release number at the limit",
			input: "1.0-" + atLimit,
		},
		{
			name:  "dev number at the limit",
			input: "1.0.dev" + atLimit,
		},

		// Other spellings of the pre-release, post-release and dev parts.
		{
			name:    "alpha spelling over the limit",
			input:   "1.0alpha" + overLimit,
			wantErr: true,
		},
		{
			name:    "beta spelling with a dot over the limit",
			input:   "1.0.beta" + overLimit,
			wantErr: true,
		},
		{
			name:    "rc spelling over the limit",
			input:   "1.0rc" + overLimit,
			wantErr: true,
		},
		{
			name:    "c spelling over the limit",
			input:   "1.0c" + overLimit,
			wantErr: true,
		},
		{
			name:    "pre spelling with a dash over the limit",
			input:   "1.0-pre" + overLimit,
			wantErr: true,
		},
		{
			name:    "rev spelling over the limit",
			input:   "1.0.rev" + overLimit,
			wantErr: true,
		},
		{
			name:    "r spelling over the limit",
			input:   "1.0r" + overLimit,
			wantErr: true,
		},
		{
			name:    "post with an underscore over the limit",
			input:   "1.0_post" + overLimit,
			wantErr: true,
		},
		{
			name:    "dev with a dash over the limit",
			input:   "1.0-dev" + overLimit,
			wantErr: true,
		},

		// Later release parts.
		{
			name:    "third release part over the limit",
			input:   "1.2." + overLimit,
			wantErr: true,
		},
		{
			// The limit is for each number, not for the whole release.
			name:  "two release parts at the limit",
			input: atLimit + "." + atLimit,
		},

		// Text around the version.
		{
			name:  "leading v at the limit",
			input: "v" + atLimit,
		},
		{
			name:    "leading v over the limit",
			input:   "v" + overLimit,
			wantErr: true,
		},
		{
			name:    "whitespace around a number over the limit",
			input:   "  " + overLimit + "\t",
			wantErr: true,
		},

		// Local segments.
		{
			name:    "single numeric local segment over the limit",
			input:   "1.0+" + overLimit,
			wantErr: true,
		},
		{
			name:    "numeric local segment before text over the limit",
			input:   "1.0+" + overLimit + ".abc",
			wantErr: true,
		},
		{
			name:    "numeric local segment after an underscore over the limit",
			input:   "1.0+abc_" + overLimit,
			wantErr: true,
		},
		{
			name:    "upper-case local text, then a numeric segment over the limit",
			input:   "1.0+ABC." + overLimit,
			wantErr: true,
		},

		// Leading zeros count in each kind of number.
		{
			name:    "leading zeros in a local segment",
			input:   "1.0+" + zerosThenOne,
			wantErr: true,
		},
		{
			name:    "leading zeros in a pre-release number",
			input:   "1.0a" + zerosThenOne,
			wantErr: true,
		},
		{
			name:    "leading zeros in an epoch",
			input:   zerosThenOne + "!1.0",
			wantErr: true,
		},

		{
			// No single number is over the limit, so the version is valid,
			// although it has about 30,000 digits.
			name: "every number at the limit",
			input: atLimit + "!" + atLimit + "." + atLimit + "a" + atLimit +
				".post" + atLimit + ".dev" + atLimit + "+" + atLimit,
		},
		{
			// Before the limit, this allocated GBs in math/big.
			name:    "a million digits",
			input:   "1" + strings.Repeat("7", 1_000_000),
			wantErr: true,
		},
	}

	// Parse must reject a long number before math/big reads it. Without the
	// limit, "a million digits" allocates about 2 GB, but takes less than 1 s
	// on a fast machine, so this checks the bytes allocated, not the time. The
	// largest row allocates about 350 KB, also under -race.
	const maxAlloc = 4 << 20

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := Parse(tt.input)
			runtime.ReadMemStats(&after)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(maxAlloc), "bytes allocated")
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Less(t, len(err.Error()), 1000, "error text is short")
			want := "a number has more than 4300 digits"
			if len(tt.input) > MaxVersionLen {
				want = "longer than 65536 bytes"
			}
			assert.Contains(t, err.Error(), want)
		})
	}
}

// The version of a specifier goes through Parse, so the same limit applies,
// for each operator and each number of the version. The results match
// packaging 24.1 on Python 3.13, where int() has the same limit.
func TestNewSpecifiers_NumberDigitLimit(t *testing.T) {
	atLimit := strings.Repeat("1", maxNumberDigits)
	overLimit := atLimit + "1"

	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		// The release segment.
		{
			name:  "second release part at the limit",
			input: ">=1." + atLimit,
		},
		{
			name:    "second release part over the limit",
			input:   ">=1." + overLimit,
			wantErr: true,
		},
		{
			name:  "first release part at the limit",
			input: ">=" + atLimit,
		},
		{
			name:    "first release part over the limit",
			input:   ">=" + overLimit,
			wantErr: true,
		},
		{
			// The digits are counted as written, as Python's int() counts them.
			name:    "leading zeros count",
			input:   "==" + strings.Repeat("0", maxNumberDigits) + "1",
			wantErr: true,
		},

		// Each operator.
		{
			name:    "equal over the limit",
			input:   "==" + overLimit,
			wantErr: true,
		},
		{
			name:    "not equal over the limit",
			input:   "!=" + overLimit,
			wantErr: true,
		},
		{
			name:    "less than over the limit",
			input:   "<" + overLimit,
			wantErr: true,
		},
		{
			name:    "less than or equal over the limit",
			input:   "<=" + overLimit,
			wantErr: true,
		},
		{
			name:    "greater than over the limit",
			input:   ">" + overLimit,
			wantErr: true,
		},
		{
			name:  "compatible release at the limit",
			input: "~=1." + atLimit,
		},
		{
			name:    "compatible release over the limit",
			input:   "~=1." + overLimit,
			wantErr: true,
		},
		{
			// The ".*" is removed before Parse.
			name:  "prefix match at the limit",
			input: "==1." + atLimit + ".*",
		},
		{
			name:    "prefix match over the limit",
			input:   "==1." + overLimit + ".*",
			wantErr: true,
		},

		// The other numbers of a version.
		{
			name:    "epoch over the limit",
			input:   "==" + overLimit + "!1.0",
			wantErr: true,
		},
		{
			name:    "pre-release number over the limit",
			input:   "==1.0a" + overLimit,
			wantErr: true,
		},
		{
			name:    "post-release number over the limit",
			input:   "==1.0.post" + overLimit,
			wantErr: true,
		},
		{
			name:    "dev number over the limit",
			input:   "==1.0.dev" + overLimit,
			wantErr: true,
		},
		{
			name:    "numeric local segment over the limit",
			input:   "==1.0+" + overLimit,
			wantErr: true,
		},
		{
			// packaging keeps a local segment that is not all digits as a
			// string, so it has no digit limit.
			name:  "alphanumeric local segment is not limited",
			input: "==1.0+a" + overLimit,
		},

		// Arbitrary equality.
		{
			// The operand of "===" is a string, not a version, so it has no
			// digit limit. packaging 24.1 fails on this input only because
			// other code, such as canonicalize_version, parses the operand as
			// a version and lets the int() ValueError through.
			name:  "arbitrary equality is not limited",
			input: "===" + overLimit,
		},

		// More than one specifier.
		{
			name:    "second specifier over the limit",
			input:   ">=1.0, <" + overLimit,
			wantErr: true,
		},
		{
			// "||" is this package's own syntax. packaging has no OR.
			name:    "second OR group over the limit",
			input:   ">=1.0 || ==" + overLimit,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewSpecifiers(tt.input)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Less(t, len(err.Error()), 1000, "error text is short")
			assert.Contains(t, err.Error(), "a number has more than 4300 digits")
		})
	}
}

// setWithOrGroups returns a specifier set with n OR groups.
func setWithOrGroups(t *testing.T, n int) Specifiers {
	t.Helper()
	groups := make([][]Specifier, n)
	for i := range groups {
		s, err := NewSpecifier("==" + strconv.Itoa(i) + ".0")
		require.NoError(t, err)
		groups[i] = []Specifier{s}
	}
	return setFromGroups(groups)
}

// setFromGroups returns a set of groups. NewSpecifiers parses at most
// MaxSpecifiers specifiers, but And can make larger sets, so the And tests
// build their large sets here.
func setFromGroups(groups [][]Specifier) Specifiers {
	if len(groups) == 0 {
		return universalSpecifiers(conf{})
	}
	return Specifiers{specifiers: groups}
}

// And makes one OR group for each pair of groups, so when both sets have more
// than one group, the result may have at most maxOrGroups groups. A set with
// one group does not make the count grow, so it has no limit.
func TestSpecifiersAnd_OrGroupLimit(t *testing.T) {
	tests := []struct {
		name        string
		left, right int
		wantGroups  int
	}{
		{name: "100 x 100 is at the limit", left: 100, right: 100, wantGroups: maxOrGroups},
		{name: "2 x 5,000 is at the limit", left: 2, right: maxOrGroups / 2, wantGroups: maxOrGroups},
		{name: "100 x 101 is over the limit", left: 100, right: 101},
		{name: "2 x 5,001 is over the limit", left: 2, right: maxOrGroups/2 + 1},
		{name: "2,000 x 2,000 is over the limit", left: 2000, right: 2000},
		{name: "small sets are unchanged", left: 2, right: 3, wantGroups: 6},

		// One group on either side keeps the count of the other side.
		{name: "1 x 10,000", left: 1, right: maxOrGroups, wantGroups: maxOrGroups},
		{name: "1 x 10,001", left: 1, right: maxOrGroups + 1, wantGroups: maxOrGroups + 1},
		{name: "20,000 x 1", left: 2 * maxOrGroups, right: 1, wantGroups: 2 * maxOrGroups},
	}

	// And must stop before it builds the groups. This checks the bytes that
	// And allocates, not the time, because a time limit depends on the speed
	// of the machine. The largest row ("20,000 x 1") allocates about 37 MB.
	// Without the limit, "2,000 x 2,000" builds 4 million groups.
	const maxAlloc = 128 << 20

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left, right := setWithOrGroups(t, tt.left), setWithOrGroups(t, tt.right)
			var got Specifiers
			var err error
			allocbudget.CheckMaxBytes(t, maxAlloc, func() { got, err = left.And(right) })
			if tt.wantGroups == 0 {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrTooManyOrGroups), "want ErrTooManyOrGroups")
				return
			}
			require.NoError(t, err)
			assert.Len(t, got.orGroups(), tt.wantGroups)
		})
	}
}

// Each And multiplies the group counts, so a chain of small sets reaches the
// limit too.
func TestSpecifiersAnd_ChainReachesLimit(t *testing.T) {
	ten := setWithOrGroups(t, 10)
	s := ten
	for range 3 {
		var err error
		s, err = s.And(ten)
		require.NoError(t, err)
	}
	assert.Len(t, s.orGroups(), maxOrGroups)

	_, err := s.And(setWithOrGroups(t, 2))
	assert.True(t, errors.Is(err, ErrTooManyOrGroups), "want ErrTooManyOrGroups")
}

// A set with more OR groups than the limit, which And of sets with one group
// can make, can still be combined with an empty set or a set with one group. Before, both
// returned ErrTooManyOrGroups.
func TestSpecifiersAnd_LargeSetWithOneGroup(t *testing.T) {
	big := setWithOrGroups(t, maxOrGroups+1)
	empty, err := NewSpecifiers("")
	require.NoError(t, err)
	one, err := NewSpecifiers(">=1.0")
	require.NoError(t, err)

	for name, other := range map[string]Specifiers{"empty": empty, "one group": one} {
		t.Run(name, func(t *testing.T) {
			got, err := big.And(other)
			require.NoError(t, err)
			assert.Len(t, got.orGroups(), maxOrGroups+1)

			got, err = other.And(big)
			require.NoError(t, err)
			assert.Len(t, got.orGroups(), maxOrGroups+1)
		})
	}
}

// setWithSizedGroups returns a set of n OR groups of size specifiers each. All
// the specifiers are different, as "!=major.k", so And removes no duplicates.
// n = 0 gives the empty set.
func setWithSizedGroups(t *testing.T, n, size, major int) Specifiers {
	t.Helper()
	groups := make([][]Specifier, n)
	k := 0
	for i := range groups {
		members := make([]Specifier, size)
		for j := range members {
			s, err := NewSpecifier("!=" + strconv.Itoa(major) + "." + strconv.Itoa(k))
			require.NoError(t, err)
			members[j] = s
			k++
		}
		groups[i] = members
	}
	return setFromGroups(groups)
}

// And copies all the specifiers of both groups into each result group, so the
// result may have at most maxAndSpecifiers specifiers, or as many as the two
// sets together when that is more. The OR group limit does not see the size
// of each group.
func TestSpecifiersAnd_SpecifierLimit(t *testing.T) {
	type side struct{ groups, size int }
	tests := []struct {
		name           string
		left, right    side
		wantSpecifiers int
	}{
		// 2 x 5,000 is at the OR group limit, but each group has 2,001
		// specifiers: 20,010,000 in all.
		{name: "2 groups of 2,000 and 5,000 groups of 1", left: side{2, 2000}, right: side{maxOrGroups / 2, 1}},
		// A set with one group has no OR group limit: 4,020,000 in all.
		{name: "1 group of 200 and 20,000 groups of 1", left: side{1, 200}, right: side{20_000, 1}},
		{name: "1 group of 4 and 20,000 groups of 1 is at the limit", left: side{1, 4}, right: side{20_000, 1}, wantSpecifiers: maxAndSpecifiers},
		{name: "1 group of 4 and 20,001 groups of 1 is over the limit", left: side{1, 4}, right: side{20_001, 1}},
		{name: "small sets are unchanged", left: side{2, 3}, right: side{3, 2}, wantSpecifiers: 2*3*3 + 3*2*2},

		// A result no larger than the input has no limit.
		{name: "1 group of 60,000 and 1 group of 60,000", left: side{1, 60_000}, right: side{1, 60_000}, wantSpecifiers: 120_000},
		{name: "empty set and 1 group of 120,000", left: side{0, 0}, right: side{1, 120_000}, wantSpecifiers: 120_000},
	}

	// And must stop before it copies the specifiers. This checks the bytes
	// that And allocates, not the time, because a time limit depends on the
	// speed of the machine. The largest row ("empty set and 1 group of
	// 120,000") allocates about 128 MB. Without the limit, the first row
	// copies 20 million specifiers.
	const maxAlloc = 384 << 20

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left := setWithSizedGroups(t, tt.left.groups, tt.left.size, 1)
			right := setWithSizedGroups(t, tt.right.groups, tt.right.size, 2)
			var got Specifiers
			var err error
			allocbudget.CheckMaxBytes(t, maxAlloc, func() { got, err = left.And(right) })
			if tt.wantSpecifiers == 0 {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrTooManySpecifiers), "want ErrTooManySpecifiers")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantSpecifiers, countSpecifiers(got.orGroups()))
		})
	}
}

// A version at MaxVersionLen still compares right when a derived version,
// here the earliest pre-release of X.post0, is longer than MaxVersionLen.
// derivedMargin is what lets parseDerived read it.
func TestDerivedVersions_AtLengthLimit(t *testing.T) {
	// 1,000 release segments, 5 bytes short of MaxVersionLen.
	x := strings.Repeat("1", 596) + strings.Repeat("."+strings.Repeat("1", 64), 999)
	require.Equal(t, MaxVersionLen-5, len(x))

	v, err := Parse(x + "rdev1")
	require.NoError(t, err)
	s, err := NewSpecifier("<" + x + "r")
	require.NoError(t, err)
	assert.False(t, s.Check(v), "a dev release of X.post0 is not below X.post0 for <")
}
