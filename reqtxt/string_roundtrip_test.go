// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entryValues returns the values that each entry of f holds, so that two
// parses can be compared.
func entryValues(f *File) []string {
	out := make([]string, len(f.Entries))
	for i, e := range f.Entries {
		switch v := e.(type) {
		case *RequirementEntry:
			var hashes []string
			for _, h := range v.Hashes {
				hashes = append(hashes, h.Algorithm+":"+h.Digest)
			}
			out[i] = "requirement " + v.Requirement.String() + " hashes " + strings.Join(hashes, ",")
		case *UnnamedEntry:
			out[i] = "unnamed " + v.Raw
		case *IncludeEntry:
			out[i] = "include " + v.Path
		case *OptionEntry:
			out[i] = "option " + v.Name + "=" + v.Value
		}
	}
	return out
}

// pip reads " #" as a comment even inside quotes, and " -" as the start of the
// options, so String() must not write either one inside a value.
func TestString_RoundTripSpecialCharacters(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantString string
	}{
		// URLs.
		{
			// Found by fuzzing.
			name:       "URL that is only a hash",
			input:      "0@# #0000000000000000000",
			wantString: "0 @#",
		},
		{
			name:       "URL that starts with a hash",
			input:      "0@#frag",
			wantString: "0 @#frag",
		},
		{
			name:       "URL that starts with a dash",
			input:      "0@-x",
			wantString: "0 @-x",
		},
		{
			name:       "URL with a fragment is unchanged",
			input:      "foo @ https://example.com/p#egg=foo",
			wantString: "foo @ https://example.com/p#egg=foo",
		},
		{
			// Found by fuzzing. A line that ends with "\" would continue on
			// the next line, so a space follows it.
			name:       "URL that ends with a backslash",
			input:      `00000@\ `,
			wantString: `00000 @ \ `,
		},
		{
			name:       "local path that ends with a backslash",
			input:      "./pkg\\ \nbar",
			wantString: "./pkg\\ \nbar",
		},

		// Marker literals.
		{
			// "\n" in a literal would split the line.
			name:       "newline in a literal",
			input:      `foo; os_name == "a\nb"`,
			wantString: `foo; os_name == "a\nb"`,
		},
		{
			name:       "line separator in a literal",
			input:      `foo; os_name == "a\u2028b"`,
			wantString: `foo; os_name == "a\u2028b"`,
		},
		{
			name:       "next line U+0085 in a literal",
			input:      `foo; os_name == "a\x85b"`,
			wantString: `foo; os_name == "a\x85b"`,
		},
		{
			name:       "vertical tab and file separator in a literal",
			input:      `foo; os_name == "\v\x1c"`,
			wantString: `foo; os_name == "\v\x1c"`,
		},
		{
			name:       "space then hash in a literal",
			input:      `foo; os_name == "\x20#"`,
			wantString: `foo; os_name == " \x23"`,
		},
		{
			name:       "tab then hash in a literal",
			input:      `foo; os_name == "a\t#b"`,
			wantString: "foo; os_name == \"a\t\\x23b\"",
		},
		{
			name:       "no-break space then hash in a literal",
			input:      "foo; os_name == \"a\u00a0\\x23\"",
			wantString: "foo; os_name == \"a\u00a0\\x23\"",
		},
		{
			name:       "space then dash in a literal",
			input:      `foo; os_name == "a\x20-b"`,
			wantString: `foo; os_name == "a \x2db"`,
		},
		{
			name:       "tab then dash in a literal",
			input:      `foo; os_name == "a\t-b"`,
			wantString: "foo; os_name == \"a\t\\x2db\"",
		},
		{
			name:       "hash after a quote is unchanged",
			input:      `foo; platform_version == "#1 SMP"`,
			wantString: `foo; platform_version == "#1 SMP"`,
		},
		{
			name:       "two spaces in a literal are kept",
			input:      `foo; os_name == "a  b"`,
			wantString: `foo; os_name == "a  b"`,
		},
		{
			name:       "tab in a literal is kept",
			input:      "foo; os_name == \"a\tb\"",
			wantString: "foo; os_name == \"a\tb\"",
		},

		// Option and hash values.
		{
			name:       "per-requirement value with a space then a hash",
			input:      `foo --config-settings=k=a\ \#b`,
			wantString: `foo --config-settings="k=a "\#"b"`,
		},
		{
			name:       "option value with a space then a hash",
			input:      `--index-url=a\ \#b`,
			wantString: `--index-url="a "\#"b"`,
		},
		{
			name:       "option value that starts with a hash",
			input:      `--index-url=\#a`,
			wantString: `--index-url="#a"`,
		},
		{
			name:       "option value with a single quote",
			input:      `--index-url=it\'s`,
			wantString: `--index-url="it's"`,
		},
		{
			name:       "option value with a backslash",
			input:      `--index-url=a\\b`,
			wantString: `--index-url="a\\b"`,
		},
		{
			// Found by fuzzing. A line loses Unicode whitespace at its end, so a
			// name or value that ends with a no-break space is quoted.
			name:       "option name that ends with a no-break space",
			input:      "-\u00a0=",
			wantString: "-\"\u00a0\"",
		},
		{
			name:       "option value that ends with a no-break space",
			input:      "--index-url='a\u00a0'",
			wantString: "--index-url=\"a\u00a0\"",
		},
		{
			name:       "include path that ends with a no-break space",
			input:      "-r 'a.txt\u00a0'",
			wantString: "-r \"a.txt\u00a0\"",
		},
		{
			name:       "option value with a space is unchanged",
			input:      `--index-url=a\ b`,
			wantString: `--index-url="a b"`,
		},
		{
			name:       "quoted option value keeps two spaces",
			input:      `foo --config-settings="k=a  b"`,
			wantString: `foo --config-settings="k=a  b"`,
		},

		// Option names. A line is an option line only if it starts with "-",
		// so only the part after the "-" is quoted.
		{
			// Found by fuzzing.
			name:       "option name with a space",
			input:      `-\ 0`,
			wantString: `-" 0"`,
		},
		{
			// Found by fuzzing. A line loses its trailing whitespace, so `-\ `
			// would lose the space.
			name:       "option name that ends with a space",
			input:      `-' '''''`,
			wantString: `-" "`,
		},
		{
			name:       "option name with a hash is unchanged",
			input:      `-a\#b`,
			wantString: `-a#b`,
		},
		{
			name:       "option name with a space then a hash",
			input:      `-a\ \#b`,
			wantString: `-"a "\#"b"`,
		},
		{
			name:       "per-line option name with a space",
			input:      `foo -\ x`,
			wantString: `foo -" x"`,
		},

		// Include paths and editable targets.
		{
			name:       "include path with a space",
			input:      `-r a\ b.txt`,
			wantString: `-r "a b.txt"`,
		},
		{
			name:       "include path with a space then a hash",
			input:      `-r a\ \#b.txt`,
			wantString: `-r "a "\#"b.txt"`,
		},
		{
			name:       "include path that starts with a hash",
			input:      `-r \#a.txt`,
			wantString: `-r "#a.txt"`,
		},
		{
			name:       "constraint path with a single quote",
			input:      `-c it\'s.txt`,
			wantString: `-c "it's.txt"`,
		},
		{
			name:       "editable path with a space",
			input:      `-e ./a\ b`,
			wantString: `-e "./a b"`,
		},
		{
			name:       "editable path with a space then a hash",
			input:      `-e ./a\ \#b`,
			wantString: `-e "./a "\#"b"`,
		},
		{
			name:       "plain path is unchanged",
			input:      "./pkg",
			wantString: "./pkg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, text, again.String(), "String() is stable")
			assert.Equal(t, entryValues(f), entryValues(again), "same values after a round trip")
		})
	}
}

