// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
	"errors"
	"io/fs"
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
	for _, name := range []string{
		"METADATA",
		"NOTMETADATA.txt",
		"foo-1.0.dist-info/x/METADATA",
		// A root directory that is not a .dist-info directory.
		"evil/METADATA",
		"foo-1.0.data/METADATA",
		// A .dist-info directory that is not at the root, such as a vendored
		// project.
		"vendor/foo-1.0.dist-info/METADATA",
		// A .dist-info directory with no name.
		".dist-info/METADATA",
	} {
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
		// Only the name is different, so a check of the version alone does
		// not catch these.
		{"wheel of another project with the same version", func(t *testing.T) string {
			return writeChecksWheel(t, "foo-7.0-py3-none-any.whl", fixtureEntry{name: "bar-7.0.dist-info/METADATA", contents: bar})
		}, false},
		{"sdist of another project with the same version", func(t *testing.T) string {
			return writeChecksSDist(t, "foo-7.0.tar.gz", fixtureEntry{name: "foo-7.0/PKG-INFO", contents: bar})
		}, false},
		// Only the version is different.
		{"sdist of another version", func(t *testing.T) string {
			return writeChecksSDist(t, "foo-2.0.tar.gz", fixtureEntry{name: "foo-2.0/PKG-INFO", contents: checksMetadata})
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
			// For a wheel, the name of the .dist-info directory is checked
			// first.
			assert.Regexp(t, `the file name does not match the metadata|the \.dist-info directory "[^"]*" does not match the file name`, err.Error())

			// WithoutMetadataChecks reads the file as before.
			_, err = parseOne(t, path, distribution.WithoutMetadataChecks())
			require.NoError(t, err)
		})
	}
}

// Name must be a valid project name and Version a valid PEP 440 version.
// Before, any value that was not empty was returned, and SafeName kept "..".
// WithoutMetadataChecks turns each of these checks off.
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
		{"Dynamic names Name", "Metadata-Version: 2.2\nName: foo\nVersion: 1.0\nDynamic: Name\n", "Dynamic must not name"},
		{"Dynamic names Metadata-Version", "Metadata-Version: 2.2\nName: foo\nVersion: 1.0\nDynamic: Metadata-Version\n", "Dynamic must not name"},
		// Parse removes these control characters from a header value, so
		// without the check, Name would be read as "foo" and Version as "1.0".
		{"Name with a NUL", "Metadata-Version: 2.1\nName: fo\x00o\nVersion: 1.0\n", "has a control character"},
		{"Name with an ESC", "Metadata-Version: 2.1\nName: \x1bfoo\nVersion: 1.0\n", "has a control character"},
		{"Version with a DEL", "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\x7f\n", "has a control character"},
		// Parse removes these control characters from a header value, so
		// Dynamic would be read as "Name" or "name".
		{"Dynamic names Name with a NUL", "Metadata-Version: 2.2\nName: foo\nVersion: 1.0\nDynamic: Na\x00me\n", "Dynamic must not name"},
		{"Dynamic names name with an ESC", "Metadata-Version: 2.2\nName: foo\nVersion: 1.0\nDynamic: \x1bname\n", "Dynamic must not name"},
		{"Dynamic names name with a DEL", "Metadata-Version: 2.2\nName: foo\nVersion: 1.0\nDynamic: name\x7f\n", "Dynamic must not name"},
		{"two Metadata-Version headers", "Metadata-Version: 2.1\nMetadata-Version: 2.2\nName: foo\nVersion: 1.0\n", "2 Metadata-Version headers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
				fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: tt.metadata})
			_, err := parseOne(t, path)
			require.ErrorIs(t, err, distribution.ErrInvalidMetadata)
			assert.Contains(t, err.Error(), tt.wantErr)

			_, err = parseOne(t, path, distribution.WithoutMetadataChecks())
			require.NoError(t, err, "WithoutMetadataChecks")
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

