// SPDX-License-Identifier: Apache-2.0 OR MIT

package tags

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// field returns n dot-separated values: "<prefix>0.<prefix>1...".
func field(prefix string, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return strings.Join(parts, ".")
}

// overflowTag has 2^21 values in each of its three fields, about 12 MB.
var overflowTag = func() string {
	f := strings.Repeat("a.", 1<<21-1) + "a"
	return f + "-" + f + "-" + f
}()

func TestParseTag_Limit(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// wantTags is the number of tags on success. Zero means an error.
		wantTags int
	}{
		{
			name:     "100 x 100 x 1 is at the limit",
			input:    field("py", 100) + "-" + field("abi", 100) + "-any",
			wantTags: maxTags,
		},
		{
			name:     "1 x 1 x 10,000 is at the limit",
			input:    "py3-none-" + field("plat", maxTags),
			wantTags: maxTags,
		},
		{
			name:  "73 x 137 x 1 is 10,001, one over the limit",
			input: field("py", 73) + "-" + field("abi", 137) + "-any",
		},
		{
			name:  "1 x 1 x 10,001 is one over the limit",
			input: "py3-none-" + field("plat", maxTags+1),
		},
		{
			// Found by hand: 200 x 200 x 200 is 8 million tags from 1.2 KB.
			name:  "three short fields with many values",
			input: strings.Repeat("a.", 199) + "a-" + strings.Repeat("b.", 199) + "b-" + strings.Repeat("c.", 199) + "c",
		},
		{
			// The first two fields alone pass the limit, so the product of all
			// three is never computed.
			name:  "first two fields are over the limit",
			input: field("py", 1000) + "-" + field("abi", 1000) + "-" + field("p", 1000),
		},
		{
			// 2^21 values in each field make 2^63 tags, which wraps to a
			// negative int64. A check that multiplies all three counts
			// passes it, and make then panics.
			name:  "product of all three fields overflows int64",
			input: overflowTag,
		},
		{
			// 2^16 x 2^16 is 2^32, which wraps to 0 in a 32-bit int. A check
			// that multiplies the first two counts passes it there.
			name:  "product of the first two fields overflows int32",
			input: field("py", 1<<16) + "-" + field("abi", 1<<16) + "-any",
		},
		{
			name:     "a real compressed tag is unchanged",
			input:    "cp38.cp39.cp310-abi3-manylinux_2_17_x86_64.manylinux2014_x86_64",
			wantTags: 6,
		},
	}

	// ParseTag must stop before it makes the tags. This checks the bytes that
	// ParseTag allocates, not the time, because a time limit depends on the
	// speed of the machine. The largest row ("product of all three fields
	// overflows int64") allocated about 101 MB to split its 6 million values,
	// before ParseTag counted the dots first. Now a long tag over the limit
	// allocates almost nothing, a tag of at most maxSplitTagLen bytes over
	// the limit about 10 KB to split, and a tag at the limit about 1 MB.
	// Without the limit, "three short fields with many values" makes 8
	// million tags, about 400 MB.
	const maxAlloc = 4 << 20

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []Tag
			var err error
			allocbudget.CheckMaxBytes(t, maxAlloc, func() { got, err = ParseTag(tt.input) })
			if tt.wantTags == 0 {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidTag), "want ErrInvalidTag")
				assert.Contains(t, err.Error(), "more than 10000 tags")
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Len(t, got, tt.wantTags)
		})
	}
}

// An error for a platform tag cuts the tag, as errtext.Quote does. Before, it
// quoted the whole tag: a 1 MB tag gave a 4 MB error, and IsCompatibleOrNewer
// made one for each tag that did not match, and then dropped it.
func TestPlatformTagErrorText_IsCut(t *testing.T) {
	long := strings.Repeat("\x00", 1<<20)
	// The reason after the tag cuts the value too: the architecture of the
	// PEP 600 form, and the architecture and alias of the legacy form. Such an
	// error quotes the tag and one or two values from it, each cut to
	// errtext.MaxLen bytes, and a quoted "\x00" is 4 bytes. So the limit is
	// 4 KiB, not 1 KiB. Before, these errors were 4 MB.
	for _, tag := range []string{
		"manylinux_" + long,
		"manylinux_2_17_" + long,
		"manylinux2014_" + long,
		"manylinux" + long + "_x86_64",
	} {
		_, err := BaselinesFor(tag)
		require.ErrorIs(t, err, ErrInvalidTag)
		assert.Less(t, len(err.Error()), 4096)
	}

	_, _, _, err := parseMacosPlatformTag("macosx_" + long)
	require.ErrorIs(t, err, ErrInvalidTag)
	assert.Less(t, len(err.Error()), 1024)
}

// ParseTag counts the values of a tag longer than maxSplitTagLen before it
// splits the tag, and the values of a shorter tag after. The two give the same
// result. Each case is padded to maxSplitTagLen bytes and to one byte more.
func TestParseTag_SameResultEitherSideOfSplitLen(t *testing.T) {
	// pad makes tag n bytes long: it lengthens the last value of the tag.
	pad := func(tag string, n int) string { return tag + strings.Repeat("x", n-len(tag)) }
	for _, tag := range []string{
		"py3-none-any",
		"cp38.cp39.cp310-abi3-manylinux_2_17_x86_64.manylinux2014_x86_64",
		field("py", 73) + "-" + field("abi", 137) + "-any",  // 10,001 tags
		field("py", 100) + "-" + field("abi", 100) + "-any", // 10,000 tags
		"py3-none-any-x",
		"py3-none",
		"py3..cp3-none-any",
		"py3--any",
	} {
		short, long := pad(tag, maxSplitTagLen), pad(tag, maxSplitTagLen+1)
		shortTags, shortErr := ParseTag(short)
		longTags, longErr := ParseTag(long)
		name := tag[:min(len(tag), 30)]
		assert.Len(t, longTags, len(shortTags), name)
		if shortErr == nil {
			assert.NoError(t, longErr, name)
			continue
		}
		require.Error(t, longErr, name)
		assert.Equal(t, shortErr.Error(), longErr.Error(), name)
		assert.True(t, errors.Is(longErr, ErrInvalidTag), name)
	}
}
