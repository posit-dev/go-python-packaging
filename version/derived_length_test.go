// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// longRelease returns a release segment of exactly n bytes, in segments of at
// most 99 digits. A release of 64 KiB has 656 segments, so it is under the
// segment limit, and it is too long to pack.
func longRelease(n int) string {
	k := (n - 1) / 100
	var b strings.Builder
	b.WriteString(strings.Repeat("9", n-100*k))
	for range k {
		b.WriteByte('.')
		b.WriteString(strings.Repeat("9", 99))
	}
	return b.String()
}

// mustParseAtLimit parses s, and fails the test if s is longer than
// MaxVersionLen or does not parse.
func mustParseAtLimit(t *testing.T, s string) Version {
	t.Helper()
	require.LessOrEqual(t, len(s), MaxVersionLen)
	v, err := Parse(s)
	require.NoError(t, err)
	return v
}

// The PEP 440 checks that use a derived version also run for a version or an
// operand near MaxVersionLen. Before, the derived version did not parse when
// it was longer than MaxVersionLen. Then the check did not run, and these
// results were wrong.
func TestSpecifierCheck_DerivedVersionAtLengthLimit(t *testing.T) {
	for _, tt := range []struct {
		name    string
		spec    string
		version string
		want    bool
	}{
		{
			// earliestPreRelease of the operand is X.dev0, 65,537 bytes.
			// "<V must not allow a pre-release of V".
			name:    "less than excludes a pre-release of the operand",
			spec:    "<" + longRelease(MaxVersionLen-4),
			version: longRelease(MaxVersionLen-4) + "a1",
			want:    false,
		},
		{
			// earliestPreRelease of X.post0 is X.post0.dev0, 65,544 bytes.
			name:    "less than a post-release excludes its dev release",
			spec:    "<" + longRelease(MaxVersionLen-4) + "r",
			version: longRelease(MaxVersionLen-4) + "rdev",
			want:    false,
		},
		{
			// postBase of the version is Xrc0, 65,538 bytes.
			// ">V must not allow a post-release of V".
			name:    "greater than excludes a post-release of the operand",
			spec:    ">" + longRelease(MaxVersionLen-2) + "c",
			version: longRelease(MaxVersionLen-2) + "cr",
			want:    false,
		},
		{
			// publicVersion of the version is Y.post1, 65,537 bytes.
			name:    "greater than or equal matches a version with a local label",
			spec:    ">=1",
			version: longRelease(MaxVersionLen-5) + "-1+l",
			want:    true,
		},
		{
			// publicVersion of the version is Yrc0.post0.dev0, 65,543 bytes.
			name:    "greater than or equal matches at the maximum growth",
			spec:    ">=1",
			version: longRelease(MaxVersionLen-7) + "crdev+a",
			want:    true,
		},
		{
			name:    "equal matches a version with a local label",
			spec:    "==" + longRelease(MaxVersionLen-5) + "-1",
			version: longRelease(MaxVersionLen-5) + "-1+l",
			want:    true,
		},
		{
			name:    "not equal excludes a version with a local label",
			spec:    "!=" + longRelease(MaxVersionLen-5) + "-1",
			version: longRelease(MaxVersionLen-5) + "-1+l",
			want:    false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := NewSpecifier(tt.spec)
			require.NoError(t, err)
			v := mustParseAtLimit(t, tt.version)
			assert.Equal(t, tt.want, s.Check(v))
		})
	}
}

// earliestPreRelease grows its input the most: "cr" becomes "rc0.post0.dev0",
// 12 bytes more, still within derivedMargin.
func TestEarliestPreRelease_AtLengthLimit(t *testing.T) {
	d, ok := mustParseAtLimit(t, longRelease(MaxVersionLen-2)+"cr").earliestPreRelease()
	require.True(t, ok)
	assert.Len(t, d.String(), MaxVersionLen+12)
}
