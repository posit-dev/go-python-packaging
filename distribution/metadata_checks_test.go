// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/posit-dev/go-python-packaging/distribution"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const checksMetadata = "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\n"

// writeChecksWheel writes a wheel named file with the given entries, and
// returns its path.
func writeChecksWheel(t *testing.T, file string, entries ...fixtureEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), file)
	writeWheelFixture(t, path, entries)
	return path
}

// writeChecksSDist writes a gzipped tar sdist named file with the given
// entries, and returns its path.
func writeChecksSDist(t *testing.T, file string, entries ...fixtureEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), file)
	writeSDistFixture(t, path, entries)
	return path
}

// parseOne parses path, and returns the metadata map of the one file.
func parseOne(t *testing.T, path string, opts ...distribution.Option) (map[string][]string, error) {
	t.Helper()
	got, err := distribution.ParseWithOptions([]string{path}, opts...)
	if err != nil {
		return nil, err
	}
	require.Len(t, got, 1)
	return (*got[0].Metadata).MetadataMap(), nil
}

// Only {name}-{version}.dist-info/METADATA at the root of a wheel is read.
// Before, any entry whose name held METADATA was a candidate, and the
// shallowest one won, so a root METADATA replaced the real one.
func TestParse_WheelMetadataLocation(t *testing.T) {
	evil := "Metadata-Version: 2.1\nName: evil\nVersion: 9.9\n"
	for _, name := range []string{"METADATA", "NOTMETADATA.txt", "foo-1.0.dist-info/x/METADATA"} {
		t.Run(name, func(t *testing.T) {
			path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
				fixtureEntry{name: name, contents: evil},
				fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata},
			)
			m, err := parseOne(t, path)
			require.NoError(t, err)
			assert.Equal(t, []string{"foo"}, m["name"])
			assert.Equal(t, []string{"1.0"}, m["version"])
		})
	}
}

// The name and version in the file name must match the metadata. Before, a
// file named foo-2.0 gave the metadata of bar 7.0.
func TestParse_FileNameMustMatchMetadata(t *testing.T) {
	bar := "Metadata-Version: 2.1\nName: bar\nVersion: 7.0\n"
	tests := []struct {
		name string
		path func(t *testing.T) string
		ok   bool
	}{
		{"wheel of another project", func(t *testing.T) string {
			return writeChecksWheel(t, "foo-2.0-py3-none-any.whl", fixtureEntry{name: "bar-7.0.dist-info/METADATA", contents: bar})
		}, false},
		{"wheel of another version", func(t *testing.T) string {
			return writeChecksWheel(t, "foo-2.0-py3-none-any.whl", fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata})
		}, false},
		{"sdist of another project", func(t *testing.T) string {
			return writeChecksSDist(t, "foo-1.0.tar.gz", fixtureEntry{name: "foo-1.0/PKG-INFO", contents: bar})
		}, false},
		{"sdist name and version normalize to the metadata", func(t *testing.T) string {
			meta := "Metadata-Version: 2.1\nName: Foo.Bar-baz\nVersion: 1.0.0\n"
			return writeChecksSDist(t, "foo_bar_baz-1.0.tar.gz", fixtureEntry{name: "foo_bar_baz-1.0/PKG-INFO", contents: meta})
		}, true},
		{"sdist name with dashes", func(t *testing.T) string {
			meta := "Metadata-Version: 2.1\nName: foo-bar\nVersion: 1.0.post1\n"
			return writeChecksSDist(t, "foo-bar-1.0-1.tar.gz", fixtureEntry{name: "foo-bar-1.0-1/PKG-INFO", contents: meta})
		}, true},
		{"wheel name normalizes to the metadata", func(t *testing.T) string {
			meta := "Metadata-Version: 2.1\nName: Foo-Bar\nVersion: 1.0\n"
			return writeChecksWheel(t, "foo_bar-1.0.0-py3-none-any.whl", fixtureEntry{name: "foo_bar-1.0.0.dist-info/METADATA", contents: meta})
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.path(t)
			_, err := parseOne(t, path)
			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, distribution.ErrInvalidMetadata)
			assert.Contains(t, err.Error(), "the file name does not match the metadata")

			// WithoutMetadataChecks reads the file as before.
			_, err = parseOne(t, path, distribution.WithoutMetadataChecks())
			require.NoError(t, err)
		})
	}
}