// With WithEnv, Parse can give three kinds of value that a requirements file
// cannot write (see File.String): a value with a line break, a target that
// starts with "-" or has a comment start, and a URL that has a comment start.
// This test records that limit:
// String() writes the value unchanged, so the output is no longer the same
// file. If String() ever writes such a value in a form that reads back, change
// this test.
func TestString_UnwritableValueFromEnvironment(t *testing.T) {
	env := WithEnv(func(name string) (string, bool) {
		v, ok := map[string]string{
			"HASH": "#", "US": "\x1f", "NBSP": "\u00a0", "NL": "a\nb", "LS": "a\u2028b",
		}[name]
		return v, ok
	})

	tests := []struct {
		name  string
		input string
		// wantString is what String() writes.
		wantString string
	}{
		{name: "quoted include path", input: `-r "${NL}"`, wantString: "-r \"a\nb\""},
		{name: "include path", input: "-r ${LS}", wantString: "-r \"a\u2028b\""},
		{name: "option value", input: "--index-url ${LS}", wantString: "--index-url=\"a\u2028b\""},
		{name: "editable target", input: "-e ./${LS}", wantString: "-e \"./a\u2028b\""},
		{name: "URL of a requirement", input: "foo @ https://h/${LS}", wantString: "foo @ https://h/a\u2028b"},

		// A target is written as it was read, with no quotes or escapes.
		{
			// "#/" reads back as a comment, so the entry is lost.
			name:       "target that starts with a hash",
			input:      "${HASH}/",
			wantString: "#/",
		},
		{
			// Parse removes the leading U+001F, which is whitespace in pip,
			// so the target is "-/". It reads back as an option.
			name:       "target that starts with a dash",
			input:      "${US}-/",
			wantString: "-/",
		},
		{
			// U+001F is whitespace for pip's comments but not for
			// strings.Fields, so this is one target. "\x1f#b" reads back as a
			// comment, so the target becomes "./a".
			name:       "target with a hash after whitespace",
			input:      "./a${US}#b",
			wantString: "./a\x1f#b",
		},

		// A URL is written as it was read, with no quotes or escapes.
		{
			// Parse finds comments before it expands ${NBSP}, so the first
			// URL keeps "#b". U+00A0 is whitespace in pip, so " #b"
			// reads back as a comment, and the URL becomes "https://h/a".
			name:       "URL with a hash after whitespace",
			input:      "foo @ https://h/a${NBSP}#b",
			wantString: "foo @ https://h/a #b",
		},
		{
			name:       "URL with a hash after U+001F",
			input:      "foo @ https://h/a${US}#b",
			wantString: "foo @ https://h/a\x1f#b",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input, env)
			require.NoError(t, err)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			if err == nil {
				assert.NotEqual(t, entryValues(f), entryValues(again), "the output reads back as a different file")
			}
		})
	}
}

