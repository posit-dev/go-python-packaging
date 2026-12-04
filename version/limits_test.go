// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/race"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A number in a version may have at most maxNumberDigits digits, the same
// default limit as Python's int().
func TestParse_NumberDigitLimit(t *testing.T) {
	atLimit := "1" + strings.Repeat("0", maxNumberDigits-1)
	overLimit := atLimit + "0"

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
		{
			// Before the limit, this allocated GBs in math/big.
			name:    "a million digits",
			input:   "1" + strings.Repeat("7", 1_000_000),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			_, err := Parse(tt.input)
			// The race detector makes the code much slower (see package race).
			if !race.Enabled {
				assert.Less(t, time.Since(start), time.Second, "Parse stops quickly")
			}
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
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "==" + strconv.Itoa(i) + ".0"
	}
	s, err := NewSpecifiers(strings.Join(parts, "||"))
	require.NoError(t, err)
	return s
}

// And makes one OR group for each pair of groups, so the result may have at
// most maxOrGroups groups.
func TestSpecifiersAnd_OrGroupLimit(t *testing.T) {
	tests := []struct {
		name        string
		left, right int
		wantGroups  int
	}{
		{name: "100 x 100 is at the limit", left: 100, right: 100, wantGroups: maxOrGroups},
		{name: "1 x 10,000 is at the limit", left: 1, right: maxOrGroups, wantGroups: maxOrGroups},
		{name: "100 x 101 is over the limit", left: 100, right: 101},
		{name: "1 x 10,001 is over the limit", left: 1, right: maxOrGroups + 1},
		{name: "2,000 x 2,000 is over the limit", left: 2000, right: 2000},
		{name: "small sets are unchanged", left: 2, right: 3, wantGroups: 6},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left, right := setWithOrGroups(t, tt.left), setWithOrGroups(t, tt.right)
			start := time.Now()
			got, err := left.And(right)
			// The race detector makes the code much slower (see package race).
			if !race.Enabled {
				assert.Less(t, time.Since(start), 5*time.Second, "And stops quickly")
			}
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
