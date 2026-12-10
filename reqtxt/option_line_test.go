// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On an option line, pip ignores each token that does not start with "-",
// and still reads the options after it. Checked with pip 21.2.4.
func TestParse_TokensAfterOptions(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			// Found by fuzzing. "0 /" was a separate entry that File.String()
			// could not write back. A lone "-" is not an option, so pip
			// ignores it too.
			name:  "dash then a quoted token",
			input: `- 0' '/`,
			want:  []string{},
		},
		{
			name:  "lone dash between options",
			input: "--pre - --no-index",
			want:  []string{"option --pre=", "option --no-index="},
		},
		{
			name:  "known option then a requirement",
			input: "--pre foo",
			want:  []string{"option --pre="},
		},
		{
			name:  "known option then two tokens",
			input: "--pre foo bar",
			want:  []string{"option --pre="},
		},
		{
			name:  "known option then a quoted token",
			input: "--pre 'foo bar'",
			want:  []string{"option --pre="},
		},
		{
			// Before, these were errors, because the token was parsed as a
			// requirement. pip ignores them.
			name:  "known option then a token that is not a requirement",
			input: "--pre !!!",
			want:  []string{"option --pre="},
		},
		{
			name:  "known option then an unclosed extras list",
			input: "--pre foo[",
			want:  []string{"option --pre="},
		},
		{
			name:  "known option then an operator only",
			input: "--pre ===",
			want:  []string{"option --pre="},
		},
		{
			name:  "unknown option then a requirement",
			input: "--frob foo",
			want:  []string{"option --frob="},
		},
		{
			name:  "option with a value then a requirement",
			input: "--index-url=https://example.com foo",
			want:  []string{"option --index-url=https://example.com"},
		},
		{
			name:  "include then a requirement",
			input: "-r other.txt foo",
			want:  []string{"include other.txt"},
		},
		{
			name:  "an option after an ignored token is still read",
			input: "--pre foo --index-url=https://example.com",
			want:  []string{"option --pre=", "option --index-url=https://example.com"},
		},
		{
			// pip ignores the other options of a line with -r (see
			// TestParse_OptionLineKind).
			name:  "an option before an include is ignored",
			input: "--pre -r other.txt",
			want:  []string{"include other.txt"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, entryValues(f))

			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, tt.want, entryValues(again), "same entries after a round trip")
		})
	}
}

// After "-e <target>", every token must be a per-requirement option. Unlike
// pip, which ignores such a token, this package returns an error.
// describeEntry returns a short text for e that shows its type, and for an
// include or an editable requirement, the option.
func describeEntry(e Entry) string {
	switch v := e.(type) {
	case *IncludeEntry:
		if v.Constraint {
			return "-c " + v.Path
		}
		return "-r " + v.Path
	case *UnnamedEntry:
		if v.Editable {
			// renderEntry also writes the hashes and the options.
			return renderEntry(v)
		}
		return "unnamed " + v.Raw
	case *OptionEntry:
		return "option " + v.Name + "=" + v.Value
	case *RequirementEntry:
		// renderEntry also writes the hashes and the options.
		return "requirement " + renderEntry(v)
	}
	return ""
}

