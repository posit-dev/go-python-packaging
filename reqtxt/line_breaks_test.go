// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pip splits a file with Python's str.splitlines(), so each of these ends a
// line. Checked with pip 21.2.4.
func TestParse_LineBreaks(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "LF", input: "foo\nbar"},
		{name: "CRLF", input: "foo\r\nbar"},
		{name: "CR", input: "foo\rbar"},
		{name: "vertical tab", input: "foo\vbar"},
		{name: "form feed", input: "foo\fbar"},
		{name: "file separator", input: "foo\x1cbar"},
		{name: "group separator", input: "foo\x1dbar"},
		{name: "record separator", input: "foo\x1ebar"},
		{name: "next line U+0085", input: "foo\u0085bar"},
		{name: "line separator U+2028", input: "foo\u2028bar"},
		{name: "paragraph separator U+2029", input: "foo\u2029bar"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			require.Len(t, f.Entries, 2)
			for i, want := range []struct {
				name string
				line int
			}{{"foo", 1}, {"bar", 2}} {
				e, ok := f.Entries[i].(*RequirementEntry)
				require.True(t, ok, "entry %d is a *RequirementEntry", i)
				assert.Equal(t, want.name, e.Requirement.Name)
				assert.Equal(t, want.line, e.Source.Line)
			}
			assert.Equal(t, "foo\nbar", f.String())
		})
	}
}

// A line break inside an option line splits it, as in pip.
func TestParse_LineBreakInOptionLine(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// wantErr is a substring of the error. Empty means no error.
		wantErr string
		// wantString is File.String() on success.
		wantString string
	}{
		{
			// Found by fuzzing. pip reads "-e" with no value.
			name:    "editable then vertical tab",
			input:   "-e\v .",
			wantErr: "line 1: -e/--editable requires a value",
		},
		{
			name:    "requirement option then form feed",
			input:   "-r\fother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			// Found by fuzzing. pip ignores the lone "-", which is not an
			// option, and then reads the requirement "0".
			name:       "dash then vertical tab",
			input:      "-\v 0",
			wantString: "0",
		},
		{
			name:       "hash option on the next line",
			input:      "foo\v--hash=sha256:abc",
			wantString: "foo\n--hash=sha256:abc",
		},

		// Each line break that str.splitlines() knows splits the option from
		// its value.
		{
			name:    "LF",
			input:   "-r\nother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "CR",
			input:   "-r\rother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "CRLF",
			input:   "-r\r\nother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "file separator",
			input:   "-r\x1cother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "group separator",
			input:   "-r\x1dother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "record separator",
			input:   "-r\x1eother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "next line U+0085",
			input:   "-r\u0085other.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "line separator U+2028",
			input:   "-r\u2028other.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "paragraph separator U+2029",
			input:   "-r\u2029other.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "line break on line 2",
			input:   "foo\n-r\u0085other.txt",
			wantErr: "line 2: -r/--requirement requires a value",
		},

		// Other options that take a value.
		{
			name:    "constraint option",
			input:   "-c\vconstraints.txt",
			wantErr: "line 1: -c/--constraint requires a value",
		},
		{
			name:    "long requirement option",
			input:   "--requirement\vother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "long editable option",
			input:   "--editable\u2028./pkg",
			wantErr: "line 1: -e/--editable requires a value",
		},
		{
			name:    "index URL option",
			input:   "--index-url\vhttps://example.com/simple",
			wantErr: "line 1: --index-url requires a value",
		},
		{
			name:    "short index URL option",
			input:   "-i\u2029https://example.com/simple",
			wantErr: "line 1: --index-url requires a value",
		},
		{
			name:    "find links option",
			input:   "-f\fwheels",
			wantErr: "line 1: --find-links requires a value",
		},
		{
			name:    "hash option of a requirement",
			input:   "foo --hash\vsha256:abc",
			wantErr: "line 1: --hash requires a value",
		},
		{
			name:    "config settings option of a requirement",
			input:   "foo --config-settings\vx",
			wantErr: "line 1: --config-settings requires a value",
		},

		// An "=" then a line break gives an empty value.
		{
			name:    "requirement option, equals, line break",
			input:   "-r=\vother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			// The URL on the next line is a requirement of its own.
			name:       "index URL option, equals, line break",
			input:      "--index-url=\vhttps://example.com/simple",
			wantString: "--index-url=\"\"\nhttps://example.com/simple",
		},

		// The text after the line break is a new line.
		{
			// On one line, pip ignores "foo" after "--pre". On the next
			// line, "foo" is a requirement.
			name:       "boolean option, then a requirement",
			input:      "--pre\vfoo",
			wantString: "--pre\nfoo",
		},
		{
			name:       "two boolean options",
			input:      "--no-index\v--pre",
			wantString: "--no-index\n--pre",
		},
		{
			name:       "include, then an option",
			input:      "-r other.txt\v--pre",
			wantString: "-r other.txt\n--pre"},
		{
			// An unknown option does not take the value from the next line.
			name:       "unknown option, then a value",
			input:      "--unknown\vvalue",
			wantString: "--unknown\nvalue",
		},
		{
			// The hash is not an option of the editable requirement.
			name:       "editable requirement, then a hash option",
			input:      "-e ./pkg\v--hash=sha256:abc",
			wantString: "-e ./pkg\n--hash=sha256:abc",
		},
		{
			name:       "requirement, then a config settings option",
			input:      "foo\v--config-settings=x",
			wantString: "foo\n--config-settings=x",
		},
		{
			name:       "option, then a comment",
			input:      "--pre\v# comment",
			wantString: "--pre",
		},

		// These do not split the line.
		{
			// A backslash at the end of a line joins it to the next line.
			name:       "backslash, then a line break",
			input:      "-r \\\vother.txt",
			wantString: "-r other.txt",
		},
		{
			name:       "tab is not a line break",
			input:      "-r\tother.txt",
			wantString: "-r other.txt",
		},
		{
			// The line break is inside the quotes, but the quote is not closed
			// on line 1.
			name:    "line break inside a quoted value",
			input:   "-r 'a\vb.txt'",
			wantErr: "line 1: invalid requirements file: unterminated single-quoted string",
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
			text := f.String()
			assert.Equal(t, tt.wantString, text)
			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, text, again.String(), "String() is stable")
		})
	}
}

