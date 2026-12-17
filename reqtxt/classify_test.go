// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClassifyTarget(t *testing.T) {
	cases := []struct {
		name     string
		tok      string
		wantKind Kind
		wantOK   bool
	}{
		{
			name:     "vcs git+https with egg fragment",
			tok:      "git+https://h/p@v1#egg=n",
			wantKind: KindVCS,
			wantOK:   true,
		},
		{
			name:     "url https to a wheel",
			tok:      "https://h/x-1.0.whl",
			wantKind: KindURL,
			wantOK:   true,
		},
		{
			name:     "url file scheme",
			tok:      "file:///a/b",
			wantKind: KindURL,
			wantOK:   true,
		},
		// pip's is_url accepts "ftp". Before, this was a local path.
		{"url ftp scheme", "ftp://h/x-1.0.tar.gz", KindURL, true},
		{"url ftp scheme in upper case", "FTP://h/x-1.0.tar.gz", KindURL, true},
		{
			name:     "bare tar.gz archive",
			tok:      "foo-1.0.tar.gz",
			wantKind: KindLocalPath,
			wantOK:   true,
		},
		{
			name:     "bare wheel archive",
			tok:      "x.whl",
			wantKind: KindLocalPath,
			wantOK:   true,
		},
		{
			name:     "relative path with leading dot-slash",
			tok:      "./local",
			wantKind: KindLocalPath,
			wantOK:   true,
		},
		{
			name:     "relative path with leading dot-dot-slash",
			tok:      "../up",
			wantKind: KindLocalPath,
			wantOK:   true,
		},
		{
			name:     "absolute path",
			tok:      "/abs/pkg",
			wantKind: KindLocalPath,
			wantOK:   true,
		},
		{
			name:     "path shape via embedded slash",
			tok:      "subdir/pkg",
			wantKind: KindLocalPath,
			wantOK:   true,
		},
		{
			name:     "current directory",
			tok:      ".",
			wantKind: KindLocalPath,
			wantOK:   true,
		},
		{
			name:   "plain requirement name",
			tok:    "flask",
			wantOK: false,
		},
		{
			name:   "plain requirement with version specifier",
			tok:    "flask>=2.0",
			wantOK: false,
		},
		{
			name:   "plain requirement with extras",
			tok:    "requests[security]",
			wantOK: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotKind, gotOK := classifyTarget(c.tok)
			assert.Equal(t, c.wantOK, gotOK, "ok mismatch for %q", c.tok)
			if c.wantOK {
				assert.Equal(t, c.wantKind.String(), gotKind.String(), "kind mismatch for %q", c.tok)
			}
		})
	}
}

func TestClassifyTargetVCSSchemePrefixes(t *testing.T) {
	for _, prefix := range []string{"git+", "hg+", "svn+", "bzr+"} {
		tok := prefix + "https://h/p"
		kind, ok := classifyTarget(tok)
		assert.True(t, ok, "expected %q to classify as VCS", tok)
		assert.Equal(t, KindVCS.String(), kind.String(), "expected %q to be KindVCS", tok)
	}
}

func TestClassifyTargetVCSSchemePrefixCaseInsensitive(t *testing.T) {
	kind, ok := classifyTarget("Git+https://h/p")
	assert.True(t, ok, `expected "Git+https://h/p" to classify as VCS`)
	assert.Equal(t, KindVCS.String(), kind.String(), `expected "Git+https://h/p" to be KindVCS`)
}

func TestClassifyTargetArchiveExtensions(t *testing.T) {
	// pip 21.2.4's ARCHIVE_EXTENSIONS.
	exts := []string{
		".zip", ".whl",
		".tar.bz2", ".tbz",
		".tar.gz", ".tgz", ".tar",
		".tar.xz", ".txz", ".tlz", ".tar.lz", ".tar.lzma",
	}
	for _, ext := range exts {
		tok := "pkg-1.0" + ext
		kind, ok := classifyTarget(tok)
		assert.True(t, ok, "expected %q to classify as an archive", tok)
		assert.Equal(t, KindLocalPath.String(), kind.String(), "expected %q to be KindLocalPath", tok)
	}
}

// Each row was checked against pip 21.2.4's is_archive_file.
func TestHasArchiveExtension(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		// The xz and bz2 extensions.
		{"foo.tar.xz", true},
		{"foo.txz", true},
		{"foo.tlz", true},
		{"foo.tar.lz", true},
		{"foo.tar.lzma", true},
		{"foo.tbz", true},
		{"foo.tar.bz2", true},
		{"FOO.TAR.XZ", true},
		{"foo.xz", false},
		{"foo.lz", false},
		{"foo.lzma", false},

		// pip's splitext adds a ".tar" before the extension, so the
		// extension of "foo.tar.zip" is ".tar.zip", which is not an archive
		// extension.
		{"a.tar.gz", true},
		{"foo.tar.tar", false},
		{"foo.tar.zip", false},
		{"foo.TAR.zip", false},
		{"foo.tar.whl", false},
		{"foo.tar.tgz", false},

		// posixpath.splitext gives no extension when only dots come before
		// the last dot of the last path element.
		{".zip", false},
		{"..zip", false},
		{"dir/.zip", false},
		{".tar.gz", true},
		{"x..zip", true},

		// The extension is in the last path element only.
		{"a.zip/b", false},
		{"dir/foo.whl", true},

		// Trailing whitespace is part of the extension.
		{"foo.zip ", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasArchiveExtension(tt.name))
		})
	}
}

