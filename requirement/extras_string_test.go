// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// String() writes each normalized extra so that it parses again. An extra
// that normalizes to a trailing "-" is written with a trailing "_". Only "_"
// can end an extra in the input: "foo[a.]" does not parse, as in packaging.
func TestString_ExtrasRoundTrip(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantExtras []string
		wantString string
	}{
		{
			// Found by fuzzing.
			name:       "trailing underscore",
			input:      "0[00_]",
			wantExtras: []string{"00-"},
			wantString: "0[00_]",
		},
		{
			name:       "dot then underscore at the end",
			input:      "foo[a._]",
			wantExtras: []string{"a-"},
			wantString: "foo[a_]",
		},
		{
			name:       "run of trailing separators",
			input:      "foo[a_.__]",
			wantExtras: []string{"a-"},
			wantString: "foo[a_]",
		},
		{
			name:       "separators inside and at the end",
			input:      "foo[A__B_]",
			wantExtras: []string{"a-b-"},
			wantString: "foo[a-b_]",
		},
		{
			name:       "separator inside only is unchanged",
			input:      "foo[a_b]",
			wantExtras: []string{"a-b"},
			wantString: "foo[a-b]",
		},
		{
			name:       "two extras, one with a trailing separator",
			input:      "foo[x_,y]>=1.0",
			wantExtras: []string{"x-", "y"},
			wantString: "foo[x_,y]>=1.0",
		},
		{
			name:       "trailing separator with a marker",
			input:      `foo[x_]; python_version >= "3.8"`,
			wantExtras: []string{"x-"},
			wantString: `foo[x_]; python_version >= "3.8"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.wantExtras, r.Extras)
			text := r.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, tt.wantExtras, again.Extras, "same extras after a round trip")
			assert.Equal(t, text, again.String(), "String() is stable")
		})
	}
}

// A URL that starts with "#" or "-" follows "@" with no space. In a
// requirements file, " #" starts a comment and " -" starts the options.
func TestString_URLStart(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantURL    string
		wantString string
	}{
		{
			name:       "hash",
			input:      "0@#",
			wantURL:    "#",
			wantString: "0 @#",
		},
		{
			name:       "hash fragment",
			input:      "foo @ #frag",
			wantURL:    "#frag",
			wantString: "foo @#frag",
		},
		{
			name:       "dash",
			input:      "foo@-x",
			wantURL:    "-x",
			wantString: "foo @-x",
		},
		{
			name:       "dash with a marker",
			input:      `foo @ -x ; os_name == "a"`,
			wantURL:    "-x",
			wantString: `foo @-x ; os_name == "a"`,
		},
		{
			name:       "normal URL is unchanged",
			input:      "foo@https://example.com/foo.whl#sha256=abc",
			wantURL:    "https://example.com/foo.whl#sha256=abc",
			wantString: "foo @ https://example.com/foo.whl#sha256=abc",
		},

		// A URL that starts with "#" or "-".
		{
			name:       "dash only",
			input:      "foo@-",
			wantURL:    "-",
			wantString: "foo @-",
		},
		{
			name:       "two dashes",
			input:      "foo@--x",
			wantURL:    "--x",
			wantString: "foo @--x",
		},
		{
			// With a space after "@", a requirements file reads this URL as a
			// "--hash" option.
			name:       "looks like a hash option",
			input:      "foo @ --hash=sha256:abc",
			wantURL:    "--hash=sha256:abc",
			wantString: "foo @--hash=sha256:abc",
		},
		{
			name:       "two hashes",
			input:      "foo@##",
			wantURL:    "##",
			wantString: "foo @##",
		},
		{
			name:       "hash then dash",
			input:      "foo@#-x",
			wantURL:    "#-x",
			wantString: "foo @#-x",
		},
		{
			name:       "dash then hash",
			input:      "foo@-#x",
			wantURL:    "-#x",
			wantString: "foo @-#x",
		},
		{
			name:       "hash with a marker",
			input:      `foo @ #frag ; os_name == "a"`,
			wantURL:    "#frag",
			wantString: `foo @#frag ; os_name == "a"`,
		},
		{
			name:       "hash with extras",
			input:      "foo[bar] @ #x",
			wantURL:    "#x",
			wantString: "foo[bar] @#x",
		},
		{
			name:       "dash with extras",
			input:      "foo[bar,baz]@-x",
			wantURL:    "-x",
			wantString: "foo[bar,baz] @-x",
		},
		{
			name:       "dash with extras and a marker",
			input:      `foo[bar] @ -x ; extra == "bar"`,
			wantURL:    "-x",
			wantString: `foo[bar] @-x ; extra == "bar"`,
		},

		// The whitespace around "@" in the input does not change the output.
		{
			name:       "tab before a hash",
			input:      "foo @\t#x",
			wantURL:    "#x",
			wantString: "foo @#x",
		},
		{
			name:       "many spaces before a dash",
			input:      "foo   @   -x",
			wantURL:    "-x",
			wantString: "foo @-x",
		},
		{
			name:       "whitespace around the requirement",
			input:      "  foo@#x  ",
			wantURL:    "#x",
			wantString: "foo @#x"},

		// A URL that has "#" or "-" after its first character keeps the space.
		{
			name:       "hash after the first character",
			input:      "foo@a#b",
			wantURL:    "a#b",
			wantString: "foo @ a#b",
		},
		{
			name:       "dash after the first character",
			input:      "foo@a-b",
			wantURL:    "a-b",
			wantString: "foo @ a-b",
		},
		{
			name:       "file URL with a dash in the path",
			input:      "foo @ file:///tmp/-x",
			wantURL:    "file:///tmp/-x",
			wantString: "foo @ file:///tmp/-x",
		},

		// Other start characters keep the space.
		{
			name:       "semicolon",
			input:      "foo@;x",
			wantURL:    ";x",
			wantString: "foo @ ;x",
		},
		{
			name:       "at sign",
			input:      "foo@@x",
			wantURL:    "@x",
			wantString: "foo @ @x",
		},
		{
			name:       "slash",
			input:      "foo@/tmp/x",
			wantURL:    "/tmp/x",
			wantString: "foo @ /tmp/x",
		},
		{
			name:       "en dash is not a dash",
			input:      "foo@–x",
			wantURL:    "–x",
			wantString: "foo @ –x",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.wantURL, r.URL)
			text := r.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, tt.wantURL, again.URL)
			assert.Equal(t, text, again.String(), "String() is stable")
		})
	}
}

