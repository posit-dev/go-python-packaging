// SPDX-License-Identifier: Apache-2.0 OR MIT

// Package errtext shortens input text that an error message shows, so one
// long input cannot make a very large error. It also escapes control
// characters, so an input cannot write a raw newline or a terminal escape
// sequence into an error message.
package errtext

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxLen is the maximum number of bytes of input text that an error shows.
// The limit applies to the input bytes, before Cut escapes them, so the
// escaped text can be longer than MaxLen bytes.
const MaxLen = 200

// Cut returns input s with its control characters escaped, and adds no
// quotes. When s is longer than MaxLen bytes, Cut uses only its first MaxLen
// bytes, followed by "..." and followed by the input's length.
//
// Cut escapes the characters that strconv.Quote escapes, in the same way:
// C0 controls (such as "\n", "\r", and "\t"), DEL, C1 controls, other
// characters that are not printable, and bytes that are not valid UTF-8.
// Printable text, non-ASCII letters included, is not changed. Cut does not
// escape '"' or '\\', so the result is for a person to read, not to parse.
func Cut(s string) string {
	if len(s) <= MaxLen {
		return Escape(s)
	}
	return fmt.Sprintf("%s... (%d bytes)", Escape(s[:cutIndex(s)]), len(s))
}

// Quote is like Cut, but quotes the text like %q.
func Quote(s string) string {
	if len(s) <= MaxLen {
		return strconv.Quote(s)
	}
	return fmt.Sprintf("%s... (%d bytes)", strconv.Quote(s[:cutIndex(s)]), len(s))
}

// Escape returns s with its control characters escaped as Cut escapes them,
// but does not limit the length. It returns s itself, with no allocation,
// when there is nothing to escape.
func Escape(s string) string {
	if !needsEscape(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			// Not valid UTF-8: strconv.Quote writes the byte as \xHH.
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case strconv.IsPrint(r):
			b.WriteString(s[i : i+size])
		default:
			// strconv.QuoteRune escapes r as strconv.Quote does; remove
			// its single quotes.
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
		}
		i += size
	}
	return b.String()
}

// needsEscape reports whether Escape changes s.
func needsEscape(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f {
			return true
		} else if c >= utf8.RuneSelf {
			// Non-ASCII: check each character from here.
			for _, r := range s[i:] {
				// A valid U+FFFD is printable; an invalid byte also decodes
				// as U+FFFD, so check validity separately.
				if r != utf8.RuneError && !strconv.IsPrint(r) {
					return true
				}
			}
			return !utf8.ValidString(s[i:])
		}
	}
	return false
}

// cutIndex returns where to cut s: MaxLen, or less so that a multi-byte
// character is not cut in two. s must be longer than MaxLen.
//
// A character is at most utf8.UTFMax bytes, so the cut moves back at most
// utf8.UTFMax-1 bytes. If there is no character start in that range, the bytes
// are not valid UTF-8 and the cut splits no character. Without this limit, a
// long run of continuation bytes moves the cut to 0, and the error shows none
// of the input.
func cutIndex(s string) int {
	i := MaxLen
	for i > MaxLen-(utf8.UTFMax-1) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}
