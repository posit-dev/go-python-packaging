// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The expected results follow upstream packaging at UpstreamPackagingSHA
// (26.3.dev0). Its requirement grammar allows only space and tab between the
// parts of a requirement (WS is [ \t]+). Its specifier pattern runs on a str,
// so it allows Python's "\s" between an operator and its version, and a "==="
// value is anything up to Python whitespace, ";" or ")".

// pythonSpaceNotSpaceOrTab are the characters of Python's "\s" other than
// space and tab.
var pythonSpaceNotSpaceOrTab = map[string]string{
	"line feed":                "\n",
	"carriage return":          "\r",
	"vertical tab":             "\v",
	"form feed":                "\f",
	"unit separator U+001F":    "\x1f",
	"next line U+0085":         "\u0085",
	"no-break space U+00A0":    "\u00a0",
	"line separator U+2028":    "\u2028",
	"ideographic space U+3000": "\u3000",
}

// otherControls are characters that are not whitespace for Python.
var otherControls = map[string]string{
	"NUL":                     "\x00",
	"start of heading":        "\x01",
	"escape":                  "\x1b",
	"delete":                  "\x7f",
	"zero width space U+200B": "\u200b",
}

func allNotSpaceOrTab() map[string]string {
	all := make(map[string]string, len(pythonSpaceNotSpaceOrTab)+len(otherControls))
	for k, v := range pythonSpaceNotSpaceOrTab {
		all[k] = v
	}
	for k, v := range otherControls {
		all[k] = v
	}
	return all
}

func TestParse_ControlCharacterBetweenParts(t *testing.T) {
	for name, c := range allNotSpaceOrTab() {
		t.Run(name, func(t *testing.T) {
			for _, input := range []string{
				c + "foo",
				"foo" + c,
				"foo" + c + ">=1.0",
				"foo>=1.0" + c,
				"foo>=1.0" + c + ",<2.0",
				"foo>=1.0," + c + "<2.0",
				"foo[a" + c + "]",
				"foo[a]" + c + ">=1.0",
				"foo>=1.0" + c + "; os_name == \"a\"",
			} {
				_, err := Parse(input)
				if assert.Error(t, err, "%q", input) {
					assert.True(t, errors.Is(err, ErrInvalidRequirement), "%q: want ErrInvalidRequirement", input)
				}
			}
		})
	}
}

// Python whitespace is allowed between an operator and its version. Before,
// the U+001C to U+001F characters were an error there.
func TestParse_PythonWhitespaceAfterOperator(t *testing.T) {
	for name, c := range pythonSpaceNotSpaceOrTab {
		t.Run(name, func(t *testing.T) {
			r, err := Parse("foo>=" + c + "1.0,<" + c + c + "2.0")
			require.NoError(t, err)
			assert.Equal(t, "foo>=1.0,<2.0", r.String())

			r, err = Parse("foo===" + c + "x")
			require.NoError(t, err)
			assert.Equal(t, "foo===x", r.String())

			// A "===" value ends at whitespace, and then only space or tab
			// may follow.
			_, err = Parse("foo===x" + c + "y")
			assert.Error(t, err)
		})
	}
}

// A character that is not whitespace is part of a "===" value, and is an
// error in any other version.
func TestParse_OtherControlCharacterInVersion(t *testing.T) {
	for name, c := range otherControls {
		t.Run(name, func(t *testing.T) {
			r, err := Parse("foo===x" + c)
			require.NoError(t, err)
			assert.Equal(t, "foo===x"+c, r.String())

			_, err = Parse("foo>=" + c + "1.0")
			assert.Error(t, err)
			_, err = Parse("foo>=1" + c + ".0")
			assert.Error(t, err)
		})
	}
}

// Space and tab are allowed between the parts of a requirement.
func TestParse_SpaceAndTabBetweenParts(t *testing.T) {
	for _, c := range []string{" ", "\t", " \t "} {
		r, err := Parse(c + "foo" + c + "[a]" + c + ">=1.0" + c + "," + c + "<2.0" + c + ";" + c + "os_name == \"a\"" + c)
		require.NoError(t, err, "%q", c)
		assert.Equal(t, "foo", r.Name)
		assert.Equal(t, []string{"a"}, r.Extras)
	}
}

// A quoted marker literal can hold any character but its own quote. String()
// writes it so that it parses back the same.
func TestParse_ControlCharacterInMarkerLiteral(t *testing.T) {
	for name, c := range allNotSpaceOrTab() {
		t.Run(name, func(t *testing.T) {
			r, err := Parse("foo; os_name == \"a" + c + "b\"")
			require.NoError(t, err)

			again, err := Parse(r.String())
			require.NoError(t, err, "String() output parses again: %q", r.String())
			assert.Equal(t, r.String(), again.String())
		})
	}
}