func TestEggName(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "vcs fragment with egg only",
			raw:  "git+https://h/p#egg=name",
			want: "name",
		},
		{
			name: "vcs fragment with egg and subdirectory",
			raw:  "git+https://h/p#egg=name&subdirectory=x",
			want: "name",
		},
		{
			name: "no fragment at all",
			raw:  "./x",
			want: "",
		},
		{
			name: "vcs fragment with subdirectory before egg",
			raw:  "git+https://h/p#subdirectory=src&egg=name",
			want: "name",
		},
		// pip searches the whole URL with `[#&]egg=([^&]*)`.
		{"egg in the query", "git+https://h/p?x=1&egg=name", "name"},
		{"egg after a second hash", "git+https://h/p#a=1#egg=name", "name"},
		{"the value runs to the next ampersand, not to a hash", "git+https://h/p#egg=name#x&y", "name#x"},
		{"the first egg wins", "git+https://h/p?a&egg=first&x#egg=second", "first"},
		{"egg= not after a hash or an ampersand", "git+https://h/p#xegg=name", ""},
		{"egg= at the start", "egg=name", ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, eggName(c.raw))
		})
	}
}

// parseEggName returns an error for an "egg=" value that is not a valid
// project name. A local path that pip does not read as a URL gives "" and no error,
// whatever its "egg=" value, because pip never reads "egg=" from one.
func TestParseEggName(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		kind    Kind
		want    string
		wantErr bool
	}{
		// A valid name gives the name, for each kind.
		{name: "vcs", raw: "git+https://h/r#egg=name", kind: KindVCS, want: "name"},
		{name: "url", raw: "https://h/x.tar.gz#egg=Name.with_all-3", kind: KindURL, want: "Name.with_all-3"},
		{name: "file url without //", raw: "file:./pkg#egg=pkg", kind: KindLocalPath, want: "pkg"},
		{name: "one character", raw: "git+https://h/r#egg=a", kind: KindVCS, want: "a"},

		// No "egg=" gives "" and no error.
		{name: "no egg", raw: "git+https://h/r", kind: KindVCS},
		{name: "no egg in a local path", raw: "./pkg", kind: KindLocalPath},
		{name: "egg= not after # or &", raw: "git+https://h/r#xegg=../x", kind: KindVCS},

		// A value that is not valid is an error for a URL or VCS target.
		{name: "vcs path", raw: "git+https://h/r#egg=../../etc/passwd", kind: KindVCS, wantErr: true},
		{name: "vcs empty", raw: "git+https://h/r#egg=", kind: KindVCS, wantErr: true},
		{name: "vcs extras", raw: "git+https://h/r#egg=name[x]", kind: KindVCS, wantErr: true},
		{name: "vcs leading separator", raw: "git+https://h/r#egg=-name", kind: KindVCS, wantErr: true},
		{name: "vcs trailing separator", raw: "git+https://h/r#egg=name.", kind: KindVCS, wantErr: true},
		{name: "url escape", raw: "https://h/x.tar.gz#egg=na%2Fme", kind: KindURL, wantErr: true},
		{name: "egg in the query", raw: "git+https://h/r?x=1&egg=../x", kind: KindVCS, wantErr: true},

		// A "file:" URL is a URL, also when its kind is KindLocalPath.
		{name: "file url without // and a path", raw: "file:./pkg#egg=../../x", kind: KindLocalPath, wantErr: true},
		{name: "file url in upper case", raw: "FILE:./pkg#egg=../../x", kind: KindLocalPath, wantErr: true},
		{name: "file url with //", raw: "file:///abs/pkg#egg=../../x", kind: KindURL, wantErr: true},
		// pip's is_url needs only a scheme and ":", so these are URLs too.
		{name: "https url without //", raw: "https:h/x.tar.gz#egg=../x", kind: KindLocalPath, wantErr: true},
		{name: "https url without // and a valid name", raw: "HTTPS:h/x.tar.gz#egg=x", kind: KindLocalPath, want: "x"},
		// pip's is_url does not take a bare VCS scheme, so this is a path.
		{name: "bare vcs scheme", raw: "git://h/r#egg=../x", kind: KindLocalPath},

		// A local path gives "" and no error, with a valid value or not.
		// Found by review: a valid value, as in "./a&egg=requests", gave that
		// name, so a caller could trust a name that pip never reads.
		{name: "local path with a valid name", raw: "./pkg#egg=pkg", kind: KindLocalPath},
		{name: "local path with a valid &egg=", raw: "./a&egg=requests", kind: KindLocalPath},
		{name: "local archive with a valid &egg=", raw: "pkgs/foo-1.0.tar.gz&egg=requests", kind: KindLocalPath},
		{name: "local path with &egg= after #", raw: "./pkg#x=1&egg=pkg", kind: KindLocalPath},
		{name: "local path with a path", raw: "./pkg#egg=../../x", kind: KindLocalPath},
		{name: "local path with &egg= and a path", raw: "./a&egg=_x/pkg-1.0.tar.gz", kind: KindLocalPath},
		// A URL is still searched as pip searches it.
		{name: "url with a valid &egg= in the query", raw: "https://h/x.tar.gz?x=1&egg=requests", kind: KindURL, want: "requests"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseEggName(c.raw, c.kind, 7)
			if c.wantErr {
				require.ErrorIs(t, err, ErrInvalidRequirementsFile)
				assert.Contains(t, err.Error(), "line 7: ")
				assert.Contains(t, err.Error(), "is not a valid project name")
				assert.Empty(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

// pip's parse_editable rewrites "<vcs>:" to "<vcs>+<vcs>:", so an editable
// "git://h/r" is a VCS target, and its egg is read and checked.
func TestParse_EditableBareVCSScheme(t *testing.T) {
	f, err := Parse("-e git://h/r#egg=name\n-e SVN://h/r\n-e https:h/x.tar.gz#egg=x\n")
	require.NoError(t, err)
	require.Len(t, f.Entries, 3)
	first := f.Entries[0].(*UnnamedEntry)
	assert.Equal(t, "git://h/r#egg=name", first.Raw)
	assert.Equal(t, KindVCS, first.Kind)
	assert.Equal(t, "name", first.EggName)
	assert.Equal(t, KindVCS, f.Entries[1].(*UnnamedEntry).Kind)
	assert.Equal(t, "x", f.Entries[2].(*UnnamedEntry).EggName)

	for _, line := range []string{"-e git://h/r#egg=../x", "-e svn://h/r#egg=../x", "-e https:h/x.tar.gz#egg=../x", "https:h/x.tar.gz#egg=../x"} {
		_, err := Parse(line)
		require.ErrorIs(t, err, ErrInvalidRequirementsFile, line)
		assert.Contains(t, err.Error(), "is not a valid project name", line)
	}
}

// stripExtras removes a trailing "[extras]" that is not empty and holds no
// "]", as pip's `^(.+)(\[[^\]]+\])$` does.
func TestStripExtras(t *testing.T) {
	cases := []struct{ in, want string }{
		{"file:./pkg#egg=pkg[dev]", "file:./pkg#egg=pkg"},
		{"file:./pkg#egg=pkg[dev,test]", "file:./pkg#egg=pkg"},
		{"file:./pkg[dev]", "file:./pkg"},
		{"a[x]", "a"},
		// Only the last "[extras]" is removed.
		{"pkg[a][b]", "pkg[a]"},
		{"pkg[[x]", "pkg["},
		{"a]b[x]", "a]b"},
		// pip's regexp gives "pkg", but pip then rejects the extras "[x[]".
		// Keeping them makes the line an error here too.
		{"pkg[x[]", "pkg[x[]"},

		// No match.
		{"", ""},
		{"file:./pkg#egg=pkg", "file:./pkg#egg=pkg"},
		{"pkg[]", "pkg[]"},
		{"pkg[x]y", "pkg[x]y"},
		{"pkg]x]", "pkg]x]"},
		{"pkg[x]]", "pkg[x]]"},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			assert.Equal(t, c.want, stripExtras(c.in))
			// With no whitespace before the extras, stripEditableExtras is the same.
			assert.Equal(t, c.want, stripEditableExtras(c.in))
		})
	}
}

// stripEditableExtras is stripExtras, and it also removes the Python
// whitespace before the extras that it removes, as pip's rstrip does.
func TestStripEditableExtras(t *testing.T) {
	cases := []struct{ in, want string }{
		{"file:./pkg#egg=pkg [dev]", "file:./pkg#egg=pkg"},
		{"file:./pkg#egg=pkg \t[dev,test]", "file:./pkg#egg=pkg"},
		// Python whitespace that Go's unicode.IsSpace does not have.
		{"file:./pkg#egg=pkg\x1f[dev]", "file:./pkg#egg=pkg"},
		{"file:./pkg#egg=pkg [dev]", "file:./pkg#egg=pkg"},
		// Only the whitespace just before the extras is removed.
		{"file:./pkg #egg=pkg [dev]", "file:./pkg #egg=pkg"},
		{"pkg[a] [b]", "pkg[a]"},

		// With no extras removed, the whitespace stays, as in pip.
		{"file:./pkg#egg=pkg ", "file:./pkg#egg=pkg "},
		{"file:./pkg#egg=pkg []", "file:./pkg#egg=pkg []"},
		{"file:./pkg#egg=pkg [x]y", "file:./pkg#egg=pkg [x]y"},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			assert.Equal(t, c.want, stripEditableExtras(c.in))
		})
	}
}
