// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"errors"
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
		{name: "hash", input: "0@#", wantURL: "#", wantString: "0 @#"},
		{name: "hash fragment", input: "foo @ #frag", wantURL: "#frag", wantString: "foo @#frag"},
		{
			name: 		"dash",
			input: 		"foo@-x",
			wantURL: 	"-x",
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
	for _, input := range []string{"foo[a.]", "foo[a-]", "foo[.a]", "foo[-a]", "foo[a,b.]"} {
		t.Run(input, func(t *testing.T) {
			_, err := Parse(input)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidRequirement), "want ErrInvalidRequirement")
		})
	}
}
