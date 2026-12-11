// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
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

// zerosArchive builds, in memory, an archive with one entry that holds size
// zero bytes. format is "zip" or "tar.gz".
func zerosArchive(t *testing.T, format, name string, size int64) []byte {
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
	return buf.Bytes()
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
			data := zerosArchive(t, tt.format, "PKG-INFO", tt.size)

			// Both formats are read from memory.
			var read func() ([]byte, error)
			switch tt.format {
			case "zip":
				read = func() ([]byte, error) {
					return archiver.ZipReadFileWithin(bytes.NewReader(data), int64(len(data)), "PKG-INFO", limit, limit)
				}
			case "tar.gz":
				read = func() ([]byte, error) {
					return archiver.TarReadFileWithin(bytes.NewReader(data), "PKG-INFO", limit, limit, archiver.DefaultMaxDecompressedSize)
				}
			}

			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			got, err := read()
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
// Each row writes names of nameLen bytes, then one last name. The last name
// brings the total to the limit plus over bytes, so a negative over is under
// the limit. The rows at the limit and 1 byte on each side of it make the test
// fail if the limit check moves by 1 byte in either direction.
func TestTarFileNames_ManyShortNames(t *testing.T) {
	const limit = 65_536 // 64 KiB

	tests := []struct {
		name     string
		nameLen  int   // the length of each short name
		over     int   // the bytes that the names go over the limit
		dataSize int64 // the bytes of data in each entry
		wantErr  bool
	}{
		{name: "one byte under the limit", nameLen: 1, over: -1},
		{name: "at the limit", nameLen: 1},
		{name: "one byte over the limit", nameLen: 1, over: 1, wantErr: true},
		// An empty name counts only its 16 bytes. Without them, 4,096 empty
		// names would count 0 bytes.
		{name: "empty names at the limit", nameLen: 0},
		{name: "empty names one byte over the limit", nameLen: 0, over: 1, wantErr: true},
		{name: "10-byte names at the limit", nameLen: 10},
		{name: "10-byte names one byte over the limit", nameLen: 10, over: 1, wantErr: true},
		// The limit counts names only. If the data is counted, the names go
		// far over the limit.
		{name: "entry data does not count", nameLen: 1, dataSize: 512},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// count names of cost bytes leave between cost and 2*cost-1 bytes
			// of the limit, so the last name at the limit is never negative.
			cost := tt.nameLen + 16
			count := limit/cost - 1
			lastLen := limit - count*cost - 16 + tt.over
			require.GreaterOrEqual(t, lastLen, 0)
			require.Equal(t, limit+tt.over, count*cost+lastLen+16, "the names count the limit plus over")

			want := make([]string, 0, count+1)
			for range count {
				want = append(want, strings.Repeat("a", tt.nameLen))
			}
			want = append(want, strings.Repeat("b", lastLen))

			var buf bytes.Buffer
			gzw := newGzipWriter(t, &buf)
			tw := tar.NewWriter(gzw)
			for _, name := range want {
				require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: tt.dataSize}))
				_, err := io.CopyN(tw, zeroReader{}, tt.dataSize)
				require.NoError(t, err)
			}
			require.NoError(t, tw.Close())
			require.NoError(t, gzw.Close())

			names, err := archiver.TarFileNamesWithin(&buf, limit, archiver.DefaultMaxDecompressedSize)
			if tt.wantErr {
				require.ErrorIs(t, err, archiver.ErrTooLarge)
				assert.Contains(t, err.Error(), "entry names are over 65536 bytes")
				assert.Nil(t, names, "names over the limit must not be returned cut off")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want, names)
		})
	}
}

// With MaxReadSize, this test wrote 64 MiB of names and took 4 seconds under
// -race, so it uses a limit of 4 MiB.
//
// Each row writes count long names, then one more name of lastLen bytes if
// lastLen is not 0. The rows "exactly at limit" and "one byte over limit" make
// the test fail if the limit check moves by 1 byte in either direction.
func TestTarFileNames_SizeLimit(t *testing.T) {
	const limit = 4_194_304 // 4 MiB
	// Each long name goes in a GNU long-name record, which tar limits to 1 MiB.
	longName := strings.Repeat("a", 1<<20-1024)
	perName := len(longName) + 16 // each name also counts 16 bytes
	fit := limit / perName        // the most long names that the limit allows
	// rest is the part of the limit that fit long names leave. A last name of
	// rest-16 bytes brings the total exactly to the limit.
	rest := limit - fit*perName
	require.Greater(t, rest, 16, "the rest of the limit must hold a name of at least 1 byte")
	require.Equal(t, limit, fit*perName+(rest-16)+16, "the row at the limit is exactly at the limit")

	tests := []struct {
		name     string
		count    int   // the number of long names
		lastLen  int   // the length of one more name; 0 writes no more name
		dataSize int64 // the bytes of data in each entry
		wantErr  bool
	}{
		{name: "one long name", count: 1},
		{name: "one short name", lastLen: 1},
		{name: "under limit", count: fit},
		{name: "exactly at limit", count: fit, lastLen: rest - 16},
		{name: "one byte over limit", count: fit, lastLen: rest - 16 + 1, wantErr: true},
		{name: "over limit", count: fit + 1, wantErr: true},
		{name: "far over limit", count: 2 * fit, wantErr: true},
		// The limit counts names only. Each entry holds more data than the
		// space that is left, so the row fails if the data is counted.
		{name: "entry data does not count", count: fit, lastLen: rest - 16, dataSize: int64(rest) + 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want []string
			for range tt.count {
				want = append(want, longName)
			}
			if tt.lastLen > 0 {
				want = append(want, strings.Repeat("b", tt.lastLen))
			}

			var buf bytes.Buffer
			gzw := newGzipWriter(t, &buf)
			tw := tar.NewWriter(gzw)
			for _, name := range want {
				require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: tt.dataSize, Format: tar.FormatGNU}))
				_, err := io.CopyN(tw, zeroReader{}, tt.dataSize)
				require.NoError(t, err)
			}
			require.NoError(t, tw.Close())
			require.NoError(t, gzw.Close())

			names, err := archiver.TarFileNamesWithin(&buf, limit, archiver.DefaultMaxDecompressedSize)
			if tt.wantErr {
				require.ErrorIs(t, err, archiver.ErrTooLarge)
				assert.Contains(t, err.Error(), "entry names are over 4194304 bytes")
				assert.Nil(t, names, "names over the limit must not be returned cut off")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want, names)
		})
	}
}