// pip reads all of the options of a line first, so an invalid option is an
// error anywhere on the line. Then a line with -e is only that editable
// requirement. Otherwise a line with -r only includes its first -r file, and
// otherwise a line with -c only includes its first -c file. pip ignores the
// other options of such a line. Checked with pip 21.2.4. pip main has the same
// rules.
func TestParse_OptionLineKind(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// want is the describeEntry text of each entry, before and after the
		// round trip through String().
		want []string
		// wantErr is a part of the error text. A row with wantErr expects an
		// error.
		wantErr string
	}{
		// A line with -r.
		{
			name:  "option before the include is ignored",
			input: "--pre -r a.txt",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "option after the include is ignored",
			input: "-r a.txt --pre",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "index URL after the include is ignored",
			input: "-r a.txt -i https://example.com/simple",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "hash after the include is ignored",
			input: "-r a.txt --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "only the first of two requirements includes",
			input: "-r a.txt -r b.txt",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "an empty second requirements include is not an error",
			input: "-r a.txt -r ''",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "requirements include after a constraints include wins",
			input: "-c a.txt -r b.txt",
			want:  []string{"-r b.txt"},
		},
		{
			name:  "requirements include before a constraints include wins",
			input: "-r a.txt -c b.txt",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "an empty constraints include is not an error when -r wins",
			input: "-c '' -r a.txt",
			want:  []string{"-r a.txt"},
		},

		// A line with -c and no -r.
		{
			name:  "only the first of two constraints includes",
			input: "-c a.txt -c b.txt",
			want:  []string{"-c a.txt"},
		},
		{
			name:  "option before the constraints include is ignored",
			input: "--pre -c a.txt",
			want:  []string{"-c a.txt"},
		},

		// A line with -e.
		{
			name:  "editable requirement wins over an include",
			input: "-r a.txt -e ./pkg",
			want:  []string{"-e ./pkg"},
		},
		{
			name:  "option before the editable requirement is ignored",
			input: "--pre -e ./pkg",
			want:  []string{"-e ./pkg"},
		},

		// A line with no -r, -c or -e keeps all of its options.
		{
			name:  "two options",
			input: "--pre --index-url=https://example.com/simple",
			want:  []string{"option --pre=", "option --index-url=https://example.com/simple"},
		},

		// An invalid option is an error, also when pip ignores the option.
		{
			name:    "empty path in the include that pip uses",
			input:   "-r '' -r a.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "option with no value after the include",
			input:   "-r a.txt --index-url",
			wantErr: "line 1: --index-url requires a value",
		},
		{
			name:    "boolean option with a value after the include",
			input:   "-r a.txt --no-index=x",
			wantErr: "line 1: --no-index does not take a value",
		},
		{
			name:    "ambiguous option after the include",
			input:   "-r a.txt --p",
			wantErr: "line 1: ambiguous option --p",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			got := make([]string, len(f.Entries))
			for i, e := range f.Entries {
				got[i] = describeEntry(e)
			}
			assert.Equal(t, tt.want, got)

			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again")
			gotAgain := make([]string, len(again.Entries))
			for i, e := range again.Entries {
				gotAgain[i] = describeEntry(e)
			}
			assert.Equal(t, tt.want, gotAgain, "same entries after a round trip")
		})
	}
}

