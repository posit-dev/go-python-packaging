// SPDX-License-Identifier: Apache-2.0 OR MIT

package wheelname

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/tags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_BadFilenames(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		// wantIs is the sentinel the error must wrap.
		wantIs  error
		wantErr string
	}{
		{
			// Found by fuzzing. packaging 24.1 accepts it.
			name:     "empty name",
			filename: "-0-0-0-0.whl",
			wantIs:   ErrInvalidWheelFilename,
			wantErr:  "empty name",
		},
		{
			name:     "empty name with a build tag",
			filename: "-1.0-1-py3-none-any.whl",
			wantIs:   ErrInvalidWheelFilename,
			wantErr:  "empty name",
		},
		{
			// 101 x 100 x 1 = 10,100 tags, over the 10,000-tag limit.
			name:     "too many tags",
			filename: "foo-1.0-" + alternatives("py", 101) + "-" + alternatives("abi", 100) + "-any.whl",
			wantIs:   tags.ErrInvalidTag,
			wantErr:  "more than 10000 tags",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.filename)
			require.Error(t, err)
			assert.True(t, errors.Is(err, tt.wantIs), "want %v", tt.wantIs)
			assert.Contains(t, err.Error(), tt.wantErr)
			require.Less(t, len(err.Error()), 1000, "error text is short")

			_, err = ParseTags(tt.filename)
			assert.True(t, errors.Is(err, tt.wantIs), "ParseTags: want %v", tt.wantIs)
		})
	}
}

// alternatives returns n dot-separated tag values: "<prefix>0.<prefix>1...".
func alternatives(prefix string, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return strings.Join(parts, ".")
}

// The leading number of a build tag can be of any size.
func TestCompareBuildTags_LargeNumbers(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want int
	}{
		{
			// Found by hand. strconv.Atoi overflowed and gave -1.
			name: "20 digits with suffixes",
			a:    "99999999999999999999a",
			b:    "99999999999999999998b",
			want: 1,
		},
		{
			// Found by hand. Both overflowed int and compared equal.
			name: "2^64 and 2^63-1",
			a:    "18446744073709551616",
			b:    "9223372036854775807",
			want: 1,
		},
		{
			name: "longer number is larger",
			a:    "100000000000000000000000000000",
			b:    "99999999999999999999999999999",
			want: 1,
		},
		{
			name: "leading zeros do not count",
			a:    "000000000000000000000000000001",
			b:    "2",
			want: -1,
		},
		{
			name: "same large number, then the suffix decides",
			a:    "123456789012345678901234567890a",
			b:    "123456789012345678901234567890b",
			want: -1,
		},
		{
			name: "same large number with and without leading zeros",
			a:    "0123456789012345678901234567890",
			b:    "123456789012345678901234567890",
			want: 0,
		},
		{
			name: "small numbers are unchanged",
			a:    "10",
			b:    "9",
			want: 1,
		},
		{
			name: "absent build tag sorts first",
			a:    "",
			b:    "99999999999999999999",
			want: -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, CompareBuildTags(tt.a, tt.b))
			assert.Equal(t, -tt.want, CompareBuildTags(tt.b, tt.a), "reversed")
		})
	}
}