// tarEntry is an entry for tarGzWith.
type tarEntry struct {
	name     string
	contents string
}

// tarGzWith returns a gzipped tar archive with the given entries, in order.
// It also returns the size of the tar archive before it is compressed.
func tarGzWith(t *testing.T, entries ...tarEntry) (gz []byte, tarSize uint64) {
	t.Helper()
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	for _, e := range entries {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.contents))}))
		_, err := tw.Write([]byte(e.contents))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	tarSize = uint64(tarBuf.Len())

	var gzBuf bytes.Buffer
	gzw := newGzipWriter(t, &gzBuf)
	_, err := gzw.Write(tarBuf.Bytes())
	require.NoError(t, err)
	require.NoError(t, gzw.Close())
	return gzBuf.Bytes(), tarSize
}

// tarGzOf returns a gzipped tar archive with an empty entry for each name. It
// also returns the size of the tar archive before it is compressed.
func tarGzOf(t *testing.T, names ...string) (gz []byte, tarSize uint64) {
	t.Helper()
	entries := make([]tarEntry, len(names))
	for i, name := range names {
		entries[i] = tarEntry{name: name}
	}
	return tarGzWith(t, entries...)
}

// fileNames reads from an io.Reader, so these rows need no file. An empty
// archive is one of them: NewArchiveReader rejects it before FileNames runs.
func TestTarFileNames_Reader(t *testing.T) {
	const limit = archiver.MaxReadSize
	names := []string{"example-1.0.0/PKG-INFO", "example-1.0.0/setup.py", "example-1.0.0/src/example/__init__.py"}
	gz, tarSize := tarGzOf(t, names...)
	emptyGz, _ := tarGzOf(t)

	tests := []struct {
		name            string
		data            []byte
		maxDecompressed uint64
		want            []string
		wantErrIs       error
		wantErrText     string
	}{
		{
			name:            "names in order",
			data:            gz,
			maxDecompressed: archiver.DefaultMaxDecompressedSize,
			want:            names,
		},
		{
			name:            "no entries",
			data:            emptyGz,
			maxDecompressed: archiver.DefaultMaxDecompressedSize,
		},
		{
			name:            "decompresses exactly to the limit",
			data:            gz,
			maxDecompressed: tarSize,
			want:            names,
		},
		{
			name:            "decompresses to one byte over the limit",
			data:            gz,
			maxDecompressed: tarSize - 1,
			wantErrIs:       archiver.ErrTooLarge,
			wantErrText:     "decompress more than",
		},
		{
			name:            "not gzip data",
			data:            []byte("not a gzip stream"),
			maxDecompressed: archiver.DefaultMaxDecompressedSize,
			wantErrIs:       gzip.ErrHeader,
		},
		{
			name:            "no data",
			data:            nil,
			maxDecompressed: archiver.DefaultMaxDecompressedSize,
			wantErrIs:       io.EOF,
		},
		{
			name:            "cut-off gzip data",
			data:            gz[:len(gz)/2],
			maxDecompressed: archiver.DefaultMaxDecompressedSize,
			wantErrIs:       io.ErrUnexpectedEOF,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := archiver.TarFileNamesWithin(bytes.NewReader(tt.data), limit, tt.maxDecompressed)
			if tt.wantErrIs != nil {
				require.ErrorIs(t, err, tt.wantErrIs)
				if tt.wantErrText != "" {
					assert.Contains(t, err.Error(), tt.wantErrText)
				}
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// FileNames opens the archive file for each call, and closes it again.
func TestTarReader_FileNames(t *testing.T) {
	names := []string{"example-1.0.0/PKG-INFO", "example-1.0.0/setup.py"}
	gz, _ := tarGzOf(t, names...)
	path := filepath.Join(t.TempDir(), "example-1.0.0.tar.gz")
	require.NoError(t, os.WriteFile(path, gz, 0o600))

	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, reader.Close())
	}()

	for range 2 {
		got, err := reader.FileNames()
		require.NoError(t, err)
		assert.Equal(t, names, got)
	}

	// When the file is gone, FileNames returns the error from os.Open.
	require.NoError(t, os.Remove(path))
	got, err := reader.FileNames()
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Nil(t, got)
}

// readFile reads from an io.Reader, so these rows need no file. An empty
// archive is one of them: NewArchiveReader rejects it before ReadFile runs.
func TestTarReadFile_Reader(t *testing.T) {
	const (
		pkgInfo = "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"
		setupPy = "from setuptools import setup\nsetup()\n"
		initPy  = "__version__ = '1.0.0'\n"
		size    = uint64(len(pkgInfo))
		big     = uint64(archiver.MaxReadSize)
		dmax    = archiver.DefaultMaxDecompressedSize
	)
	gz, tarSize := tarGzWith(t,
		tarEntry{name: "example-1.0.0/PKG-INFO", contents: pkgInfo},
		tarEntry{name: "example-1.0.0/setup.py", contents: setupPy},
		tarEntry{name: "example-1.0.0/empty.txt"},
		tarEntry{name: "example-1.0.0/src/__init__.py", contents: initPy},
	)
	dupGz, _ := tarGzWith(t, tarEntry{name: "PKG-INFO", contents: "first"}, tarEntry{name: "PKG-INFO", contents: "second"})
	emptyGz, _ := tarGzWith(t)

	tests := []struct {
		name            string
		data            []byte
		entry           string
		limit           uint64
		budget          uint64
		maxDecompressed uint64
		want            string
		wantErrIs       error  // nil when the error wraps no sentinel
		wantErrText     string // "" when the text is not checked
	}{
		{name: "first entry", data: gz, entry: "example-1.0.0/PKG-INFO", limit: big, budget: big, maxDecompressed: dmax, want: pkgInfo},
		{name: "middle entry", data: gz, entry: "example-1.0.0/setup.py", limit: big, budget: big, maxDecompressed: dmax, want: setupPy},
		{name: "last entry", data: gz, entry: "example-1.0.0/src/__init__.py", limit: big, budget: big, maxDecompressed: dmax, want: initPy},
		{name: "empty entry with no budget", data: gz, entry: "example-1.0.0/empty.txt", limit: big, budget: 0, maxDecompressed: dmax, want: ""},
		{name: "duplicate name reads the first", data: dupGz, entry: "PKG-INFO", limit: big, budget: big, maxDecompressed: dmax, want: "first"},

		{name: "missing entry", data: gz, entry: "example-1.0.0/METADATA", limit: big, budget: big, maxDecompressed: dmax, wantErrText: `file not found: "example-1.0.0/METADATA"`},
		{name: "a name must match in full", data: gz, entry: "PKG-INFO", limit: big, budget: big, maxDecompressed: dmax, wantErrText: `file not found: "PKG-INFO"`},
		{name: "no entries", data: emptyGz, entry: "PKG-INFO", limit: big, budget: big, maxDecompressed: dmax, wantErrText: `file not found: "PKG-INFO"`},

		{name: "entry exactly at the limit", data: gz, entry: "example-1.0.0/PKG-INFO", limit: size, budget: big, maxDecompressed: dmax, want: pkgInfo},
		{
			name: "entry one byte over the limit", data: gz, entry: "example-1.0.0/PKG-INFO", limit: size - 1, budget: big, maxDecompressed: dmax,
			wantErrIs: archiver.ErrTooLarge, wantErrText: fmt.Sprintf("is over %d bytes", size-1),
		},
		{name: "entry exactly at the budget", data: gz, entry: "example-1.0.0/PKG-INFO", limit: big, budget: size, maxDecompressed: dmax, want: pkgInfo},
		{
			name: "entry one byte over the budget", data: gz, entry: "example-1.0.0/PKG-INFO", limit: big, budget: size - 1, maxDecompressed: dmax,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "in all",
		},
		{
			name: "no budget", data: gz, entry: "example-1.0.0/PKG-INFO", limit: big, budget: 0, maxDecompressed: dmax,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "in all",
		},

		// A missing entry makes readFile decompress the whole archive.
		{name: "decompresses exactly to the limit", data: gz, entry: "missing", limit: big, budget: big, maxDecompressed: tarSize, wantErrText: `file not found: "missing"`},
		{
			name: "decompresses to one byte over the limit", data: gz, entry: "missing", limit: big, budget: big, maxDecompressed: tarSize - 1,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "decompress more than",
		},

		{name: "not gzip data", data: []byte("not a gzip stream"), entry: "PKG-INFO", limit: big, budget: big, maxDecompressed: dmax, wantErrIs: gzip.ErrHeader},
		{name: "no data", data: nil, entry: "PKG-INFO", limit: big, budget: big, maxDecompressed: dmax, wantErrIs: io.EOF},
		{name: "cut-off gzip data", data: gz[:len(gz)/2], entry: "missing", limit: big, budget: big, maxDecompressed: dmax, wantErrIs: io.ErrUnexpectedEOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := archiver.TarReadFileWithin(bytes.NewReader(tt.data), tt.entry, tt.limit, tt.budget, tt.maxDecompressed)
			if tt.wantErrIs != nil || tt.wantErrText != "" {
				require.Error(t, err)
				if tt.wantErrIs != nil {
					require.ErrorIs(t, err, tt.wantErrIs)
				}
				if tt.wantErrText != "" {
					assert.Contains(t, err.Error(), tt.wantErrText)
				}
				assert.Nil(t, got, "an entry that is not read must not be returned cut off")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

// ReadFile and ReadFileBudget open the archive file for each call, and close
// it again.
func TestTarReader_ReadFile(t *testing.T) {
	const pkgInfo = "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"
	gz, _ := tarGzWith(t, tarEntry{name: "example-1.0.0/PKG-INFO", contents: pkgInfo})
	path := filepath.Join(t.TempDir(), "example-1.0.0.tar.gz")
	require.NoError(t, os.WriteFile(path, gz, 0o600))

	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, reader.Close())
	}()

	for range 2 {
		got, err := reader.ReadFile("example-1.0.0/PKG-INFO")
		require.NoError(t, err)
		assert.Equal(t, pkgInfo, string(got))
	}
	got, err := reader.ReadFileBudget("example-1.0.0/PKG-INFO", uint64(len(pkgInfo)))
	require.NoError(t, err)
	assert.Equal(t, pkgInfo, string(got))
	_, err = reader.ReadFileBudget("example-1.0.0/PKG-INFO", uint64(len(pkgInfo))-1)
	require.ErrorIs(t, err, archiver.ErrTooLarge)

	// When the file is gone, ReadFile and ReadFileBudget return the error
	// from os.Open.
	require.NoError(t, os.Remove(path))
	got, err = reader.ReadFile("example-1.0.0/PKG-INFO")
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Nil(t, got)
	got, err = reader.ReadFileBudget("example-1.0.0/PKG-INFO", archiver.MaxReadSize)
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Nil(t, got)
}

// scanVisit records one call of visit.
type scanVisit struct {
	name  string
	data  string
	errIs error // nil when visit got no error
}

// scanEntries are the entries of the archive that the Scan tests read.
var scanEntries = []tarEntry{
	{name: "example-1.0.0/PKG-INFO", contents: "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"},
	{name: "example-1.0.0/big.txt", contents: strings.Repeat("x", 200)},
	{name: "example-1.0.0/empty.txt"},
	{name: "example-1.0.0/setup.py", contents: "from setuptools import setup\nsetup()\n"},
}

// scanAndRecord calls TarScanWithin, and returns the visits and the budget
// that is left.
func scanAndRecord(t *testing.T, data []byte, limit, budget, maxDecompressed uint64, match func(string, uint64) bool) ([]scanVisit, uint64, error) {
	t.Helper()
	var visits []scanVisit
	err := archiver.TarScanWithin(bytes.NewReader(data), limit, &budget, maxDecompressed, match, func(name string, data []byte, err error) {
		v := scanVisit{name: name, data: string(data)}
		if err != nil {
			require.Nil(t, data, "an entry that is not read must not be given cut off")
			v.errIs = err
		}
		visits = append(visits, v)
	})
	return visits, budget, err
}

// scan reads from an io.Reader, so these rows need no file. An empty archive
// is one of them: NewArchiveReader rejects it before Scan runs.
func TestTarScan_Reader(t *testing.T) {
	const (
		big  = uint64(archiver.MaxReadSize)
		dmax = archiver.DefaultMaxDecompressedSize
	)
	pkgInfo, bigTxt, empty, setupPy := scanEntries[0], scanEntries[1], scanEntries[2], scanEntries[3]
	ok := func(e tarEntry) scanVisit { return scanVisit{name: e.name, data: e.contents} }
	tooLarge := func(e tarEntry) scanVisit { return scanVisit{name: e.name, errIs: archiver.ErrTooLarge} }
	size := func(e tarEntry) uint64 { return uint64(len(e.contents)) }
	all := size(pkgInfo) + size(bigTxt) + size(setupPy)

	gz, tarSize := tarGzWith(t, scanEntries...)
	emptyGz, _ := tarGzWith(t)
	matchAll := func(string, uint64) bool { return true }
	matchNone := func(string, uint64) bool { return false }
	matchText := func(name string, _ uint64) bool { return strings.HasSuffix(name, ".txt") }

	tests := []struct {
		name            string
		data            []byte
		limit           uint64
		budget          uint64
		maxDecompressed uint64
		match           func(string, uint64) bool
		want            []scanVisit
		wantBudget      uint64
		wantErrIs       error // nil when Scan returns no error
	}{
		{
			name: "all entries in order", data: gz, limit: big, budget: big, maxDecompressed: dmax, match: matchAll,
			want: []scanVisit{ok(pkgInfo), ok(bigTxt), ok(empty), ok(setupPy)}, wantBudget: big - all,
		},
		{name: "no entry matches", data: gz, limit: big, budget: big, maxDecompressed: dmax, match: matchNone, wantBudget: big},
		{
			name: "only matching entries", data: gz, limit: big, budget: big, maxDecompressed: dmax, match: matchText,
			want: []scanVisit{ok(bigTxt), ok(empty)}, wantBudget: big - size(bigTxt),
		},
		{name: "no entries", data: emptyGz, limit: big, budget: big, maxDecompressed: dmax, match: matchAll, wantBudget: big},

		// An entry that is too large does not stop the scan, and it does not
		// use the budget.
		{
			name: "entry exactly at the limit", data: gz, limit: size(bigTxt), budget: big, maxDecompressed: dmax, match: matchAll,
			want: []scanVisit{ok(pkgInfo), ok(bigTxt), ok(empty), ok(setupPy)}, wantBudget: big - all,
		},
		{
			name: "entry one byte over the limit", data: gz, limit: size(bigTxt) - 1, budget: big, maxDecompressed: dmax, match: matchAll,
			want: []scanVisit{ok(pkgInfo), tooLarge(bigTxt), ok(empty), ok(setupPy)}, wantBudget: big - all + size(bigTxt),
		},
		{
			name: "budget exactly for all entries", data: gz, limit: big, budget: all, maxDecompressed: dmax, match: matchAll,
			want: []scanVisit{ok(pkgInfo), ok(bigTxt), ok(empty), ok(setupPy)}, wantBudget: 0,
		},
		{
			name: "budget one byte short", data: gz, limit: big, budget: all - 1, maxDecompressed: dmax, match: matchAll,
			want: []scanVisit{ok(pkgInfo), ok(bigTxt), ok(empty), tooLarge(setupPy)}, wantBudget: size(setupPy) - 1,
		},
		{
			name: "an entry over the budget leaves it for later entries", data: gz, limit: big, budget: size(pkgInfo) + size(setupPy), maxDecompressed: dmax, match: matchAll,
			want: []scanVisit{ok(pkgInfo), tooLarge(bigTxt), ok(empty), ok(setupPy)}, wantBudget: 0,
		},
		{
			name: "no budget reads only empty entries", data: gz, limit: big, budget: 0, maxDecompressed: dmax, match: matchAll,
			want: []scanVisit{tooLarge(pkgInfo), tooLarge(bigTxt), ok(empty), tooLarge(setupPy)}, wantBudget: 0,
		},

		{
			name: "decompresses exactly to the limit", data: gz, limit: big, budget: big, maxDecompressed: tarSize, match: matchNone,
			wantBudget: big,
		},
		{
			name: "decompresses to one byte over the limit", data: gz, limit: big, budget: big, maxDecompressed: tarSize - 1, match: matchNone,
			wantBudget: big, wantErrIs: archiver.ErrTooLarge,
		},

		{name: "not gzip data", data: []byte("not a gzip stream"), limit: big, budget: big, maxDecompressed: dmax, match: matchAll, wantBudget: big, wantErrIs: gzip.ErrHeader},
		{name: "no data", data: nil, limit: big, budget: big, maxDecompressed: dmax, match: matchAll, wantBudget: big, wantErrIs: io.EOF},
		{name: "cut-off gzip data", data: gz[:len(gz)/2], limit: big, budget: big, maxDecompressed: dmax, match: matchNone, wantBudget: big, wantErrIs: io.ErrUnexpectedEOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, budget, err := scanAndRecord(t, tt.data, tt.limit, tt.budget, tt.maxDecompressed, tt.match)
			if tt.wantErrIs != nil {
				require.ErrorIs(t, err, tt.wantErrIs)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, got, len(tt.want))
			for i, w := range tt.want {
				assert.Equal(t, w.name, got[i].name)
				if w.errIs != nil {
					require.ErrorIs(t, got[i].errIs, w.errIs, "visit of %s", w.name)
					continue
				}
				require.NoError(t, got[i].errIs, "visit of %s", w.name)
				assert.Equal(t, w.data, got[i].data)
			}
			assert.Equal(t, tt.wantBudget, budget)
		})
	}
}

// match gets each name and the size from its header, in order, also for the
// entries that it does not accept.
func TestTarScan_MatchGetsNamesAndSizes(t *testing.T) {
	gz, _ := tarGzWith(t, scanEntries...)
	type call struct {
		name string
		size uint64
	}
	var got []call
	_, _, err := scanAndRecord(t, gz, archiver.MaxReadSize, archiver.MaxReadSize, archiver.DefaultMaxDecompressedSize, func(name string, size uint64) bool {
		got = append(got, call{name, size})
		return false
	})
	require.NoError(t, err)

	want := make([]call, len(scanEntries))
	for i, e := range scanEntries {
		want[i] = call{e.name, uint64(len(e.contents))}
	}
	assert.Equal(t, want, got)
}

// Scan calls visit for an entry before it calls match for the next entry, so
// match can use what visit found.
func TestTarScan_VisitBeforeNextMatch(t *testing.T) {
	gz, _ := tarGzWith(t, scanEntries...)
	budget := uint64(archiver.MaxReadSize)
	var found bool
	var visited []string
	err := archiver.TarScanWithin(bytes.NewReader(gz), archiver.MaxReadSize, &budget, archiver.DefaultMaxDecompressedSize,
		func(string, uint64) bool { return !found },
		func(name string, _ []byte, err error) {
			require.NoError(t, err)
			found = true
			visited = append(visited, name)
		})
	require.NoError(t, err)
	assert.Equal(t, []string{scanEntries[0].name}, visited, "match must see the first visit")
}

// Two scans that get the same budget share it: the second scan can read only
// what the first one left.
func TestTarScan_SharedBudget(t *testing.T) {
	gz, _ := tarGzWith(t, scanEntries...)
	pkgInfo := scanEntries[0]
	budget := uint64(len(pkgInfo.contents))
	matchPKGInfo := func(name string, _ uint64) bool { return name == pkgInfo.name }

	var errs []error
	visit := func(_ string, _ []byte, err error) { errs = append(errs, err) }
	for range 2 {
		require.NoError(t, archiver.TarScanWithin(bytes.NewReader(gz), archiver.MaxReadSize, &budget, archiver.DefaultMaxDecompressedSize, matchPKGInfo, visit))
	}
	require.Len(t, errs, 2)
	require.NoError(t, errs[0], "the first scan has the budget for the entry")
	require.ErrorIs(t, errs[1], archiver.ErrTooLarge, "the first scan used the budget")
	assert.Contains(t, errs[1].Error(), "in all")
	assert.Equal(t, uint64(0), budget)
}

// Scan opens the archive file for each call, and closes it again.
func TestTarReader_Scan(t *testing.T) {
	gz, _ := tarGzWith(t, scanEntries...)
	path := filepath.Join(t.TempDir(), "example-1.0.0.tar.gz")
	require.NoError(t, os.WriteFile(path, gz, 0o600))

	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, reader.Close())
	}()
	scanner, ok := reader.(archiver.Scanner)
	require.True(t, ok, "a tar reader is a Scanner")

	matchAll := func(string, uint64) bool { return true }
	for range 2 {
		budget := uint64(archiver.MaxReadSize)
		var got []string
		require.NoError(t, scanner.Scan(&budget, matchAll, func(_ string, data []byte, err error) {
			require.NoError(t, err)
			got = append(got, string(data))
		}))
		want := make([]string, len(scanEntries))
		for i, e := range scanEntries {
			want[i] = e.contents
		}
		assert.Equal(t, want, got)
	}

	// When the file is gone, Scan returns the error from os.Open, and it
	// calls neither match nor visit.
	require.NoError(t, os.Remove(path))
	budget := uint64(archiver.MaxReadSize)
	err = scanner.Scan(&budget,
		func(string, uint64) bool { t.Error("match was called"); return true },
		func(string, []byte, error) { t.Error("visit was called") })
	require.ErrorIs(t, err, os.ErrNotExist)
}

// zipEntry is an entry for zipWith. A raw entry is written as it is, with
// the header fields in hdr, so that its header can disagree with its data.
type zipEntry struct {
	name     string
	contents string
	method   uint16
	raw      *zip.FileHeader
}

// zipWith returns a zip archive with the given entries, in order.
func zipWith(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		var w io.Writer
		var err error
		if e.raw != nil {
			w, err = zw.CreateRaw(e.raw)
		} else {
			w, err = zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: e.method})
		}
		require.NoError(t, err)
		_, err = w.Write([]byte(e.contents))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// rawStored returns the header of a stored entry that holds data, but whose