// optparse reads a token that is only "--" as the end of the options, so pip
// ignores the rest of the line. This applies on an option line and on a
// requirement line. An option that takes a value still takes "--" as its
// value. "--=x" is an error, because optparse reads "--" as a prefix of every
// long option. Checked with pip 21.2.4.
func TestParse_EndOfOptions(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// want is the describeEntry text of each entry, before and after the
		// round trip through String().
		want []string
		// wantErr is a part of the error text. A row with wantErr expects an
		// error.
		wantErr string
	}{
		// Option lines.
		{
			name:  "two dashes only",
			input: "--",
			want:  []string{},
		},
		{
			name:  "token after two dashes",
			input: "-- foo",
			want:  []string{},
		},
		{
			name:  "option before two dashes",
			input: "--pre --",
			want:  []string{"option --pre="},
		},
		{
			name:  "option after two dashes is ignored",
			input: "--pre -- --index-url x",
			want:  []string{"option --pre="},
		},
		{
			name:  "only an option after two dashes",
			input: "-- --pre",
			want:  []string{},
		},
		{
			name:  "include after two dashes is ignored",
			input: "-r a.txt -- -r b.txt",
			want:  []string{"-r a.txt"},
		},
		{
			name:  "only an include after two dashes",
			input: "-- -r a.txt",
			want:  []string{},
		},
		{
			name:  "option before two dashes and an include after them",
			input: "--pre -- -r a.txt",
			want:  []string{"option --pre="},
		},
		{
			name:  "only an editable requirement after two dashes",
			input: "-- -e ./pkg",
			want:  []string{},
		},

		// Requirement and editable lines.
		{
			name:  "editable requirement before two dashes",
			input: "-e ./pkg --",
			want:  []string{"-e ./pkg"},
		},
		{
			name:  "requirement before two dashes",
			input: "foo --",
			want:  []string{"requirement foo"},
		},
		{
			name:  "hash after two dashes is ignored",
			input: "foo -- --hash=sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			want:  []string{"requirement foo"},
		},
		{
			name:  "hash before two dashes is kept",
			input: "foo --hash=sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee -- --hash=sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
			want:  []string{"requirement foo --hash=sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"},
		},
		{
			// A token that does not start with "-" is an error after a
			// requirement, but not after "--".
			name:  "token after two dashes on a requirement line",
			input: "foo -- bar",
			want:  []string{"requirement foo"},
		},

		// Two dashes as the value of an option.
		{
			name:  "two dashes as an index URL",
			input: "--index-url --",
			want:  []string{"option --index-url=--"},
		},
		{
			name:  "two dashes as an include path",
			input: "-r --",
			want:  []string{"-r --"},
		},

		// Two dashes with a value.
		{
			name:    "two dashes with a value on an option line",
			input:   "--=x",
			wantErr: "line 1: ambiguous option --",
		},
		{
			name:    "two dashes with a value after an option",
			input:   "--pre --=x",
			wantErr: "line 1: ambiguous option --",
		},
		{
			name:    "two dashes with a value on a requirement line",
			input:   "foo --=x",
			wantErr: "line 1: ambiguous option --",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			got := make([]string, len(f.Entries))
			for i, e := range f.Entries {
				got[i] = describeEntry(e)
			}
			assert.Equal(t, tt.want, got)

			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again: %q", f.String())
			gotAgain := make([]string, len(again.Entries))
			for i, e := range again.Entries {
				gotAgain[i] = describeEntry(e)
			}
			assert.Equal(t, tt.want, gotAgain, "same entries after a round trip")
		})
	}
}