// Only PKG-INFO at the root or in the top directory of an sdist is read. The
// other entries come first in the archive, so a check that accepts one of
// them reads the wrong metadata.
func TestParse_SDistMetadataLocation(t *testing.T) {
	evil := "Metadata-Version: 2.1\nName: evil\nVersion: 9.9\n"
	for _, name := range []string{
		"PKG-INFO.txt",
		"foo-1.0/PKG-INFO.txt",
		"foo-1.0/vendor/PKG-INFO",
		"foo-1.0/vendor/evil-9.9/PKG-INFO",
		"../PKG-INFO",
		"./../PKG-INFO",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeChecksSDist(t, "foo-1.0.tar.gz",
				fixtureEntry{name: name, contents: evil},
				fixtureEntry{name: "foo-1.0/PKG-INFO", contents: checksMetadata},
			)
			m, err := parseOne(t, path)
			require.NoError(t, err)
			assert.Equal(t, []string{"foo"}, m["name"])
		})
	}

	// A leading "./", which some tar tools write, does not count.
	for _, name := range []string{"./PKG-INFO", "./foo-1.0/PKG-INFO"} {
		t.Run(name, func(t *testing.T) {
			path := writeChecksSDist(t, "foo-1.0.tar.gz", fixtureEntry{name: name, contents: checksMetadata})
			m, err := parseOne(t, path)
			require.NoError(t, err)
			assert.Equal(t, []string{"foo"}, m["name"])
		})
	}
}

// WithoutMetadataChecks does not change where Parse looks for the PKG-INFO of
// an sdist: only at the root or in a top directory. Before, any entry whose
// name held "PKG-INFO" was read. A .tar.gz sdist and a .zip sdist find their
// candidates on different paths, so the test uses both.
func TestParse_SDistMetadataLocationWithoutChecks(t *testing.T) {
	tests := []struct {
		entry   string
		wantErr bool
	}{
		{entry: "PKG-INFO"},
		{entry: "foo-1.0/PKG-INFO"},
		{entry: "foo.egg-info/PKG-INFO", wantErr: true},
		{entry: "foo-1.0/foo.egg-info/PKG-INFO", wantErr: true},
		{entry: "foo-1.0/sub/PKG-INFO", wantErr: true},
	}
	write := map[string]func(t *testing.T, file string, entries ...fixtureEntry) string{
		"foo-1.0.tar.gz": writeChecksSDist,
		"foo-1.0.zip":    writeChecksWheel, // writes a zip archive
	}
	for file, writeFn := range write {
		for _, tt := range tests {
			t.Run(file+"/"+tt.entry, func(t *testing.T) {
				path := writeFn(t, file, fixtureEntry{name: tt.entry, contents: checksMetadata})
				m, err := parseOne(t, path, distribution.WithoutMetadataChecks())
				if tt.wantErr {
					assert.ErrorContains(t, err, "no PKG-INFO in archive")
					return
				}
				require.NoError(t, err)
				assert.Equal(t, []string{"foo"}, m["name"])
			})
		}
	}
}

// A root *.egg-info/PKG-INFO is not a metadata candidate. An sdist without a
// top directory has it next to the root PKG-INFO, and that sdist parses.
// Before, the two counted as two PKG-INFO files, which is an error.
func TestParse_SDistEggInfoIsNotACandidate(t *testing.T) {
	evil := "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\nRequires-Dist: evilpkg\n"
	write := map[string]func(t *testing.T, file string, entries ...fixtureEntry) string{
		"foo-1.0.tar.gz": writeChecksSDist,
		"foo-1.0.zip":    writeChecksWheel, // writes a zip archive
	}
	for file, writeFn := range write {
		t.Run(file+"/no top directory", func(t *testing.T) {
			path := writeFn(t, file,
				fixtureEntry{name: "PKG-INFO", contents: checksMetadata},
				fixtureEntry{name: "foo.egg-info/PKG-INFO", contents: checksMetadata},
				fixtureEntry{name: "setup.py", contents: "setup()"},
			)
			m, err := parseOne(t, path)
			require.NoError(t, err)
			assert.Equal(t, []string{"foo"}, m["name"])
		})

		// An egg-info that comes first, at the same depth as the real
		// PKG-INFO, is not read, also with WithoutMetadataChecks.
		t.Run(file+"/decoy egg-info", func(t *testing.T) {
			path := writeFn(t, file,
				fixtureEntry{name: "aaa.egg-info/PKG-INFO", contents: evil},
				fixtureEntry{name: "foo-1.0/PKG-INFO", contents: checksMetadata},
			)
			for _, opts := range [][]distribution.Option{nil, {distribution.WithoutMetadataChecks()}} {
				m, err := parseOne(t, path, opts...)
				require.NoError(t, err)
				assert.Empty(t, m["requires_dist"])
			}
		})

		t.Run(file+"/only an egg-info", func(t *testing.T) {
			path := writeFn(t, file, fixtureEntry{name: "foo.egg-info/PKG-INFO", contents: checksMetadata})
			_, err := parseOne(t, path)
			assert.ErrorContains(t, err, "no PKG-INFO in archive")
		})
	}
}