// An extra must end with a letter, a digit or "_", and start with a letter or
// a digit, as in packaging.
func TestParse_ExtraWithBadEnds(t *testing.T) {
	inputs := []string{
		"foo[a.]",
		"foo[a-]",
		"foo[.a]",
		"foo[-a]",
		"foo[a,b.]",

		// A run of separators at the end.
		"foo[a..]",
		"foo[a--]",
		"foo[a.-]",
		"foo[a-.]",
		"foo[a_.]",
		"foo[a_-]",

		// A bad start. "_" can end an extra, but it cannot start one.
		"foo[_a]",
		"foo[..a]",
		"foo[-.a]",

		// A separator only.
		"foo[.]",
		"foo[-]",
		"foo[_]",

		// A bad end or start in one extra of a list.
		"foo[a.,b]",
		"foo[a-,b]",
		"foo[a,b-]",
		"foo[a,.b]",
		"foo[a,_b]",
		"foo[a,b,c.]",

		// Whitespace in the brackets does not hide the bad end.
		"foo[ a. ]",
		"foo[a , b-]",

		// A non-ASCII letter is not a letter in an extra.
		"foo[éa]",
		"foo[aé]",

		// A bad extra before a specifier, a URL or a marker.
		"foo[a.]>=1.0",
		"foo[a-] @ https://example.com/foo.whl",
		`foo[_a]; python_version >= "3.8"`,
	}
	for _, input := range inputs {
		// Go writes each space in a subtest name as "_". Then "foo[ a. ]" gets
		// the name "foo[_a._]". "␣" shows each space in the name.
		name := strings.ReplaceAll(input, " ", "␣")
		t.Run(name, func(t *testing.T) {
			_, err := Parse(input)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidRequirement), "want ErrInvalidRequirement")
		})
	}
}