// pip reads an option line with Python's optparse, which reads "-rother.txt"
// as "-r" with the value "other.txt". Checked with Python's optparse module.
func TestParse_ShortOptionWithAttachedValue(t *testing.T) {
	nbsp := string(rune(0x00a0))

	tests := []struct {
		name       string
		input      string
		want       []string
		wantString string
	}{
		{
			name:       "requirement option",
			input:      "-rother.txt",
			want:       []string{"-r other.txt"},
			wantString: "-r other.txt",
		},
		{
			name:       "constraint option",
			input:      "-cconstraints.txt",
			want:       []string{"-c constraints.txt"},
			wantString: "-c constraints.txt",
		},
		{
			name:       "editable option with the current directory",
			input:      "-e.",
			want:       []string{"-e ."},
			wantString: "-e .",
		},
		{
			name:       "editable option with a path",
			input:      "-e./pkg",
			want:       []string{"-e ./pkg"},
			wantString: "-e ./pkg",
		},
		{
			name:       "index URL option",
			input:      "-ihttps://example.com/simple",
			want:       []string{"option --index-url=https://example.com/simple"},
			wantString: "--index-url=https://example.com/simple",
		},
		{
			name:       "find links option",
			input:      "-fwheels",
			want:       []string{"option --find-links=wheels"},
			wantString: "--find-links=wheels",
		},
		{
			// optparse keeps a "=" that is not directly after the option.
			name:       "value with an equals sign",
			input:      "-rfoo=bar.txt",
			want:       []string{"-r foo=bar.txt"},
			wantString: "-r foo=bar.txt",
		},
		{
			name:       "value that starts with a dash",
			input:      "-r-dev.txt",
			want:       []string{"-r -dev.txt"},
			wantString: "-r -dev.txt",
		},
		{
			// A no-break space is not a token separator for shlex.
			name:       "value that starts with a no-break space",
			input:      "-r" + nbsp + "other.txt",
			want:       []string{"-r " + nbsp + "other.txt"},
			wantString: `-r "` + nbsp + `other.txt"`,
		},
		{
			// U+001F is not a line break. It is Python whitespace (see
			// isPythonSpace), so String() quotes the value, as for the
			// no-break space above.
			name:       "value that starts with a control character",
			input:      "-r\x1fother.txt",
			want:       []string{"-r \x1fother.txt"},
			wantString: "-r \"\x1fother.txt\"",
		},
		{
			// pip ignores the other options of a line with -r (see
			// TestParse_OptionLineKind).
			name:       "option before the short option",
			input:      "--pre -rother.txt",
			want:       []string{"-r other.txt"},
			wantString: "-r other.txt",
		},
		{
			name:       "option after the short option",
			input:      "-rother.txt --pre",
			want:       []string{"-r other.txt"},
			wantString: "-r other.txt",
		},

		// These do not change.
		{
			// Different from pip: optparse reads the path "=other.txt".
			name:       "short option, then equals",
			input:      "-r=other.txt",
			want:       []string{"-r other.txt"},
			wantString: "-r other.txt",
		},
		{
			name:       "long option, then equals",
			input:      "--requirement=other.txt",
			want:       []string{"-r other.txt"},
			wantString: "-r other.txt",
		},
		{
			// Only a short option takes the rest of the token.
			name:       "long option with no equals",
			input:      "--rother.txt",
			want:       []string{"option --rother.txt="},
			wantString: "--rother.txt",
		},
		{
			name:       "unknown short option",
			input:      "-xfoo",
			want:       []string{"option -xfoo="},
			wantString: "-xfoo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			var got []string
			for _, e := range f.Entries {
				got = append(got, describeEntry(e))
			}
			assert.Equal(t, tt.want, got)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			var gotAgain []string
			for _, e := range again.Entries {
				gotAgain = append(gotAgain, describeEntry(e))
			}
			assert.Equal(t, got, gotAgain, "same entries after a round trip")
		})
	}
}

