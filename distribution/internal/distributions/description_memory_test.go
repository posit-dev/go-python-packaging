// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"runtime"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/race"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A short description does not keep the headers of the file in memory. Found
// by review: before, the body was a substring of the file, so a 1-byte
// description after 60 headers of 1 MiB kept 61 MiB after GC, also when the
// caller dropped the headers.
func TestParse_ShortDescriptionDoesNotKeepFile(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector changes the heap")
	}
	// Measure before the input exists. The input is freed before the second
	// measure, so it must not be in the first one.
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	data := []byte("Metadata-Version: 2.1\nName: example\nVersion: 1.0\n" +
		strings.Repeat("Classifier: "+strings.Repeat("c", 1<<20-100)+"\n", 60) + "\nx")
	var bd BaseDistribution
	// data is not used after Parse, so GC can free it.
	require.NoError(t, bd.Parse(data))
	bd.Classifiers = nil

	runtime.GC()
	runtime.ReadMemStats(&after)
	assert.Equal(t, "x", bd.Description)
	kept := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	assert.Less(t, kept, int64(4<<20), "bytes kept after Parse")
	runtime.KeepAlive(&bd)
}
