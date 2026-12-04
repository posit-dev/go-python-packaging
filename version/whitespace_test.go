// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pythonWhitespace is each character that Python's "\s" matches on a str,
// beyond the [\t\n\r ] that Go's \s and Python's share. packaging's Version
// and Specifier patterns allow "\s" around a version and around a specifier.
var pythonWhitespace = map[string]string{
	"vertical tab":                     "\v",
	"form feed":                        "\f",
	"file separator U+001C":            "\x1c",
	"group separator U+001D":           "\x1d",
	"record separator U+001E":          "\x1e",
	"unit separator U+001F":            "\x1f",
	"next line U+0085":                 "\u0085",
	"no-break space U+00A0":            "\u00a0",
	"ogham space mark U+1680":          "\u1680",
	"en quad U+2000":                   "\u2000",
	"hair space U+200A":                "\u200a",
	"line separator U+2028":            "\u2028",
	"paragraph separator U+2029":       "\u2029",
	"narrow no-break space U+202F":     "\u202f",
	"medium mathematical space U+205F": "\u205f",
	"ideographic space U+3000":         "\u3000",
}

// otherControls are characters that are not whitespace for Python, so
// packaging rejects them around a version or a specifier. A "===" value can
// hold them, because its pattern is only "not whitespace".
var otherControls = map[string]string{
	"NUL":                     "\x00",
	"start of heading":        "\x01",
	"start of text":           "\x02",
	"enquiry":                 "\x05",
	"bell":                    "\x07",
	"backspace":               "\x08",
	"shift out":               "\x0e",
	"data link escape":        "\x10",
	"substitute":              "\x1a",
	"escape":                  "\x1b",
	"delete":                  "\x7f",
	"zero width space U+200B": "\u200b",
	"byte order mark U+FEFF":  "\ufeff",
}

// Each expected result was checked against packaging 21.0, as vendored in
// pip 21.2.4: Version(...) and Specifier(...). Current packaging uses the
// same "\s" patterns for both.
func TestParse_PythonWhitespace(t *testing.T) {
	for name, c := range pythonWhitespace {
		t.Run(name, func(t *testing.T) {
			v, err := Parse(c + "1.0" + c)
			require.NoError(t, err, "whitespace around a version is allowed")
			assert.Equal(t, "1.0", v.String())

			_, err = Parse("1" + c + ".0")
			assert.Error(t, err, "whitespace inside a version is not allowed")

			s, err := NewSpecifier(c + ">=" + c + "1.0" + c)
			require.NoError(t, err, "whitespace around a specifier and after its operator is allowed")
			assert.Equal(t, ">=1.0", s.String())

			s, err = NewSpecifier("===" + c + "x")
			require.NoError(t, err)
			assert.Equal(t, "===x", s.String())

			_, err = NewSpecifier("===x" + c + "y")
			assert.Error(t, err, "a === value ends at whitespace")

			// packaging's SpecifierSet removes Python whitespace from each
			// comma-separated item.
			ss, err := NewSpecifiers(">=1.0," + c + "<2.0" + c)
			require.NoError(t, err)
			assert.Equal(t, "<2.0,>=1.0", sortedSpecifiers(t, ss))
		})
	}
}

func TestParse_OtherControlCharacters(t *testing.T) {
	for name, c := range otherControls {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(c + "1.0")
			assert.Error(t, err, "before a version")
			_, err = Parse("1.0" + c)
			assert.Error(t, err, "after a version")
			_, err = Parse("1" + c + ".0")
			assert.Error(t, err, "inside a version")

			_, err = NewSpecifier(">=" + c + "1.0")
			assert.Error(t, err, "between the operator and the version")
			_, err = NewSpecifier(">=1.0" + c)
			assert.Error(t, err, "after the specifier")

			s, err := NewSpecifier("===" + c + "x")
			require.NoError(t, err, "a === value can hold a character that is not whitespace")
			assert.Equal(t, "==="+c+"x", s.String())
		})
	}
}

// A "||" segment that holds only Python whitespace is empty, like a segment
// with only spaces. "||" is this package's own syntax, so packaging has no
// answer here; the rule matches the comma rule above.
func TestNewSpecifiers_SegmentOfPythonWhitespace(t *testing.T) {
	for name, c := range pythonWhitespace {
		t.Run(name, func(t *testing.T) {
			_, err := NewSpecifiers(">=1.0||" + c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "empty || segment")

			ss, err := NewSpecifiers(c)
			require.NoError(t, err, "only whitespace is the universal set")
			assert.Equal(t, "", ss.String())
		})
	}
}

// sortedSpecifiers returns the specifiers of ss, which has one group, in
// String() order: this package does not sort, so sort here to compare.
func sortedSpecifiers(t *testing.T, ss Specifiers) string {
	t.Helper()
	groups := ss.orGroups()
	require.Len(t, groups, 1)
	parts := make([]string, len(groups[0]))
	for i, s := range groups[0] {
		parts[i] = s.String()
	}
	if len(parts) == 2 && parts[0] > parts[1] {
		parts[0], parts[1] = parts[1], parts[0]
	}
	out := parts[0]
	for _, p := range parts[1:] {
		out += "," + p
	}
	return out
}
