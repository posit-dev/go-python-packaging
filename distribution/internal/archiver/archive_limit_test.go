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

// tarGzNames returns a gzipped tar archive with an entry for each name, in
// order. Each entry holds dataSize zero bytes. format is the tar format of
// each header: tar.FormatGNU puts a long name in a GNU long-name record.
func tarGzNames(t *testing.T, names []string, dataSize int64, format tar.Format) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := newGzipWriter(t, &buf)
	tw := tar.NewWriter(gzw)
	for _, name := range names {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: dataSize, Format: format}))
		_, err := io.CopyN(tw, zeroReader{}, dataSize)
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())
	return buf.Bytes()
}

// TarFileNamesWithin returns the entry names of a gzipped tar archive, with a
// limit on the names and a limit on decompression. It reads from an
// io.Reader, so the rows need no file. An empty archive is one of them:
// NewArchiveReader rejects it before FileNames runs.
//
// A row gives only what is different from the defaults. A limit of 0 is
// MaxReadSize, and a maxDecompressed of 0 is DefaultMaxDecompressedSize. An
// ErrTooLarge row with no wantErrText expects the error of the names limit.
//
// The names limit counts 16 bytes for each entry, so that many short names
// cannot make a list of names far larger than the limit: each string in the
// list takes 16 bytes more than its text. With MaxReadSize, the short-name
// rows needed about 3.9 million entries and took 8.5 seconds. The long-name
// rows wrote 64 MiB of names and took 4 seconds under -race. So these rows use
// smaller limits. The rows at a limit and 1 byte on each side of it make the
// test fail if the limit check moves by 1 byte in either direction.
func TestTarFileNamesWithin(t *testing.T) {
	const (
		shortLimit = 65_536    // 64 KiB, for the short-name rows
		longLimit  = 4_194_304 // 4 MiB, for the long-name rows
	)

	names := []string{"example-1.0.0/PKG-INFO", "example-1.0.0/setup.py", "example-1.0.0/src/example/__init__.py"}
	gz, tarSize := tarGzOf(t, names...)
	emptyGz, _ := tarGzOf(t)
	inMemory := func(data []byte, want []string) func(*testing.T) ([]byte, []string) {
		return func(*testing.T) ([]byte, []string) { return data, want }
	}

	// shortNames writes names of nameLen bytes, then one last name. The last
	// name brings the total to shortLimit plus over bytes, so a negative over
	// is under the limit. Each entry holds dataSize bytes of data.
	shortNames := func(nameLen, over int, dataSize int64) func(*testing.T) ([]byte, []string) {
		return func(t *testing.T) ([]byte, []string) {
			// count names of cost bytes leave between cost and 2*cost-1 bytes
			// of the limit, so the last name at the limit is never negative.
			cost := nameLen + 16
			count := shortLimit/cost - 1
			lastLen := shortLimit - count*cost - 16 + over
			require.GreaterOrEqual(t, lastLen, 0)
			require.Equal(t, shortLimit+over, count*cost+lastLen+16, "the names count the limit plus over")

			want := make([]string, 0, count+1)
			for range count {
				want = append(want, strings.Repeat("a", nameLen))
			}
			want = append(want, strings.Repeat("b", lastLen))
			return tarGzNames(t, want, dataSize, tar.FormatUnknown), want
		}
	}

	// Each long name goes in a GNU long-name record, which tar limits to 1 MiB.
	longName := strings.Repeat("a", 1<<20-1024)
	perName := len(longName) + 16 // each name also counts 16 bytes
	fit := longLimit / perName    // the most long names that the limit allows
	// rest is the part of the limit that fit long names leave. A last name of
	// rest-16 bytes brings the total exactly to the limit.
	rest := longLimit - fit*perName
	require.Greater(t, rest, 16, "the rest of the limit must hold a name of at least 1 byte")
	require.Equal(t, longLimit, fit*perName+(rest-16)+16, "the row at the limit is exactly at the limit")

	// longNames writes count long names, then one more name of lastLen bytes
	// if lastLen is not 0. Each entry holds dataSize bytes of data.
	longNames := func(count, lastLen int, dataSize int64) func(*testing.T) ([]byte, []string) {
		return func(t *testing.T) ([]byte, []string) {
			var want []string
			for range count {
				want = append(want, longName)
			}
			if lastLen > 0 {
				want = append(want, strings.Repeat("b", lastLen))
			}
			return tarGzNames(t, want, dataSize, tar.FormatGNU), want
		}
	}

	tests := []struct {
		name            string
		archive         func(t *testing.T) (data []byte, want []string)
		limit           uint64 // 0 is MaxReadSize
		maxDecompressed uint64 // 0 is DefaultMaxDecompressedSize
		wantErrIs       error
		wantErrText     string
	}{
		{name: "names in order", archive: inMemory(gz, names)},
		{name: "no entries", archive: inMemory(emptyGz, nil)},
		{name: "decompresses exactly to the limit", archive: inMemory(gz, names), maxDecompressed: tarSize},
		{
			name: "decompresses to one byte over the limit", archive: inMemory(gz, nil), maxDecompressed: tarSize - 1,
			wantErrIs: archiver.ErrTooLarge, wantErrText: "decompress more than",
		},
		{name: "not gzip data", archive: inMemory([]byte("not a gzip stream"), nil), wantErrIs: gzip.ErrHeader},
		{name: "no data", archive: inMemory(nil, nil), wantErrIs: io.EOF},
		{name: "cut-off gzip data", archive: inMemory(gz[:len(gz)/2], nil), wantErrIs: io.ErrUnexpectedEOF},

		{name: "short names one byte under the limit", archive: shortNames(1, -1, 0), limit: shortLimit},
		{name: "short names at the limit", archive: shortNames(1, 0, 0), limit: shortLimit},
		{name: "short names one byte over the limit", archive: shortNames(1, 1, 0), limit: shortLimit, wantErrIs: archiver.ErrTooLarge},
		// An empty name counts only its 16 bytes. Without them, 4,096 empty
		// names would count 0 bytes.
		{name: "empty names at the limit", archive: shortNames(0, 0, 0), limit: shortLimit},
		{name: "empty names one byte over the limit", archive: shortNames(0, 1, 0), limit: shortLimit, wantErrIs: archiver.ErrTooLarge},
		{name: "10-byte names at the limit", archive: shortNames(10, 0, 0), limit: shortLimit},
		{name: "10-byte names one byte over the limit", archive: shortNames(10, 1, 0), limit: shortLimit, wantErrIs: archiver.ErrTooLarge},
		// The limit counts names only. If the data is counted, the names go
		// far over the limit.
		{name: "short names with entry data", archive: shortNames(1, 0, 512), limit: shortLimit},

		{name: "one long name", archive: longNames(1, 0, 0), limit: longLimit},
		{name: "one short name under the long limit", archive: longNames(0, 1, 0), limit: longLimit},
		{name: "long names under the limit", archive: longNames(fit, 0, 0), limit: longLimit},
		{name: "long names exactly at the limit", archive: longNames(fit, rest-16, 0), limit: longLimit},
		{name: "long names one byte over the limit", archive: longNames(fit, rest-16+1, 0), limit: longLimit, wantErrIs: archiver.ErrTooLarge},
		{name: "long names over the limit", archive: longNames(fit+1, 0, 0), limit: longLimit, wantErrIs: archiver.ErrTooLarge},
		{name: "long names far over the limit", archive: longNames(2*fit, 0, 0), limit: longLimit, wantErrIs: archiver.ErrTooLarge},
		// The limit counts names only. Each entry holds more data than the
		// space that is left, so the row fails if the data is counted.
		{name: "long names with entry data", archive: longNames(fit, rest-16, int64(rest)+1), limit: longLimit},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limit, maxDecompressed, wantErrText := tt.limit, tt.maxDecompressed, tt.wantErrText
			if limit == 0 {
				limit = archiver.MaxReadSize
			}
			if maxDecompressed == 0 {
				maxDecompressed = archiver.DefaultMaxDecompressedSize
			}
			if errors.Is(tt.wantErrIs, archiver.ErrTooLarge) && wantErrText == "" {
				wantErrText = fmt.Sprintf("entry names are over %d bytes", limit)
			}

			data, want := tt.archive(t)
			got, err := archiver.TarFileNamesWithin(bytes.NewReader(data), limit, maxDecompressed)
			if tt.wantErrIs != nil {
				require.ErrorIs(t, err, tt.wantErrIs)
				if wantErrText != "" {
					assert.Contains(t, err.Error(), wantErrText)
				}
				assert.Nil(t, got, "names over a limit must not be returned cut off")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

// noBudget in a row is a budget of 0, since a 0 there is the default.
const noBudget = math.MaxUint64

// withDefaults gives the limits of a row. A 0 limit or budget is MaxReadSize,
// a 0 maxDecompressed is DefaultMaxDecompressedSize, and noBudget is 0.
func withDefaults(limit, budget, maxDecompressed uint64) (uint64, uint64, uint64) {
	if limit == 0 {
		limit = archiver.MaxReadSize
	}
	switch budget {
	case 0:
		budget = archiver.MaxReadSize
	case noBudget:
		budget = 0
	}
	if maxDecompressed == 0 {
		maxDecompressed = archiver.DefaultMaxDecompressedSize
	}
	return limit, budget, maxDecompressed
}

// checkRead checks a read: want if the row expects no error, else an error
// that wraps wantErrIs and holds wantErrText, and no data.
func checkRead(t *testing.T, got []byte, err error, want string, wantErrIs error, wantErrText string) {
	t.Helper()
	if wantErrIs == nil && wantErrText == "" {
		require.NoError(t, err)
		assert.Equal(t, want, string(got))
		return
	}
	require.Error(t, err)
	if wantErrIs != nil {
		require.ErrorIs(t, err, wantErrIs)
	}
	if wantErrText != "" {
		assert.Contains(t, err.Error(), wantErrText)
	}
	assert.Nil(t, got, "an entry that is not read must not be returned cut off")
}

// ReadFile of each format reads from memory, so these rows need no file. An
// empty archive is one of them: NewArchiveReader rejects it before ReadFile
// runs. A row with no format runs on both.
func TestReadFileWithin(t *testing.T) {
	const (
		pkg     = "example-1.0.0/PKG-INFO"
		pkgInfo = "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"
		record  = "example/__init__.py,,\n"
		initPy  = "__version__ = '1.0.0'\n"
		size    = uint64(len(pkgInfo))
		hello   = "hello"
	)
	entries := []zipEntry{
		{name: pkg, contents: pkgInfo, method: zip.Deflate},
		{name: "example-1.0.0/RECORD", contents: record, method: zip.Store},
		{name: "example-1.0.0/empty.txt", method: zip.Deflate},
		{name: "example-1.0.0/src/__init__.py", contents: initPy, method: zip.Deflate},
	}
	tarEntries := make([]tarEntry, len(entries))
	for i, e := range entries {
		tarEntries[i] = tarEntry{name: e.name, contents: e.contents}
	}
	gz, tarSize := tarGzWith(t, tarEntries...)
	dupGz, _ := tarGzWith(t, tarEntry{"PKG-INFO", "first"}, tarEntry{"PKG-INFO", "second"})
	emptyGz, _ := tarGzWith(t)
	archives := map[string]map[string][]byte{
		"zip": {
			"":      zipWith(t, entries...),
			"dup":   zipWith(t, zipEntry{name: "PKG-INFO", contents: "first"}, zipEntry{name: "PKG-INFO", contents: "second"}),
			"empty": zipWith(t),
		},
		"tar.gz": {"": gz, "dup": dupGz, "empty": emptyGz},
	}
	helloCRC := crc32.ChecksumIEEE([]byte(hello))
	zipRaw := func(size uint64, crc uint32) []byte {
		return zipWith(t, zipEntry{name: "METADATA", contents: hello, raw: rawStored("METADATA", hello, size, crc)})
	}
	longHeader := zipRaw(10, helloCRC) // the header gives 10 bytes, the entry holds 5

	tests := []struct {
		name, format                   string // no format runs the row on both
		data                           []byte // nil is the archive of the format that archive names
		archive                        string // "", "dup" or "empty"
		entry                          string
		limit, budget, maxDecompressed uint64 // see withDefaults
		want                           string
		wantErrIs                      error  // nil when the error wraps no sentinel
		wantErrText                    string // "" when the text is not checked
	}{
		{name: "first entry", entry: pkg, want: pkgInfo},
		{name: "middle entry, stored in zip", entry: "example-1.0.0/RECORD", want: record},
		{name: "last entry", entry: "example-1.0.0/src/__init__.py", want: initPy},
		{name: "empty entry with no budget", entry: "example-1.0.0/empty.txt", budget: noBudget, want: ""},
		{name: "duplicate name reads the first", archive: "dup", entry: "PKG-INFO", want: "first"},

		{name: "missing entry", entry: "example-1.0.0/METADATA", wantErrText: `file not found: "example-1.0.0/METADATA"`},
		{name: "a name must match in full", entry: "PKG-INFO", wantErrText: `file not found: "PKG-INFO"`},
		{name: "no entries", archive: "empty", entry: "PKG-INFO", wantErrText: `file not found: "PKG-INFO"`},

		{name: "entry exactly at the limit", entry: pkg, limit: size, want: pkgInfo},
		{name: "entry one byte over the limit", entry: pkg, limit: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: fmt.Sprintf("is over %d bytes", size-1)},
		{name: "entry exactly at the budget", entry: pkg, budget: size, want: pkgInfo},
		{name: "entry one byte over the budget", entry: pkg, budget: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: "in all"},
		{name: "no budget", entry: pkg, budget: noBudget, wantErrIs: archiver.ErrTooLarge, wantErrText: "in all"},

		// A missing entry makes readFile decompress the whole archive.
		{name: "decompresses exactly to the limit", format: "tar.gz", entry: "missing", maxDecompressed: tarSize, wantErrText: `file not found: "missing"`},
		{name: "decompresses to one byte over the limit", format: "tar.gz", entry: "missing", maxDecompressed: tarSize - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: "decompress more than"},
		{name: "not gzip data", format: "tar.gz", data: []byte("not a gzip stream"), entry: "PKG-INFO", wantErrIs: gzip.ErrHeader},
		{name: "no data", format: "tar.gz", data: []byte{}, entry: "PKG-INFO", wantErrIs: io.EOF},
		{name: "cut-off gzip data", format: "tar.gz", data: gz[:len(gz)/2], entry: "missing", wantErrIs: io.ErrUnexpectedEOF},

		// archive/zip finds that a header disagrees with its data only when
		// it reads the data.
		{name: "header size smaller than the data", format: "zip", data: zipRaw(3, helloCRC), entry: "METADATA", wantErrIs: zip.ErrFormat},
		{name: "header size larger than the data", format: "zip", data: longHeader, entry: "METADATA", wantErrIs: io.ErrUnexpectedEOF},
		{name: "bad checksum", format: "zip", data: zipRaw(5, helloCRC+1), entry: "METADATA", wantErrIs: zip.ErrChecksum},
		// The header size is checked before the data is read.
		{name: "header size over the limit", format: "zip", data: longHeader, entry: "METADATA", limit: 9, wantErrIs: archiver.ErrTooLarge, wantErrText: "is over 9 bytes"},
	}

	for _, tt := range tests {
		for _, format := range []string{"zip", "tar.gz"} {
			if tt.format != "" && tt.format != format {
				continue
			}
			t.Run(format+"/"+tt.name, func(t *testing.T) {
				data := tt.data
				if data == nil {
					data = archives[format][tt.archive]
				}
				limit, budget, maxDecompressed := withDefaults(tt.limit, tt.budget, tt.maxDecompressed)
				var got []byte
				var err error
				if format == "zip" {
					got, err = archiver.ZipReadFileWithin(bytes.NewReader(data), int64(len(data)), tt.entry, limit, budget)
				} else {
					got, err = archiver.TarReadFileWithin(bytes.NewReader(data), tt.entry, limit, budget, maxDecompressed)
				}
				checkRead(t, got, err, tt.want, tt.wantErrIs, tt.wantErrText)
			})
		}
	}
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
	const big = uint64(archiver.MaxReadSize)
	pkgInfo, bigTxt, empty, setupPy := scanEntries[0], scanEntries[1], scanEntries[2], scanEntries[3]
	ok := func(e tarEntry) scanVisit { return scanVisit{name: e.name, data: e.contents} }
	tooLarge := func(e tarEntry) scanVisit { return scanVisit{name: e.name, errIs: archiver.ErrTooLarge} }
	size := func(e tarEntry) uint64 { return uint64(len(e.contents)) }
	all := size(pkgInfo) + size(bigTxt) + size(setupPy)
	allOK := []scanVisit{ok(pkgInfo), ok(bigTxt), ok(empty), ok(setupPy)}

	gz, tarSize := tarGzWith(t, scanEntries...)
	emptyGz, _ := tarGzWith(t)
	matchNone := func(string, uint64) bool { return false }
	matchText := func(name string, _ uint64) bool { return strings.HasSuffix(name, ".txt") }

	tests := []struct {
		name                           string
		data                           []byte
		limit, budget, maxDecompressed uint64                    // see withDefaults
		match                          func(string, uint64) bool // nil matches all
		want                           []scanVisit
		wantBudget                     uint64
		wantErrIs                      error // nil when Scan returns no error
	}{
		{name: "all entries in order", data: gz, want: allOK, wantBudget: big - all},
		{name: "no entry matches", data: gz, match: matchNone, wantBudget: big},
		{name: "only matching entries", data: gz, match: matchText, want: []scanVisit{ok(bigTxt), ok(empty)}, wantBudget: big - size(bigTxt)},
		{name: "no entries", data: emptyGz, wantBudget: big},

		// An entry that is too large does not stop the scan, and it does not
		// use the budget.
		{name: "entry exactly at the limit", data: gz, limit: size(bigTxt), want: allOK, wantBudget: big - all},
		{
			name: "entry one byte over the limit", data: gz, limit: size(bigTxt) - 1,
			want: []scanVisit{ok(pkgInfo), tooLarge(bigTxt), ok(empty), ok(setupPy)}, wantBudget: big - all + size(bigTxt),
		},
		{name: "budget exactly for all entries", data: gz, budget: all, want: allOK, wantBudget: 0},
		{
			name: "budget one byte short", data: gz, budget: all - 1,
			want: []scanVisit{ok(pkgInfo), ok(bigTxt), ok(empty), tooLarge(setupPy)}, wantBudget: size(setupPy) - 1,
		},
		{
			name: "an entry over the budget leaves it for later entries", data: gz, budget: size(pkgInfo) + size(setupPy),
			want: []scanVisit{ok(pkgInfo), tooLarge(bigTxt), ok(empty), ok(setupPy)}, wantBudget: 0,
		},
		{
			name: "no budget reads only empty entries", data: gz, budget: noBudget,
			want: []scanVisit{tooLarge(pkgInfo), tooLarge(bigTxt), ok(empty), tooLarge(setupPy)}, wantBudget: 0,
		},

		{name: "decompresses exactly to the limit", data: gz, maxDecompressed: tarSize, match: matchNone, wantBudget: big},
		{name: "decompresses to one byte over the limit", data: gz, maxDecompressed: tarSize - 1, match: matchNone, wantBudget: big, wantErrIs: archiver.ErrTooLarge},

		{name: "not gzip data", data: []byte("not a gzip stream"), wantBudget: big, wantErrIs: gzip.ErrHeader},
		{name: "no data", data: nil, wantBudget: big, wantErrIs: io.EOF},
		{name: "cut-off gzip data", data: gz[:len(gz)/2], match: matchNone, wantBudget: big, wantErrIs: io.ErrUnexpectedEOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match := tt.match
			if match == nil {
				match = func(string, uint64) bool { return true }
			}
			limit, budget, maxDecompressed := withDefaults(tt.limit, tt.budget, tt.maxDecompressed)
			got, budget, err := scanAndRecord(t, tt.data, limit, budget, maxDecompressed, match)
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

// A zip Scan with less budget than one read costs skips the entry and leaves
// the budget as it was, so the budget cannot underflow.
func TestZipScan_BudgetUnderMinCost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a-1.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(path, zipWith(t, zipEntry{name: "a", contents: "x"}), 0o600))
	r, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, r.Close()) })

	budget := uint64(100)
	var errs []error
	require.NoError(t, r.Scan(&budget, func(string, uint64) bool { return true }, func(_ string, _ []byte, err error) { errs = append(errs, err) }))
	require.Len(t, errs, 1)
	require.ErrorIs(t, errs[0], archiver.ErrTooLarge)
	assert.Equal(t, uint64(100), budget)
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

// A zip reader for an archive in memory has no file to close, so its Close
// does nothing. Its other methods work as for a file. FileNames reads no entry
// data, so an entry whose data is bad is still listed.
func TestZipReader_FromMemory(t *testing.T) {
	const hello = "hello"
	helloCRC := crc32.ChecksumIEEE([]byte(hello))
	longName := strings.Repeat("a", 65_535) // the zip format stores a name length in 16 bits
	data := zipWith(t,
		zipEntry{name: "METADATA", contents: "Name: example\n", method: zip.Deflate},
		zipEntry{name: "example/", method: zip.Store},
		zipEntry{name: "exämple/日本語.txt", method: zip.Deflate},
		zipEntry{name: longName, method: zip.Store},
		zipEntry{name: "short", contents: hello, raw: rawStored("short", hello, 3, helloCRC)},
		zipEntry{name: "long", contents: hello, raw: rawStored("long", hello, 10, helloCRC)},
		zipEntry{name: "bad-crc", contents: hello, raw: rawStored("bad-crc", hello, 5, helloCRC+1)},
	)
	reader, err := archiver.ZipReaderFrom(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)

	names, err := reader.FileNames()
	require.NoError(t, err)
	assert.Equal(t, []string{"METADATA", "example/", "exämple/日本語.txt", longName, "short", "long", "bad-crc"}, names)
	got, err := reader.ReadFile("METADATA")
	require.NoError(t, err)
	assert.Equal(t, "Name: example\n", string(got))

	require.NoError(t, reader.Close())
	require.NoError(t, reader.Close(), "a second Close also does nothing")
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
	)
	errRead := errors.New("read error")
	notRead := func(t *testing.T) io.Reader { return mustNotRead{t} }
	overLimit := fmt.Sprintf("is over %d bytes", size-1)

	tests := []struct {
		name          string
		r             func(t *testing.T) io.Reader // nil reads metadata
		size          uint64                       // the size from the header of the entry
		limit, budget uint64                       // see withDefaults
		want          string
		wantErrIs     error
		wantErrText   string // "" when the text is not checked
	}{
		{name: "header size is the data size", size: size, want: metadata},
		{name: "header size 0", size: 0, want: metadata},
		{name: "header size smaller than the data", size: 3, want: metadata},
		{name: "header size larger than the data", size: size + 100, want: metadata},
		{name: "empty entry with no budget", r: func(*testing.T) io.Reader { return strings.NewReader("") }, budget: noBudget, want: ""},

		{name: "entry exactly at the limit", size: size, limit: size, want: metadata},
		{name: "entry one byte over the limit", size: size, limit: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: overLimit},
		{name: "data over the limit, header size under it", size: 0, limit: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: overLimit},
		{name: "header size over the limit is rejected before the read", r: notRead, size: size, limit: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: overLimit},

		{name: "entry exactly at the budget", size: size, budget: size, want: metadata},
		{name: "entry one byte over the budget", size: size, budget: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: "in all"},
		{name: "data over the budget, header size under it", size: 0, budget: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: "in all"},
		{name: "header size over the budget is rejected before the read", r: notRead, size: size, budget: size - 1, wantErrIs: archiver.ErrTooLarge, wantErrText: "in all"},
		{name: "no budget", size: size, budget: noBudget, wantErrIs: archiver.ErrTooLarge, wantErrText: "in all"},

		{name: "read error", r: func(*testing.T) io.Reader { return iotest.ErrReader(errRead) }, size: size, wantErrIs: errRead},
		{
			name: "read error after some data", size: size, wantErrIs: errRead,
			r: func(*testing.T) io.Reader {
				return io.MultiReader(strings.NewReader(metadata[:10]), iotest.ErrReader(errRead))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r io.Reader = strings.NewReader(metadata)
			if tt.r != nil {
				r = tt.r(t)
			}
			limit, budget, _ := withDefaults(tt.limit, tt.budget, 0)
			got, err := archiver.ZipReadEntryWithin(r, "METADATA", tt.size, limit, budget)
			checkRead(t, got, err, tt.want, tt.wantErrIs, tt.wantErrText)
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

// Each pass over a tar archive stops at the entry after maxEntries. An archive
// at the limit is read. TestNewArchiveReaderWithLimit_TooManyZipEntries covers
// the open of a zip archive.
func TestArchiveReader_MaxEntries(t *testing.T) {
	names := []string{"pkg-1.0/a", "pkg-1.0/b", "pkg-1.0/PKG-INFO"}
	gz, _ := tarGzOf(t, names...)
	tarPath := filepath.Join(t.TempDir(), "pkg-1.0.tar.gz")
	require.NoError(t, os.WriteFile(tarPath, gz, 0o600))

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
		require.NoError(t, r.Scan(&budget, matchAll, visitNone))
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
		require.ErrorIs(t, r.Scan(&budget, matchAll, visitNone), archiver.ErrTooLarge)

		// An entry before the limit is still found.
		got, err := r.ReadFile("pkg-1.0/a")
		require.NoError(t, err)
		assert.NotNil(t, got)
	})
}

// A tar reader opens the file on each call, so a removed file is an error. A
// zip reader keeps the file open until Close.
func TestReader_FileGone(t *testing.T) {
	dir := t.TempDir()
	gz, _ := tarGzOf(t, "example-1.0.0/PKG-INFO")
	tarPath := filepath.Join(dir, "example-1.0.0.tar.gz")
	require.NoError(t, os.WriteFile(tarPath, gz, 0o600))
	tr, err := archiver.NewArchiveReader(tarPath)
	require.NoError(t, err)
	require.NoError(t, os.Remove(tarPath))
	_, err = tr.FileNames()
	assert.ErrorIs(t, err, os.ErrNotExist)
	_, err = tr.ReadFile("example-1.0.0/PKG-INFO")
	assert.ErrorIs(t, err, os.ErrNotExist)
	budget := uint64(archiver.MaxReadSize)
	err = tr.Scan(&budget, func(string, uint64) bool { return true }, func(string, []byte, error) {})
	assert.ErrorIs(t, err, os.ErrNotExist)

	zipPath := filepath.Join(dir, "example-1.0.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(zipPath, zipWith(t, zipEntry{name: "a/METADATA", contents: "x", method: zip.Deflate}), 0o600))
	zr, err := archiver.NewArchiveReader(zipPath)
	require.NoError(t, err)
	require.NoError(t, zr.Close())
	_, err = zr.ReadFile("a/METADATA")
	assert.ErrorIs(t, err, os.ErrClosed)
}
