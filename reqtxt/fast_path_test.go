// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// fastPathPieces are short strings that the fast paths treat specially.
// fastPathInputs joins them in every order of up to three pieces.
var fastPathPieces = []string{
	"a", "Z", "0", "#", "-", ";", "@", "/", ".", " ", "\t", "\n", "\r", "\r\n",
	"\v", "\f", "\x1c", "\x1e", "\x1f", "\x00", "\x7f", "\"", "'", "\\",
	"\u0085", "\u00a0", "\u2028", "\u2029", "\u00e9",
	"\xc2", "\xe2\x80", "\xe2", "\xff", "\x85", "\xa8",
}

func fastPathInputs() []string {
	out := []string{""}
	for _, a := range fastPathPieces {
		out = append(out, a)
		for _, b := range fastPathPieces {
			out = append(out, a+b)
			for _, c := range fastPathPieces {
				out = append(out, a+b+c)
			}
		}
	}
	return out
}

// normalizeLineEndings skips lineBreaks.Replace when there is nothing to
// replace, so the two must agree on every input, also one that is not valid
// UTF-8 or that holds only part of a multi-byte line break.
func TestNormalizeLineEndings_FastPathMatchesReplacer(t *testing.T) {
	for _, s := range fastPathInputs() {
		if got, want := normalizeLineEndings(s), lineBreaks.Replace(s); got != want {
			t.Errorf("normalizeLineEndings(%q) = %q, want %q", s, got, want)
		}
	}
}

// When plainASCII is true, the full check in quoteIfNeeded must also leave s
// unchanged, so the fast path never skips a quote that is needed.
func TestPlainASCII_ImpliesNoQuotes(t *testing.T) {
	for _, s := range fastPathInputs() {
		if !plainASCII(s) {
			continue
		}
		needsQuotes := strings.ContainsAny(s, `"'\`) || strings.IndexFunc(s, isPythonSpace) >= 0 || commentStartIndex(s) >= 0
		assert.False(t, needsQuotes, "%q is plain ASCII but needs quotes", s)
	}
	for _, s := range []string{"abc", "sha256:0123abcdef", "a#b", "x-y", "1.0", "https://h/p?q=1"} {
		assert.True(t, plainASCII(s), "%q", s)
	}
	for _, s := range []string{"", "#a", "a b", "a\tb", "a\"b", "a'b", `a\b`, "a\x7f", "caf\u00e9"} {
		assert.False(t, plainASCII(s), "%q", s)
	}
}

// firstField must return the first field that strings.Fields gives.
func TestFirstField_MatchesFields(t *testing.T) {
	for _, s := range fastPathInputs() {
		want := ""
		if fields := strings.Fields(s); len(fields) > 0 {
			want = fields[0]
		}
		if got := firstField(s); got != want {
			t.Errorf("firstField(%q) = %q, want %q", s, got, want)
		}
	}
}

// hasTarSuffix compares only the last 4 bytes, so it must agree with the
// ToLower code that it replaces on every input: also with letters in upper
// case, with runes that lower to ASCII (U+212A and U+0130), and with text
// that is not valid UTF-8.
func TestHasTarSuffix_MatchesToLower(t *testing.T) {
	pieces := []string{
		"", ".", "t", "T", "a", "A", "r", "R", ".t", ".T", "ar", "AR", "aR",
		"x", "K", "İ", "é", "\xff", "\xe2", "\xe2\x80",
	}
	for _, a := range pieces {
		for _, b := range pieces {
			for _, c := range pieces {
				for _, d := range pieces {
					s := a + b + c + d
					want := strings.HasSuffix(strings.ToLower(s), ".tar")
					assert.Equal(t, want, hasTarSuffix(s), "hasTarSuffix(%q)", s)
				}
			}
		}
	}
}
