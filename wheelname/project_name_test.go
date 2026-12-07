// SPDX-License-Identifier: Apache-2.0 OR MIT

package wheelname

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The project name of a wheel filename may hold only Python word characters
// (a Unicode letter or number, or "_") and ".", with no "__". Each row was
// checked against packaging 21.0, as vendored in pip 21.2.4, which has the
// same rule as packaging at UpstreamPackagingSHA, except that it allows an
// empty name.
func TestParse_ProjectName(t *testing.T) {
	tests := []struct {
		name  string
		valid bool
	}{
		{"foo", true},
		{"Foo_Bar", true},
		{"foo.bar", true},
		{"foo_", true},
		{"_foo", true},
		{".foo", true},
		{".", true},
		{"foo1", true},
		{"caf\u00e9", true},    // Latin small e with acute
		{"\u65e5\u672c", true}, // CJK ideographs
		{"foo\u00b2", true},    // superscript two, a number
		{"\u2167", true},       // Roman numeral eight, a number
		{"\u0661\u0662", true}, // Arabic-Indic digits
		{"foo__bar", false},    // PEP 427 escapes a run to one "_"
		{"foo___bar", false},
		{"__", false},
		{"foo bar", false},
		{"foo+bar", false},
		{"foo!bar", false},
		{"foo~", false},
		{"foo\x00", false},       // NUL
		{"foo\t", false},         // tab
		{"foo\x1f", false},       // unit separator
		{"foo\u00a0", false},     // no-break space
		{"foo\u200b", false},     // zero width space
		{"foo\u0301", false},     // combining acute accent, a mark
		{"foo\ufffd", false},     // replacement character, a symbol
		{"foo\U0001f600", false}, // emoji, a symbol
		{"foo\xff", false},       // not valid UTF-8
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filename := tt.name + "-1.0-py3-none-any.whl"
			w, err := Parse(filename)
			_, tagsErr := ParseTags(filename)
			if !tt.valid {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidWheelFilename), "want ErrInvalidWheelFilename")
				assert.Contains(t, err.Error(), "invalid project name")
				assert.Error(t, tagsErr, "ParseTags checks the name too")
				return
			}
			require.NoError(t, err)
			require.NoError(t, tagsErr)
			assert.NotEmpty(t, w.Name)
		})
	}
}
