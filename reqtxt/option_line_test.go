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
func TestParse_EditableWithTrailingToken(t *testing.T) {
	_, err := Parse("-e ./x foo")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
	assert.Contains(t, err.Error(), `unexpected token "foo"`)
}
