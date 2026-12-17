// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// packedKey.postBase gives the packed key of Version.postBase, for every
// post-release in the grid whose public version is packable. The grid covers
// the limit of each packed field.
func TestPackedPostBaseAgreesWithPostBase(t *testing.T) {
	checked := 0
	for _, v := range gridVersions(t) {
		if !v.publicPackable || !v.IsPostRelease() {
			continue
		}
		base, ok := v.postBase()
		require.True(t, ok, "postBase of %q", v.Original())
		require.True(t, base.packable, "postBase of %q is packable", v.Original())
		if got := v.packed.postBase(); got != base.packed {
			t.Errorf("packed postBase of %q = %+v, want the key of %q, %+v",
				v.Original(), got, base.Original(), base.packed)
		}
		checked++
	}
	require.NotZero(t, checked, "the grid has packable post-releases")
}

// ">V" does not match a post-release of V, unless V is a post-release. The
// packed path finds the base of the post-release from its packed key, so it
// does not allocate. Found by review: before, it rendered and parsed the base
// for each post-release: 15 allocations and about 900 ns, not 0 and 45 ns.
func TestSpecifierGreaterThan_PackedPostRelease(t *testing.T) {
	tests := []struct {
		spec, version string
		want          bool
	}{
		{">1.0", "1.0.post1", false},
		{">1.0", "2.0.post1", true},
		{">1.0", "1.0.1.post1", true},
		{">1.0", "1.0.post1.dev1", false},
		{">1.0", "1.0.post1+local", false},
		// Trailing zeros of the release do not count.
		{">1.0.0", "1.0.post1", false},
		{">1", "1.0.0.post1", false},
		// The base keeps the pre-release.
		{">1.0a1", "1.0a1.post1", false},
		{">1.0rc1", "1.0rc1.post1.dev2", false},
		{">1.0a1", "1.0.post0", true},
		{">1.0a1", "1.0b1.post1", true},
		// The base drops the dev segment, so it is not a dev release.
		{">1.0.dev1", "1.0.post1", true},
		// A post-release operand allows a later post-release.
		{">1.0.post1", "1.0.post2", true},
		{">1.0.post1", "1.0.post1", false},
	}
	for _, tt := range tests {
		t.Run(tt.spec+" "+tt.version, func(t *testing.T) {
			// specifierGreaterThan is the match of ">" alone, before the
			// pre-release policy of Check.
			s, err := NewSpecifier(tt.spec)
			require.NoError(t, err)
			v, err := Parse(tt.version)
			require.NoError(t, err)
			op := operand{text: s.operand, norm: s.norm, key: s.key, cache: s.cache}
			_, _, _, packed := op.packedWith(v)
			require.True(t, packed, "the packed path applies")

			assert.Equal(t, tt.want, specifierGreaterThan(v, op))
			allocbudget.Check(t, 0, func() { _ = specifierGreaterThan(v, op) })
		})
	}
}
