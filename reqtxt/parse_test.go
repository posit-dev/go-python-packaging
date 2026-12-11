// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"testing"

	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_Requirement(t *testing.T) {
	f, err := Parse("flask>=2.0")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "flask", re.Requirement.Name)
}

func TestParse_RequirementWithUnquotedWhitespaceInSpecifier(t *testing.T) {
	// Regression test: Parse used to shlex-tokenize the whole logical
	// line and require every token after tokens[0] to be a per-line
	// option, so unquoted whitespace inside a version specifier ("Django
	// >= 3.2, < 4.0") errored on ">=" looking like an unexpected token.
	f, err := Parse("Django >= 3.2, < 4.0")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "Django", re.Requirement.Name)
	assert.Equal(t, ">=3.2,<4.0", re.Requirement.Specifiers.String())
}

func TestParse_RequirementWithQuotedMarker(t *testing.T) {
	// Regression test: naively rejoining shlex tokens does not fix this
	// case, because shlex strips the marker's quotes, and the quotes are
	// semantically significant in a PEP 508 marker (python_version >=
	// "3.8" is a string comparison, not a bareword). Parse must pass the
	// requirement text through to requirement.Parse verbatim.
	f, err := Parse(`flask ; python_version >= "3.8"`)
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "flask", re.Requirement.Name)
	assert.False(t, re.Requirement.Marker.IsEmpty())
	assert.Contains(t, re.Requirement.Marker.String(), "python_version")
}

func TestParse_RequirementWithExtrasSpecifierAndHash(t *testing.T) {
	f, err := Parse("requests[security] >= 2.0 --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "requests", re.Requirement.Name)
	assert.Equal(t, []string{"security"}, re.Requirement.Extras)
	assert.Equal(t, ">=2.0", re.Requirement.Specifiers.String())
	require.Len(t, re.Hashes, 1)
	assert.Equal(t, Hash{Algorithm: "sha256", Digest: "abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca"}, re.Hashes[0])
}

func TestParse_URLRequirementNotSplitOnHyphenInFilename(t *testing.T) {
	// Regression test: the requirement text must be classified/parsed
	// as a whole, not mis-split at the "-" inside the wheel filename
	// (breakArgsOptions only ever looks at whether a *token* starts with
	// "-", never at a "-" occurring mid-token).
	f, err := Parse("pkg @ https://h/x-1.0.whl")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "pkg", re.Requirement.Name)
	assert.Equal(t, "https://h/x-1.0.whl", re.Requirement.URL)
}

func TestParse_ArityZeroKnownOptionRejectsValue(t *testing.T) {
	_, err := Parse("--no-index=x")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
}

func TestParse_Include(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    IncludeEntry
	}{
		{name: "-r space form", content: "-r base.txt", want: IncludeEntry{Path: "base.txt", Source: Source{Line: 1}}},
		{name: "-c space form is a constraint", content: "-c c.txt", want: IncludeEntry{Path: "c.txt", Constraint: true, Source: Source{Line: 1}}},
		{name: "--requirement= form", content: "--requirement=x.txt", want: IncludeEntry{Path: "x.txt", Source: Source{Line: 1}}},
		{name: "--constraint= form is a constraint", content: "--constraint=x.txt", want: IncludeEntry{Path: "x.txt", Constraint: true, Source: Source{Line: 1}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, err := Parse(c.content)
			require.NoError(t, err)
			require.Len(t, f.Entries, 1)

			ie, ok := f.Entries[0].(*IncludeEntry)
			require.True(t, ok, "want *IncludeEntry, got %T", f.Entries[0])
			assert.Equal(t, c.want, *ie)
		})
	}
}

func TestParse_Editable(t *testing.T) {
	f, err := Parse("-e ./pkg")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	ue, ok := f.Entries[0].(*UnnamedEntry)
	require.True(t, ok, "want *UnnamedEntry, got %T", f.Entries[0])
	assert.True(t, ue.Editable)
	assert.Equal(t, KindLocalPath, ue.Kind)
	assert.Equal(t, "./pkg", ue.Raw)
	assert.Empty(t, ue.EggName)

	f, err = Parse("-e git+https://h/p#egg=n")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	ue, ok = f.Entries[0].(*UnnamedEntry)
	require.True(t, ok, "want *UnnamedEntry, got %T", f.Entries[0])
	assert.True(t, ue.Editable)
	assert.Equal(t, KindVCS, ue.Kind)
	assert.Equal(t, "n", ue.EggName)
}

