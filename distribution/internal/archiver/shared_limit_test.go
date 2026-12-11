// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The passes of one tarReader share its decompression limit. Before, each
// pass had the full limit, so a reader that read the archive two times could
// decompress twice the limit.
func TestTarReader_PassesShareDecompressLimit(t *testing.T) {
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	text := strings.Repeat("x", 10_000)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "a/PKG-INFO", Mode: 0o644, Size: int64(len(text))}))
	_, err := tw.Write([]byte(text))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	tarSize := uint64(tarBuf.Len())

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, err = gzw.Write(tarBuf.Bytes())
	require.NoError(t, err)
	require.NoError(t, gzw.Close())
	gz := gzBuf.Bytes()

	matchNone := func(string, uint64) bool { return false }
	visit := func(string, []byte, error) {}
	pass := func(r *tarReader) error {
		budget := uint64(MaxReadSize)
		return r.scan(bytes.NewReader(gz), MaxReadSize, &budget, matchNone, visit)
	}

	tests := []struct {
		name       string
		limit      uint64
		wantSecond bool // whether the second pass is in the limit
	}{
		{name: "two passes exactly at the limit", limit: 2 * tarSize, wantSecond: true},
		{name: "two passes one byte over the limit", limit: 2*tarSize - 1},
		{name: "the limit of one pass", limit: tarSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newTarReader("", nil, tt.limit, DefaultMaxEntries)

			require.NoError(t, pass(r), "first pass")
			assert.Equal(t, tt.limit-tarSize, r.decompressLeft, "the first pass decreases the limit")

			err := pass(r)
			if tt.wantSecond {
				require.NoError(t, err, "second pass")
				return
			}
			require.ErrorIs(t, err, ErrTooLarge)
			assert.Contains(t, err.Error(), "the passes over the archive decompress more than")
		})
	}
}
