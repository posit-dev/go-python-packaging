// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zipBytes returns a zip archive with one entry.
func zipBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("METADATA")
	require.NoError(t, err)
	_, err = w.Write([]byte("Name: foo\n"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// zipBytesWithName returns a zip archive with one entry of the given name.
func zipBytesWithName(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	require.NoError(t, err)
	_, err = w.Write([]byte("Name: foo\n"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// gzipBytes returns data, gzipped.
func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	_, err := gzw.Write(data)
	require.NoError(t, err)
	require.NoError(t, gzw.Close())
	return buf.Bytes()
}

// tarGzBytes returns a gzipped tar archive with one entry.
func tarGzBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	const contents = "Name: foo\n"
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "foo-1.0/PKG-INFO", Mode: 0o644, Size: int64(len(contents))}))
	_, err := tw.Write([]byte(contents))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	return gzipBytes(t, buf.Bytes())
}

// The name of a file decides its format. A name that ends in ".whl" or
// ".zip" is read only as a zip archive, and a name that ends in ".tar.gz" or
// ".tgz" only as a gzipped tar archive. Any other name gives ErrUnknownFormat
// without a read.
func TestNewArchiveReader_UnknownFormat(t *testing.T) {
	text := []byte("not archive data")
	zipData := zipBytes(t)
	tarGzData := tarGzBytes(t)

	tests := []struct {
		name     string
		filename string
		contents []byte
		// want is "zip" or "tar" for the reader that NewArchiveReader
		// returns. It is "" when NewArchiveReader returns an error.
		want      string
		wantErrIs error
		// zipCause says that an ErrUnknownFormat error also wraps
		// zip.ErrFormat, because the file was read as a zip archive.
		zipCause bool
	}{
		// A ".whl" or ".zip" name is read only as a zip archive. When that
		// fails, the error wraps ErrUnknownFormat and the zip error.
		{name: "zip archive in a wheel", filename: "foo-1.0-py3-none-any.whl", contents: zipData, want: "zip"},
		{name: "zip archive in a zip sdist", filename: "foo-1.0.zip", contents: zipData, want: "zip"},
		{name: "text in a wheel", filename: "foo-1.0-py3-none-any.whl", contents: text, wantErrIs: ErrUnknownFormat, zipCause: true},
		{name: "empty wheel", filename: "foo-1.0-py3-none-any.whl", contents: nil, wantErrIs: ErrUnknownFormat, zipCause: true},
		{name: "text in a zip sdist", filename: "foo-1.0.zip", contents: text, wantErrIs: ErrUnknownFormat, zipCause: true},
		{name: "cut-off zip archive in a wheel", filename: "foo-1.0-py3-none-any.whl", contents: zipData[:len(zipData)-10], wantErrIs: ErrUnknownFormat, zipCause: true},
		{name: "gzipped tar archive in a wheel", filename: "foo-1.0-py3-none-any.whl", contents: tarGzData, wantErrIs: ErrUnknownFormat, zipCause: true},

		// A ".tar.gz" or ".tgz" name is read only as a gzipped tar archive.
		// When that fails, the error is the one from compress/gzip or
		// archive/tar, not ErrUnknownFormat.
		{name: "gzipped tar archive in a .tar.gz file", filename: "foo-1.0.tar.gz", contents: tarGzData, want: "tar"},
		{name: "gzipped tar archive in a .tgz file", filename: "foo-1.0.tgz", contents: tarGzData, want: "tar"},
		{name: "text in a .tar.gz file", filename: "foo-1.0.tar.gz", contents: text, wantErrIs: gzip.ErrHeader},
		{name: "text in a .tgz file", filename: "foo-1.0.tgz", contents: text, wantErrIs: gzip.ErrHeader},
		{name: "empty .tar.gz file", filename: "foo-1.0.tar.gz", contents: nil, wantErrIs: io.EOF},
		{name: "gzipped text in a .tar.gz file", filename: "foo-1.0.tar.gz", contents: gzipBytes(t, text), wantErrIs: io.ErrUnexpectedEOF},
		{name: "zip archive in a .tar.gz file", filename: "foo-1.0.tar.gz", contents: zipData, wantErrIs: gzip.ErrHeader},

		// Any other name gives ErrUnknownFormat, whatever the contents.
		{name: "text with no extension", filename: "foo-1.0", contents: text, wantErrIs: ErrUnknownFormat},
		{name: "zip archive with no extension", filename: "foo-1.0", contents: zipData, wantErrIs: ErrUnknownFormat},
		{name: "gzipped tar archive in a .tar.bz2 file", filename: "foo-1.0.tar.bz2", contents: tarGzData, wantErrIs: ErrUnknownFormat},
		{name: "zip archive in a .egg file", filename: "foo-1.0.egg", contents: zipData, wantErrIs: ErrUnknownFormat},
		{name: "a name that only contains .tar.gz", filename: "foo-1.0.tar.gz.bak", contents: tarGzData, wantErrIs: ErrUnknownFormat},
		{name: "a name that only contains .whl", filename: "foo-1.0.whl.bak", contents: zipData, wantErrIs: ErrUnknownFormat},
		{name: "an extension in capital letters", filename: "FOO-1.0-PY3-NONE-ANY.WHL", contents: zipData, wantErrIs: ErrUnknownFormat},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.filename)
			require.NoError(t, os.WriteFile(path, tt.contents, 0o600))

			r, err := NewArchiveReader(path)
			if tt.wantErrIs != nil {
				require.ErrorIs(t, err, tt.wantErrIs)
				assert.Nil(t, r)
				switch {
				case tt.zipCause:
					require.ErrorIs(t, err, zip.ErrFormat, "the error gives the cause from archive/zip")
					assert.Equal(t, "not a known archive format: "+strconv.Quote(path)+": zip: not a valid zip file", err.Error())
				case tt.wantErrIs == ErrUnknownFormat:
					assert.NotErrorIs(t, err, zip.ErrFormat, "the file is not read")
					assert.Equal(t, "not a known archive format: "+strconv.Quote(path), err.Error())
				default:
					assert.NotErrorIs(t, err, ErrUnknownFormat)
				}
				return
			}

			require.NoError(t, err)
			defer func() {
				require.NoError(t, r.Close())
			}()
			switch tt.want {
			case "zip":
				assert.IsType(t, &zipReader{}, r)
			case "tar":
				assert.IsType(t, &tarReader{}, r)
			default:
				t.Fatalf("unknown want %q", tt.want)
			}
		})
	}
}