func TestParse_FileOptions(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []OptionEntry
	}{
		{
			name:    "--index-url space form",
			content: "--index-url https://i/simple",
			want:    []OptionEntry{{Name: "--index-url", Value: "https://i/simple", Source: Source{Line: 1}}},
		},
		{
			name:    "-i short form normalizes to --index-url",
			content: "-i https://i/simple",
			want:    []OptionEntry{{Name: "--index-url", Value: "https://i/simple", Source: Source{Line: 1}}},
		},
		{
			name:    "--index-url= form",
			content: "--index-url=https://i",
			want:    []OptionEntry{{Name: "--index-url", Value: "https://i", Source: Source{Line: 1}}},
		},
		{
			name:    "--no-index is boolean",
			content: "--no-index",
			want:    []OptionEntry{{Name: "--no-index", Value: "", Source: Source{Line: 1}}},
		},
		{
			name:    "--find-links repeated across lines",
			content: "--find-links a\n--find-links b",
			want:    []OptionEntry{{Name: "--find-links", Value: "a", Source: Source{Line: 1}}, {Name: "--find-links", Value: "b", Source: Source{Line: 2}}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, err := Parse(c.content)
			require.NoError(t, err)
			require.Len(t, f.Entries, len(c.want))

			for i, e := range f.Entries {
				oe, ok := e.(*OptionEntry)
				require.True(t, ok, "entry %d: want *OptionEntry, got %T", i, e)
				assert.Equal(t, c.want[i], *oe)
			}
		})
	}
}

// An option that is not in knownOptions gives an OptionEntry with the name as
// written. pip fails on an unknown option, but this package keeps it, so that a
// caller can see it. Only "--name=value" gives a value: a bare unknown option
// does not take the next token.
func TestParse_UnknownFlag(t *testing.T) {
	line1 := Source{Line: 1}
	opt := func(name, value string) *OptionEntry {
		return &OptionEntry{Name: name, Value: value, Source: line1}
	}

	tests := []struct {
		name  string
		input string
		want  []Entry
	}{
		// The value.
		{name: "value after equals", input: "--frobnicate=1", want: []Entry{opt("--frobnicate", "1")}},
		{name: "no value", input: "--frob", want: []Entry{opt("--frob", "")}},
		{name: "empty value after equals", input: "--frob=", want: []Entry{opt("--frob", "")}},
		{
			// Only the first "=" splits the name from the value.
			name:  "value with an equals sign",
			input: "--frob=a=b",
			want:  []Entry{opt("--frob", "a=b")},
		},
		{name: "quoted value with a space", input: "--frob='a b'", want: []Entry{opt("--frob", "a b")}},
		{name: "quoted value with a hash", input: `--frob="a#b"`, want: []Entry{opt("--frob", "a#b")}},
		{
			// Parse expands variables only with WithEnv.
			name:  "value with a variable",
			input: "--frob=${HOME}",
			want:  []Entry{opt("--frob", "${HOME}")},
		},

		// The tokens after the option.
		{
			// pip ignores a token after the options on an option line, so
			// "foo" gives no entry.
			name:  "requirement after the option",
			input: "--frob foo",
			want:  []Entry{opt("--frob", "")},
		},
		{
			// The quoted token is not the value of the option.
			name:  "quoted token after the option",
			input: "--frob 'a b'",
			want:  []Entry{opt("--frob", "")},
		},
		{name: "known option after the option", input: "--frob --pre", want: []Entry{opt("--frob", ""), opt("--pre", "")}},
		{
			name:  "token, then a known option",
			input: "--frob foo --pre",
			want:  []Entry{opt("--frob", ""), opt("--pre", "")},
		},
		{name: "value, then a known option", input: "--frob=1 --pre", want: []Entry{opt("--frob", "1"), opt("--pre", "")}},
		{name: "same option two times", input: "--frob=1 --frob=2", want: []Entry{opt("--frob", "1"), opt("--frob", "2")}},
		{
			// pip ignores the other options of a line with -r (see
			// TestParse_OptionLineKind).
			name:  "include after the option",
			input: "--frob -r other.txt",
			want:  []Entry{&IncludeEntry{Path: "other.txt", Source: line1}},
		},
		{
			// The editable requirement takes the rest of the line as its own
			// options. pip ignores the other options of a line with -e (see
			// TestParse_OptionLineKind).
			name:  "editable requirement after the option",
			input: "--frob -e ./pkg --pre",
			want: []Entry{
				&UnnamedEntry{
					Raw:      "./pkg",
					Kind:     KindLocalPath,
					Editable: true,
					Options:  []OptionEntry{{Name: "--pre", Source: line1}},
					Source:   line1,
				},
			},
		},

		// The name is kept as written.
		{name: "short option", input: "-x", want: []Entry{opt("-x", "")}},
		{
			// Only -r, -c, -e, -i and -f take the rest of the token as a value.
			name:  "short option with text after it",
			input: "-xfoo",
			want:  []Entry{opt("-xfoo", "")},
		},
		{name: "short option with equals", input: "-x=1", want: []Entry{opt("-x", "1")}},
		// optparse reads a lone "-" as an argument, not an option, so pip
		// ignores it.
		{name: "one dash", input: "-", want: nil},
		{name: "one dash then a word", input: "- foo", want: nil},
		{name: "three dashes", input: "---frob", want: []Entry{opt("---frob", "")}},
		{name: "upper case is kept", input: "--Frob", want: []Entry{opt("--Frob", "")}},

		// The file text around the option.
		{name: "comment after the option", input: "--frob=1 # comment", want: []Entry{opt("--frob", "1")}},
		{
			name:  "option on line 2",
			input: "--pre\n--frob=1",
			want:  []Entry{opt("--pre", ""), &OptionEntry{Name: "--frob", Value: "1", Source: Source{Line: 2}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, f.Entries)

			// The line numbers can change, so compare entryValues.
			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, entryValues(f), entryValues(again), "same values after a round trip")
		})
	}
}