// requirement.Parse accepts a URL with "-" after whitespace other than a space
// or a tab, but Parse never gives one: it finds the options at that "-" before
// it reads the requirement. So String() cannot write such a URL, and the rest
// of the URL reads back as an option (see File.String). If String() ever
// writes such a URL in a form that reads back, change this test.
func TestString_URLWithDashAfterWhitespace(t *testing.T) {
	req, err := requirement.Parse("foo @ https://h/a -b")
	require.NoError(t, err)
	require.Equal(t, "https://h/a -b", req.URL)

	f := &File{Entries: []Entry{&RequirementEntry{Requirement: req}}}
	text := f.String()
	assert.Equal(t, "foo @ https://h/a -b", text)

	again, err := Parse(text)
	require.NoError(t, err)
	require.Len(t, again.Entries, 1)
	got, ok := again.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want a *RequirementEntry, got %T", again.Entries[0])
	assert.Equal(t, "https://h/a", got.Requirement.URL)
	assert.Equal(t, []OptionEntry{{Name: "-b", Source: Source{Line: 1}}}, got.Options)
}

// Parse reads a line as a local path when its first token contains "/", or when
// the text before the marker ends with an archive extension after non-empty
// extras are removed, as pip does. An arbitrary-equality version or a local
// version can do either, and so can a name. String() writes these
// requirements in a form that reads back as a requirement (see
// requirementText).
func TestString_RequirementThatLooksLikePath(t *testing.T) {
	hash := "sha256:" + strings.Repeat("a", 64)

	tests := []struct {
		name       string
		input      string
		wantString string
	}{
		{
			// Found by fuzzing.
			name:       "version that is only a slash",
			input:      "0 ===/",
			wantString: "0 ===/",
		},
		{
			name:       "version with a slash",
			input:      "0 ===a/b",
			wantString: "0 ===a/b",
		},
		{
			name:       "space after the operator",
			input:      "0 === a/b",
			wantString: "0 ===a/b",
		},
		{
			// "foo ===x.whl" reads as a wheel file, as in pip.
			name:       "version that ends with a wheel extension",
			input:      "foo (===x.whl )",
			wantString: "foo (===x.whl )",
		},
		{
			name:       "version that ends with a tar.gz extension",
			input:      "foo (===x.tar.gz )",
			wantString: "foo (===x.tar.gz )",
		},
		{
			name:       "local version that ends with a zip extension",
			input:      "foo (==1.0+a.zip)",
			wantString: "foo (==1.0+a.zip )",
		},
		{
			name:       "extras",
			input:      "foo[bar,baz] ===a/b",
			wantString: "foo[bar,baz] ===a/b",
		},
		{
			// "0===a/b;" would read as a path, and a path cannot have a marker.
			name:       "marker",
			input:      `0 ===a/b ; os_name == "x"`,
			wantString: `0 ===a/b; os_name == "x"`,
		},
		{
			name:       "hash option",
			input:      "0 ===a/b --hash=" + hash,
			wantString: "0 ===a/b --hash=" + hash,
		},

		// A version that does not look like a path gets no space.
		{
			name:       "arbitrary equality with no slash",
			input:      "0 ===a",
			wantString: "0===a",
		},
		{
			name:       "slash only in the marker",
			input:      `foo ===1.0; os_name == "a/b"`,
			wantString: `foo===1.0; os_name == "a/b"`,
		},
		{
			name:       "named URL that looks like an archive",
			input:      "foo.whl @ https://example.com/foo.whl",
			wantString: "foo.whl @ https://example.com/foo.whl",
		},

		// A name with an archive extension and no version gets empty extras,
		// or a space before its extras. pip 21.2.4 reads "foo.whl" and
		// "foo.whl[x]" as wheel files, and "foo.whl[]" and "foo.whl [x]" as
		// the project foo.whl.
		{
			name:       "name with a wheel extension",
			input:      "foo.whl[]",
			wantString: "foo.whl[]",
		},
		{
			name:       "name with a tar.gz extension, in upper case",
			input:      "FOO.TAR.GZ[]",
			wantString: "FOO.TAR.GZ[]",
		},
		{
			// "foo.tar.gz;" would read as a path, and a path cannot have a
			// marker.
			name:       "name with an archive extension, and a marker",
			input:      `foo.tar.gz[] ; python_version > "3"`,
			wantString: `foo.tar.gz[]; python_version > "3"`,
		},
		{
			name:       "name with an archive extension, and a hash option",
			input:      "foo.zip[] --hash=" + hash,
			wantString: "foo.zip[] --hash=" + hash,
		},
		{
			name:       "name with an archive extension, and extras",
			input:      "foo.whl [x]",
			wantString: "foo.whl [x]",
		},
		{
			name:       "name with an archive extension, extras and a marker",
			input:      `foo.zip [x,y];os_name=="a"`,
			wantString: `foo.zip [x,y]; os_name == "a"`,
		},
		{
			name:       "name with an archive extension, and a version with a slash",
			input:      "foo.whl[] ===a/b",
			wantString: "foo.whl ===a/b",
		},
		{
			name:       "name with an archive extension, and a normal version",
			input:      "foo.whl[] >=1.0",
			wantString: "foo.whl>=1.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			require.Len(t, f.Requirements(), 1, "the input is a requirement")
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, text, again.String(), "String() is stable")
			assert.Equal(t, entryValues(f), entryValues(again), "same values after a round trip")
		})
	}
}

