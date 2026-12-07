// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// String() writes each character that Python's str.splitlines() reads as a
// line break as an escape, so the literal stays on one line in a requirements
// file.
func TestString_LineBreakEscapes(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantString string
	}{
		{name: "LF", input: `os_name == "a\nb"`, wantString: `os_name == "a\nb"`},
		{name: "CR", input: `os_name == "a\rb"`, wantString: `os_name == "a\rb"`},
		{name: "vertical tab", input: `os_name == "a\vb"`, wantString: `os_name == "a\vb"`},
		{name: "form feed", input: `os_name == "a\fb"`, wantString: `os_name == "a\fb"`},
		{name: "file separator", input: `os_name == "a\x1cb"`, wantString: `os_name == "a\x1cb"`},
		{name: "group separator", input: `os_name == "a\x1db"`, wantString: `os_name == "a\x1db"`},
		{name: "record separator", input: `os_name == "a\x1eb"`, wantString: `os_name == "a\x1eb"`},
		{name: "next line U+0085", input: `os_name == "a\x85b"`, wantString: `os_name == "a\x85b"`},
		{name: "line separator U+2028", input: `os_name == "a\u2028b"`, wantString: `os_name == "a\u2028b"`},
		{name: "paragraph separator U+2029", input: `os_name == "a\u2029b"`, wantString: `os_name == "a\u2029b"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := Parse(tt.input)
			require.NoError(t, err)
			text := m.String()
			assert.Equal(t, tt.wantString, text)
			assert.False(
				t,
				strings.ContainsAny(text, "\n\r\v\f\x1c\x1d\x1e\u0085\u2028\u2029"),
				"String() has no raw line break",
			)
			again, err := Parse(text)
			require.NoError(t, err)
			assert.Equal(t, m.ast, again.ast, "the parsed value is the same")
		})
	}
}