// header gives size as its uncompressed size and crc as its checksum.
func rawStored(name, data string, size uint64, crc uint32) *zip.FileHeader {
	return &zip.FileHeader{
		Name:               name,
		Method:             zip.Store,
		CRC32:              crc,
		CompressedSize64:   uint64(len(data)),
		UncompressedSize64: size,
	}
}

// openAndReadFile of the zip reader finds, opens and reads an entry of an
// archive in memory, so these rows need no file.
func TestZipReadFile_Reader(t *testing.T) {
	const (
		metadata = "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"
		record   = "example/__init__.py,,\n"
		initPy   = "__version__ = '1.0.0'\n"
		size     = uint64(len(metadata))
		big      = uint64(archiver.MaxReadSize)
	)
	data := zipWith(t,
		zipEntry{name: "example-1.0.0.dist-info/METADATA", contents: metadata, method: zip.Deflate},
		zipEntry{name: "example-1.0.0.dist-info/RECORD", contents: record, method: zip.Store},
		zipEntry{name: "example-1.0.0.dist-info/empty.txt", method: zip.Deflate},
		zipEntry{name: "example/__init__.py", contents: initPy, method: zip.Deflate},
	)
	dupData := zipWith(t,
		zipEntry{name: "METADATA", contents: "first", method: zip.Deflate},
		zipEntry{name: "METADATA", contents: "second", method: zip.Deflate},
	)
	emptyData := zipWith(t)
	const hello = "hello"
	helloCRC := crc32.ChecksumIEEE([]byte(hello))
	// The header gives a size of 3 bytes, but the entry holds 5.
	shortHeader := zipWith(t, zipEntry{name: "METADATA", contents: hello, raw: rawStored("METADATA", hello, 3, helloCRC)})
	// The header gives a size of 10 bytes, but the entry holds 5.
	longHeader := zipWith(t, zipEntry{name: "METADATA", contents: hello, raw: rawStored("METADATA", hello, 10, helloCRC)})
	badCRC := zipWith(t, zipEntry{name: "METADATA", contents: hello, raw: rawStored("METADATA", hello, 5, helloCRC+1)})

	tests := []struct {
		name        string
		data        []byte
		entry       string
		limit       uint64
		budget      uint64
		want        string
		wantErrIs   error  // nil when the error wraps no sentinel
		wantErrText string // "" when the text is not checked
	}{
		{name: "first entry", data: data, entry: "example-1.0.0.dist-info/METADATA", limit: big, budget: big, want: metadata},
		{name: "stored entry", data: data, entry: "example-1.0.0.dist-info/RECORD", limit: big, budget: big, want: record},
		{name: "last entry", data: data, entry: "example/__init__.py", limit: big, budget: big, want: initPy},
		{name: "empty entry with no budget", data: data, entry: "example-1.0.0.dist-info/empty.txt", limit: big, budget: 0, want: ""},
		{name: "duplicate name reads the first", data: dupData, entry: "METADATA", limit: big, budget: big, want: "first"},

		{name: "missing entry", data: data, entry: "example-1.0.0.dist-info/WHEEL", limit: big, budget: big, wantErrText: `file not found: "example-1.0.0.dist-info/WHEEL"`},
		{name: "a name must match in full", data: data, entry: "METADATA", limit: big, budget: big, wantErrText: `file not found: "METADATA"`},
		{name: "no entries", data: emptyData, entry: "METADATA", limit: big, budget: big, wantErrText: `file not found: "METADATA"`},

		{name: "entry exactly at the limit", data: data, entry: "example-1.0.0.dist-info/METADATA", limit: size, budget: big, want: metadata},
		{
			name: "entry one byte over the limit", data: data, entry: "example-1.0.0.dist-info/METADATA", limit: size - 1, budget: big,
			wantErrIs: archiver.ErrTooLarge, wantErrText: fmt.Sprintf("is over %d bytes", size-1),
		},
		{name: "entry exactly at the budget", data: data, entry: "example-1.0.0.dist-info/METADATA", limit: big, budget: size, want: metadata},
		{
			name: "entry one byte over the budget", data: data, entry: "example-1.0.0.dist-info/METADATA", limit: big, budget: size - 1,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "in all",
		},
		{
			name: "no budget", data: data, entry: "example-1.0.0.dist-info/METADATA", limit: big, budget: 0,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "in all",
		},

		// archive/zip finds that a header disagrees with its data only when
		// it reads the data.
		{name: "header size smaller than the data", data: shortHeader, entry: "METADATA", limit: big, budget: big, wantErrIs: zip.ErrFormat},
		{name: "header size larger than the data", data: longHeader, entry: "METADATA", limit: big, budget: big, wantErrIs: io.ErrUnexpectedEOF},
		{name: "bad checksum", data: badCRC, entry: "METADATA", limit: big, budget: big, wantErrIs: zip.ErrChecksum},
		// The header size is checked before the data is read.
		{
			name: "header size over the limit", data: longHeader, entry: "METADATA", limit: 9, budget: big,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "is over 9 bytes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := archiver.ZipReadFileWithin(bytes.NewReader(tt.data), int64(len(tt.data)), tt.entry, tt.limit, tt.budget)
			if tt.wantErrIs != nil || tt.wantErrText != "" {
				require.Error(t, err)
				if tt.wantErrIs != nil {
					require.ErrorIs(t, err, tt.wantErrIs)
				}
				if tt.wantErrText != "" {
					assert.Contains(t, err.Error(), tt.wantErrText)
				}
				assert.Nil(t, got, "an entry that is not read must not be returned cut off")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

// A zip reader for an archive in memory has no file to close, so its Close
// does nothing. Its other methods work as for a file.
func TestZipReader_FromMemory(t *testing.T) {
	data := zipWith(t,
		zipEntry{name: "METADATA", contents: "Name: example\n", method: zip.Deflate},
		zipEntry{name: "RECORD", method: zip.Deflate},
	)
	reader, err := archiver.ZipReaderFrom(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)

	names, err := reader.FileNames()
	require.NoError(t, err)
	assert.Equal(t, []string{"METADATA", "RECORD"}, names)
	got, err := reader.ReadFile("METADATA")
	require.NoError(t, err)
	assert.Equal(t, "Name: example\n", string(got))

	require.NoError(t, reader.Close())
	require.NoError(t, reader.Close(), "a second Close also does nothing")
}

// A zip reader opens the archive file once, in NewArchiveReader. ReadFile and
// ReadFileBudget read from that open file, and Close closes it.
func TestZipReader_ReadFile(t *testing.T) {
	const metadata = "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"
	data := zipWith(t, zipEntry{name: "example-1.0.0.dist-info/METADATA", contents: metadata, method: zip.Deflate})
	path := filepath.Join(t.TempDir(), "example-1.0.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(path, data, 0o600))

	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)

	for range 2 {
		got, err := reader.ReadFile("example-1.0.0.dist-info/METADATA")
		require.NoError(t, err)
		assert.Equal(t, metadata, string(got))
	}
	got, err := reader.ReadFileBudget("example-1.0.0.dist-info/METADATA", uint64(len(metadata)))
	require.NoError(t, err)
	assert.Equal(t, metadata, string(got))
	_, err = reader.ReadFileBudget("example-1.0.0.dist-info/METADATA", uint64(len(metadata))-1)
	require.ErrorIs(t, err, archiver.ErrTooLarge)

	// The reader keeps the file open, so it can still read after the file
	// is removed.
	require.NoError(t, os.Remove(path))
	got, err = reader.ReadFile("example-1.0.0.dist-info/METADATA")
	require.NoError(t, err)
	assert.Equal(t, metadata, string(got))

	// Close closes the file. After that, ReadFile cannot read the entry.
	require.NoError(t, reader.Close())
	got, err = reader.ReadFile("example-1.0.0.dist-info/METADATA")
	require.ErrorIs(t, err, os.ErrClosed)
	assert.Nil(t, got)
}

// FileNames of the zip reader reads an archive from memory, so these rows
// need no file. FileNames reads no entry data, so an entry whose data is bad
// is still listed.
func TestZipFileNames_Reader(t *testing.T) {
	const hello = "hello"
	helloCRC := crc32.ChecksumIEEE([]byte(hello))
	many := make([]zipEntry, 10_000)
	manyNames := make([]string, len(many))
	for i := range many {
		manyNames[i] = fmt.Sprintf("example/module_%05d.py", i)
		many[i] = zipEntry{name: manyNames[i], method: zip.Store}
	}
	// The zip format stores a name length in 16 bits.
	longName := strings.Repeat("a", 65_535)

	tests := []struct {
		name    string
		entries []zipEntry
		want    []string
	}{
		{
			name: "names in order",
			entries: []zipEntry{
				{name: "example-1.0.0.dist-info/METADATA", contents: "Name: example\n", method: zip.Deflate},
				{name: "example-1.0.0.dist-info/RECORD", method: zip.Store},
				{name: "example/__init__.py", contents: "__version__ = '1.0.0'\n", method: zip.Deflate},
			},
			want: []string{"example-1.0.0.dist-info/METADATA", "example-1.0.0.dist-info/RECORD", "example/__init__.py"},
		},
		{
			name:    "directory entries",
			entries: []zipEntry{{name: "example/", method: zip.Store}, {name: "example/__init__.py", method: zip.Deflate}},
			want:    []string{"example/", "example/__init__.py"},
		},
		{
			name:    "non-ASCII names",
			entries: []zipEntry{{name: "exämple/日本語.txt", method: zip.Deflate}},
			want:    []string{"exämple/日本語.txt"},
		},
		{name: "longest name", entries: []zipEntry{{name: longName, method: zip.Store}}, want: []string{longName}},
		{name: "many names", entries: many, want: manyNames},
		{
			name: "entries with bad data",
			entries: []zipEntry{
				{name: "short", contents: hello, raw: rawStored("short", hello, 3, helloCRC)},
				{name: "long", contents: hello, raw: rawStored("long", hello, 10, helloCRC)},
				{name: "bad-crc", contents: hello, raw: rawStored("bad-crc", hello, 5, helloCRC+1)},
			},
			want: []string{"short", "long", "bad-crc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := zipWith(t, tt.entries...)
			reader, err := archiver.ZipReaderFrom(bytes.NewReader(data), int64(len(data)))
			require.NoError(t, err)

			got, err := reader.FileNames()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// zip.OpenReader reads the names of a zip archive into memory, in
// NewArchiveReader. So FileNames returns them again on each call, and also
// after Close.
func TestZipReader_FileNames(t *testing.T) {
	data := zipWith(t,
		zipEntry{name: "example-1.0.0.dist-info/METADATA", contents: "Name: example\n", method: zip.Deflate},
		zipEntry{name: "example/__init__.py", method: zip.Deflate},
	)
	path := filepath.Join(t.TempDir(), "example-1.0.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	want := []string{"example-1.0.0.dist-info/METADATA", "example/__init__.py"}

	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	for range 2 {
		got, err := reader.FileNames()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}

	require.NoError(t, reader.Close())
	got, err := reader.FileNames()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

// mustNotRead is a reader that fails the test when it is read.
type mustNotRead struct{ t *testing.T }

func (r mustNotRead) Read([]byte) (int, error) {
	r.t.Error("the entry was read")
	return 0, io.EOF
}

// readFile of the zip reader reads the data of an entry from any reader, so
// these rows need no zip archive. The header size is only a hint for the
// first allocation: readFile reads all the data that r gives, up to the
// limit and the budget. archive/zip finds a header that disagrees with its
// data, not readFile.
func TestZipReadEntry(t *testing.T) {
	const (
		metadata = "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"
		size     = uint64(len(metadata))
		big      = uint64(archiver.MaxReadSize)
	)
	errRead := errors.New("read error")

	tests := []struct {
		name        string
		r           func(t *testing.T) io.Reader
		size        uint64 // the size from the header of the entry
		limit       uint64
		budget      uint64
		want        string
		wantErrIs   error
		wantErrText string // "" when the text is not checked
	}{
		{name: "header size is the data size", size: size, limit: big, budget: big, want: metadata},
		{name: "header size 0", size: 0, limit: big, budget: big, want: metadata},
		{name: "header size smaller than the data", size: 3, limit: big, budget: big, want: metadata},
		{name: "header size larger than the data", size: size + 100, limit: big, budget: big, want: metadata},
		{
			name: "empty entry with no budget", r: func(*testing.T) io.Reader { return strings.NewReader("") },
			size: 0, limit: big, budget: 0, want: "",
		},

		{name: "entry exactly at the limit", size: size, limit: size, budget: big, want: metadata},
		{
			name: "entry one byte over the limit", size: size, limit: size - 1, budget: big,
			wantErrIs: archiver.ErrTooLarge, wantErrText: fmt.Sprintf("is over %d bytes", size-1),
		},
		{
			name: "data over the limit, header size under it", size: 0, limit: size - 1, budget: big,
			wantErrIs: archiver.ErrTooLarge, wantErrText: fmt.Sprintf("is over %d bytes", size-1),
		},
		{
			name: "header size over the limit is rejected before the read", r: func(t *testing.T) io.Reader { return mustNotRead{t} },
			size: size, limit: size - 1, budget: big,
			wantErrIs: archiver.ErrTooLarge, wantErrText: fmt.Sprintf("is over %d bytes", size-1),
		},

		{name: "entry exactly at the budget", size: size, limit: big, budget: size, want: metadata},
		{
			name: "entry one byte over the budget", size: size, limit: big, budget: size - 1,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "in all",
		},
		{
			name: "data over the budget, header size under it", size: 0, limit: big, budget: size - 1,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "in all",
		},
		{
			name: "header size over the budget is rejected before the read", r: func(t *testing.T) io.Reader { return mustNotRead{t} },
			size: size, limit: big, budget: size - 1,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "in all",
		},
		{name: "no budget", size: size, limit: big, budget: 0, wantErrIs: archiver.ErrTooLarge, wantErrText: "in all"},

		{
			name: "read error", r: func(*testing.T) io.Reader { return iotest.ErrReader(errRead) },
			size: size, limit: big, budget: big, wantErrIs: errRead,
		},
		{
			name: "read error after some data",
			r: func(*testing.T) io.Reader {
				return io.MultiReader(strings.NewReader(metadata[:10]), iotest.ErrReader(errRead))
			},
			size: size, limit: big, budget: big, wantErrIs: errRead,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r io.Reader = strings.NewReader(metadata)
			if tt.r != nil {
				r = tt.r(t)
			}
			got, err := archiver.ZipReadEntryWithin(r, "METADATA", tt.size, tt.limit, tt.budget)
			if tt.wantErrIs != nil {
				require.ErrorIs(t, err, tt.wantErrIs)
				if tt.wantErrText != "" {
					assert.Contains(t, err.Error(), tt.wantErrText)
				}
				assert.Nil(t, got, "an entry that is not read must not be returned cut off")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

// A zip header can give a size larger than its data, so readFile does not
// allocate the header size before it reads. An entry with 3 bytes of data
// and a header size of MaxReadSize allocates far less than MaxReadSize.
func TestZipReadEntry_DoesNotTrustHeaderSize(t *testing.T) {
	var got []byte
	var err error
	allocbudget.CheckMaxBytes(t, 4<<20, func() {
		got, err = archiver.ZipReadEntryWithin(strings.NewReader("abc"), "METADATA", archiver.MaxReadSize, archiver.MaxReadSize, archiver.MaxReadSize)
	})
	require.NoError(t, err)
	assert.Equal(t, "abc", string(got))
}

// zipFiles returns hand-built zip entries with the given names. They have
// headers but no data.
func zipFiles(names ...string) []*zip.File {
	files := make([]*zip.File, len(names))
	for i, name := range names {
		files[i] = &zip.File{FileHeader: zip.FileHeader{Name: name}}
	}
	return files
}

// fileNames of the zip reader reads only the entry headers, so these rows
// use entries built by hand, with no zip archive.
func TestZipFileNames(t *testing.T) {
	tests := []struct {
		name  string
		files []*zip.File
		want  []string
	}{
		{name: "nil entries"},
		{name: "no entries", files: []*zip.File{}},
		{
			name:  "names in order",
			files: zipFiles("example-1.0.0.dist-info/METADATA", "example-1.0.0.dist-info/RECORD", "example/__init__.py"),
			want:  []string{"example-1.0.0.dist-info/METADATA", "example-1.0.0.dist-info/RECORD", "example/__init__.py"},
		},
		{name: "duplicate names are all listed", files: zipFiles("METADATA", "METADATA"), want: []string{"METADATA", "METADATA"}},
		{name: "an empty name is listed", files: zipFiles("", "METADATA"), want: []string{"", "METADATA"}},
		{
			// The names are given as they are, with no cleaning.
			name:  "names are not cleaned",
			files: zipFiles("./a/../METADATA", "/abs/path", `dir\file`),
			want:  []string{"./a/../METADATA", "/abs/path", `dir\file`},
		},
		{
			// fileNames reads no sizes, so a header size does not matter.
			name: "header sizes do not matter",
			files: []*zip.File{
				{FileHeader: zip.FileHeader{Name: "huge", UncompressedSize64: math.MaxUint64}},
				{FileHeader: zip.FileHeader{Name: "empty"}},
			},
			want: []string{"huge", "empty"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, archiver.ZipFileNamesOf(tt.files))
		})
	}
}

// TestOpenTarGz_CheckHasDecompressLimit tests that the format check of
// NewArchiveReaderWithLimit has the decompression limit of the other passes.
// One tar.Reader.Next call reads all the PAX headers in a sequence, so a
// sequence of large PAX headers before the first entry made the check
// decompress without a limit.
func TestOpenTarGz_CheckHasDecompressLimit(t *testing.T) {
	// A tar archive of one empty file with a PAX record of almost 1 MiB is: the PAX
	// header block and its data, then the file header, then two zero blocks.
	// Keep the PAX part only.
	var one bytes.Buffer
	tw := tar.NewWriter(&one)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name:       "pad",
		Typeflag:   tar.TypeReg,
		Mode:       0o644,
		Format:     tar.FormatPAX,
		PAXRecords: map[string]string{"comment": strings.Repeat("a", 1<<20-64)},
	}))
	require.NoError(t, tw.Close())
	pax := one.Bytes()[:one.Len()-3*512]

	// The PAX header 8 times, then a real entry: about 8 MiB decompressed
	// before the first entry.
	var raw bytes.Buffer
	for range 8 {
		raw.Write(pax)
	}
	tw = tar.NewWriter(&raw)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "foo-1.0/PKG-INFO", Mode: 0o644, Size: 2}))
	_, err := tw.Write([]byte("ok"))
	require.NoError(t, err)
	require.NoError(t, tw.Close())

	var gz bytes.Buffer
	gzw := newGzipWriter(t, &gz)
	_, err = gzw.Write(raw.Bytes())
	require.NoError(t, err)
	require.NoError(t, gzw.Close())
	path := filepath.Join(t.TempDir(), "foo-1.0.tar.gz")
	require.NoError(t, os.WriteFile(path, gz.Bytes(), 0o600))

	// With a limit larger than the archive, the check reads the entry.
	reader, err := archiver.NewArchiveReaderWithLimit(path, uint64(raw.Len()), archiver.DefaultMaxEntries)
	require.NoError(t, err)
	require.NoError(t, reader.Close())

	// With a limit of 1 MiB, the check stops in the PAX headers.
	_, err = archiver.NewArchiveReaderWithLimit(path, 1<<20, archiver.DefaultMaxEntries)
	require.ErrorIs(t, err, archiver.ErrTooLarge)
}

// Each pass over a tar archive, and the open of a zip archive, stops at the
// entry after maxEntries. An archive at the limit is read.
func TestArchiveReader_MaxEntries(t *testing.T) {
	names := []string{"pkg-1.0/a", "pkg-1.0/b", "pkg-1.0/PKG-INFO"}
	gz, _ := tarGzOf(t, names...)
	tarPath := filepath.Join(t.TempDir(), "pkg-1.0.tar.gz")
	require.NoError(t, os.WriteFile(tarPath, gz, 0o600))

	zipEntries := make([]zipEntry, len(names))
	for i, n := range names {
		zipEntries[i] = zipEntry{name: n, contents: "x"}
	}
	zipPath := filepath.Join(t.TempDir(), "pkg-1.0.zip")
	require.NoError(t, os.WriteFile(zipPath, zipWith(t, zipEntries...), 0o600))

	open := func(t *testing.T, path string, maxEntries uint64) archiver.ArchiveReader {
		t.Helper()
		r, err := archiver.NewArchiveReaderWithLimit(path, archiver.DefaultMaxDecompressedSize, maxEntries)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, r.Close()) })
		return r
	}
	matchAll := func(string, uint64) bool { return true }
	visitNone := func(string, []byte, error) {}

	t.Run("tar at the limit", func(t *testing.T) {
		r := open(t, tarPath, 3)
		got, err := r.FileNames()
		require.NoError(t, err)
		assert.Equal(t, names, got)
		_, err = r.ReadFile("pkg-1.0/PKG-INFO")
		require.NoError(t, err)
		budget := uint64(archiver.MaxReadSize)
		require.NoError(t, r.(archiver.Scanner).Scan(&budget, matchAll, visitNone))
	})

	t.Run("tar over the limit", func(t *testing.T) {
		// The open reads one entry, so it passes with a limit of 2. Each pass
		// stops at the third entry.
		r := open(t, tarPath, 2)
		_, err := r.FileNames()
		require.ErrorIs(t, err, archiver.ErrTooLarge)
		assert.Contains(t, err.Error(), "the archive has more than 2 entries")
		_, err = r.ReadFile("pkg-1.0/PKG-INFO")
		require.ErrorIs(t, err, archiver.ErrTooLarge)
		budget := uint64(archiver.MaxReadSize)
		require.ErrorIs(t, r.(archiver.Scanner).Scan(&budget, matchAll, visitNone), archiver.ErrTooLarge)

		// An entry before the limit is still found.
		got, err := r.ReadFile("pkg-1.0/a")
		require.NoError(t, err)
		assert.NotNil(t, got)
	})

	t.Run("zip at the limit", func(t *testing.T) {
		got, err := open(t, zipPath, 3).FileNames()
		require.NoError(t, err)
		assert.Equal(t, names, got)
	})

	t.Run("zip over the limit", func(t *testing.T) {
		_, err := archiver.NewArchiveReaderWithLimit(zipPath, archiver.DefaultMaxDecompressedSize, 2)
		require.ErrorIs(t, err, archiver.ErrTooLarge)
		assert.Contains(t, err.Error(), "the archive has more than 2 entries")
	})
}