// pip reads an option line with Python's optparse, which accepts a unique
// prefix of a long option, and fails on a prefix of two or more options.
// Checked with Python's optparse module and pip's option list.
func TestParse_AbbreviatedLongOption(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
		// wantString is File.String() on success.
		wantString string
		// wantErr is a substring of the error. Empty means no error.
		wantErr string
	}{
		// A unique prefix gives the full option.
		{
			name:       "index URL with equals",
			input:      "--ind=https://example.com/simple",
			want:       []string{"option --index-url=https://example.com/simple"},
			wantString: "--index-url=https://example.com/simple",
		},
		{
			name:       "index URL with a separate value",
			input:      "--index https://example.com/simple",
			want:       []string{"option --index-url=https://example.com/simple"},
			wantString: "--index-url=https://example.com/simple",
		},
		{
			name:       "extra index URL",
			input:      "--extra https://example.com/simple",
			want:       []string{"option --extra-index-url=https://example.com/simple"},
			wantString: "--extra-index-url=https://example.com/simple",
		},
		{
			name:       "requirement option",
			input:      "--requirem other.txt",
			want:       []string{"-r other.txt"},
			wantString: "-r other.txt",
		},
		{
			name:       "constraint option",
			input:      "--constr=c.txt",
			want:       []string{"-c c.txt"},
			wantString: "-c c.txt",
		},
		{
			name:       "editable option",
			input:      "--edit ./pkg",
			want:       []string{"-e ./pkg"},
			wantString: "-e ./pkg",
		},
		{
			name:       "find links option",
			input:      "--find wheels",
			want:       []string{"option --find-links=wheels"},
			wantString: "--find-links=wheels",
		},
		{
			name:       "boolean option",
			input:      "--pref",
			want:       []string{"option --prefer-binary="},
			wantString: "--prefer-binary",
		},
		{
			name:       "prefix on the second option of a line",
			input:      "--pre --ind https://example.com/simple",
			want:       []string{"option --pre=", "option --index-url=https://example.com/simple"},
			wantString: "--pre\n--index-url=https://example.com/simple",
		},
		{
			name:       "hash option of a requirement",
			input:      "foo --ha=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
			want:       []string{"requirement foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca"},
			wantString: "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
		},
		{
			name:       "config settings option of a requirement",
			input:      "foo --conf=x=y",
			want:       []string{"requirement foo --config-settings=x=y"},
			wantString: "foo --config-settings=x=y",
		},

		// Options that were not known before.
		{
			// pip has "--pypi-url" as a second long name of --index-url.
			name:       "PyPI URL option",
			input:      "--pypi-url https://example.com/simple",
			want:       []string{"option --index-url=https://example.com/simple"},
			wantString: "--index-url=https://example.com/simple",
		},
		{
			name:       "prefix of the PyPI URL option",
			input:      "--py https://example.com/simple",
			want:       []string{"option --index-url=https://example.com/simple"},
			wantString: "--index-url=https://example.com/simple",
		},
		{
			name:       "no require hashes option",
			input:      "--no-r",
			want:       []string{"option --no-require-hashes="},
			wantString: "--no-require-hashes",
		},

		// A full name is not a prefix, also when it starts another name.
		{
			// "--pre" is also the start of "--prefer-binary".
			name:       "full name that starts another name",
			input:      "--pre",
			want:       []string{"option --pre="},
			wantString: "--pre",
		},

		// A prefix of two or more options is an error, as in pip.
		{
			name:    "prefix of the requirement and require hashes options",
			input:   "--req=other.txt",
			wantErr: "line 1: ambiguous option --req: it matches --require-hashes, --requirement",
		},
		{
			name:    "prefix of three options",
			input:   "--no-",
			wantErr: "line 1: ambiguous option --no-: it matches --no-binary, --no-index, --no-require-hashes",
		},
		{
			name:    "ambiguous prefix on the second option of a line",
			input:   "--pre --p",
			wantErr: "line 1: ambiguous option --p: it matches --pre, --prefer-binary, --pypi-url",
		},
		{
			name:    "ambiguous prefix on a requirement line",
			input:   "foo --co=x",
			wantErr: "line 1: ambiguous option --co: it matches --config-settings, --constraint",
		},
		{
			name:    "ambiguous prefix on line 2",
			input:   "foo\n--e ./pkg",
			wantErr: "line 2: ambiguous option --e: it matches --editable, --extra-index-url",
		},

		// These stay unknown options.
		{
			// "--global-option" is not an option of pip now, so it has no
			// prefix. The full name still works.
			name:       "prefix of an option of older pip versions",
			input:      "foo --glob=x",
			want:       []string{"requirement foo --glob=x"},
			wantString: "foo --glob=x",
		},
		{
			name:       "name that is longer than an option",
			input:      "--hashes",
			want:       []string{"option --hashes="},
			wantString: "--hashes",
		},
		{
			// "--" alone ends the options (see TestParse_EndOfOptions). With
			// a value, optparse reads "--" as a prefix of every long option.
			name:    "two dashes with a value",
			input:   "--=x",
			wantErr: "line 1: ambiguous option --: it matches --all-releases, --config-settings,",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			var got []string
			for _, e := range f.Entries {
				got = append(got, describeEntry(e))
			}
			assert.Equal(t, tt.want, got)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			var gotAgain []string
			for _, e := range again.Entries {
				gotAgain = append(gotAgain, describeEntry(e))
			}
			assert.Equal(t, got, gotAgain, "same entries after a round trip")
		})
	}
}

