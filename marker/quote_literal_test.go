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

		// Each whitespace character before "#" or "-" causes the escape, not
		// only a space. The whitespace stays as it is.
		{
			name:       "tab then hash",
			input:      `os_name == "a\t#b"`,
			wantString: "os_name == \"a\t\\x23b\"",
		},
		{
			name:       "no-break space then hash",
			input:      `os_name == "a\xa0#b"`,
			wantString: "os_name == \"a\u00a0\\x23b\"",
		},
		{
			name:       "ideographic space then dash",
			input:      `os_name == "a\u3000-b"`,
			wantString: "os_name == \"a\u3000\\x2db\"",
		},
		{
			// The line break is written as an escape, so the "#" does not
			// need its escape. String() writes it all the same.
			name:       "line break then hash",
			input:      `os_name == "a\r\n#b"`,
			wantString: `os_name == "a\r\n\x23b"`,
		},

		// Combinations of the escapes.
		{
			name:       "two spaces then hash",
			input:      `os_name == "a  #b"`,
			wantString: `os_name == "a  \x23b"`,
		},
		{
			// Only the first character after the space gets an escape.
			name:       "space, hash, then dash",
			input:      `os_name == "a #-b"`,
			wantString: `os_name == "a \x23-b"`,
		},
		{
			name:       "two spaces, each followed by a hash",
			input:      `os_name == "a # #b"`,
			wantString: `os_name == "a \x23 \x23b"`,
		},
		{
			name:       "value is a space then a hash",
			input:      `os_name == " #"`,
			wantString: `os_name == " \x23"`,
		},
		{
			name:       "backslash, space, then hash",
			input:      `os_name == "a\\ #b"`,
			wantString: `os_name == "a\\ \x23b"`,
		},
		{
			name:       "both quote characters and space then hash",
			input:      `os_name == "\x22 #'"`,
			wantString: `os_name == "\x22 \x23'"`,
		},

		// Literals in other places of a comparison.
		{
			name:       "literal on the left side",
			input:      `"a #b" == os_name`,
			wantString: `"a \x23b" == os_name`,
		},
		{
			name:       "literal with the 'in' operator",
			input:      `"a -b" in os_name`,
			wantString: `"a \x2db" in os_name`,
		},
		{
			// The parser normalizes the extra before String() writes it.
			name:       "extra value with space then dash",
			input:      `extra == "A -B"`,
			wantString: `extra == "a \x2db"`,
		},

		// Other characters are written as they are, not as escapes.
		{
			name:       "non-ASCII characters from escapes",
			input:      `os_name == "\u00e9\U0001F600"`,
			wantString: "os_name == \"é😀\"",
		},
		{
			// U+001F is next to the U+001C to U+001E line breaks, but it is
			// not a line break.
			name:       "control characters that are not line breaks",
			input:      `os_name == "\t\a\b\x00\x1b\x1f\x7f"`,
			wantString: "os_name == \"\t\a\b\x00\x1b\x1f\x7f\"",
		},
		{
			name:       "octal escapes",
			input:      `os_name == "\101\0"`,
			wantString: "os_name == \"A\x00\"",
		},
		{
			// A known gap: Go cannot hold a lone surrogate in a string, so the
			// parser writes U+FFFD. See decodeQuotedStringContents.
			name:       "lone surrogate becomes U+FFFD",
			input:      `os_name == "\ud800"`,
			wantString: "os_name == \"\ufffd\"",
		},

		// A byte that is not valid UTF-8 is written unchanged. Before, String()
		// wrote U+FFFD in its place, so the value changed.
		{
			name:       "invalid UTF-8 byte",
			input:      "os_name == \"a\xffb\"",
			wantString: "os_name == \"a\xffb\"",
		},
		{
			name:       "invalid UTF-8 byte only",
			input:      "os_name == \"\xff\"",
			wantString: "os_name == \"\xff\"",
		},
		{
			// The first two bytes of "€".
			name:       "cut multi-byte character",
			input:      "os_name == \"a\xe2\x82\"",
			wantString: "os_name == \"a\xe2\x82\"",
		},
		{
			// U+0085 is the two bytes C2 85. One 0x85 byte is not a line break,
			// so String() does not write it as the `\x85` escape.
			name:       "byte 0x85 alone is not a line break",
			input:      "os_name == \"a\x85b\"",
			wantString: "os_name == \"a\x85b\"",
		},
		{
			name:       "invalid UTF-8 byte then space then hash",
			input:      "os_name == \"\xff #b\"",
			wantString: "os_name == \"\xff \\x23b\"",
		},
		{
			// The input has the 3 bytes of U+FFFD, not an invalid byte.
			name:       "U+FFFD character is unchanged",
			input:      "os_name == \"a\ufffdb\"",
			wantString: "os_name == \"a\ufffdb\"",
		},

		// The quote characters of the input do not change the output.
		{
			name:       "empty value",
			input:      `os_name == ""`,
			wantString: `os_name == ""`,
		},
		{
			name:       "empty single-quoted value",
			input:      `os_name == ''`,
			wantString: `os_name == ""`,
		},
		{
			name:       "single-quoted plain value is double-quoted",
			input:      `os_name == 'posix'`,
			wantString: `os_name == "posix"`,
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
