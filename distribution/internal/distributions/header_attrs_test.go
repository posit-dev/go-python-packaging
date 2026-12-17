// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// GetHeaderAttrs returns a shared list clipped to its length, so an append by
// one parse copies it and cannot write into the array another parse reads.
func TestGetHeaderAttrs_AppendCopies(t *testing.T) {
	for v, shared := range HeaderAttrs {
		got, err := (&BaseDistribution{MetadataVersion: v}).GetHeaderAttrs()
		require.NoError(t, err)
		assert.Equal(t, len(got), cap(got), "version %s has no spare capacity", v)
		before := slices.Clone(shared[:cap(shared)])
		_ = append(got, HeaderAttr{HeaderName: "X-Extra"})
		assert.Equal(t, before, shared[:cap(shared)], "version %s", v)
	}
}

// A parse reads allHeaderAttrs for every Metadata-Version, so it must hold
// every header of every version.
func TestAllHeaderAttrsHoldsEveryVersion(t *testing.T) {
	for v, attrs := range HeaderAttrs {
		for _, a := range attrs {
			assert.Contains(t, allHeaderAttrs, a, "version %s", v)
		}
	}
}
