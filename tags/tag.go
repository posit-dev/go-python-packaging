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

// ParseTag parses one PEP 425 tag component, expanding dot-compressed
// alternatives across all three fields as a full Cartesian product. It returns
// an error that wraps ErrInvalidTag if the product has more than 10,000 tags.
func ParseTag(s string) ([]Tag, error) {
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
	// Divide instead of multiply, so no product can overflow int, also where
	// int is 32 bits. splitField gives at least one value for each field.
	if len(abis) > maxTags/len(interps) ||
		len(plats) > maxTags/(len(interps)*len(abis)) {
		return nil, fmt.Errorf("%w: more than %d tags", ErrInvalidTag, maxTags)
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
