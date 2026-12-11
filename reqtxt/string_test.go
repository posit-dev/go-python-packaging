// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/marker"
	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entryFields returns a text for each entry of f. The text shows each field
// that File.String() writes, so that a test can compare all of the entries of
// two files. It does not show Source, because String() does not write it.
func entryFields(f *File) []string {
	out := make([]string, len(f.Entries))
	for i, e := range f.Entries {
		switch v := e.(type) {
		case *RequirementEntry:
			out[i] = fmt.Sprintf(
				"requirement %s hashes=%s options=%s",
				v.Requirement.String(),
				hashesText(v.Hashes),
				optionsText(v.Options),
			)
		case *UnnamedEntry:
			out[i] = fmt.Sprintf(
				"unnamed %s kind=%s editable=%t egg=%s hashes=%s options=%s",
				v.Raw,
				v.Kind,
				v.Editable,
				v.EggName,
				hashesText(v.Hashes),
				optionsText(v.Options),
			)
		case *IncludeEntry:
			out[i] = fmt.Sprintf("include %s constraint=%t", v.Path, v.Constraint)
		case *OptionEntry:
			out[i] = "option " + v.Name + "=" + v.Value
		default:
			out[i] = fmt.Sprintf("unknown entry type %T", e)
		}
	}
	return out
}

// hashesText returns the hashes as "algorithm:digest" values divided by ",".
func hashesText(hashes []Hash) string {
	parts := make([]string, len(hashes))
	for i, h := range hashes {
		parts[i] = h.Algorithm + ":" + h.Digest
	}
	return strings.Join(parts, ",")
}

// optionsText returns the options as "name=value" values divided by ",".
func optionsText(options []OptionEntry) string {
	parts := make([]string, len(options))
	for i, o := range options {
		parts[i] = o.Name + "=" + o.Value
	}
	return strings.Join(parts, ",")
}