// pip has "-C" as the short form of "--config-settings". Checked with
// Python's optparse module.
func TestParse_ShortConfigSettingsOption(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
		// wantString is File.String() on success.
		wantString string
		// wantErr is a substring of the error. Empty means no error.
		wantErr string
	}{
		{
			name:       "separate value",
			input:      "foo -C x=y",
			want:       []string{"requirement foo --config-settings=x=y"},
			wantString: "foo --config-settings=x=y",
		},
		{
			name:       "attached value",
			input:      "foo -Cx=y",
			want:       []string{"requirement foo --config-settings=x=y"},
			wantString: "foo --config-settings=x=y",
		},
		{
			// Different from pip: optparse reads the value "=x=y".
			name:       "equals, then the value",
			input:      "foo -C=x=y",
			want:       []string{"requirement foo --config-settings=x=y"},
			wantString: "foo --config-settings=x=y",
		},
		{
			name:       "two settings",
			input:      "foo -C a=1 -Cb=2",
			want:       []string{"requirement foo --config-settings=a=1 --config-settings=b=2"},
			wantString: "foo --config-settings=a=1 --config-settings=b=2",
		},
		{
			name:       "after a hash option",
			input:      "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca -C x=y",
			want:       []string{"requirement foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca --config-settings=x=y"},
			wantString: "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca --config-settings=x=y",
		},
		{
			name:       "editable requirement",
			input:      "-e ./pkg -C x=y",
			want:       []string{"-e ./pkg --config-settings=x=y"},
			wantString: "-e ./pkg --config-settings=x=y",
		},
		{
			name:    "no value",
			input:   "foo -C",
			wantErr: "line 1: --config-settings requires a value",
		},
		{
			// Short options are case sensitive. "-c" is the constraint
			// option, not "--config-settings". As in pip, it takes the next
			// token as its value. pip then ignores it on a requirement line,
			// and this package keeps it as a "--constraint" option.
			name:       "lower case c",
			input:      "foo -c x=y",
			want:       []string{"requirement foo --constraint=x=y"},
			wantString: "foo --constraint=x=y",
		},

		// An option line with no requirement. "-C" gives the same entry as
		// "--config-settings".
		{
			name:       "attached value with no requirement",
			input:      "-Cx=y",
			want:       []string{"option --config-settings=x=y"},
			wantString: "--config-settings=x=y",
		},
		{
			// As with "--config-settings x=y", the next token is not the
			// value. String() writes the empty value of an option that
			// takes a value as "".
			name:       "separate value with no requirement",
			input:      "-C x=y",
			want:       []string{"option --config-settings="},
			wantString: `--config-settings=""`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			var got []string
			for _, e := range f.Entries {
				got = append(got, describeEntry(e))
			}
			assert.Equal(t, tt.want, got)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			var gotAgain []string
			for _, e := range again.Entries {
				gotAgain = append(gotAgain, describeEntry(e))
			}
			assert.Equal(t, got, gotAgain, "same entries after a round trip")
		})
	}
}

// A lone "-" after a requirement is not an option, so it is an unexpected
// token, like any other word there. Before, it was an option named "-".
func TestParse_LoneDashAfterRequirement(t *testing.T) {
	for _, input := range []string{"foo -", "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca -", "-e ./x -"} {
		t.Run(input, func(t *testing.T) {
			_, err := Parse(input)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.Contains(t, err.Error(), `line 1: unexpected token "-"`)
		})
	}
}

func TestParse_EditableWithTrailingToken(t *testing.T) {
	_, err := Parse("-e ./x foo")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
	assert.Contains(t, err.Error(), `unexpected token "foo"`)
}

