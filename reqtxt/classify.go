// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pip
// (https://github.com/pypa/pip), specifically pip/_internal/utils/misc.py's
// is_url and splitext, pip/_internal/utils/filetypes.py's is_archive_file and
// ARCHIVE_EXTENSIONS, and the VCS scheme registration in
// pip/_internal/vcs/{git,mercurial,subversion,bazaar}.py, used under the MIT
// license; see NOTICE for full license and copyright detail.
// Changed: translated from Python to Go as a pure, shape-only string
// classifier that never touches the filesystem, unlike pip's originals.

package reqtxt

import (
	"strings"

	"github.com/posit-dev/go-python-packaging/internal/canonname"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// vcsSchemePrefixes are the "<vcs>+" prefixes pip recognizes on a
// requirement target, one per supported VCS backend (pip's
// pip/_internal/vcs/{git,mercurial,subversion,bazaar}.py each register a
// scheme of this form via VersionControl.register).
var vcsSchemePrefixes = []string{"git+", "hg+", "svn+", "bzr+"}

// urlSchemes are the URL schemes classifyTarget treats as a direct URL
// target. They are the schemes other than VCS schemes that pip's is_url
// (pip/_internal/vcs/versioncontrol.py) accepts: "http", "https", "file" and
// "ftp".
var urlSchemes = []string{"http://", "https://", "file://", "ftp://"}

// archiveExtensions are pip's ARCHIVE_EXTENSIONS
// (pip/_internal/utils/filetypes.py): the zip, bz2, tar and xz extensions, in
// lower case.
var archiveExtensions = map[string]bool{
	".zip": true, ".whl": true,
	".tar.bz2": true, ".tbz": true,
	".tar.gz": true, ".tgz": true, ".tar": true,
	".tar.xz": true, ".txz": true, ".tlz": true, ".tar.lz": true, ".tar.lzma": true,
}

// classifyTarget determines whether tok is shaped like a VCS reference, a
// direct URL, a local archive, or a local path — the non-PEP-508
// requirement forms pip accepts on a requirement line — and if so, which
// Kind it is. It reports (_, false) when tok doesn't match any of those
// shapes, meaning the caller should instead try parsing it as a PEP 508
// requirement (name/version/extras/marker).
//
// This mirrors the target recognition performed by pip's is_url and
// is_archive_file (pip/_internal/utils/misc.py) and the VCS scheme
// dispatch in pip/_internal/vcs/__init__.py, but is a pure, shape-only
// string classifier: unlike pip, it never touches the filesystem. pip
// additionally treats a bare local name as a path if it exists on disk
// (via os.path.exists) even without a "/", "./", or recognized
// extension; this package deliberately does not reproduce that
// filesystem-dependent fallback, so a bare name with no path/URL/archive
// shape (e.g. "flask") always falls through to (_, false) here.
func classifyTarget(tok string) (kind Kind, ok bool) {
	if kind, ok := classifyURL(tok); ok {
		return kind, true
	}
	if hasArchiveExtension(tok) || looksLikePath(tok) {
		return KindLocalPath, true
	}
	return 0, false
}

// classifyURL is the first part of classifyTarget: it reports whether tok
// starts with a VCS prefix or a URL scheme, in any case, and which Kind it is.
// readAsTarget uses it alone, because it checks for a local path itself.
func classifyURL(tok string) (kind Kind, ok bool) {
	lower := strings.ToLower(tok)
	for _, prefix := range vcsSchemePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return KindVCS, true
		}
	}
	for _, scheme := range urlSchemes {
		if strings.HasPrefix(lower, scheme) {
			return KindURL, true
		}
	}
	return 0, false
}

// hasArchiveExtension reports whether pip's is_archive_file is true for s:
// whether the extension that pip's splitext gives for s, in lower case, is
// one of archiveExtensions. So "foo.tar.xz" is an archive, but "foo.tar.zip"
// (extension ".tar.zip") and ".zip" (no extension) are not.
func hasArchiveExtension(s string) bool {
	return archiveExtensions[strings.ToLower(pipExtension(s))]
}

// pipExtension returns the extension of path, as pip's splitext
// (pip/_internal/utils/misc.py) gives it: the extension from Python's
// posixpath.splitext, with ".tar" added in front when the rest of path ends
// with ".tar" in any case. posixpath.splitext takes the text from the last "."
// of the last path element, but gives no extension when only dots come
// before that "." in the element, as in ".zip" or "..zip".
func pipExtension(path string) string {
	dot := strings.LastIndexByte(path, '.')
	slash := strings.LastIndexByte(path, '/')
	if dot <= slash || strings.Trim(path[slash+1:dot], ".") == "" {
		return ""
	}
	base, ext := path[:dot], path[dot:]
	if hasTarSuffix(base) {
		ext = base[len(base)-len(".tar"):] + ext
	}
	return ext
}

