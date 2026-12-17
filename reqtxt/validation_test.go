// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A --hash value must use an algorithm that pip allows (sha256, sha384, or
// sha512) and a hex digest of the right length for it. Before, any
// "algorithm:digest" was accepted.
func TestParse_HashValidation(t *testing.T) {
	sha256 := strings.Repeat("a", 64)
	sha384 := strings.Repeat("B", 96)
	sha512 := strings.Repeat("0123456789abcdef", 8)

	for _, h := range []Hash{
		{"sha256", sha256},
		{"sha384", sha384},
		{"sha512", sha512},
		{"sha256", strings.ToUpper(strings.Repeat("ab", 32))},
	} {
		t.Run("valid "+h.Algorithm, func(t *testing.T) {
			for _, line := range []string{
				"foo --hash=" + h.Algorithm + ":" + h.Digest,
				"-e ./pkg --hash=" + h.Algorithm + ":" + h.Digest,
				"https://h/x.whl --hash " + h.Algorithm + ":" + h.Digest,
			} {
				f, err := Parse(line)
				require.NoError(t, err, line)
				require.Len(t, f.Entries, 1)
				var hashes []Hash
				switch e := f.Entries[0].(type) {
				case *RequirementEntry:
					hashes = e.Hashes
				case *UnnamedEntry:
					hashes = e.Hashes
				}
				assert.Equal(t, []Hash{h}, hashes, line)
			}
		})
	}

	for _, value := range []string{
		"md5:" + strings.Repeat("a", 32),
		"sha1:" + strings.Repeat("a", 40),
		"sha224:" + strings.Repeat("a", 56),
		"SHA256:" + sha256, // pip compares the algorithm exactly
		":",
		":" + sha256,
		"sha256:",
		"sha256:not-hex!!",
		"sha256:abc",
		"sha256:" + sha256 + "a",
		"sha256:" + sha256[:63] + "g",
		"sha384:" + sha256,
		"sha512:" + sha384,
	} {
		t.Run("invalid "+value, func(t *testing.T) {
			for _, line := range []string{
				"foo --hash=" + value,
				"-e ./pkg --hash=" + value,
				"https://h/x.whl --hash=" + value,
			} {
				_, err := Parse(line)
				require.Error(t, err, line)
				assert.ErrorIs(t, err, ErrInvalidRequirementsFile, line)
			}
		})
	}

	_, err := Parse("foo --hash=md5:" + strings.Repeat("a", 32))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allowed hash algorithms for --hash are sha256, sha384, sha512")
}

// An "#egg=" value must be a valid PEP 508 project name, as in pip 26.0 and
// later, which raises InvalidEggFragment. pip 23.0 to 25.3 accept such a
// value with a deprecation warning. Before, EggName could be a path such as
// "../../etc/passwd".
func TestParse_EggNameValidation(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{"-e git+https://h/r#egg=name", "name"},
		{"-e git+https://h/r#egg=Name.with_all-3", "Name.with_all-3"},
		{"-e git+https://h/r#egg=a", "a"},
		{"git+https://h/r#subdirectory=src&egg=x1", "x1"},
		// pip searches the whole URL for "#egg=" or "&egg=", so an "egg="
		// parameter in the query names the requirement too.
		{"git+https://h/r?x=1&egg=foo", "foo"},
		{"-e git+https://h/r?x=1&egg=foo", "foo"},
		{"-e ./pkg", ""},
		{"https://h/x.tar.gz#sha256=abc", ""},
		// pip converts a local path to a URL that encodes "#" and "&", so it
		// never reads "egg=" from a local path. The "egg=" text is part of
		// the path: it gives no EggName and no error, with a valid name or
		// not. Found by review: "./a&egg=requests" gave "requests".
		{"./pkg#egg=pkg", ""},
		{"-e ./pkg#egg=pkg", ""},
		{"./pkg#x=1&egg=pkg", ""},
		{"./a&egg=requests", ""},
		{"pkgs/foo-1.0.tar.gz&egg=requests", ""},
		{"-e ./a&egg=requests", ""},
		{"./pkg#egg=../../x", ""},
		{"./a&egg=_x/pkg-1.0.tar.gz", ""},
		{"./dist#egg=bad!/pkg-1.0.tar.gz", ""},
		{"-e ./pkg#egg=../../x", ""},
		// A "file:" URL is a URL, so its valid "egg=" value is read.
		{"file:./pkg#egg=pkg", "pkg"},
		// pip's is_url accepts "ftp", so an "ftp://" URL is a URL too.
		{"ftp://h/pkg.tar.gz#egg=pkg", "pkg"},
	} {
		t.Run(tc.line, func(t *testing.T) {
			f, err := Parse(tc.line)
			require.NoError(t, err)
			require.Len(t, f.Entries, 1)
			e, ok := f.Entries[0].(*UnnamedEntry)
			require.True(t, ok, "got %T", f.Entries[0])
			assert.Equal(t, tc.want, e.EggName)
		})
	}

	for _, line := range []string{
		"-e git+https://h/r#egg=../../etc/passwd",
		// A "file:" URL is a URL, also without "//".
		"file:./pkg#egg=../../x",
		"-e file:./pkg#egg=../../x",
		"FILE:///abs/pkg#egg=../../x",
		// pip 26.1.2 raises InvalidEggFragment for this "ftp://" URL. Before,
		// it was a local path, and the value was not checked.
		"ftp://h/pkg.tar.gz#egg=../x",
		"FTP://h/pkg.tar.gz#egg=../x",
		"-e git+https://h/r#egg=",
		"-e git+https://h/r#egg=name[extra]",
		"-e git+https://h/r#egg=-name",
		"-e git+https://h/r#egg=name.",
		"-e git+https://h/r#egg=na%2Fme",
		"git+https://h/r#egg=a/b&subdirectory=x",
		"https://h/x.tar.gz#egg=x\x1b[31m",
		// pip finds these with its regular expression `[#&]egg=([^&]*)`, so
		// their values are checked too: an "&egg=" in the query, and a
		// "#egg=" after a second "#".
		"git+https://h/r?x=1&egg=../../x",
		"git+https://h/r#a=1#egg=../x",
	} {
		t.Run(line, func(t *testing.T) {
			_, err := Parse(line)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
			assert.Contains(t, err.Error(), "is not a valid project name")
			assert.NotContains(t, err.Error(), "\x1b")
		})
	}
}

