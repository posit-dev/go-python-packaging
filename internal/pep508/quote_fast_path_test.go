// SPDX-License-Identifier: Apache-2.0 OR MIT

package pep508

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

// slowQuoteLiteral is quoteLiteral without its plainLiteral fast path.
func slowQuoteLiteral(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = escapeLineBreaks(v)
	switch {
	case !strings.Contains(v, `"`):
		return `"` + v + `"`
	case !strings.Contains(v, "'"):
		return "'" + v + "'"
	default:
		return `"` + strings.ReplaceAll(v, `"`, `\x22`) + `"`
	}
}

// slowEscapeLineBreaks is escapeLineBreaks without its fast path.
func slowEscapeLineBreaks(v string) string {
	var b strings.Builder
	for i, r := range v {
		esc, isBreak := lineBreakEscapes[r]
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(v[i:], string(utf8.RuneError)):
			b.WriteByte(v[i])
		case isBreak:
			b.WriteString(esc)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// The fast paths in quoteLiteral and escapeLineBreaks must not change any
// result: each input is quoted as the slow path quotes it.
func TestQuoteLiteral_FastPathMatchesSlowPath(t *testing.T) {
	pieces := []string{
		"a", "0", " ", "~", "#", "-", "'", "\"", "\\", "\t", "\n", "\r", "\v",
		"\x1c", "\x1f", "\x00", "\x7f", "\u0085", "\u00a0", "\u2028", "\u00e9",
		"\xff", "\xc2", "\xe2\x80",
	}
	inputs := []string{""}
	for _, a := range pieces {
		inputs = append(inputs, a)
		for _, b := range pieces {
			inputs = append(inputs, a+b)
			for _, c := range pieces {
				inputs = append(inputs, a+b+c)
			}
		}
	}
	for _, v := range inputs {
		if got, want := quoteLiteral(v), slowQuoteLiteral(v); got != want {
			t.Errorf("quoteLiteral(%q) = %q, want %q", v, got, want)
		}
		if got, want := escapeLineBreaks(v), slowEscapeLineBreaks(v); got != want {
			t.Errorf("escapeLineBreaks(%q) = %q, want %q", v, got, want)
		}
	}
	for _, v := range []string{"", "posix", "3.8", "a b", "x86_64", "it's", "~=1"} {
		assert.True(t, plainLiteral(v), "%q", v)
	}
	for _, v := range []string{`a"b`, `a\b`, "a\tb", "a\x7f", "caf\u00e9"} {
		assert.False(t, plainLiteral(v), "%q", v)
	}
}