// hasTarSuffix reports whether strings.ToLower(s) ends with ".tar", without
// the cost of ToLower for all of s. No rune other than ".", "t", "T", "a",
// "A", "r" and "R" lowers to text with one of the characters of ".tar", so
// only the last 4 bytes of s count.
func hasTarSuffix(s string) bool {
	if len(s) < len(".tar") {
		return false
	}
	tail := s[len(s)-len(".tar"):]
	return tail[0] == '.' &&
		tail[1]|0x20 == 't' &&
		tail[2]|0x20 == 'a' &&
		tail[3]|0x20 == 'r'
}

// looksLikePath reports whether tok is shaped like a local path: it is "." or
// contains "/".
func looksLikePath(tok string) bool {
	return tok == "." || strings.Contains(tok, "/")
}

// stripExtras returns s without non-empty extras in brackets at its end, as
// pip's _strip_extras (pip._internal.req.constructors) does with the regular
// expression `^(.+)(\[[^\]]+\])$`. So "foo.whl[x]" gives "foo.whl", and
// "foo.whl[]" and "foo.whl[x]>=1" are returned unchanged.
func stripExtras(s string) string {
	if !strings.HasSuffix(s, "]") {
		return s
	}
	i := strings.LastIndexByte(s, '[')
	if i < 0 || i+2 >= len(s) || strings.Contains(s[i+1:len(s)-1], "]") {
		return s
	}
	return s[:i]
}

// stripEditableExtras is stripExtras, but when it removes extras, it also
// removes the Python whitespace before them, as pip's strip_extras does with
// rstrip. So "file:./pkg#egg=pkg [dev]" gives "file:./pkg#egg=pkg". Text with
// no extras keeps its whitespace.
func stripEditableExtras(s string) string {
	t := stripExtras(s)
	if len(t) == len(s) {
		return s
	}
	return strings.TrimRightFunc(t, isPythonSpace)
}

// eggName returns the value of an "egg=<name>" parameter on raw (pip's
// legacy way of naming a VCS/URL requirement whose distribution name can't
// otherwise be inferred; see pip's _egg_fragment in
// pip/_internal/models/link.py). It returns "" if raw has no such parameter.
// eggName finds the parameter as eggFragment does. It does not validate the
// value; see parseEggName.
func eggName(raw string) string {
	name, _ := eggFragment(raw)
	return name
}

// eggFragment is eggName, and also reports whether raw has an "egg="
// parameter, so that an empty value can be told apart from no value.
//
// pip finds the parameter with the regular expression `[#&]egg=([^&]*)`,
// searched over the whole URL. So eggFragment does the same: it finds the
// first "egg=" that comes after a "#" or a "&", anywhere in raw, also in the
// query or after a second "#". The value runs to the next "&" or to the end
// of raw. For example "#subdirectory=src&egg=name", "?x=1&egg=name" and
// "#a=1#egg=name" all give "name".
func eggFragment(raw string) (string, bool) {
	from := 0
	for {
		j := strings.Index(raw[from:], "egg=")
		if j < 0 {
			return "", false
		}
		j += from
		if j > 0 && (raw[j-1] == '#' || raw[j-1] == '&') {
			name := raw[j+len("egg="):]
			if k := strings.IndexByte(name, '&'); k >= 0 {
				name = name[:k]
			}
			return name, true
		}
		// "egg=" cannot start again inside itself, so the next search can
		// start after this "e".
		from = j + 1
	}
}

// parseEggName returns the "egg=" value of raw (see eggFragment), a target of
// kind kind. When the value is not a valid PEP 508 project name, it returns
// an error, as pip (since 26.0) does.
//
// A local path gives "" and no error. pip converts a local path to a URL
// that encodes "#" and "&", so it never reads "egg=" from one. Text that
// pip's is_url takes as a URL, as "file:./pkg", is not a local path, also
// when its kind is KindLocalPath.
func parseEggName(raw string, kind Kind, lineNum int) (string, error) {
	if kind == KindLocalPath && !isURL(raw) {
		return "", nil
	}
	name, ok := eggFragment(raw)
	if !ok {
		return "", nil
	}
	if !canonname.Valid(name) {
		return "", lineError(lineNum, "the egg fragment %s is not a valid project name", errtext.Quote(name))
	}
	return name, nil
}

// scheme returns the text of s before its first ":", in lower case, or "" if
// s has no ":".
func scheme(s string) string {
	before, _, found := strings.Cut(s, ":")
	if !found {
		return ""
	}
	return strings.ToLower(before)
}

// isURL reports whether pip's is_url is true for s: whether its scheme is
// http, https, file, ftp or "<vcs>+...". It needs no "//", so "https:h/x" is a
// URL.
func isURL(s string) bool {
	switch sc := scheme(s); sc {
	case "http", "https", "file", "ftp":
		return true
	default:
		_, ok := classifyURL(sc)
		return ok
	}
}

// isBareVCSScheme reports whether s starts with "git:", "hg:", "svn:" or
// "bzr:", in any case. pip's parse_editable rewrites such an editable to
// "<vcs>+<vcs>:", a VCS URL.
func isBareVCSScheme(s string) bool {
	switch scheme(s) {
	case "git", "hg", "svn", "bzr":
		return true
	}
	return false
}