func TestParse_Hashes(t *testing.T) {
	f, err := Parse("requests==2.0 --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca --hash sha256:defdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefd")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	require.Len(t, re.Hashes, 2)
	assert.Equal(t, Hash{Algorithm: "sha256", Digest: "abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca"}, re.Hashes[0])
	assert.Equal(t, Hash{Algorithm: "sha256", Digest: "defdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefdefd"}, re.Hashes[1])

	_, err = Parse("foo --hash=bad")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidRequirementsFile)

	// A standalone --hash is NOT an error: pip logs "line %s has --hash but no
	// requirement, and will be ignored" and carries on, so a file containing one
	// installs fine. It surfaces as a file-level option instead; see
	// TestStandaloneHash_IsNotAnError.
	f, err = Parse("--hash=sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")
	require.NoError(t, err)
	assert.Empty(t, f.Requirements())
}

func TestParse_ConfigSettings(t *testing.T) {
	f, err := Parse("foo==1.0 --config-settings=x=y")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	require.Len(t, re.Options, 1)
	assert.Equal(t, OptionEntry{Name: "--config-settings", Value: "x=y", Source: Source{Line: 1}}, re.Options[0])
}

func TestParse_BareArchiveIsUnnamed(t *testing.T) {
	f, err := Parse("foo-1.0.tar.gz")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	ue, ok := f.Entries[0].(*UnnamedEntry)
	require.True(t, ok, "want *UnnamedEntry, got %T", f.Entries[0])
	assert.Equal(t, KindLocalPath, ue.Kind)
	assert.Equal(t, "foo-1.0.tar.gz", ue.Raw)
}

