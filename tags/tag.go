// SPDX-License-Identifier: Apache-2.0 OR MIT
package tags

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidTag is returned by ParseTag for a malformed tag component.
var ErrInvalidTag = errors.New("invalid PEP 425 tag")

// Tag is a single PEP 425 (interpreter, abi, platform) triple.
type Tag struct {
	Interpreter string
	ABI         string
	Platform    string
}

func (t Tag) String() string { return t.Interpreter + "-" + t.ABI + "-" + t.Platform }

// maxTags is the maximum number of tags that ParseTag returns. The product of
// the three fields grows with the cube of the input length, so without a
// limit a 1.2 KB tag gives 8 million tags. Real wheels have a few dozen.
const maxTags = 10_000

// maxSplitTagLen is the longest tag that ParseTag splits before it counts
// its values. A split of a short tag allocates little, so ParseTag counts the
// values after the split, from the split itself. A longer tag can hold many
// dots, so ParseTag counts them first, and a tag over maxTags allocates
// nothing. The count reads the tag four more times, which made ParseTag about
// 18% slower on real tags. Real tags are well under 4 KiB.
const maxSplitTagLen = 4096

// ParseTag parses one PEP 425 tag component, expanding dot-compressed
// alternatives across all three fields as a full Cartesian product. It returns
// an error that wraps ErrInvalidTag if the product has more than 10,000 tags.
//
// The fields are returned with ASCII letters in lower case, as packaging's Tag
// stores them, so "PY3-NONE-ANY" gives the tag py3-none-any.
func ParseTag(s string) ([]Tag, error) {
	if len(s) > maxSplitTagLen {
		// Count before splitting: before, a 1 MB field of dots made a slice
		// of 18 MB first. Each field has one value more than it has dots.
		if strings.Count(s, "-") != 2 {
			return nil, ErrInvalidTag
		}
		i, rest, _ := strings.Cut(s, "-")
		a, p, _ := strings.Cut(rest, "-")
		if tooManyTags(strings.Count(i, ".")+1, strings.Count(a, ".")+1, strings.Count(p, ".")+1) {
			return nil, errTooManyTags()
		}
	}
	// Lowercase the whole tag once, before the split. Most values are shorter
	// than 8 bytes, so a pass over each value cannot use the 8-byte search in
	// asciiLower. That made ParseTag about 14% slower than main, not 5%.
	// asciiLower does not change "-" or ".", so the split gives the same
	// values.
	s = asciiLower(s)
	parts := strings.Split(s, "-")
	if len(parts) != 3 {
		return nil, ErrInvalidTag
	}
	interps, err := splitField(parts[0])
	if err != nil {
		return nil, err
	}
	abis, err := splitField(parts[1])
	if err != nil {
		return nil, err
	}
	plats, err := splitField(parts[2])
	if err != nil {
		return nil, err
	}
	if tooManyTags(len(interps), len(abis), len(plats)) {
		return nil, errTooManyTags()
	}
	out := make([]Tag, 0, len(interps)*len(abis)*len(plats))
	for _, i := range interps {
		for _, a := range abis {
			for _, p := range plats {
				out = append(out, Tag{i, a, p})
			}
		}
	}
	return out, nil
}

// tooManyTags reports whether the product of ni, na and np, each at least 1,
// is more than maxTags. It divides instead of multiplies, so no product can
// overflow int, also where int is 32 bits.
func tooManyTags(ni, na, np int) bool {
	return na > maxTags/ni || np > maxTags/(ni*na)
}

func errTooManyTags() error {
	return fmt.Errorf("%w: more than %d tags", ErrInvalidTag, maxTags)
}

func splitField(f string) ([]string, error) {
	if f == "" {
		return nil, ErrInvalidTag
	}
	elems := strings.Split(f, ".")
	for _, e := range elems {
		if e == "" {
			return nil, ErrInvalidTag
		}
	}
	return elems, nil
}

// asciiLower returns s with ASCII letters in lower case. It returns s itself,
// with no allocation, when s has no upper-case ASCII letter, which is true of
// nearly every real tag. Other bytes are not changed: a tag with a non-ASCII
// character matches no generated tag either way.
//
// The search for the first upper-case letter reads 8 bytes at a time. A
// search of one byte at a time made ParseTag about 20% slower than main on
// real tags. This search makes it about 5% slower.
func asciiLower(s string) string {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		// The compiler combines these loads into one 8-byte load.
		x := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if hasUpper8(x) {
			break
		}
	}
	for i < len(s) && (s[i] < 'A' || s[i] > 'Z') {
		i++
	}
	if i == len(s) {
		return s
	}
	b := []byte(s)
	for ; i < len(b); i++ {
		if 'A' <= b[i] && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

const (
	lowBits  = 0x0101010101010101 // 0x01 in each byte
	highBits = 0x8080808080808080 // 0x80 in each byte
)

// hasUpper8 reports whether one of the 8 bytes of x is an ASCII upper-case
// letter, 'A' to 'Z'.
//
// t is x with the high bit of each byte cleared, so each byte of t is at most
// 0x7F. An addition of at most 0x3F to such a byte gives at most 0xBE, so no
// carry goes into the next byte. In ge, the high bit of a byte is set when
// the byte of t is at least 'A'. In gt, it is set when the byte of t is more
// than 'Z'. The result needs a byte with the high bit set in ge, clear in gt,
// and clear in x. The last condition rejects bytes of 0x80 and more.
func hasUpper8(x uint64) bool {
	t := x &^ highBits
	ge := t + lowBits*(0x80-'A')
	gt := t + lowBits*(0x80-'Z'-1)
	return ge&^gt&^x&highBits != 0
}