// A wheel or sdist with more than one metadata candidate is an error, also
// when the candidates have the same name. Before, the first candidate in
// archive order was read, so a decoy that came first, and that gave the right
// Name and Version, gave its own dependencies. pip reads only the one
// .dist-info directory of a wheel, and Python reads the last of two entries
// with the same name.
func TestParse_DecoyMetadataIsAnError(t *testing.T) {
	evil := checksMetadata + "Requires-Dist: evilpkg\n"
	tests := []struct {
		name    string
		path    func(t *testing.T) string
		wantErr string
		// skipOK is true when WithoutMetadataChecks reads the file.
		skipOK bool
	}{
		{"decoy .dist-info before the real one", func(t *testing.T) string {
			return writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
				fixtureEntry{name: "aaa-1.0.dist-info/METADATA", contents: evil},
				fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata})
		}, "the wheel has 2 .dist-info/METADATA files", false},
		{"two METADATA entries with the same name", func(t *testing.T) string {
			return writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
				fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata},
				fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: evil})
		}, "the wheel has 2 .dist-info/METADATA files", false},
		{"only a .dist-info of another project", func(t *testing.T) string {
			return writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
				fixtureEntry{name: "bar-9.dist-info/METADATA", contents: checksMetadata})
		}, `the .dist-info directory "bar-9.dist-info" does not match the file name`, true},
		{"only a .dist-info of another version", func(t *testing.T) string {
			return writeChecksWheel(t, "foo-1.0-py3-none-any.whl",
				fixtureEntry{name: "foo-2.0.dist-info/METADATA", contents: checksMetadata})
		}, `the .dist-info directory "foo-2.0.dist-info" does not match the file name`, true},
		{"decoy sdist top directory before the real one", func(t *testing.T) string {
			return writeChecksSDist(t, "foo-1.0.tar.gz",
				fixtureEntry{name: "zzz/PKG-INFO", contents: evil},
				fixtureEntry{name: "foo-1.0/PKG-INFO", contents: checksMetadata})
		}, "the sdist has 2 PKG-INFO files", true},
		{"two PKG-INFO entries with the same name", func(t *testing.T) string {
			return writeChecksSDist(t, "foo-1.0.tar.gz",
				fixtureEntry{name: "foo-1.0/PKG-INFO", contents: checksMetadata},
				fixtureEntry{name: "foo-1.0/PKG-INFO", contents: evil})
		}, "the sdist has 2 PKG-INFO files", true},
		{"root PKG-INFO and a top directory PKG-INFO", func(t *testing.T) string {
			return writeChecksSDist(t, "foo-1.0.tar.gz",
				fixtureEntry{name: "PKG-INFO", contents: checksMetadata},
				fixtureEntry{name: "foo-1.0/PKG-INFO", contents: checksMetadata})
		}, "the sdist has 2 PKG-INFO files", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.path(t)
			_, err := parseOne(t, path)
			require.ErrorIs(t, err, distribution.ErrInvalidMetadata)
			assert.Contains(t, err.Error(), tt.wantErr)

			_, err = parseOne(t, path, distribution.WithoutMetadataChecks())
			if tt.skipOK {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, distribution.ErrInvalidMetadata)
			}
		})
	}

	// A .dist-info name with "_" for "-" and another spelling of the version
	// matches the file name.
	path := writeChecksWheel(t, "foo_bar-1.0-py3-none-any.whl",
		fixtureEntry{name: "Foo_Bar-1.0.0.dist-info/METADATA", contents: "Metadata-Version: 2.1\nName: foo-bar\nVersion: 1.0\n"})
	_, err := parseOne(t, path)
	require.NoError(t, err)
}