// The text that String() avoids writing does not read back as written. This
// is why String() escapes or quotes it.
func TestParse_UnescapedSpecialCharacters(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// want is the entries on success. Nil means an error.
		want []string
	}{
		{
			// " #" starts a comment, so the literal is cut and not closed.
			name:  "space then hash in a literal",
			input: `foo; os_name == "a #b"`,
		},
		{
			// " -" starts the options, inside the literal.
			name:  "space then dash in a literal",
			input: `foo; os_name == "a -b"`,
		},
		{
			// " #" starts a comment, so the URL is lost.
			name:  "URL that starts with a hash after a space",
			input: "0 @ #",
		},
		{
			// A line that ends with "\" continues on the next line.
			name:  "URL that ends with a backslash",
			input: "00000 @ \\\nbar",
			want:  []string{"requirement 00000 @ bar hashes "},
		},
		{
			// The unquoted space splits the path, and "b.txt" is ignored.
			name:  "include path with an unquoted space",
			input: "-r a b.txt",
			want:  []string{"include a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.want == nil {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, entryValues(f))
		})
	}
}

// A quoted value keeps each byte that is not valid UTF-8. Before, String()
// wrote U+FFFD in its place, so the value read back was different.
func TestString_QuotedValueKeepsInvalidUTF8(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantString string
	}{
		{
			name:       "option value",
			input:      "--index-url=\"a \xffb\"",
			wantString: "--index-url=\"a \xffb\"",
		},
		{
			name:       "include path",
			input:      "-r \"a \xff.txt\"",
			wantString: "-r \"a \xff.txt\"",
		},
		{
			name:       "per-requirement option",
			input:      "foo --config-settings=\"k=a \xff\"",
			wantString: "foo --config-settings=\"k=a \xff\"",
		},
		{
			name:       "editable target with a quote",
			input:      "-e \"./a\\\"\xc3\"",
			wantString: "-e \"./a\\\"\xc3\"",
		},
		{
			// A " #" starts a comment also inside quotes, so the input
			// escapes the "#" the same way String() does.
			name:       "hash after whitespace",
			input:      "--index-url=\"\xff \"\\#\"b\"",
			wantString: "--index-url=\"\xff \"\\#\"b\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, describeEntries(f), describeEntries(again), "same entries after a round trip")
		})
	}
}

func describeEntries(f *File) []string {
	var out []string
	for _, e := range f.Entries {
		out = append(out, describeEntry(e))
	}
	return out
}
