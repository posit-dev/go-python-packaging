// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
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
			got, err := readEntry(bytes.NewReader(make([]byte, tt.size)), "PKG-INFO", 0, MaxReadSize, MaxReadSize)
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
		got, err := readAllSized(bytes.NewReader(data), size, size)
		require.NoError(t, err, "size %d", size)
		assert.Equal(t, data, got, "size %d", size)
	}

	got, err := readAllSized(bytes.NewReader(nil), 0, 0)
	require.NoError(t, err)
	assert.Empty(t, got)

	allocs := testing.AllocsPerRun(10, func() {
		_, _ = readAllSized(bytes.NewReader(data), uint64(len(data)), uint64(len(data)))
	})
	assert.LessOrEqual(t, allocs, 2.0, "one buffer, and the bytes.Reader")
}

// A header that claims a large size for a small entry allocates at most
// about maxPreallocSize, not the size it claims.
func TestReadEntry_LyingHeaderPreallocatesAtMostTheCap(t *testing.T) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := readEntry(bytes.NewReader([]byte("small")), "METADATA", MaxReadSize, MaxReadSize, MaxReadSize)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Equal(t, "small", string(got))
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(2*maxPreallocSize), "bytes allocated")
}

// decompressLimiter stops a pass that decompresses more than its limit. An
// archive of exactly the limit is not an error.
func TestDecompressLimiter(t *testing.T) {
	data := strings.Repeat("x", 100)

	left := uint64(100)
	l := newDecompressLimiter(strings.NewReader(data), &left, 100)
	got, err := io.ReadAll(l)
	require.NoError(t, err)
	assert.Equal(t, data, string(got))

	left = 99
	l = newDecompressLimiter(strings.NewReader(data), &left, 99)
	_, err = io.ReadAll(l)
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Contains(t, err.Error(), "the passes over the archive decompress more than 99 bytes in all")
}

// When the buffer fills, readAllSized doubles it, but not past size+1. So an
// entry as long as its header says allocates about three times its size at
// most. An exact size allocates once.
func TestReadAllSized_GrowsToSize(t *testing.T) {
	const size = 20 << 20
	data := make([]byte, size)
	var got []byte
	var err error
	allocbudget.CheckMaxBytes(t, 3*size, func() {
		got, err = readAllSized(bytes.NewReader(data), maxPreallocSize, size)
	})
	require.NoError(t, err)
	assert.Len(t, got, size)

	allocbudget.CheckMaxBytes(t, size+(1<<20), func() {
		got, err = readAllSized(bytes.NewReader(data), size, size)
	})
	require.NoError(t, err)
	assert.Len(t, got, size)
}

// An entry over the budget, but not over the limit, gives an error that says
// the entries are over the limit in all. An entry over the limit gives the
// error for the entry.
func TestReadEntry_Budget(t *testing.T) {
	_, err := readEntry(strings.NewReader("abcdef"), "a", 6, MaxReadSize, 5)
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Contains(t, err.Error(), `with "a", the entries read are over`)

	// The header undercounts, so only the read finds that it is over.
	_, err = readEntry(strings.NewReader("abcdef"), "a", 0, MaxReadSize, 5)
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Contains(t, err.Error(), "the entries read are over")

	_, err = readEntry(strings.NewReader("abcdef"), "a", 6, 5, 100)
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Contains(t, err.Error(), `"a" is over 5 bytes`)

	got, err := readEntry(strings.NewReader("abcdef"), "a", 6, MaxReadSize, 6)
	require.NoError(t, err)
	assert.Equal(t, "abcdef", string(got))
}

// limitReaderSize gives n+1, so that a read of more than n bytes can be found.
// io.LimitReader takes an int64, so the result is at most math.MaxInt64.
func TestLimitReaderSize(t *testing.T) {
	tests := []struct {
		n    uint64
		want int64
	}{
		{n: 0, want: 1},
		{n: MaxReadSize, want: MaxReadSize + 1},
		{n: math.MaxInt64 - 1, want: math.MaxInt64},
		{n: math.MaxInt64, want: math.MaxInt64},
		{n: math.MaxInt64 + 1, want: math.MaxInt64},
		{n: math.MaxUint64, want: math.MaxInt64},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, limitReaderSize(tt.n), "limitReaderSize(%d)", tt.n)
	}
}

// A limit or a budget above math.MaxInt64 does not wrap when readEntry gives
// it to io.LimitReader: the entry is read.
func TestReadEntry_LimitAboveMaxInt64(t *testing.T) {
	got, err := readEntry(strings.NewReader("abcdef"), "a", 6, math.MaxUint64, math.MaxUint64)
	require.NoError(t, err)
	assert.Equal(t, "abcdef", string(got))
}

// With a limit of 0, the limiter gives an archive with no data, and rejects
// any data.
func TestDecompressLimiter_ZeroLimit(t *testing.T) {
	var left uint64
	got, err := io.ReadAll(newDecompressLimiter(strings.NewReader(""), &left, 0))
	require.NoError(t, err)
	assert.Empty(t, got)

	_, err = io.ReadAll(newDecompressLimiter(strings.NewReader("x"), &left, 0))
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Contains(t, err.Error(), "the passes over the archive decompress more than 0 bytes in all")
}

// A truncated tar entry whose header claims 60 MiB allocates about
// maxPreallocSize before the read fails, not the size it claims.
func TestTarReadFile_TruncatedEntryPreallocatesAtMostTheCap(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "foo-1.0/PKG-INFO", Mode: 0o644, Size: 60 << 20}))
	_, err := tw.Write([]byte("Metadata-Version: 2.1\n"))
	require.NoError(t, err)
	require.NoError(t, gz.Close()) // no tw.Close: the entry is cut short

	allocbudget.CheckMaxBytes(t, 4*maxPreallocSize, func() {
		_, err = TarReadFileWithin(bytes.NewReader(buf.Bytes()), "foo-1.0/PKG-INFO", MaxReadSize, MaxReadSize, math.MaxUint64)
	})
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}