// With WithoutMetadataChecks, an sdist with more than one candidate is read
// as before: the shallowest, then the first in archive order. A leading "./"
// does not make a candidate deeper. Before, "./foo-1.0/PKG-INFO" lost to
// "x/PKG-INFO", which came later.
func TestParse_SDistCandidateDepthIgnoresDotSlash(t *testing.T) {
	path := writeChecksSDist(t, "foo-1.0.tar.gz",
		fixtureEntry{name: "./foo-1.0/PKG-INFO", contents: checksMetadata},
		fixtureEntry{name: "x/PKG-INFO", contents: "Metadata-Version: 2.1\nName: x\nVersion: 9\n"})
	m, err := parseOne(t, path, distribution.WithoutMetadataChecks())
	require.NoError(t, err)
	assert.Equal(t, []string{"foo"}, m["name"])
}

// A wheel file name that is not valid is an error that wraps
// ErrInvalidMetadata, and WithoutMetadataChecks reads the file.
func TestParse_InvalidWheelFileName(t *testing.T) {
	path := writeChecksWheel(t, "foo.whl", fixtureEntry{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata})
	_, err := parseOne(t, path)
	require.ErrorIs(t, err, distribution.ErrInvalidMetadata)

	m, err := parseOne(t, path, distribution.WithoutMetadataChecks())
	require.NoError(t, err)
	assert.Equal(t, []string{"foo"}, m["name"])
}

// Whitespace in a header value becomes one space, and a text that keeps its
// lines keeps "\t" and "\r". The test of collapseLeadingWS makes its expected
// values with the same strip functions, so it cannot catch a change to them.
func TestParse_WhitespaceInValues(t *testing.T) {
	path := writeChecksWheel(t, "foo-1.0-py3-none-any.whl", fixtureEntry{
		name:     "foo-1.0.dist-info/METADATA",
		contents: checksMetadata + "Summary: a\tb\u0085c\n\nx\r\n\ty\u0085z\n",
	})
	m, err := parseOne(t, path)
	require.NoError(t, err)
	assert.Equal(t, []string{"a b c"}, m["summary"])
	// U+0085 is whitespace and a control character. A header changes it to a
	// space, and a text that keeps its lines removes it.
	assert.Equal(t, []string{"x\r\n\tyz\n"}, m["description"])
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

// Parse returns an error for a path that does not exist, a path that it
// cannot stat, and a directory that it cannot read. The error text escapes
// the control characters of the path, and the error still wraps the
// *fs.PathError.
func TestParse_PathErrors(t *testing.T) {
	dir := t.TempDir()
	noRawEscape := func(t *testing.T, err error) {
		t.Helper()
		assert.NotContains(t, err.Error(), "\x1b", "the text has a raw ESC")
		assert.Contains(t, err.Error(), `\x1b[31m`, "the text has the escaped ESC")
		var pathErr *fs.PathError
		assert.ErrorAs(t, err, &pathErr)
	}

	missing := filepath.Join(dir, "missing\x1b[31m")
	_, err := distribution.Parse(missing)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `missing\x1b[31m" does not exist: stat `)
	require.ErrorIs(t, err, fs.ErrNotExist)
	noRawEscape(t, err)

	// A path through a file is not "does not exist", but stat fails.
	file := filepath.Join(dir, "file\x1b[31m")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	_, err = distribution.Parse(filepath.Join(file, "x"))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "does not exist")
	noRawEscape(t, err)

	_, err = distribution.Parse(t.TempDir())
	require.EqualError(t, err, "no files to parse")

	if os.Geteuid() == 0 {
		t.Skip("root can read a directory with mode 0")
	}
	locked := filepath.Join(dir, "locked\x1b[31m")
	require.NoError(t, os.Mkdir(locked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	_, err = distribution.Parse(locked)
	require.ErrorIs(t, err, os.ErrPermission)
	noRawEscape(t, err)
}

// More errors escape a file name. Before, the name reached these errors as it
// was: the error for a file whose extension is not a package extension, the
// read error of a GPG signature, and the error for a broken symlink in a
// directory, which also did not wrap the stat error.
func TestParse_MoreFileNameErrorsAreEscaped(t *testing.T) {
	noRawControl := func(t *testing.T, err error) {
		t.Helper()
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "\x1b")
		assert.Contains(t, err.Error(), `\x1b[31m`)
	}

	t.Run("unknown format", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "x\x1b[31mevil.txt"), nil, 0o600))
		_, err := distribution.Parse(dir)
		noRawControl(t, err)
		assert.Contains(t, err.Error(), "unknown distribution format: ")
	})

	t.Run("broken symlink", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "a\x1b[31m-1.0-py3-none-any.whl")))
		_, err := distribution.Parse(dir)
		noRawControl(t, err)
		assert.Contains(t, err.Error(), "cannot find file")
		assert.ErrorIs(t, err, fs.ErrNotExist)
		assert.True(t, os.IsNotExist(errors.Unwrap(errors.Unwrap(err))), "the stat error is an *fs.PathError")
	})

	t.Run("signature read error", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "d\x1b[31m")
		require.NoError(t, os.Mkdir(dir, 0o700))
		writeWheelFixture(t, filepath.Join(dir, "foo-1.0-py3-none-any.whl"), []fixtureEntry{
			{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata},
		})
		// The .asc is a symlink to a directory, so the read fails. Parse lists
		// it as a file, because the directory entry is a symlink.
		require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(dir, "foo-1.0-py3-none-any.whl.asc")))
		_, err := distribution.Parse(dir)
		noRawControl(t, err)
	})
}

