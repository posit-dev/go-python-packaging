// SPDX-License-Identifier: Apache-2.0 OR MIT

// Package pyspace holds Python's whitespace: the characters for which
// str.isspace() is true. They are also the characters that str.strip()
// removes, and that "\s" matches in a str pattern of Python's re package.
// Go's unicode.IsSpace has all of them except U+001C to U+001F, and Go's
// regexp "\s" has only [\t\n\f\r ].
package pyspace

import (
	"strings"
	"unicode"
)

// IsSpace reports whether r is Python whitespace: a character of
// unicode.IsSpace, or U+001C to U+001F, which Python also counts because their
// bidirectional class is B or S.
func IsSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= '\x1c' && r <= '\x1f')
}

// Trim returns s without Python whitespace at its start and end, as Python's
// str.strip() does.
func Trim(s string) string {
	return strings.TrimFunc(s, IsSpace)
}

// Chars is the inside of a Go regexp character class, with no brackets, that
// matches the same characters as IsSpace. Use Class in place of Python's "\s",
// and "[^" + Chars + "...]" in place of "[^\s...]".
const Chars = `\t\n\v\f\r \x{1c}-\x{1f}\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// Class is a Go regexp character class that matches one Python whitespace
// character, as "\s" does in Python.
const Class = "[" + Chars + "]"
