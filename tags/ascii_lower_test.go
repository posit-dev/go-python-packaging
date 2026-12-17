// SPDX-License-Identifier: Apache-2.0 OR MIT
package tags

import (
	"strings"
	"testing"
)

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