// zip.NewReader returns zip.ErrInsecurePath for an entry name such as
// "../x" when GODEBUG has zipinsecurepath=0. The file is a zip archive, so
// the error does not wrap ErrUnknownFormat. With the default GODEBUG, the
// archive is read. The error escapes the path of the file.
func TestNewArchiveReader_InsecurePath(t *testing.T) {
	data := zipBytesWithName(t, "../PKG-INFO")
	for _, filename := range []string{"foo-1.0-py3-none-any.whl", "foo-1.0.zip"} {
		t.Run(filename, func(t *testing.T) {
			path := filepath.Join(escDir(t), filename)
			require.NoError(t, os.WriteFile(path, data, 0o600))

			r, err := NewArchiveReader(path)
			require.NoError(t, err, "the default GODEBUG reads the archive")
			require.NoError(t, r.Close())

			t.Setenv("GODEBUG", "zipinsecurepath=0")
			r, err = NewArchiveReader(path)
			require.ErrorIs(t, err, zip.ErrInsecurePath)
			assert.NotErrorIs(t, err, ErrUnknownFormat)
			assert.Nil(t, r)
			assertPathEscaped(t, err)
		})
	}
}

// An error from opening the file is not a format error, so it does not wrap
// ErrUnknownFormat. A name of no known format gives ErrUnknownFormat before
// the file is opened, so its mode does not matter. Each error escapes the
// path of the file.
func TestNewArchiveReader_OpenError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not stop a read on Windows")
	}
	if os.Getuid() == 0 {
		t.Skip("root can read a file with mode 0")
	}

	tests := []struct {
		filename  string
		wantErrIs error
	}{
		{filename: "foo-1.0-py3-none-any.whl", wantErrIs: os.ErrPermission},
		{filename: "foo-1.0.tar.gz", wantErrIs: os.ErrPermission},
		{filename: "foo-1.0.tar.bz2", wantErrIs: ErrUnknownFormat},
	}
	for _, tt := range tests {
		t.Run(tt.filename, func(t *testing.T) {
			path := filepath.Join(escDir(t), tt.filename)
			require.NoError(t, os.WriteFile(path, []byte("not archive data"), 0o000))

			r, err := NewArchiveReader(path)
			require.ErrorIs(t, err, tt.wantErrIs)
			assert.Nil(t, r)
			assertPathEscaped(t, err)
			if tt.wantErrIs == os.ErrPermission {
				assert.NotErrorIs(t, err, ErrUnknownFormat)
			}
		})
	}
}

// A zip archive with more than maxEntries entries is an error that escapes
// the path of the file.
func TestNewArchiveReaderWithLimit_TooManyZipEntries(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"a.py", "b.py"} {
		_, err := zw.Create(name)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	path := filepath.Join(escDir(t), "foo-1.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

	r, err := NewArchiveReaderWithLimit(path, DefaultMaxDecompressedSize, 2)
	require.NoError(t, err, "two entries are at the limit")
	require.NoError(t, r.Close())

	_, err = NewArchiveReaderWithLimit(path, DefaultMaxDecompressedSize, 1)
	require.ErrorIs(t, err, ErrTooLarge)
	assertPathEscaped(t, err)
}

// The first lookup of a zip reader searches the entries in order, and does not build
// a map: most callers read only one entry. A later lookup builds the map.
// Each lookup gives the first entry of a name that is used twice, and nil for
// a missing name.
func TestZipReader_Find(t *testing.T) {
	files := []*zip.File{
		{Name: "a"},
		{Name: "b"},
		{Name: "a"},
	}
	lookups := []struct {
		name string
		want *zip.File
	}{
		{"a", files[0]},
		{"missing", nil},
		{"b", files[1]},
		{"a", files[0]},
	}

	for first := range lookups {
		t.Run("first lookup "+lookups[first].name, func(t *testing.T) {
			z := &zipReader{Reader: &zip.Reader{File: files}}
			assert.Same(t, lookups[first].want, z.find(lookups[first].name))
			assert.Nil(t, z.byName, "the first lookup builds no map")

			for _, l := range lookups {
				assert.Same(t, l.want, z.find(l.name), l.name)
			}
			assert.Len(t, z.byName, 2, "a later lookup builds the map")
		})
	}
}

// escDir returns a new directory with an ESC in its name. An error that
// writes a path in this directory must escape the ESC, so that the error text
// cannot send a control sequence to a terminal or a log.
func escDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a Windows file name cannot contain a control character")
	}
	dir := filepath.Join(t.TempDir(), "esc\x1bdir")
	require.NoError(t, os.Mkdir(dir, 0o700))
	return dir
}

// assertPathEscaped checks that err names a path in an escDir directory, with
// the ESC escaped.
func assertPathEscaped(t *testing.T, err error) {
	t.Helper()
	assert.NotContains(t, err.Error(), "\x1b", "the error has a raw ESC")
	assert.Contains(t, err.Error(), `esc\x1bdir`, "the error names the path")
}