// File.String() writes one line for each entry, and Parse reads that text back
// to the same entries.
func TestFileString(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantString  string
		wantEntries []string // entryFields of the parsed file, before and after the round trip
	}{
		// Requirements and targets.
		{
			name:        "requirement with extras, a marker and hashes",
			input:       `requests[security]>=2.0 ; python_version >= "3.8" --hash=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa --hash=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb`,
			wantString:  `requests[security]>=2.0; python_version >= "3.8" --hash=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa --hash=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb`,
			wantEntries: []string{`requirement requests[security]>=2.0; python_version >= "3.8" hashes=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa,sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb options=`},
		},
		{
			name:        "requirement with a per-line option",
			input:       "flask --config-settings=key=val",
			wantString:  "flask --config-settings=key=val",
			wantEntries: []string{"requirement flask hashes= options=--config-settings=key=val"},
		},
		{
			// A value-taking per-line option with an empty value must render
			// in the explicit '<name>=""' form, as a file-level option does.
			name:        "requirement with a per-line option that has an empty value",
			input:       "flask --global-option=",
			wantString:  `flask --global-option=""`,
			wantEntries: []string{"requirement flask hashes= options=--global-option="},
		},
		{
			name:        "editable VCS target with an egg name",
			input:       "-e git+https://h/p#egg=n",
			wantString:  "-e git+https://h/p#egg=n",
			wantEntries: []string{"unnamed git+https://h/p#egg=n kind=vcs editable=true egg=n hashes= options="},
		},
		{
			name:        "archive",
			input:       "foo-1.0.tar.gz",
			wantString:  "foo-1.0.tar.gz",
			wantEntries: []string{"unnamed foo-1.0.tar.gz kind=local-path editable=false egg= hashes= options="},
		},

		// Includes.
		{
			name:       "requirements include and constraints include",
			input:      "-r base.txt\n-c constraints.txt",
			wantString: "-r base.txt\n-c constraints.txt",
			wantEntries: []string{
				"include base.txt constraint=false",
				"include constraints.txt constraint=true",
			},
		},

		// File-level options.
		{
			name:       "known options with and without a value",
			input:      "--index-url https://i/simple\n--no-index\n--find-links x\n--find-links y",
			wantString: "--index-url=https://i/simple\n--no-index\n--find-links=x\n--find-links=y",
			wantEntries: []string{
				"option --index-url=https://i/simple",
				"option --no-index=",
				"option --find-links=x",
				"option --find-links=y",
			},
		},
		{
			name:        "known option with a value that has a space",
			input:       `--find-links "/opt/my links"`,
			wantString:  `--find-links="/opt/my links"`,
			wantEntries: []string{"option --find-links=/opt/my links"},
		},
		{
			// Regression test: an unknown file-level option with a value must
			// round-trip through the "=" form. A bare "--cert /etc/ssl/ca.pem"
			// reparse would silently corrupt this into a boolean "--cert" plus
			// a phantom UnnamedEntry for "/etc/ssl/ca.pem" (dispatchFileOption
			// only recovers a value for an unrecognized flag from the inline
			// "=value" form).
			name:        "unknown option with a value",
			input:       "--cert=/etc/ssl/ca.pem",
			wantString:  "--cert=/etc/ssl/ca.pem",
			wantEntries: []string{"option --cert=/etc/ssl/ca.pem"},
		},
		{
			// Regression test: a value-taking option given an explicitly empty
			// value (e.g. "--index-url=") must round-trip through the explicit
			// '<name>=""' form. Rendering it as a bare "--index-url" would
			// reparse as arity-1 with no value supplied at all, which is an
			// error (the option "requires a value"), so Parse(f.String())
			// would fail.
			name:        "value-taking option with an empty value",
			input:       "--index-url=",
			wantString:  `--index-url=""`,
			wantEntries: []string{"option --index-url="},
		},
		{
			// A genuinely boolean (arity-0) option with an empty Value must
			// still render as a bare flag, not "--no-index=\"\"": only
			// value-taking options need the explicit empty-value form.
			name:        "boolean option renders bare",
			input:       "--no-index",
			wantString:  "--no-index",
			wantEntries: []string{"option --no-index="},
		},

		// The whole file.
		{
			name:        "comments are dropped",
			input:       "# c\nflask",
			wantString:  "flask",
			wantEntries: []string{"requirement flask hashes= options="},
		},
		{
			name:       "entries are joined with a newline",
			input:      "flask\nrequests",
			wantString: "flask\nrequests",
			wantEntries: []string{
				"requirement flask hashes= options=",
				"requirement requests hashes= options=",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.wantEntries, entryFields(f), "entries of the input")

			got := f.String()
			assert.Equal(t, tt.wantString, got)

			again, err := Parse(got)
			require.NoError(t, err, "String() output parses again: %q", got)
			assert.Equal(t, tt.wantEntries, entryFields(again), "same entries after a round trip")
		})
	}
}

// mayReadAsTarget is false for most requirements, so that requirementText
// does not call readAsTarget for them. It must be true for each text that
// readAsTarget reads as a target.
func TestMayReadAsTarget(t *testing.T) {
	tests := []struct {
		head string
		want bool
	}{
		// Common requirements do not go to readAsTarget.
		{"foo", false},
		{"foo==1.0.0", false},
		{"foo[bar,baz]>=2.0,<3", false},
		{"Django~=4.2", false},
		{"foo===abc", false},
		{"foo.tar.zip", false},

		// Text that can read as a target goes to readAsTarget.
		{"foo===a/b", true},
		{"foo.whl", true},
		{"FOO.TAR.GZ", true},
		{"foo.zip[x]", true},
		{"foo==1.0+a.zip", true},
		{"foo==1.0+cpu", true},
		{"foo===a;b", true},

		// A name that is not valid.
		{"", true},
		{".", true},
		{" foo", true},
		{"git+foo", true},
		{"gİt+foo", true}, // strings.ToLower gives "git+foo"
		{"é", true},
	}
	for _, tt := range tests {
		t.Run(tt.head, func(t *testing.T) {
			assert.Equal(t, tt.want, mayReadAsTarget(tt.head))
			for _, s := range []string{tt.head, tt.head + `; os_name == "x"`} {
				if _, isTarget := readAsTarget(s); isTarget {
					assert.True(t, mayReadAsTarget(tt.head), "readAsTarget(%q) is true", s)
				}
			}
		})
	}
}

