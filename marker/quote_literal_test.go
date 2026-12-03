// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// String() writes each literal so that it parses back to the same value.
func TestString_LiteralRoundTrip(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantString string
	}{
		{
			// Found by fuzzing: the value is one backslash.
			name:       "backslash only",
			input:      `extra!="\\"`,
			wantString: `extra != "\\"`,
		},
		{
			name:       "backslash in a path",
			input:      `os_name == "C:\\U"`,
			wantString: `os_name == "C:\\U"`,
		},
		{
			name:       "two backslashes",
			input:      `os_name == "a\\\\b"`,
			wantString: `os_name == "a\\\\b"`,
		},
		{
			name:       "backslash from a hex escape",
			input:      `os_name == "\x5c"`,
			wantString: `os_name == "\\"`,
		},
		{
			name:       "double quote is single-quoted",
			input:      `os_name == '"'`,
			wantString: `os_name == '"'`,
		},
		{
			name:       "single quote is double-quoted",
			input:      `os_name == "'"`,
			wantString: `os_name == "'"`,
		},
		{
			name:       "backslash and double quote",
			input:      `os_name == '\\"'`,
			wantString: `os_name == '\\"'`,
		},
		{
			// Before, a value with both quote characters could not be written.
			name:       "both quote characters",
			input:      `os_name == "a\x22b'c"`,
			wantString: `os_name == "a\x22b'c"`,
		},
		{
			name:       "both quote characters and a backslash",
			input:      `os_name == "\\\x22'"`,
			wantString: `os_name == "\\\x22'"`,
		},
		{
			name:       "text that looks like an escape",
			input:      `os_name == "\\x22"`,
			wantString: `os_name == "\\x22"`,
		},
		{
			name:       "newline from an escape",
			input:      `os_name == "a\nb"`,
			wantString: `os_name == "a\nb"`,
		},
		{
			// In a requirements file, " #" would start a comment.
			name:       "space then hash",
			input:      `os_name == "a\x20#b"`,
			wantString: `os_name == "a \x23b"`,
		},
		{
			// In a requirements file, " -" would start the options.
			name:       "space then dash",
			input:      `os_name == "a\x20-b"`,
			wantString: `os_name == "a \x2db"`,
		},
		{
			name:       "hash and dash with no whitespace before them are unchanged",
			input:      `os_name == "#1-a#b"`,
			wantString: `os_name == "#1-a#b"`,
		},
		{
			name:       "plain value is unchanged",
			input:      `python_version >= "3.8"`,
			wantString: `python_version >= "3.8"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := Parse(tt.input)
			require.NoError(t, err)
			text := m.String()
			assert.Equal(t, tt.wantString, text)

			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, text, again.String(), "String() is stable")
			assert.Equal(t, m.ast, again.ast, "the parsed value is the same")
		})
	}
}
