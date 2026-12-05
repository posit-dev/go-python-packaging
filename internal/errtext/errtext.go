// SPDX-License-Identifier: Apache-2.0 OR MIT

// Package errtext shortens input text that an error message shows, so one
// long input cannot make a very large error.
package errtext

import (
	"fmt"
	"strconv"
	"unicode/utf8"
)

// MaxLen is the maximum number of bytes of input text that an error shows.
const MaxLen = 200

// Cut returns input s unchanged when it is less than or equal to MaxLen bytes. A longer s is cut
// to its first MaxLen bytes, followed by "..." and followed by the input's length.
func Cut(s string) string {
	if len(s) <= MaxLen {
		return s
	}
	return fmt.Sprintf("%s... (%d bytes)", s[:cutIndex(s)], len(s))
}

// Quote is like Cut, but quotes the text like %q.
func Quote(s string) string {
	if len(s) <= MaxLen {
		return strconv.Quote(s)
	}
	return fmt.Sprintf("%s... (%d bytes)", strconv.Quote(s[:cutIndex(s)]), len(s))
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
