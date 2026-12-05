// SPDX-License-Identifier: Apache-2.0 OR MIT

package wheelname

import (
	"testing"

	"github.com/posit-dev/go-python-packaging/tags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// controlCharacters are whitespace and control characters, ASCII and not.
var controlCharacters = map[string]string{
	"NUL":                     "\x00",
	"start of heading":        "\x01",
	"tab":                     "\t",
	"vertical tab":            "\v",
	"escape":                  "\x1b",
	"unit separator U+001F":   "\x1f",
	"space":                   " ",
	"delete":                  "\x7f",
	"no-break space U+00A0":   "\u00a0",
	"zero width space U+200B": "\u200b",
}

// packaging's parse_wheel_filename keeps any character after the digits of a
// build tag, and any character in a tag field except "-" and ".". Checked
// against packaging 21.0, as vendored in pip 21.2.4.
func TestParse_ControlCharacterInBuildAndTags(t *testing.T) {
	for name, c := range controlCharacters {
		t.Run(name, func(t *testing.T) {
			w, err := Parse("foo-1.0-1" + c + "-py3-none-any.whl")
			require.NoError(t, err)
			assert.Equal(t, "1"+c, w.Build)

			w, err = Parse("foo-1.0-py3" + c + "-none-any.whl")
			require.NoError(t, err)
			assert.Equal(t, []tags.Tag{{Interpreter: "py3" + c, ABI: "none", Platform: "any"}}, w.Tags)
		})
	}
}

// A version with a control character is an error, as in packaging, which
// parses the version with Version().
func TestParse_ControlCharacterInVersion(t *testing.T) {
	for name, c := range controlCharacters {
		t.Run(name, func(t *testing.T) {
			_, err := Parse("foo-1" + c + ".0-py3-none-any.whl")
			assert.Error(t, err)
		})
	}
}