// FuzzMayReadAsTarget checks that mayReadAsTarget is true for each text that
// readAsTarget reads as a target, also when head is not a valid requirement.
func FuzzMayReadAsTarget(f *testing.F) {
	for _, head := range []string{
		"foo==1.0", "foo.whl", "foo.zip[x]", "foo===a/b", "git+foo",
		"gİt+foo", ".", " foo", "foo==1.0+cpu", "foo===a;b",
	} {
		f.Add(head, `os_name == "x"`)
	}
	f.Fuzz(func(t *testing.T, head, m string) {
		for _, s := range []string{head, head + "; " + m} {
			if _, isTarget := readAsTarget(s); isTarget && !mayReadAsTarget(head) {
				t.Fatalf("readAsTarget(%q) is true, but mayReadAsTarget(%q) is false", s, head)
			}
		}
	})
}

// requirementText returns r.String(), but adds a space after the name and the
// extras when Parse would otherwise read the text as a local path. Parse must
// read the result back as the same requirement.
// requirementText builds its text without calling r.String(), so it copies
// the separator that r.String() writes before a marker (markerSeparator).
// For a requirement that needs no change for a requirements file, the two
// must be equal, so this fails if requirement.String() changes its separator.
func TestRequirementText_MatchesString(t *testing.T) {
	for _, input := range []string{
		`foo; os_name == "posix"`,
		`foo[a,b]>=1.0,<2.0; python_version >= "3.8" and os_name == "posix"`,
		`foo @ https://example.com/foo.whl ; os_name == "posix"`,
		`foo[a] @ https://example.com/a;b ; extra == "x"`,
		"foo>=1.0",
		"foo @ https://example.com/foo.whl",
	} {
		r, err := requirement.Parse(input)
		require.NoError(t, err)
		assert.Equal(t, r.String(), requirementText(r), "%q", input)
	}
}