// pip reads the options of a requirement line with the same parser as an
// option line. So an option that takes a value, such as --index-url or a
// second -e, takes the next token, and the line is not an error. pip then
// ignores the option, because the line is a requirement. This package keeps
// it as an option of the requirement, the same as the "=" form.
func TestParse_ValueOptionOnRequirementLine(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		want       []string
		wantString string
		wantErr    string
	}{
		{
			name:       "index URL with a space",
			input:      "foo --index-url https://x",
			want:       []string{"requirement foo --index-url=https://x"},
			wantString: "foo --index-url=https://x",
		},
		{
			name:       "index URL with a space is the same as with =",
			input:      "foo --index-url=https://x",
			want:       []string{"requirement foo --index-url=https://x"},
			wantString: "foo --index-url=https://x",
		},
		{
			name:       "abbreviated index URL",
			input:      "foo --ind https://x",
			want:       []string{"requirement foo --index-url=https://x"},
			wantString: "foo --index-url=https://x",
		},
		{
			name:       "short find links",
			input:      "foo -f ./wheels",
			want:       []string{"requirement foo --find-links=./wheels"},
			wantString: "foo --find-links=./wheels",
		},
		{
			name:       "include with an attached value",
			input:      "foo -rother.txt",
			want:       []string{"requirement foo --requirement=other.txt"},
			wantString: "foo --requirement=other.txt",
		},
		{
			name:       "two editable requirements",
			input:      "-e ./a -e ./b",
			want:       []string{"-e ./a --editable=./b"},
			wantString: "-e ./a --editable=./b",
		},
		{
			name:       "editable requirement after a requirement",
			input:      "foo --editable ./b",
			want:       []string{"requirement foo --editable=./b"},
			wantString: "foo --editable=./b",
		},
		{
			// String() writes the empty value as "", so that the option does
			// not take the next token when the line is read again.
			name:       "empty value",
			input:      `foo -c= --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca`,
			want:       []string{"requirement foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca --constraint=\"\""},
			wantString: `foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca --constraint=""`,
		},
		{
			name:    "no value",
			input:   "foo --index-url",
			wantErr: "line 1: --index-url requires a value",
		},
		{
			name:    "no value for a short option",
			input:   "foo -i",
			wantErr: "line 1: --index-url requires a value",
		},
		{
			name:    "no value after a hash",
			input:   "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca -r",
			wantErr: "line 1: --requirement requires a value",
		},
		{
			name:    "no value after an editable requirement",
			input:   "-e ./a -e",
			wantErr: "line 1: --editable requires a value",
		},
		{
			// optparse takes the next token as the value, also when it
			// starts with "-". So the hash is the value of -i, and foo has
			// no hash, as in pip.
			name:       "a hash after the option is its value",
			input:      "foo -i --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
			want:       []string{"requirement foo --index-url=--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca"},
			wantString: "foo --index-url=--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
		},
		{
			name:       "a hash before the option is kept",
			input:      "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca -i https://x",
			want:       []string{"requirement foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca --index-url=https://x"},
			wantString: "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca --index-url=https://x",
		},
		{
			// A boolean option does not take the next token.
			name:    "boolean option",
			input:   "foo --pre x",
			wantErr: `line 1: unexpected token "x"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			var got []string
			for _, e := range f.Entries {
				got = append(got, describeEntry(e))
			}
			assert.Equal(t, tt.want, got)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			var gotAgain []string
			for _, e := range again.Entries {
				gotAgain = append(gotAgain, describeEntry(e))
			}
			assert.Equal(t, got, gotAgain, "same entries after a round trip")
		})
	}
}

// The token "-=" gives an option named "-" with an empty value. A bare "-" is
// not an option, so String() writes this option as `-=""`, which reads back
// as the same option. Found by fuzzing.
func TestString_OptionNamedDash(t *testing.T) {
	tests := []struct {
		input      string
		want       []string
		wantString string
	}{
		{input: "-=", want: []string{"option -="}, wantString: `-=""`},
		{input: "foo -=", want: []string{`requirement foo -=""`}, wantString: `foo -=""`},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			got := describeEntries(f)
			assert.Equal(t, tt.want, got)
			text := f.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, got, describeEntries(again), "same entries after a round trip")
		})
	}
}
