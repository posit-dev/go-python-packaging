// SPDX-License-Identifier: Apache-2.0 OR MIT

package wheelname_test

import (
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/tags"
	"github.com/posit-dev/go-python-packaging/wheelname"
)

func FuzzParse(f *testing.F) {
	fuzzseed.Add(f,
		"numpy-1.26.0-cp311-cp311-manylinux_2_17_x86_64.whl",
		"foo-1.0-1-py2.py3-none-any.whl",
		"torch-2.4.0+cu121-cp311-cp311-linux_x86_64.whl",
		"torch-2.5.0_post1_cpu-cp39-cp39-manylinux1_x86_64.whl",
		"dcnnt-0.3.8fix-py3-none-any.whl",
		"foo-1.0-py3--any.whl",
		"foo-1.0-x-py3-none-any.whl",
		"too-few-py3-none-any.whl",
		"Foo_Bar-1.0-cp36.cp37-abi3-manylinux1_x86_64.manylinux2010_x86_64.whl",
		"pkg-1.0-123abc-py3-none-any.whl",
	)
	alts := strings.Repeat("a.", 29) + "a"
	f.Add("foo-1.0-" + alts + "-" + alts + "-" + alts + ".whl")

	// Inputs the fuzzer found that failed before they were fixed.
	f.Add("-0-0-0-0.whl")

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		w, err := wheelname.Parse(in)
		wt, errTags := wheelname.ParseTags(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			return
		}
		if w.Name == "" {
			t.Fatalf("Parse(%q) returned no error and an empty name", in)
		}
		if len(w.Tags) == 0 {
			t.Fatalf("Parse(%q) returned no error and no tags", in)
		}
		if w.Version.String() == "" {
			t.Fatalf("Parse(%q) returned no error and an empty version", in)
		}
		if errTags != nil {
			t.Fatalf("Parse(%q) succeeded but ParseTags failed: %v", in, errTags)
		}
		if wt.Name != w.Name || wt.Build != w.Build || !sameTags(wt.Tags, w.Tags) {
			t.Fatalf("Parse(%q) and ParseTags disagree:\n%#v\n%#v", in, w, wt)
		}
	})
}

func sameTags(a, b []tags.Tag) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// FuzzCompareBuildTags checks that CompareBuildTags is antisymmetric and
// orders the leading numbers by value, as PEP 427's (int, str) tuple does.
func FuzzCompareBuildTags(f *testing.F) {
	f.Add("", "1")
	f.Add("1", "2")
	f.Add("10", "9")
	f.Add("1a", "1b")
	f.Add("01", "1")
	f.Add("abc", "0abc")
	f.Add("18446744073709551616", "1")

	// Inputs the fuzzer found that failed before they were fixed.
	f.Add("99999999999999999999a", "99999999999999999998b")
	f.Add("18446744073709551616", "9223372036854775807")

	f.Fuzz(func(t *testing.T, a, b string) {
		ab, ba := wheelname.CompareBuildTags(a, b), wheelname.CompareBuildTags(b, a)
		if ab != -ba {
			t.Fatalf("CompareBuildTags(%q, %q) = %d but reversed = %d", a, b, ab, ba)
		}
		if a == "" || b == "" {
			return
		}
		an, bn := leadingInt(a), leadingInt(b)
		if c := an.Cmp(bn); c != 0 && c != ab {
			t.Fatalf("CompareBuildTags(%q, %q) = %d, but the leading numbers compare as %d", a, b, ab, c)
		}
	})
}

func leadingInt(s string) *big.Int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n := new(big.Int)
	n.SetString(s[:i], 10) // "" leaves n at 0
	return n
}