func TestRequirementText(t *testing.T) {
	tests := []struct {
		name  string
		input string // the text that requirement.Parse reads to make r
		want  string
	}{
		// Text that Parse reads as a requirement is not changed.
		{
			name:  "name only",
			input: "foo",
			want:  "foo",
		},
		{
			name:  "version specifier",
			input: "foo>=1.0",
			want:  "foo>=1.0",
		},
		{
			name:  "extras and a version specifier",
			input: "foo[bar]>=1.0",
			want:  "foo[bar]>=1.0",
		},
		{
			name:  "arbitrary equality that is not a path",
			input: "foo===abc",
			want:  "foo===abc",
		},
		{
			name:  "slash in the marker",
			input: `foo; os_name == "a/b"`,
			want:  `foo; os_name == "a/b"`,
		},
		{
			name:  "archive extension in the marker",
			input: `foo; platform_release == "a.whl"`,
			want:  `foo; platform_release == "a.whl"`,
		},
		{
			name:  "archive-like name with a URL",
			input: "foo.zip @ https://example.com/foo.zip",
			want:  "foo.zip @ https://example.com/foo.zip",
		},
		{
			name:  "archive-like name with a URL that starts with a hash",
			input: "foo.tar@#frag",
			want:  "foo.tar @#frag",
		},
		{
			name:  "URL with a slash and a marker",
			input: `foo @ https://example.com/a/b ; os_name == "x"`,
			want:  `foo @ https://example.com/a/b ; os_name == "x"`,
		},

		// A "#" or "-" after whitespace in a marker literal gets an escape
		// (see TestEscapeMarkerLiterals).
		{
			name:  "space then hash in a marker literal",
			input: `foo; os_name == "a #b"`,
			want:  `foo; os_name == "a \x23b"`,
		},
		{
			// Only the marker is scanned for literals, so the quote in the
			// URL does not start one.
			name:  "URL with a quote and a marker literal with a space then dash",
			input: `foo @ https://example.com/a'b ; os_name == "c -d"`,
			want:  `foo @ https://example.com/a'b ; os_name == "c \x2dd"`,
		},

		{
			name:  "archive-like name with a version",
			input: "foo.whl>=1.0",
			want:  "foo.whl>=1.0",
		},

		// Text that Parse would read as a local path because its first token
		// contains "/" gets a space after the name and the extras.
		{
			name:  "arbitrary equality with a slash",
			input: "0===a/b",
			want:  "0 ===a/b",
		},
		{
			name:  "extras before the version",
			input: "foo[bar,baz]===a/b",
			want:  "foo[bar,baz] ===a/b",
		},
		{
			name:  "name that is not normalized",
			input: "Foo_Bar===a/b",
			want:  "Foo_Bar ===a/b",
		},
		{
			// requirement.String() writes the extra "a-" as "a_".
			name:  "extra with a trailing underscore",
			input: "foo[a_]===a/b",
			want:  "foo[a_] ===a/b",
		},
		{
			name:  "slash in the version and a marker",
			input: `0===a/b; os_name == "x"`,
			want:  `0 ===a/b; os_name == "x"`,
		},
		{
			name:  "archive-like name and a slash in the version",
			input: "foo.whl===a/b",
			want:  "foo.whl ===a/b",
		},

		// Text that Parse would read as an archive because it ends with an
		// archive extension. A version goes in parentheses, with a space
		// before ")" for pip 21.2.4.
		{
			name:  "arbitrary equality with an archive extension",
			input: "foo===x.whl",
			want:  "foo (===x.whl )",
		},
		{
			name:  "local version with an archive extension",
			input: "foo==1.0+a.zip",
			want:  "foo (==1.0+a.zip )",
		},
		{
			name:  "slash and an archive extension in the version",
			input: "foo===a/b.whl",
			want:  "foo (===a/b.whl )",
		},
		{
			// Only the text before the ";" decides.
			name:  "archive extension in the version and a marker",
			input: `foo===x.whl; os_name == "x"`,
			want:  `foo (===x.whl ); os_name == "x"`,
		},
		{
			name:  "archive-like name, extras and an archive extension in the version",
			input: "foo.whl[x]===x.whl",
			want:  "foo.whl[x] (===x.whl )",
		},

		// A name with an archive extension and no version. pip removes
		// non-empty extras at the end before it checks the extension, so
		// empty extras, or a space before the extras, keep it a name.
		{
			name:  "archive-like name",
			input: "foo.whl",
			want:  "foo.whl[]",
		},
		{
			name:  "archive-like name in upper case",
			input: "FOO.TAR.GZ",
			want:  "FOO.TAR.GZ[]",
		},
		{
			name:  "name with an xz extension",
			input: "foo.tar.xz",
			want:  "foo.tar.xz[]",
		},
		{
			name:  "name with a tlz extension and extras",
			input: "foo.tlz[x]",
			want:  "foo.tlz [x]",
		},
		{
			// pip's extension of "foo.tar.zip" is ".tar.zip", which is not
			// an archive extension.
			name:  "name with .tar before an archive extension",
			input: "foo.tar.zip",
			want:  "foo.tar.zip",
		},
		{
			name:  "archive-like name with extras",
			input: "foo.whl[x]",
			want:  "foo.whl [x]",
		},
		{
			name:  "archive-like name with extras and a marker",
			input: `foo.zip[x,y]; os_name == "x"`,
			want:  `foo.zip [x,y]; os_name == "x"`,
		},
		{
			name:  "archive-like name with a marker",
			input: `foo.tar.gz; os_name == "x"`,
			want:  `foo.tar.gz[]; os_name == "x"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := requirement.Parse(tt.input)
			require.NoError(t, err)

			got := requirementText(r)
			assert.Equal(t, tt.want, got)

			f, err := Parse(got)
			require.NoError(t, err, "the result parses as a requirements file")
			require.Len(t, f.Entries, 1)
			entry, ok := f.Entries[0].(*RequirementEntry)
			require.True(t, ok, "the result is a requirement, not a %T", f.Entries[0])
			assert.Equal(t, r.String(), entry.Requirement.String(), "the result is the same requirement")
		})
	}
}

// pip reads " #" as a comment and " -" as the start of the options, also
// inside quotes. So escapeMarkerLiterals writes a "#" or "-" after whitespace
// in a marker literal as `\x23` or `\x2d`. marker.String() does not write these
// escapes, so they are only in a requirements file.
func TestEscapeMarkerLiterals(t *testing.T) {
	tests := []struct {
		name  string
		input string // the text that marker.Parse reads
		want  string // escapeMarkerLiterals of marker.String()
	}{
		{
			name:  "space then hash",
			input: `os_name == "a #b"`,
			want:  `os_name == "a \x23b"`,
		},
		{
			name:  "space then dash",
			input: `os_name == "a -b"`,
			want:  `os_name == "a \x2db"`,
		},
		{
			name:  "hash and dash with no whitespace before them are unchanged",
			input: `os_name == "#1-a#b"`,
			want:  `os_name == "#1-a#b"`,
		},
		{
			name:  "plain value is unchanged",
			input: `python_version >= "3.8"`,
			want:  `python_version >= "3.8"`,
		},

		// Each whitespace character before "#" or "-" causes the escape, not
		// only a space. The whitespace stays as it is.
		{
			name:  "tab then hash",
			input: `os_name == "a\t#b"`,
			want:  "os_name == \"a\t\\x23b\"",
		},
		{
			name:  "no-break space then hash",
			input: `os_name == "a\xa0#b"`,
			want:  "os_name == \"a\u00a0\\x23b\"",
		},
		{
			name:  "ideographic space then dash",
			input: `os_name == "a\u3000-b"`,
			want:  "os_name == \"a\u3000\\x2db\"",
		},
		{
			// marker.String() writes the line break as the text `\r\n`, so no
			// whitespace comes before the "#".
			name:  "line break then hash",
			input: `os_name == "a\r\n#b"`,
			want:  `os_name == "a\r\n#b"`,
		},

		// Combinations of the escapes.
		{
			name:  "two spaces then hash",
			input: `os_name == "a  #b"`,
			want:  `os_name == "a  \x23b"`,
		},
		{
			// Only the first character after the space gets an escape.
			name:  "space, hash, then dash",
			input: `os_name == "a #-b"`,
			want:  `os_name == "a \x23-b"`,
		},
		{
			name:  "two spaces, each followed by a hash",
			input: `os_name == "a # #b"`,
			want:  `os_name == "a \x23 \x23b"`,
		},
		{
			name:  "value is a space then a hash",
			input: `os_name == " #"`,
			want:  `os_name == " \x23"`,
		},
		{
			name:  "backslash, space, then hash",
			input: `os_name == "a\\ #b"`,
			want:  `os_name == "a\\ \x23b"`,
		},
		{
			name:  "invalid UTF-8 byte then space then hash",
			input: "os_name == \"\xff #b\"",
			want:  "os_name == \"\xff \\x23b\"",
		},
		{
			// U+001F is Python whitespace, so pip finds a comment at U+001F
			// then "#" (see isPythonSpace).
			name:  "unit separator U+001F then hash",
			input: `os_name == "a\x1f#b"`,
			want:  "os_name == \"a\x1f\\x23b\"",
		},

		// The quotes of a literal.
		{
			// A single quote does not end a double-quoted literal.
			name:  "both quote characters and space then hash",
			input: `os_name == "\x22 #'"`,
			want:  `os_name == "\x22 \x23'"`,
		},
		{
			// A double quote does not end a single-quoted literal.
			name:  "single-quoted literal with a double quote",
			input: `os_name == '" #'`,
			want:  `os_name == '" \x23'`,
		},
		{
			name:  "two literals",
			input: `os_name == "a #b" and platform_release == "c -d"`,
			want:  `os_name == "a \x23b" and platform_release == "c \x2dd"`,
		},

		// Literals in other places of a comparison.
		{
			name:  "literal on the left side",
			input: `"a #b" == os_name`,
			want:  `"a \x23b" == os_name`,
		},
		{
			name:  "literal with the 'in' operator",
			input: `"a -b" in os_name`,
			want:  `"a \x2db" in os_name`,
		},
		{
			// The parser normalizes the extra before String() writes it.
			name:  "extra value with space then dash",
			input: `extra == "A -B"`,
			want:  `extra == "a \x2db"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := marker.Parse(tt.input)
			require.NoError(t, err)

			got := escapeMarkerLiterals(m.String())
			assert.Equal(t, tt.want, got)

			f, err := Parse("foo; " + got)
			require.NoError(t, err, "the result parses in a requirements file")
			require.Len(t, f.Entries, 1)
			entry, ok := f.Entries[0].(*RequirementEntry)
			require.True(t, ok, "the result is a requirement, not a %T", f.Entries[0])
			assert.Equal(t, m.String(), entry.Requirement.Marker.String(), "the result is the same marker")
		})
	}
}
