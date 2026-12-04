// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zeroReader gives an endless stream of zero bytes.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// newGzipWriter compresses at BestSpeed, which keeps the large test archives
// fast to build, also under -race.
func newGzipWriter(t *testing.T, w io.Writer) *gzip.Writer {
	t.Helper()
	gzw, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	require.NoError(t, err)
	return gzw
}

// writeZerosArchive builds, in memory, an archive with one entry that holds
// size zero bytes, and writes it to a temp file. format is "zip" or "tar.gz".
func writeZerosArchive(t *testing.T, format, name string, size int64) string {
	t.Helper()

	var buf bytes.Buffer
	switch format {
	case "zip":
		zw := zip.NewWriter(&buf)
		zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
			return flate.NewWriter(w, flate.BestSpeed)
		})
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		require.NoError(t, err)
		_, err = io.CopyN(w, zeroReader{}, size)
		require.NoError(t, err)
		require.NoError(t, zw.Close())
	case "tar.gz":
		gzw := newGzipWriter(t, &buf)
		tw := tar.NewWriter(gzw)
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: size}))
		_, err := io.CopyN(tw, zeroReader{}, size)
		require.NoError(t, err)
		require.NoError(t, tw.Close())
		require.NoError(t, gzw.Close())
	default:
		t.Fatalf("unknown format %q", format)
	}

	path := filepath.Join(t.TempDir(), "example-1.0.0."+format)
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
	return path
}

func TestReadFile_SizeLimit(t *testing.T) {
	const bomb = 100 << 20 // 100 MiB of zeros, about 100 KiB compressed

	tests := []struct {
		name    string
		format  string
		size    int64
		wantErr bool
	}{
		{name: "zip at limit", format: "zip", size: archiver.MaxReadSize},
		{name: "zip one over limit", format: "zip", size: archiver.MaxReadSize + 1, wantErr: true},
		{name: "zip bomb", format: "zip", size: bomb, wantErr: true},
		{name: "tar.gz at limit", format: "tar.gz", size: archiver.MaxReadSize},
		{name: "tar.gz one over limit", format: "tar.gz", size: archiver.MaxReadSize + 1, wantErr: true},
		{name: "tar.gz bomb", format: "tar.gz", size: bomb, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeZerosArchive(t, tt.format, "PKG-INFO", tt.size)

			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()

			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			got, err := reader.ReadFile("PKG-INFO")
			runtime.ReadMemStats(&after)

			if !tt.wantErr {
				require.NoError(t, err)
				assert.Len(t, got, int(tt.size))
				return
			}
			require.ErrorIs(t, err, archiver.ErrTooLarge)
			assert.Nil(t, got, "an entry over the limit must not be returned cut off")
			// The entry is rejected before it is read, so ReadFile allocates
			// far less than the limit, let alone the entry.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(archiver.MaxReadSize/16))
		})
	}
}

// The name limit also counts 16 bytes for each entry, so that many short names
// cannot make a list of names far larger than the limit: each string in the
// list takes 16 bytes more than its text. With MaxReadSize, a test of this
// needed about 3.9 million entries and took 8.5 seconds, so this test uses a
// limit of 64 KiB.
func TestTarFileNames_ManyShortNames(t *testing.T) {
	const limit = 64 << 10
	tests := []struct {
		name    string
		count   int
		wantErr bool
	}{
		// Each 1-byte name counts 17 bytes.
		{name: "at the limit", count: limit / 17},
		{name: "one name over the limit", count: limit/17 + 1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			gzw := newGzipWriter(t, &buf)
			tw := tar.NewWriter(gzw)
			hdr := &tar.Header{Name: "a", Mode: 0o644}
			for range tt.count {
				require.NoError(t, tw.WriteHeader(hdr))
			}
			require.NoError(t, tw.Close())
			require.NoError(t, gzw.Close())

			path := filepath.Join(t.TempDir(), "example-1.0.0.tar.gz")
			require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()

			names, err := archiver.TarFileNamesWithin(reader, limit)
			if tt.wantErr {
				require.ErrorIs(t, err, archiver.ErrTooLarge)
				assert.Contains(t, err.Error(), "entry names are over 65536 bytes")
				return
			}
			require.NoError(t, err)
			assert.Len(t, names, tt.count)
		})
	}
}

func TestTarFileNames_SizeLimit(t *testing.T) {
	// Each long name goes in a GNU long-name record, which tar limits to 1 MiB.
	longName := strings.Repeat("a", 1<<20-1024)

	tests := []struct {
		name    string
		count   int
		wantErr bool
	}{
		{name: "under limit", count: 8},
		{name: "over limit", count: archiver.MaxReadSize/len(longName) + 1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			gzw := newGzipWriter(t, &buf)
			tw := tar.NewWriter(gzw)
			for range tt.count {
				require.NoError(t, tw.WriteHeader(&tar.Header{Name: longName, Mode: 0o644, Format: tar.FormatGNU}))
			}
			require.NoError(t, tw.Close())
			require.NoError(t, gzw.Close())

			path := filepath.Join(t.TempDir(), "example-1.0.0.tar.gz")
			require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()

			names, err := reader.FileNames()
			if tt.wantErr {
				require.ErrorIs(t, err, archiver.ErrTooLarge)
				return
			}
			require.NoError(t, err)
			assert.Len(t, names, tt.count)
		})
	}
}