func TestParse_DirectReferenceRejectsMarker(t *testing.T) {
	// Regression test: UnnamedEntry has no Marker field, so a "; marker"
	// clause (or any other trailing content) trailing a bare VCS/URL/
	// archive/path target must be rejected rather than silently glued
	// into Raw/EggName.
	_, err := Parse(`./local/pkg ; python_version >= "3.8"`)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile))

	// A clean, single-token direct-reference target is still fine.
	f, err := Parse("./local/pkg")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	ue, ok := f.Entries[0].(*UnnamedEntry)
	require.True(t, ok, "want *UnnamedEntry, got %T", f.Entries[0])
	assert.Equal(t, KindLocalPath, ue.Kind)
	assert.Equal(t, "./local/pkg", ue.Raw)
}

func TestParse_QuotedDashInMarkerIsNotAnOptionsTail(t *testing.T) {
	// Regression test: breakArgsOptions splits the options tail at the
	// first *token* that starts with "-". The quoted marker value
	// "-bar" is one shlex-atom, `"-bar"`, whose first character is a
	// quote, not a dash, so it must stay part of the requirement args
	// and not be mistaken for the start of a per-line options tail.
	f, err := Parse(`foo ; extra == "-bar"`)
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "foo", re.Requirement.Name)
	assert.False(t, re.Requirement.Marker.IsEmpty())
}

func TestParse_Env(t *testing.T) {
	lookup := func(name string) (string, bool) {
		if name == "TOKEN" {
			return "t", true
		}
		return "", false
	}

	f, err := Parse("--index-url https://${TOKEN}@h/s", WithEnv(lookup))
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)
	oe, ok := f.Entries[0].(*OptionEntry)
	require.True(t, ok, "want *OptionEntry, got %T", f.Entries[0])
	assert.Equal(t, "https://t@h/s", oe.Value)

	f, err = Parse("--index-url https://${TOKEN}@h/s")
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)
	oe, ok = f.Entries[0].(*OptionEntry)
	require.True(t, ok, "want *OptionEntry, got %T", f.Entries[0])
	assert.Equal(t, "https://${TOKEN}@h/s", oe.Value)
}

// A line is trimmed before "${NAME}" expansion, so a value can add whitespace
// at the start or end of a requirement line. pip strips the requirement text
// (name.strip() in parse_req_from_line), so the whitespace is not part of the
// entry. Checked with pip 21.2.4. Found by FuzzParseWithEnv.
func TestParse_EnvValueWhitespace(t *testing.T) {
	tests := []struct {
		name  string
		value string // the value of A, in the line "${A}"
		want  []string
	}{
		{
			name:  "space after a directory",
			value: ". ",
			want:  []string{"unnamed ."},
		},
		{
			name:  "space before a path",
			value: " ./pkg",
			want:  []string{"unnamed ./pkg"},
		},
		{
			name:  "tab after a path",
			value: "./pkg\t",
			want:  []string{"unnamed ./pkg"},
		},
		{
			// U+001F is Python whitespace (see isPythonSpace).
			name:  "unit separator after a path",
			value: "./pkg\x1f",
			want:  []string{"unnamed ./pkg"},
		},
		{
			name:  "space after a requirement",
			value: "foo==1.0 ",
			want:  []string{"requirement foo==1.0 hashes "},
		},
		{
			name:  "space before a requirement",
			value: " foo",
			want:  []string{"requirement foo hashes "},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := func(name string) (string, bool) {
				if name == "A" {
					return tt.value, true
				}
				return "", false
			}
			f, err := Parse("${A}", WithEnv(lookup))
			require.NoError(t, err)
			assert.Equal(t, tt.want, entryValues(f))

			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again: %q", f.String())
			assert.Equal(t, tt.want, entryValues(again), "same entries after a round trip")
		})
	}
}

func TestParse_ErrorLineNumber(t *testing.T) {
	// Line 1 is a comment, line 2 is blank, so the bad requirement is the
	// logical line whose *physical* line number is 3.
	content := "# comment\n\nfoo[bad\n"
	_, err := Parse(content)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
	assert.ErrorIs(t, err, requirement.ErrInvalidRequirement)
	assert.Contains(t, err.Error(), "line 3")
}

func TestParse_ErrorIsErrorsIsCompatible(t *testing.T) {
	_, err := Parse("foo[bad")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile))
	assert.True(t, errors.Is(err, requirement.ErrInvalidRequirement))
}
