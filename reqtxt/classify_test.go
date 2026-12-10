// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
		{
			name: "egg in the query",
			raw:  "git+https://h/p?x=1&egg=name",
			want: "name",
		},
		{
			name: "egg after a second hash",
			raw:  "git+https://h/p#a=1#egg=name",
			want: "name",
		},
		{
			name: "the value runs to the next ampersand, not to a hash",
			raw:  "git+https://h/p#egg=name#x&y",
			want: "name#x",
		},
		{
			name: "the first egg wins",
			raw:  "git+https://h/p?a&egg=first&x#egg=second",
			want: "first",
		},
		{
			name: "egg= not after a hash or an ampersand",
			raw:  "git+https://h/p#xegg=name",
			want: "",
		},
		{
			name: "egg= at the start",
			raw:  "egg=name",
			want: "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, eggName(c.raw))
		})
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
		})
	}
}
