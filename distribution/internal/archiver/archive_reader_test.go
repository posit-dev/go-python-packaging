// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildTarGz writes a .tar.gz file at path whose entries are, in order,
// name -> contents from the given slice of pairs.
func buildTarGz(t *testing.T, path string, entries []struct {
	name     string
	contents string
}) {
	t.Helper()

	f, err := os.Create(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, f.Close())
	}()

	gzw := gzip.NewWriter(f)
	defer func() {
		require.NoError(t, gzw.Close())
	}()

	tw := tar.NewWriter(gzw)
	defer func() {
		require.NoError(t, tw.Close())
	}()

	for _, e := range entries {
		hdr := &tar.Header{
			Name: e.name,
			Mode: 0o644,
			Size: int64(len(e.contents)),
		}
		require.NoError(t, tw.WriteHeader(hdr))
		_, err := tw.Write([]byte(e.contents))
		require.NoError(t, err)
	}
}

// TestTarReader_ReadFile_FirstEntry is a regression test for a bug where
// NewArchiveReader consumed the first tar header during validation and
// stored the already-advanced reader, causing ReadFile to miss an sdist
// whose PKG-INFO is the very first member of the tarball.
func TestTarReader_ReadFile_FirstEntry(t *testing.T) {
	const pkgInfoContents = "Metadata-Version: 2.1\nName: example\nVersion: 1.0.0\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "example-1.0.0.tar.gz")

	buildTarGz(t, path, []struct {
		name     string
		contents string
	}{
		{name: "PKG-INFO", contents: pkgInfoContents},
		{name: "setup.py", contents: "from setuptools import setup\nsetup()\n"},
	})

	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, reader.Close())
	}()

	got, err := reader.ReadFile("PKG-INFO")
	require.NoError(t, err)
	assert.Equal(t, pkgInfoContents, string(got))
}

// countOpenFDs counts this process's open file descriptors via /dev/fd,
// which works on both macOS and Linux (CI is ubuntu). It reads names only
// (not os.ReadDir, which also Lstats each entry): on macOS /dev/fd entries
// can close between listing and stat, so Lstat there is flaky.
func countOpenFDs(t *testing.T) int {
	t.Helper()
	f, err := os.Open("/dev/fd")
	require.NoError(t, err)
	defer func() {
		require.NoError(t, f.Close())
	}()
	names, err := f.Readdirnames(-1)
	require.NoError(t, err)
	return len(names)
}

// TestNewArchiveReader_TarReadCheckFailure_DoesNotLeakFile is a regression
// test for a bug where NewArchiveReader opened f, then returned early on a
// tarReadCheck error without closing it.
func TestNewArchiveReader_TarReadCheckFailure_DoesNotLeakFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("counting descriptors via /dev/fd is not supported on Windows")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "broken.tar.gz")

	// A valid gzip stream with no tar data at all, so gzip.NewReader
	// succeeds but tarReadCheck's r.Next() fails (io.EOF).
	f, err := os.Create(path)
	require.NoError(t, err)
	gzw := gzip.NewWriter(f)
	require.NoError(t, gzw.Close())
	require.NoError(t, f.Close())

	before := countOpenFDs(t)

	// Run several times so a per-call leak accumulates well above noise.
	for i := 0; i < 5; i++ {
		_, err := archiver.NewArchiveReader(path)
		require.Error(t, err)
	}

	after := countOpenFDs(t)
	assert.Equal(t, before, after, "NewArchiveReader must not leak an open file when tarReadCheck fails")
}

// TestNewArchiveReader_BadGzip is a regression test for a bug where
// NewArchiveReader returned a nil reader and a nil error for a .tar.gz that
// is not gzip, so callers crashed on the nil reader.
func TestNewArchiveReader_BadGzip(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		wantErr  error
	}{
		{name: "not gzip", contents: "not gzip data", wantErr: gzip.ErrHeader},
		{name: "empty file", contents: "", wantErr: io.EOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "example-1.0.0.tar.gz")
			require.NoError(t, os.WriteFile(path, []byte(tt.contents), 0o600))

			reader, err := archiver.NewArchiveReader(path)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, reader)
		})
	}
}

// NewArchiveReader opens the file once, and closes it on every error. The
// zip error paths are checked here too: before, an archive that zip.OpenReader
// returned together with zip.ErrInsecurePath was not closed.
func TestNewArchiveReader_ErrorsDoNotLeakFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("counting descriptors via /dev/fd is not supported on Windows")
	}

	var insecure bytes.Buffer
	zw := zip.NewWriter(&insecure)
	_, err := zw.Create("../PKG-INFO")
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	tests := []struct {
		name      string
		filename  string
		contents  []byte
		godebug   string
		wantErrIs error
	}{
		{name: "not a zip archive", filename: "foo-1.0-py3-none-any.whl", contents: []byte("not zip data"), wantErrIs: archiver.ErrUnknownFormat},
		{name: "not gzip", filename: "foo-1.0.tar.gz", contents: []byte("not gzip data"), wantErrIs: gzip.ErrHeader},
		{name: "unsafe entry name", filename: "foo-1.0-py3-none-any.whl", contents: insecure.Bytes(), godebug: "zipinsecurepath=0", wantErrIs: zip.ErrInsecurePath},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.godebug != "" {
				t.Setenv("GODEBUG", tt.godebug)
			}
			path := filepath.Join(t.TempDir(), tt.filename)
			require.NoError(t, os.WriteFile(path, tt.contents, 0o600))

			before := countOpenFDs(t)
			// Run several times so a per-call leak accumulates well above noise.
			for range 5 {
				_, err := archiver.NewArchiveReader(path)
				require.ErrorIs(t, err, tt.wantErrIs)
			}
			after := countOpenFDs(t)
			assert.Equal(t, before, after, "NewArchiveReader must not leak an open file")
		})
	}
}
