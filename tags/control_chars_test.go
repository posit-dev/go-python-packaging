// SPDX-License-Identifier: Apache-2.0 OR MIT

package tags

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// controlCharacters are whitespace and control characters, ASCII and not.
var controlCharacters = map[string]string{
	"NUL":                     "\x00",
	"start of heading":        "\x01",
	"tab":                     "\t",
	"line feed":               "\n",
	"vertical tab":            "\v",
	"carriage return":         "\r",
	"escape":                  "\x1b",
	"unit separator U+001F":   "\x1f",
	"space":                   " ",
	"delete":                  "\x7f",
	"no-break space U+00A0":   "\u00a0",
	"zero width space U+200B": "\u200b",
}

// packaging's parse_tag splits a tag on "-" and "." only and keeps every
// other character, so a tag with a control character or whitespace parses,
// and the character stays in its field. Checked against packaging 21.0, as
// vendored in pip 21.2.4.
func TestParseTag_ControlCharacters(t *testing.T) {
	for name, c := range controlCharacters {
		t.Run(name, func(t *testing.T) {
			got, err := ParseTag("py3" + c + "-none-any")
			require.NoError(t, err)
			assert.Equal(t, []Tag{{Interpreter: "py3" + c, ABI: "none", Platform: "any"}}, got)

			got, err = ParseTag("py3-none-" + c + ".any")
			require.NoError(t, err)
			assert.Equal(t, []Tag{
				{Interpreter: "py3", ABI: "none", Platform: c},
				{Interpreter: "py3", ABI: "none", Platform: "any"},
			}, got)

			// Only an empty value is an error.
			_, err = ParseTag("py3-none-" + c + "..any")
			assert.ErrorIs(t, err, ErrInvalidTag)
		})
	}
}
