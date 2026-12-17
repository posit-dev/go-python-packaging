// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	distribution "github.com/posit-dev/go-python-packaging/distribution"
	"github.com/stretchr/testify/require"
)

const corruptMetadata = "Metadata-Version: 2.1\nName: gppfixture-corrupt\nVersion: 1.0.0\n"

// writeCorruptWheel writes a wheel whose METADATA entry is stored without
// compression, then changes one byte of it, so its CRC-32 does not match.
func writeCorruptWheel(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{
		Name:   "gppfixture_corrupt-1.0.0.dist-info/METADATA",
		Method: zip.Store,
	})
	require.NoError(t, err)
	_, err = w.Write([]byte(corruptMetadata))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	data := buf.Bytes()
	i := bytes.Index(data, []byte("gppfixture-corrupt"))
	require.GreaterOrEqual(t, i, 0, "stored METADATA is in the file")
	data[i] = 'G'
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

// When the METADATA entry cannot be read, Parse returns an error that wraps
// the cause, so errors.Is can match it.
func TestParse_CorruptWheelEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gppfixture_corrupt-1.0.0-py3-none-any.whl")
	writeCorruptWheel(t, path)

	_, err := distribution.Parse(path)
	require.Error(t, err)
	require.ErrorIs(t, err, zip.ErrChecksum)
}

// When an archive cannot be opened, Parse returns an error and does not panic.
// When the error has a cause, Parse wraps it, so errors.Is can match it.
func TestParse_ArchiveOpenErrors(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	_, err := zw.Create("gppfixture_bad-1.0.0/PKG-INFO")
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	tests := []struct {
		name     string
		filename string
		contents []byte
		// wantErr is the cause the error must wrap. Nil means do not check.
		wantErr error
		// wantMsg is a substring of the error.
		wantMsg string
	}{
		{
			name:     "sdist that is not gzip",
			filename: "gppfixture_bad-1.0.0.tar.gz",
			contents: []byte("not gzip data"),
			wantErr:  gzip.ErrHeader,
			wantMsg:  "error getting archive",
		},
		{
			// Before the fix, this panicked.
			name:     "empty sdist",
			filename: "gppfixture_bad-1.0.0.tar.gz",
			contents: nil,
			wantErr:  io.EOF,
			wantMsg:  "error getting archive",
		},
		{
			name:     "wheel that is not a zip",
			filename: "gppfixture_bad-1.0.0-py3-none-any.whl",
			contents: []byte("not zip data"),
			wantErr:  distribution.ErrUnknownArchiveFormat,
			wantMsg:  "not a known archive format",
		},
		{
			name:     "empty wheel",
			filename: "gppfixture_bad-1.0.0-py3-none-any.whl",
			contents: nil,
			wantErr:  distribution.ErrUnknownArchiveFormat,
			wantMsg:  "not a known archive format",
		},
		{
			// The name decides the format, so a zip archive with a ".tar.gz"
			// name is read as a gzipped tar archive, and fails.
			name:     "zip archive in a .tar.gz sdist",
			filename: "gppfixture_bad-1.0.0.tar.gz",
			contents: zipBuf.Bytes(),
			wantErr:  gzip.ErrHeader,
			wantMsg:  "error getting archive",
		},
		{
			// Parse accepts ".tar.bz2" as an sdist, but cannot read it.
			name:     "tar.bz2 sdist cannot be read",
			filename: "gppfixture_bad-1.0.0.tar.bz2",
			contents: []byte("BZh91AY&SY"),
			wantErr:  distribution.ErrUnknownArchiveFormat,
			wantMsg:  "not a known archive format",
		},
		{
			// Parse accepts ".tar.gz" but not ".tgz", so it never opens this file.
			name:     "tgz is not a known distribution format",
			filename: "gppfixture_bad-1.0.0.tgz",
			contents: nil,
			wantMsg:  "unknown distribution format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.filename)
			require.NoError(t, os.WriteFile(path, tt.contents, 0o600))

			require.NotPanics(t, func() {
				_, err := distribution.Parse(path)
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.wantMsg)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}
			})
		})
	}
}

// A wheel that cannot be opened gives an error that wraps the cause.
func TestParse_UnreadableWheel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gppfixture_locked-1.0.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o000))
	if f, err := os.Open(path); err == nil {
		_ = f.Close()
		t.Skip("the file is readable without permission (for example, the tests run as root)")
	}

	_, err := distribution.Parse(path)
	require.Error(t, err)
	require.Contains(t, err.Error(), "error getting archive")
	require.ErrorIs(t, err, fs.ErrPermission)
}