// An include with an empty path is an error. pip fails too, when it tries to
// open the empty path.
func TestParse_EmptyIncludePath(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{
			// Found by fuzzing.
			name:    "long requirement option with equals",
			input:   "--requirement=",
			wantErr: "-r/--requirement requires a value",
		},
		{
			name:    "short requirement option with equals",
			input:   "-r=",
			wantErr: "-r/--requirement requires a value",
		},
		{
			name:    "requirement option with empty quotes",
			input:   "-r ''",
			wantErr: "-r/--requirement requires a value",
		},
		{
			name:    "long constraint option with equals",
			input:   "--constraint=",
			wantErr: "-c/--constraint requires a value",
		},
		{
			name:    "constraint option with empty quotes",
			input:   `-c ""`,
			wantErr: "-c/--constraint requires a value",
		},
		{
			name:    "empty include on line 2",
			input:   "foo\n--requirement=",
			wantErr: "line 2: -r/--requirement requires a value",
		},

		// Each spelling of the two options.
		{
			name:    "short constraint option with equals",
			input:   "-c=",
			wantErr: "line 1: -c/--constraint requires a value",
		},
		{
			name:    "long requirement option with empty quotes",
			input:   "--requirement ''",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "long constraint option with empty quotes",
			input:   "--constraint ''",
			wantErr: "line 1: -c/--constraint requires a value",
		},
		{
			name:    "requirement option with empty double quotes",
			input:   `-r ""`,
			wantErr: "line 1: -r/--requirement requires a value",
		},

		// Empty quotes after "=", or directly after the option. shlex removes
		// the quotes, so the token is "-r=" or "-r".
		{
			name:    "equals, then empty quotes",
			input:   "-r=''",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "long option, equals, then empty double quotes",
			input:   `--constraint=""`,
			wantErr: "line 1: -c/--constraint requires a value",
		},
		{
			name:    "empty quotes directly after the short option",
			input:   "-r''",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "empty double quotes directly after the short option",
			input:   `-c""`,
			wantErr: "line 1: -c/--constraint requires a value",
		},

		// No value at all.
		{
			name:    "short option at the end of the line",
			input:   "-r",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "long option at the end of the line",
			input:   "--constraint",
			wantErr: "line 1: -c/--constraint requires a value",
		},

		// Other options on the same line do not change the result.
		{
			name:    "option after the empty include",
			input:   "-r '' --pre",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "option before the empty include",
			input:   "--pre -r ''",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			// pip uses only the first -r of a line, so "-r a.txt -r ''" is not
			// an error (see TestParse_OptionLineKind).
			name:    "empty include before an include",
			input:   "-r '' -r a.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "long option with equals, then an option",
			input:   "--requirement= --pre",
			wantErr: "line 1: -r/--requirement requires a value",
		},

		// The file text around the option.
		{
			name:    "equals, then a comment",
			input:   "-r= # comment",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			name:    "equals, then a tab",
			input:   "-r=\t",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			// The backslash joins line 2 to line 1. The error is on line 1.
			name:    "empty quotes on a continuation line",
			input:   "-r \\\n''",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			// A blank line and a comment line also count.
			name:    "empty include after a blank line and a comment",
			input:   "foo\n\n# c\n-c ''",
			wantErr: "line 4: -c/--constraint requires a value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
