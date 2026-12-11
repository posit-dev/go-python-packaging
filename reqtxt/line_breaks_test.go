// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"fmt"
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
			input:      "foo\v--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
			wantString: "foo\n--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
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
			input:   "foo --hash\vsha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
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
			input:      "-e ./pkg\v--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
			wantString: "-e ./pkg\n--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
		},
		{
			name:       "requirement, then a config settings option",
			input:      "foo\v--config-settings=x=y",
			wantString: "foo\n--config-settings=x=y",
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

// shlex reads the file byte by byte, so removing quotes or a backslash can join
// two bytes that are not valid UTF-8 into a line break, as "\xc2\"\"\x85" gives
// U+0085. pip decodes the file before it splits the lines, so its shlex never
// joins bytes, and no file can write a word that holds a line break. So Parse
// returns an error. Found by fuzzing: before, "-0\xc2\"\"\x85" parsed, and
// String() wrote -"0\u0085", which does not parse.
func TestParse_LineBreakJoinedByShlex(t *testing.T) {
	// Each line break, split into its first byte and the rest.
	breaks := []struct {
		name        string
		first, rest string
	}{
		{name: "U+0085", first: "\xc2", rest: "\x85"},
		{name: "U+2028", first: "\xe2", rest: "\x80\xa8"},
		{name: "U+2029", first: "\xe2\x80", rest: "\xa9"},
	}
	// How the bytes are joined.
	joins := []struct {
		name string
		join func(first, rest string) string
	}{
		{name: "empty double quotes", join: func(a, b string) string { return a + `""` + b }},
		{name: "empty single quotes", join: func(a, b string) string { return a + "''" + b }},
		{name: "quoted rest", join: func(a, b string) string { return a + `"` + b + `"` }},
		{name: "backslash", join: func(a, b string) string { return a + `\` + b }},
	}
	// Where the word is.
	places := []struct {
		name   string
		format string
	}{
		{name: "option name", format: "-0%s"},
		{name: "option value", format: "--index-url=a%sb"},
		{name: "option value after a space", format: "--extra-index-url a%sb"},
		{name: "include path", format: "-r a%s.txt"},
		{name: "constraint path", format: "-c a%s.txt"},
		{name: "editable path", format: "-e ./a%s"},
		{name: "requirement option", format: "foo --config-settings=a%sb"},
	}

	for _, br := range breaks {
		for _, j := range joins {
			for _, pl := range places {
				input := fmt.Sprintf(pl.format, j.join(br.first, br.rest))
				t.Run(br.name+"/"+j.name+"/"+pl.name, func(t *testing.T) {
					_, err := Parse(input)
					require.Error(t, err, "Parse(%q)", input)
					assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
					assert.Contains(t, err.Error(), "line 1: invalid requirements file: quotes or a backslash join bytes into the line break")
				})
			}
		}
	}
}

// A backslash continuation or a ${NAME} value can also join bytes into a line
// break. pip does neither: it decodes the file before it joins lines, and it
// gets each value as decoded text. So Parse returns an error, as it does for a
// join by shlex. Before, "-0${A}\x85x" with A="\xc2" and "-0\xc2\\\n\x85x"
// parsed, and String() wrote -"0\u0085x", which does not parse.
func TestParse_LineBreakJoinedByPreprocess(t *testing.T) {
	const (
		continuationErr = "a backslash continuation joins bytes into a line break"
		envErr          = "an environment variable value joins bytes with the text next to it into a line break"
	)
	tests := []struct {
		name    string
		input   string
		env     map[string]string
		wantErr string
	}{
		// A backslash continuation.
		{name: "continuation, option name", input: "-0\xc2\\\n\x85x", wantErr: "line 1: " + continuationErr},
		{name: "continuation, option value", input: "--index-url=a\xe2\\\n\x80\xa8b", wantErr: "line 1: " + continuationErr},
		{name: "continuation, include path", input: "-r a\xe2\x80\\\n\xa9.txt", wantErr: "line 1: " + continuationErr},
		{name: "continuation, target", input: "./a\xc2\\\n\x85b", wantErr: "line 1: " + continuationErr},
		{name: "continuation, three lines", input: "-r a\xe2\\\n\x80\\\n\xa8.txt", wantErr: "line 1: " + continuationErr},
		{
			// The join is checked before comments are removed, because the
			// line break that it makes can start a comment.
			name:    "continuation, comment",
			input:   "foo \xc2\\\n\x85#c",
			wantErr: "line 1: " + continuationErr,
		},
		{name: "continuation on line 2", input: "foo\n-r a\xc2\\\n\x85b", wantErr: "line 2: " + continuationErr},

		// A ${NAME} value and the text next to it.
		{name: "value, then text", input: "-0${A}\x85x", env: map[string]string{"A": "\xc2"}, wantErr: "line 1: " + envErr},
		{name: "text, then value", input: "-r a\xe2${A}.txt", env: map[string]string{"A": "\x80\xa8"}, wantErr: "line 1: " + envErr},
		{name: "value, then value", input: "--index-url=a${A}${B}b", env: map[string]string{"A": "\xe2\x80", "B": "\xa9"}, wantErr: "line 1: " + envErr},
		{name: "value between text", input: "-r a\xe2${A}\xa8.txt", env: map[string]string{"A": "\x80"}, wantErr: "line 1: " + envErr},
		{name: "value in a target", input: "./a${A}\x85b", env: map[string]string{"A": "\xc2"}, wantErr: "line 1: " + envErr},
		{
			// A marker literal could hold the line break, but the rule is the
			// same everywhere.
			name:    "value in a marker",
			input:   "foo; os_name == \"${A}\x85\"",
			env:     map[string]string{"A": "\xc2"},
			wantErr: "line 1: " + envErr,
		},
		{
			// A's value is a reference to B, so expandEnv uses pip's order.
			// pip replaces the copy of ${B} that A adds, because ${B} is
			// also in the line.
			name:    "value in pip's order",
			input:   "-r a\xc2${A}${B}.txt",
			env:     map[string]string{"A": "${B}", "B": "\x85"},
			wantErr: "line 1: " + envErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input, WithEnv(func(name string) (string, bool) {
				v, ok := tt.env[name]
				return v, ok
			}))
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// These words have bytes that shlex joins, or a line break, but Parse reads
// them.
func TestParse_LineBreakNotJoinedByShlex(t *testing.T) {
	tests := []struct {
		name  string
		input string
		env   map[string]string
		// wantValue is the value of the option of the first entry.
		wantValue string
	}{
		{
			// A join that makes a character that is not a line break. String()
			// can write "é", so the value reads back the same.
			name:      "join makes another character",
			input:     "--index-url=a\xc3\"\"\xa9",
			wantValue: "a\u00e9",
		},
		{
			// The quotes are before the first byte of the line break, so they
			// join nothing into it. The line break then ends the line.
			name:      "quotes before the line break",
			input:     "--index-url=a\"\"\u0085b",
			wantValue: "a",
		},
		{
			// As in pip, a value of an environment variable can put a line
			// break in a word. String() cannot write it (see File.String).
			name:      "line break from an environment variable",
			input:     "--index-url=${A}",
			env:       map[string]string{"A": "a\u2028b"},
			wantValue: "a\u2028b",
		},
		{
			name:      "quoted line break from an environment variable",
			input:     "--index-url=\"${A}\"",
			env:       map[string]string{"A": "a\u0085b"},
			wantValue: "a\u0085b",
		},
		{
			// A's value is a reference to B, so expandEnv uses pip's order.
			name:      "line break from an environment variable in pip's order",
			input:     "--index-url=x${A}${B}",
			env:       map[string]string{"A": "${B}", "B": "a\u2029b"},
			wantValue: "xa\u2029ba\u2029b",
		},
		{
			// Bytes that are not valid UTF-8 next to a line break of a value do
			// not make another line break.
			name:      "invalid bytes next to a line break from an environment variable",
			input:     "--index-url=\xc2${A}\x85",
			env:       map[string]string{"A": "\u2028"},
			wantValue: "\xc2\u2028\x85",
		},
		{
			// A continuation joins bytes, but they do not make a line break.
			name:      "continuation joins bytes into another character",
			input:     "--index-url=a\xc3\\\n\xa9",
			wantValue: "a\u00e9",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input, WithEnv(func(name string) (string, bool) {
				v, ok := tt.env[name]
				return v, ok
			}))
			require.NoError(t, err)
			require.NotEmpty(t, f.Entries)
			o, ok := f.Entries[0].(*OptionEntry)
			require.True(t, ok, "entry 0 is an *OptionEntry")
			assert.Equal(t, tt.wantValue, o.Value)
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
