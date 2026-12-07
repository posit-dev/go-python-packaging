// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"fmt"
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

// ReadFile must use MaxReadSize. Each archive has one entry whose header
// claims MaxReadSize+1 bytes, but that holds no data. ReadFile rejects the
// entry before it reads it, and the error gives the limit that ReadFile used.
func TestReadFile_UsesMaxReadSize(t *testing.T) {
	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			switch format {
			case "zip":
				zw := zip.NewWriter(&buf)
				_, err := zw.CreateRaw(&zip.FileHeader{Name: "PKG-INFO", Method: zip.Store, UncompressedSize64: archiver.MaxReadSize + 1})
				require.NoError(t, err)
				require.NoError(t, zw.Close())
			case "tar.gz":
				// WriteHeader writes the header at once. The data that the
				// header claims is not written, so tw is not closed.
				gzw := newGzipWriter(t, &buf)
				tw := tar.NewWriter(gzw)
				require.NoError(t, tw.WriteHeader(&tar.Header{Name: "PKG-INFO", Mode: 0o644, Size: archiver.MaxReadSize + 1}))
				require.NoError(t, gzw.Close())
			}
			path := filepath.Join(t.TempDir(), "example-1.0.0."+format)
			require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()

			_, err = reader.ReadFile("PKG-INFO")
			require.ErrorIs(t, err, archiver.ErrTooLarge)
			assert.Contains(t, err.Error(), fmt.Sprintf("is over %d bytes", archiver.MaxReadSize))
		})
	}
}

// With MaxReadSize, this test read 64 MiB entries and took 6 seconds under
// -race, so it uses a limit of 1 MiB. TestReadFile_UsesMaxReadSize makes sure
// that ReadFile uses MaxReadSize.
func TestReadFile_SizeLimit(t *testing.T) {
	const limit = 1_048_576 // 1 MiB
	const bomb = 16 * limit // 16 MiB of zeros, about 16 KiB compressed

	tests := []struct {
		name    string
		format  string
		size    int64
		wantErr bool
	}{
		{name: "zip at limit", format: "zip", size: limit},
		{name: "zip one over limit", format: "zip", size: limit + 1, wantErr: true},
		{name: "zip bomb", format: "zip", size: bomb, wantErr: true},
		{name: "tar.gz at limit", format: "tar.gz", size: limit},
		{name: "tar.gz one over limit", format: "tar.gz", size: limit + 1, wantErr: true},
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
			got, err := archiver.ReadFileWithin(reader, "PKG-INFO", limit)
			runtime.ReadMemStats(&after)

			if !tt.wantErr {
				require.NoError(t, err)
				assert.Len(t, got, int(tt.size))
				return
			}
			require.ErrorIs(t, err, archiver.ErrTooLarge)
			assert.Contains(t, err.Error(), "is over 1048576 bytes")
			assert.Nil(t, got, "an entry over the limit must not be returned cut off")
			// The entry is rejected before it is read, so ReadFile allocates
			// far less than the limit, let alone the entry.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(limit/4))
		})
	}
}

// The name limit also counts 16 bytes for each entry, so that many short names
// cannot make a list of names far larger than the limit: each string in the
// list takes 16 bytes more than its text. With MaxReadSize, a test of this
// needed about 3.9 million entries and took 8.5 seconds, so this test uses a
// limit of 64 KiB.
//
// The rows are exactly at the limit and exactly 1 byte over it, so that the
// test fails if the limit check moves by 1 byte in either direction.
func TestTarFileNames_ManyShortNames(t *testing.T) {
	const limit = 65_536 // 64 KiB
	// Each 1-byte name counts 17 bytes. The last name then brings the total to
	// the limit (2 bytes, counts 18) or 1 byte over it (3 bytes, counts 19).
	const short = (limit - (2 + 16)) / (1 + 16)
	require.Equal(t, limit, short*(1+16)+(2+16), "the first row is exactly at the limit")

	tests := []struct {
		name    string
		last    string
		wantErr bool
	}{
		{name: "at the limit", last: "ab"},
		{name: "one byte over the limit", last: "abc", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			gzw := newGzipWriter(t, &buf)
			tw := tar.NewWriter(gzw)
			hdr := &tar.Header{Name: "a", Mode: 0o644}
			for range short {
				require.NoError(t, tw.WriteHeader(hdr))
			}
			require.NoError(t, tw.WriteHeader(&tar.Header{Name: tt.last, Mode: 0o644}))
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
			assert.Len(t, names, short+1)
		})
	}
}

// With MaxReadSize, this test wrote 64 MiB of names and took 4 seconds under
// -race, so it uses a limit of 4 MiB.
func TestTarFileNames_SizeLimit(t *testing.T) {
	const limit = 4_194_304 // 4 MiB
	// Each long name goes in a GNU long-name record, which tar limits to 1 MiB.
	longName := strings.Repeat("a", 1<<20-1024)
	fit := limit / (len(longName) + 16) // the most names that the limit allows

	tests := []struct {
		name    string
		count   int
		wantErr bool
	}{
		{name: "under limit", count: fit},
		{name: "over limit", count: fit + 1, wantErr: true},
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

			names, err := archiver.TarFileNamesWithin(reader, limit)
			if tt.wantErr {
				require.ErrorIs(t, err, archiver.ErrTooLarge)
				assert.Contains(t, err.Error(), "entry names are over 4194304 bytes")
				return
			}
			require.NoError(t, err)
			assert.Len(t, names, tt.count)
		})
	}
}
