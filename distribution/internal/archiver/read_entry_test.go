// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestReadEntry_HeaderUndercountsSize checks the LimitReader path: a reader
// that gives more bytes than its header says is still stopped at the limit.
func TestReadEntry_HeaderUndercountsSize(t *testing.T) {
	tests := []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{name: "at limit", size: MaxReadSize},
		{name: "one over limit", size: MaxReadSize + 1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readEntry(bytes.NewReader(make([]byte, tt.size)), "PKG-INFO", 0, MaxReadSize)
			if tt.wantErr {
				require.ErrorIs(t, err, ErrTooLarge)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Len(t, got, int(tt.size))
		})
	}
}

// readAllSized must return all of r whatever size it is told, and allocate
// once when the size is right.
func TestReadAllSized(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 10_000) // 100,000 bytes
	for _, size := range []uint64{0, 1, 512, uint64(len(data)) - 1, uint64(len(data)), uint64(len(data)) + 1, 1 << 20} {
		got, err := readAllSized(bytes.NewReader(data), size)
		require.NoError(t, err, "size %d", size)
		assert.Equal(t, data, got, "size %d", size)
	}

	got, err := readAllSized(bytes.NewReader(nil), 0)
	require.NoError(t, err)
	assert.Empty(t, got)

	allocs := testing.AllocsPerRun(10, func() {
		_, _ = readAllSized(bytes.NewReader(data), uint64(len(data)))
	})
	assert.LessOrEqual(t, allocs, 2.0, "one buffer, and the bytes.Reader")
}

// A header that claims a large size for a small entry allocates at most
// about maxPreallocSize, not the size it claims.
func TestReadEntry_LyingHeaderPreallocatesAtMostTheCap(t *testing.T) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := readEntry(bytes.NewReader([]byte("small")), "METADATA", MaxReadSize, MaxReadSize)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Equal(t, "small", string(got))
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(2*maxPreallocSize), "bytes allocated")
}
