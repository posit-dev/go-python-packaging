// SPDX-License-Identifier: Apache-2.0 OR MIT

package tags_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/tags"
)

func FuzzParseTag(f *testing.F) {
	fuzzseed.Add(f,
		"cp311-cp311-manylinux_2_17_x86_64",
		"cp36.cp37-abi3-manylinux1_x86_64.manylinux2010_x86_64",
		"cp36.cp37-abi3.abi4-manylinux1_x86_64",
		"py2.py3-none-any",
		"cp313t-cp313t-musllinux_1_2_aarch64",
		"pp310-pypy310_pp73-macosx_11_0_arm64",
		"cp312-cp312-win_amd64",
		"py3--any",
		"a-b-c-d",
	)
	alts := strings.Repeat("a.", 29) + "a"
	f.Add(alts + "-" + alts + "-" + alts)

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		got, err := tags.ParseTag(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			if !errors.Is(err, tags.ErrInvalidTag) {
				t.Fatalf("ParseTag(%q) error is not ErrInvalidTag: %v", in, err)
			}
			return
		}
		if len(got) == 0 {
			t.Fatalf("ParseTag(%q) returned no error and no tags", in)
		}
		for _, tag := range got {
			if tag.Interpreter == "" || tag.ABI == "" || tag.Platform == "" {
				t.Fatalf("ParseTag(%q) returned a tag with an empty field: %#v", in, tag)
			}
			again, err := tags.ParseTag(tag.String())
			if err != nil {
				t.Fatalf("ParseTag(%q) gave %q, which does not parse: %v", in, tag, err)
			}
			if len(again) != 1 || again[0] != tag {
				t.Fatalf("ParseTag(%q) gave %q, which parses to %v", in, tag, again)
			}
		}
	})
}
