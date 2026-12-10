// SPDX-License-Identifier: Apache-2.0 OR MIT

package wheelname

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The project name of a wheel filename may hold only ASCII letters and
// digits, "_" and ".", must start and end with a letter or digit, and must not
// hold "__". This is the PEP 427 escaped form of a valid PEP 508 name.
// packaging's parse_wheel_filename is less strict: it allows any Python word
// character, so it accepts the rows marked "packaging accepts".
func TestParse_ProjectName(t *testing.T) {
	tests := []struct {
		name  string
		valid bool
	}{
		{"foo", true},
		{"Foo_Bar", true},
		{"foo.bar", true},
		{"foo1", true},
		{"a", true},
		{"1", true},
		{"A.b_C9", true},
		{"foo..bar", true},
		{"foo_", false},         // packaging and requirement.Parse accept
		{"_foo", false},         // packaging accepts
		{".foo", false},         // packaging accepts
		{"foo.", false},         // packaging accepts
		{".", false},            // packaging accepts
		{"..", false},           // packaging accepts
		{"caf\u00e9", false},    // packaging accepts: Latin small e with acute
		{"\u65e5\u672c", false}, // packaging accepts: CJK ideographs
		{"foo\u00b2", false},    // packaging accepts: superscript two, a number
		{"\u2167", false},       // packaging accepts: Roman numeral eight
		{"\u0661\u0662", false}, // packaging accepts: Arabic-Indic digits
		{"foo__bar", false},     // PEP 427 escapes a run to one "_"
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

// Name is lower case but not PEP 503 normalized. A path-like name such as ".."
// is an error; before, it gave Name "..".
func TestParse_NameIsLowerCaseNotNormalized(t *testing.T) {
	w, err := Parse("Foo.Bar_Baz-1.0-py3-none-any.whl")
	require.NoError(t, err)
	assert.Equal(t, "foo.bar_baz", w.Name)

	for _, filename := range []string{
		"..-1.0-py3-none-any.whl",
		"._x-1.0-py3-none-any.whl",
		"x_-1.0-py3-none-any.whl",
	} {
		_, err := Parse(filename)
		assert.ErrorIs(t, err, ErrInvalidWheelFilename, filename)
		_, err = ParseTags(filename)
		assert.ErrorIs(t, err, ErrInvalidWheelFilename, filename)
	}
}

// The tags of a wheel filename are lower case, as in packaging.
func TestParse_TagsAreLowerCase(t *testing.T) {
	w, err := Parse("x-1.0-PY3-NONE-ANY.whl")
	require.NoError(t, err)
	require.Len(t, w.Tags, 1)
	assert.Equal(t, "py3-none-any", w.Tags[0].String())
}
