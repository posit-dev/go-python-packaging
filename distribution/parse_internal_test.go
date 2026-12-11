// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/distribution/internal/distributions"
	"github.com/posit-dev/go-python-packaging/distribution/types"
)

// writeTestWheel writes a wheel at path with one METADATA file for name and
// version.
func writeTestWheel(t *testing.T, path, name, version string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create(name + "-" + version + ".dist-info/METADATA")
	require.NoError(t, err)
	_, err = w.Write([]byte("Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\n"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

// writeTestSDist writes a .tar.gz sdist at path with one PKG-INFO file for
// name and version, in the top directory {name}-{version}.
func writeTestSDist(t *testing.T, path, name, version string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	body := []byte("Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\n")
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name: name + "-" + version + "/PKG-INFO", Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg,
	}))
	_, err = tw.Write(body)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())
	require.NoError(t, f.Close())
}

// writeTestFile writes contents at path.
func writeTestFile(t *testing.T, path, contents string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
}

// find returns the ".asc" file that Parse got and that is the same file as
// signedFilename. It compares files, not path text, and only the files with
// the same base name.
func TestSignatureIndexFind(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	for _, dir := range []string{"d", "e"} {
		require.NoError(t, os.Mkdir(dir, 0o700))
	}
	writeTestFile(t, "d/foo.whl.asc", "sig d")
	writeTestFile(t, "e/foo.whl.asc", "sig e")
	writeTestFile(t, "d/bar.whl.asc", "sig bar")
	require.NoError(t, os.Symlink("d", "link"))

	tests := []struct {
		name           string
		added          []string
		signedFilename string
		want           string // "" when find returns false
	}{
		{"same text", []string{"d/foo.whl.asc"}, "d/foo.whl.asc", "d/foo.whl.asc"},
		{"./ before the path", []string{"d/foo.whl.asc"}, "./d/foo.whl.asc", "d/foo.whl.asc"},
		{"./ before the added path", []string{"./d/foo.whl.asc"}, "d/foo.whl.asc", "./d/foo.whl.asc"},
		{"dot-dot", []string{"d/foo.whl.asc"}, "e/../d/foo.whl.asc", "d/foo.whl.asc"},
		{"absolute path", []string{"d/foo.whl.asc"}, filepath.Join(root, "d", "foo.whl.asc"), "d/foo.whl.asc"},
		{"through a symlink", []string{"d/foo.whl.asc"}, "link/foo.whl.asc", "d/foo.whl.asc"},
		{"second candidate matches", []string{"e/foo.whl.asc", "d/foo.whl.asc"}, "d/foo.whl.asc", "d/foo.whl.asc"},

		{"empty index", nil, "d/foo.whl.asc", ""},
		{"no signature with the base name", []string{"d/bar.whl.asc"}, "d/foo.whl.asc", ""},
		{"same base name, another file", []string{"e/foo.whl.asc"}, "d/foo.whl.asc", ""},
		{"signedFilename does not exist", []string{"d/foo.whl.asc"}, "x/foo.whl.asc", ""},
		{"added path does not exist", []string{"x/foo.whl.asc"}, "d/foo.whl.asc", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := make(signatureIndex)
			for _, p := range tt.added {
				idx.add(p)
			}
			got, ok := idx.find(tt.signedFilename)
			assert.Equal(t, tt.want != "", ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// parsed is a PackageFile as the parse tests compare it: its name, version
// and signature bytes ("" for none).
type parsed struct {
	name, version, signature string
}

func summarize(files []*types.PackageFile) []parsed {
	out := []parsed{}
	for _, f := range files {
		p := parsed{name: (*f.Metadata).GetName(), version: (*f.Metadata).GetVersion()}
		if f.GPGSignature != nil {
			p.signature = string(f.GPGSignature.Bytes)
		}
		out = append(out, p)
	}
	return out
}

// parse finds the files, puts wheels first, gives each file its signature,
// and parses each file that is not a signature.
func TestParseFiles(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	for _, dir := range []string{"d", "e"} {
		require.NoError(t, os.Mkdir(dir, 0o700))
	}
	writeTestWheel(t, "d/foo-1.0-py3-none-any.whl", "foo", "1.0")
	writeTestFile(t, "d/foo-1.0-py3-none-any.whl.asc", "sig foo")
	writeTestWheel(t, "d/bar-2.0-py3-none-any.whl", "bar", "2.0")
	writeTestSDist(t, "d/baz-3.0.tar.gz", "baz", "3.0")
	writeTestFile(t, "e/foo-1.0-py3-none-any.whl.asc", "sig e")
	writeTestFile(t, "d/broken-1.0-py3-none-any.whl", "not a zip")
	// The file name does not match the metadata.
	writeTestWheel(t, "d/other-1.0-py3-none-any.whl", "foo", "1.0")

	tests := []struct {
		name    string
		dists   []string
		want    []parsed
		wantErr string
		wantIs  error
	}{
		{
			name:  "one wheel",
			dists: []string{"d/bar-2.0-py3-none-any.whl"},
			want:  []parsed{{"bar", "2.0", ""}},
		},
		{
			name:  "one sdist",
			dists: []string{"d/baz-3.0.tar.gz"},
			want:  []parsed{{"baz", "3.0", ""}},
		},
		{
			name:  "wheel and its signature",
			dists: []string{"d/foo-1.0-py3-none-any.whl", "d/foo-1.0-py3-none-any.whl.asc"},
			want:  []parsed{{"foo", "1.0", "sig foo"}},
		},
		{
			name:  "signature before the wheel",
			dists: []string{"d/foo-1.0-py3-none-any.whl.asc", "d/foo-1.0-py3-none-any.whl"},
			want:  []parsed{{"foo", "1.0", "sig foo"}},
		},
		{
			name:  "signature with other path text",
			dists: []string{"./d/foo-1.0-py3-none-any.whl", "d//foo-1.0-py3-none-any.whl.asc"},
			want:  []parsed{{"foo", "1.0", "sig foo"}},
		},
		{
			name:  "signature of another file",
			dists: []string{"d/foo-1.0-py3-none-any.whl", "e/foo-1.0-py3-none-any.whl.asc"},
			want:  []parsed{{"foo", "1.0", ""}},
		},
		{
			name:  "signature that is not listed",
			dists: []string{"d/foo-1.0-py3-none-any.whl"},
			want:  []parsed{{"foo", "1.0", ""}},
		},
		{
			name:  "wheels before sdists",
			dists: []string{"d/baz-3.0.tar.gz", "d/bar-2.0-py3-none-any.whl"},
			want:  []parsed{{"bar", "2.0", ""}, {"baz", "3.0", ""}},
		},
		{
			name:  "only a signature",
			dists: []string{"d/foo-1.0-py3-none-any.whl.asc"},
			want:  []parsed{},
		},
		{
			name:    "file does not exist",
			dists:   []string{"d/bar-2.0-py3-none-any.whl", "d/missing-1.0.tar.gz"},
			wantErr: `error finding distributions: cannot find file: "d/missing-1.0.tar.gz"`,
			wantIs:  fs.ErrNotExist,
		},
		{
			name:    "file is not a package",
			dists:   []string{"d/broken-1.0-py3-none-any.whl"},
			wantErr: `unable to parse "d/broken-1.0-py3-none-any.whl"`,
		},
		{
			name:    "metadata does not match the file name",
			dists:   []string{"d/other-1.0-py3-none-any.whl"},
			wantErr: `unable to parse "d/other-1.0-py3-none-any.whl"`,
			wantIs:  ErrInvalidMetadata,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parse(tt.dists, distributions.DefaultLimits())
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				if tt.wantIs != nil {
					assert.ErrorIs(t, err, tt.wantIs)
				}
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, summarize(got))
		})
	}
}
