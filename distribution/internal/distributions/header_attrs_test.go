// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// headerAttrsOrder gives each metadata version, and the version whose list
// it extends. A version with no new fields uses the list of the version
// before it, so its list is the same slice.
var headerAttrsOrder = []struct {
	version string
	base    string // "" for the first version
	added   int    // the number of headers that the version adds
}{
	{version: "1.0", added: 12},
	{version: "1.1", base: "1.0", added: 5},
	{version: "1.2", base: "1.1", added: 8},
	{version: "2.0", base: "1.2"},
	{version: "2.1", base: "1.2", added: 2},
	{version: "2.2", base: "2.1", added: 1},
	{version: "2.3", base: "2.2"},
	{version: "2.4", base: "2.3", added: 2},
	{version: "2.5", base: "2.4", added: 2},
	{version: "2.6", base: "2.5"},
}

// Each version's list is the list of the version that it extends, then the
// headers that it adds.
func TestHeaderAttrs_ExtendBase(t *testing.T) {
	require.Len(t, HeaderAttrs, len(headerAttrsOrder), "each version is in headerAttrsOrder")
	for _, v := range headerAttrsOrder {
		got, ok := HeaderAttrs[v.version]
		require.True(t, ok, "version %s", v.version)
		if v.base == "" {
			assert.Len(t, got, v.added, "version %s", v.version)
			continue
		}
		base := HeaderAttrs[v.base]
		require.Len(t, got, len(base)+v.added, "version %s", v.version)
		assert.True(t, slices.Equal(base, got[:len(base)]), "version %s starts with the list of %s", v.version, v.base)
	}
}

// A list that adds headers has an array of its own, so a change to one list,
// or one more list built from the same base, cannot change another list.
// Before, the lists were built with append, which reuses the spare capacity
// of its first argument: 1.1 and 1.2 shared one array, and 2.1 to 2.5 shared
// another.
func TestHeaderAttrs_NoSharedArray(t *testing.T) {
	arrays := map[*HeaderAttr]string{}
	for _, v := range headerAttrsOrder {
		got := HeaderAttrs[v.version]
		if v.added == 0 {
			// A version with no new fields is the same slice as its base.
			assert.Same(t, &HeaderAttrs[v.base][0], &got[0], "version %s is the list of %s", v.version, v.base)
			continue
		}
		// The end of the array is the same for two lists that share it,
		// whatever their lengths.
		last := &got[:cap(got)][cap(got)-1]
		if other, ok := arrays[last]; ok {
			t.Errorf("version %s shares its array with version %s", v.version, other)
		}
		arrays[last] = v.version
	}
}

// GetHeaderAttrs returns a shared list, clipped to its length. So an append
// to it copies the list, and two parses that append at the same time cannot
// write into the shared array. Some lists have spare capacity, because
// slices.Concat rounds the array up to the size that the allocator gives.
func TestGetHeaderAttrs_AppendCopies(t *testing.T) {
	extra := HeaderAttr{HeaderName: "X-Extra", AttrName: "x_extra"}
	for _, v := range headerAttrsOrder {
		t.Run(v.version, func(t *testing.T) {
			bd := &BaseDistribution{MetadataVersion: v.version}
			got, err := bd.GetHeaderAttrs()
			require.NoError(t, err)

			shared := HeaderAttrs[v.version]
			assert.True(t, slices.Equal(shared, got), "the list is the shared list")
			assert.Equal(t, len(got), cap(got), "the list has no spare capacity")

			before := slices.Clone(shared[:cap(shared)])
			grown := append(got, extra)
			assert.NotSame(t, &shared[0], &grown[0], "append copies the list")
			assert.Equal(t, before, shared[:cap(shared)], "append does not change the shared array")
		})
	}
}

// A parse reads allHeaderAttrs for every Metadata-Version, so it must hold
// every header of every version. Otherwise a file with an old version would
// lose a header that its own version has.
func TestAllHeaderAttrsHoldsEveryVersion(t *testing.T) {
	for v, attrs := range HeaderAttrs {
		for _, a := range attrs {
			assert.Contains(t, allHeaderAttrs, a, "version %s", v)
		}
	}
}