// The error for a file that is not a valid package quotes the file name.
// Before, a name that held ESC was written to the error as it is.
func TestParse_InvalidPackageNameIsQuoted(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad\x1b[31m-1.0-py3-none-any.whl"), []byte("not a zip"), 0o600))
	_, err := distribution.Parse(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unable to parse ")
	assert.Contains(t, err.Error(), `bad\x1b[31m-1.0-py3-none-any.whl"`)
	assert.NotContains(t, err.Error(), "\x1b")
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

// A signature matches its file when the two paths name the same files, also
// when the path text is different. Before, "./d/foo.whl" did not get the
// signature "d/foo.whl.asc", and Parse returned no error.
func TestParse_SignaturePathSpellings(t *testing.T) {
	const whl = "foo-1.0-py3-none-any.whl"
	root := t.TempDir()
	t.Chdir(root)
	for _, dir := range []string{"d", "e"} {
		require.NoError(t, os.Mkdir(dir, 0o700))
	}
	writeWheelFixture(t, filepath.Join("d", whl), []fixtureEntry{
		{name: "foo-1.0.dist-info/METADATA", contents: checksMetadata},
	})
	require.NoError(t, os.WriteFile(filepath.Join("d", whl+".asc"), []byte("sig d"), 0o600))
	// A signature with the same file name, for another file.
	require.NoError(t, os.WriteFile(filepath.Join("e", whl+".asc"), []byte("sig e"), 0o600))
	require.NoError(t, os.Symlink("d", "link"))

	tests := []struct {
		name      string
		wheel     string
		signature string
		want      string
	}{
		{"same text", "d/" + whl, "d/" + whl + ".asc", "sig d"},
		{"./ before the wheel", "./d/" + whl, "d/" + whl + ".asc", "sig d"},
		{"./ before the signature", "d/" + whl, "./d/" + whl + ".asc", "sig d"},
		{"double slash", "d//" + whl, "d/" + whl + ".asc", "sig d"},
		{"dot-dot", "d/../d/" + whl, "d/" + whl + ".asc", "sig d"},
		{"absolute wheel", filepath.Join(root, "d", whl), "d/" + whl + ".asc", "sig d"},
		{"absolute signature", "d/" + whl, filepath.Join(root, "d", whl+".asc"), "sig d"},
		{"wheel through a symlink", "link/" + whl, "d/" + whl + ".asc", "sig d"},
		{"signature through a symlink", "d/" + whl, "link/" + whl + ".asc", "sig d"},
		{"signature of another file", "d/" + whl, "e/" + whl + ".asc", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := distribution.Parse(tt.wheel, tt.signature)
			require.NoError(t, err)
			require.Len(t, got, 1)
			if tt.want == "" {
				assert.Nil(t, got[0].GPGSignature)
				return
			}
			require.NotNil(t, got[0].GPGSignature)
			assert.Equal(t, []byte(tt.want), got[0].GPGSignature.Bytes)
		})
	}
}
