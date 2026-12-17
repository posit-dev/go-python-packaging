// SPDX-License-Identifier: Apache-2.0 OR MIT
package tags

import (
	"strings"
	"testing"
)

// hasUpper8 must agree with a byte-at-a-time check for each byte value at
// each of the 8 positions. The fill bytes are next to the edges of the range
// 'A' to 'Z', and next to the high bit, where a carry or a wrong mask fails.
func TestHasUpper8(t *testing.T) {
	isUpper := func(c byte) bool { return 'A' <= c && c <= 'Z' }
	for _, fill := range []byte{0x00, '@', '[', 'a', 'z', 0x7F, 0x80, 0xC0, 0xDB, 0xFF} {
		for pos := 0; pos < 8; pos++ {
			for v := 0; v < 256; v++ {
				var buf [8]byte
				for i := range buf {
					buf[i] = fill
				}
				buf[pos] = byte(v)
				var x uint64
				want := false
				for i, c := range buf {
					x |= uint64(c) << (8 * i)
					want = want || isUpper(c)
				}
				if got := hasUpper8(x); got != want {
					t.Fatalf("hasUpper8(% x) = %v, want %v", buf, got, want)
				}
			}
		}
	}
}

// asciiLower must change only 'A' to 'Z', for each length around the 8-byte
// blocks and each position of the first upper-case letter.
func TestASCIILower(t *testing.T) {
	ref := func(s string) string {
		b := []byte(s)
		for i, c := range b {
			if 'A' <= c && c <= 'Z' {
				b[i] = c + 'a' - 'A'
			}
		}
		return string(b)
	}
	for n := 0; n <= 25; n++ {
		base := strings.Repeat("a-.\x80\xff@[z", 4)[:n]
		if got := asciiLower(base); got != base {
			t.Fatalf("asciiLower(%q) = %q, want it unchanged", base, got)
		}
		for pos := 0; pos < n; pos++ {
			for _, c := range []byte{'A', 'M', 'Z'} {
				b := []byte(base)
				b[pos] = c
				b[n-1-pos] = 'Q' // a second upper-case letter, at the mirror of pos
				in := string(b)
				if got, want := asciiLower(in), ref(in); got != want {
					t.Fatalf("asciiLower(%q) = %q, want %q", in, got, want)
				}
			}
		}
	}
}
