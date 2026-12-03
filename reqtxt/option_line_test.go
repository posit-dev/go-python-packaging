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
			// could not write back.
			name:  "dash then a quoted token",
			input: `- 0' '/`,
			want:  []string{"option -="},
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
			name:  "an include after an option is still read",
			input: "--pre -r other.txt",
			want:  []string{"option --pre=", "include other.txt"},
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
			// U+001F is not a line break.
			name:       "value that starts with a control character",
			input:      "-r\x1fother.txt",
			want:       []string{"-r \x1fother.txt"},
			wantString: "-r \x1fother.txt",
		},
		{
			name:       "option before the short option",
			input:      "--pre -rother.txt",
			want:       []string{"option --pre=", "-r other.txt"},
			wantString: "--pre\n-r other.txt",
		},
		{
			name:       "option after the short option",
			input:      "-rother.txt --pre",
			want:       []string{"-r other.txt", "option --pre="},
			wantString: "-r other.txt\n--pre",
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
		{name: "requirement option", input: "--requirem other.txt", want: []string{"-r other.txt"}, wantString: "-r other.txt"},
		{name: "constraint option", input: "--constr=c.txt", want: []string{"-c c.txt"}, wantString: "-c c.txt"},
		{name: "editable option", input: "--edit ./pkg", want: []string{"-e ./pkg"}, wantString: "-e ./pkg"},
		{name: "find links option", input: "--find wheels", want: []string{"option --find-links=wheels"}, wantString: "--find-links=wheels"},
		{name: "boolean option", input: "--pref", want: []string{"option --prefer-binary="}, wantString: "--prefer-binary"},
		{
			name:       "prefix on the second option of a line",
			input:      "--pre --ind https://example.com/simple",
			want:       []string{"option --pre=", "option --index-url=https://example.com/simple"},
			wantString: "--pre\n--index-url=https://example.com/simple",
		},
		{
			name:       "hash option of a requirement",
			input:      "foo --ha=sha256:abc",
			want:       []string{"requirement foo --hash=sha256:abc"},
			wantString: "foo --hash=sha256:abc",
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
			// optparse reads "--" alone as the end of the options.
			name:       "two dashes",
			input:      "--",
			want:       []string{"option --="},
			wantString: "--",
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
			input:      "foo --hash=sha256:abc -C x=y",
			want:       []string{"requirement foo --hash=sha256:abc --config-settings=x=y"},
			wantString: "foo --hash=sha256:abc --config-settings=x=y",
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
			// option, which is not an option of a requirement.
			name:    "lower case c",
			input:   "foo -c x=y",
			wantErr: `line 1: unexpected token "x=y"`,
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

func TestParse_EditableWithTrailingToken(t *testing.T) {
	_, err := Parse("-e ./x foo")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
	assert.Contains(t, err.Error(), `unexpected token "foo"`)
}