// Name must be a valid project name and Version a valid PEP 440 version.
// Before, any value that was not empty was returned, and SafeName kept "..".
func TestParse_NameAndVersionMustBeValid(t *testing.T) {
	tests := []struct {
		name, metadata, wantErr string
	}{
		{"path in Name", "Metadata-Version: 2.1\nName: ../../etc/passwd\nVersion: 1.0\n", "is not a valid project name"},
		{"dots for Name", "Metadata-Version: 2.1\nName: ..\nVersion: 1.0\n", "is not a valid project name"},
		{"text in Version", "Metadata-Version: 2.1\nName: foo\nVersion: 1.0 ; rm -rf\n", "is not a valid version"},
		{"two Name headers", "Metadata-Version: 2.1\nName: foo\nName: evil\nVersion: 1.0\n", "2 Name headers"},
		{"two Version headers", "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\nVersion: 9.9\n", "2 Version headers"},
		{"Dynamic names Version", "Metadata-Version: 2.2\nName: foo\nVersion: 1.0\nDynamic: version\n", "Dynamic must not name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
				fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: tt.metadata})
			_, err := parseOne(t, path)
			require.ErrorIs(t, err, distribution.ErrInvalidMetadata)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}

	// WithoutMetadataChecks returns the values as they are.
	path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
		fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: tests[0].metadata})
	got, err := distribution.ParseWithOptions([]string{path}, distribution.WithoutMetadataChecks())
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "../../etc/passwd", (*got[0].Metadata).GetName())
	assert.Equal(t, "..-..-etc-passwd", got[0].SafeName)
}

// A valid U+FFFD in UTF-8 metadata is kept. Before, it made the whole file
// decode again as latin1, so "café" came back as "cafÃ©".
func TestParse_ReplacementCharacterIsKept(t *testing.T) {
	path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
		fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata + "Summary: café �\n"})
	m, err := parseOne(t, path)
	require.NoError(t, err)
	assert.Equal(t, []string{"café �"}, m["summary"])

	// Bytes that are not UTF-8 are still decoded as latin1.
	path = writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
		fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata + "Summary: caf\xe9\n"})
	m, err = parseOne(t, path)
	require.NoError(t, err)
	assert.Equal(t, []string{"café"}, m["summary"])
}

// Every known header is read, whatever Metadata-Version says. Before, a file
// with Metadata-Version 1.0 hid its Requires-Dist, which pip reads.
func TestParse_ReadsHeadersOfLaterVersions(t *testing.T) {
	path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl", fixtureEntry{
		name:     "foo-1.0.dist-info/METADATA",
		contents: "Metadata-Version: 1.0\nName: foo\nVersion: 1.0\nRequires-Dist: evil\nRequires-Python: <3\n",
	})
	m, err := parseOne(t, path)
	require.NoError(t, err)
	assert.Equal(t, []string{"evil"}, m["requires_dist"])
	assert.Equal(t, []string{"<3"}, m["requires_python"])
}

// Control characters that are not whitespace are removed from the values and
// the description. Other values are kept as they are.
func TestParse_ControlCharactersAreRemoved(t *testing.T) {
	path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl", fixtureEntry{
		name: "foo-1.0.dist-info/METADATA",
		contents: checksMetadata + "Summary: a\x00b\x1b[31m\x7f\n" + "Home-page: javascript:alert(1)\n\n" +
			"line one\x00\n\tline two\x1b\n",
	})
	m, err := parseOne(t, path)
	require.NoError(t, err)
	assert.Equal(t, []string{"ab[31m"}, m["summary"])
	assert.Equal(t, []string{"javascript:alert(1)"}, m["home_page"], "a URL is not validated")
	assert.Equal(t, []string{"line one\n\tline two\n"}, m["description"])
}

// A path that Parse cannot read is an error. Before, it was expanded as a
// glob pattern, so a broken symlink named "[x]a-1.0-py3-none-any.whl" was
// replaced by "xa-1.0-py3-none-any.whl".
func TestParse_PathIsNotAGlobPattern(t *testing.T) {
	dir := t.TempDir()
	writeWheelFixture(t, filepath.Join(dir, "xa-1.0-py3-none-any.whl"), []fixtureEntry{
		{name: "xa-1.0.dist-info/METADATA", contents: "Metadata-Version: 2.1\nName: xa\nVersion: 1.0\n"},
	})
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "[x]a-1.0-py3-none-any.whl")))

	_, err := distribution.Parse(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot find file")
}

// A signature belongs to the file at the same path. Before, Parse("a", "b")
// gave a/foo.whl the signature b/foo.whl.asc.
func TestParse_SignatureIsMatchedByPath(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeWheelFixture(t, filepath.Join(a, "foo-1.0-py3-none-any.whl"), []fixtureEntry{
		{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata},
	})
	require.NoError(t, os.WriteFile(filepath.Join(b, "foo-1.0-py3-none-any.whl.asc"), []byte("sig"), 0o600))

	got, err := distribution.Parse(a, b)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Nil(t, got[0].GPGSignature, "the signature of another directory is not used")

	require.NoError(t, os.WriteFile(filepath.Join(a, "foo-1.0-py3-none-any.whl.asc"), []byte("sig"), 0o600))
	got, err = distribution.Parse(a, b)
	require.NoError(t, err)
	require.NotNil(t, got[0].GPGSignature)
	assert.Equal(t, []byte("sig"), got[0].GPGSignature.Bytes)
}