// For an editable "file:" URL, pip removes a trailing "[extras]" before it
// reads the egg, so the egg is the name without the extras. For any other
// target, the extras stay part of the egg value, which is then not valid.
// Raw keeps the extras.
func TestParse_EditableFileURLExtras(t *testing.T) {
	for _, tc := range []struct{ line, raw, egg string }{
		{"-e file:///abs/pkg#egg=pkg[extra]", "file:///abs/pkg#egg=pkg[extra]", "pkg"},
		{"-e file:./pkg#egg=pkg[dev]", "file:./pkg#egg=pkg[dev]", "pkg"},
		{"-e FILE:./pkg#egg=pkg[dev,test]", "FILE:./pkg#egg=pkg[dev,test]", "pkg"},
		{"--editable=file:./pkg#egg=pkg[dev]", "file:./pkg#egg=pkg[dev]", "pkg"},
		{"-e file:./pkg[dev]", "file:./pkg[dev]", ""},
		{"-e file:./pkg#egg=pkg", "file:./pkg#egg=pkg", "pkg"},
		// pip also removes the whitespace before the extras.
		{"-e 'file:./pkg#egg=pkg [dev]'", "file:./pkg#egg=pkg [dev]", "pkg"},
		{"-e \"file:./pkg#egg=pkg\t[dev]\"", "file:./pkg#egg=pkg\t[dev]", "pkg"},
	} {
		t.Run(tc.line, func(t *testing.T) {
			f, err := Parse(tc.line)
			require.NoError(t, err)
			require.Len(t, f.Entries, 1)
			e, ok := f.Entries[0].(*UnnamedEntry)
			require.True(t, ok, "got %T", f.Entries[0])
			assert.True(t, e.Editable)
			assert.Equal(t, tc.raw, e.Raw)
			assert.Equal(t, tc.egg, e.EggName)
		})
	}

	// pip 26.2.2 rejects each of these.
	for _, line := range []string{
		// Not editable.
		"file:./pkg#egg=pkg[extra]",
		// Not a "file:" URL.
		"-e git+https://h/r#egg=pkg[extra]",
		"-e https://h/pkg.tar.gz#egg=pkg[extra]",
		// Only the last "[extras]" is removed.
		"-e file:./pkg#egg=pkg[a][b]",
		// pip removes "[x[]", and then rejects it as extras.
		"-e file:./pkg#egg=pkg[x[]",
		// With no extras, pip does not remove the whitespace.
		"-e 'file:./pkg#egg=pkg '",
		// Not a "file:" URL, so the extras and the space stay.
		"-e 'git+https://h/r#egg=pkg [dev]'",
	} {
		t.Run(line, func(t *testing.T) {
			_, err := Parse(line)
			require.ErrorIs(t, err, ErrInvalidRequirementsFile)
			assert.Contains(t, err.Error(), "is not a valid project name")
		})
	}
}

// An error that wraps another package's error escapes the control characters
// in its text, so the input cannot write a terminal escape sequence into it.
// The line breaks of requirement.Parse's own layout are kept.
func TestParse_WrappedErrorEscapesControlCharacters(t *testing.T) {
	for _, line := range []string{
		"foo\x1b[31m==1",
		"foo ==\x1b[31m",
		"foo; os_name == \x1b[31m",
		"foo\x07[x",
	} {
		t.Run(line, func(t *testing.T) {
			_, err := Parse(line)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
			assert.ErrorIs(t, err, requirement.ErrInvalidRequirement)
			msg := err.Error()
			assert.NotContains(t, msg, "\x1b")
			assert.NotContains(t, msg, "\x07")
			assert.Contains(t, msg, "line 1: ")
		})
	}
}
