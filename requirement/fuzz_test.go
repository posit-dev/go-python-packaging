// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/requirement"
)

func FuzzParse(f *testing.F) {
	fuzzseed.Add(f,
		"requests",
		"requests>=2.0",
		"requests [security,tests] >= 2.8.1, == 2.8.* ; python_version < \"2.7\"",
		"name@ http://foo.com",
		"name @ https://example.com/pkg.whl ; os_name == \"posix\"",
		"name @ git+https://example.com/repo.git@v1.0#egg=name;foo",
		"Foo_Bar.baz[Extra_One]~=1.4.2",
		"pip (>=20.0)",
		"name===arbitrary-string",
		"name>=1.0.dev0,!=1.1.*,<2",
		"torch==2.4.0+cu121",
		"name[]",
		"name; extra == 'test'",
	)
	f.Add("name" + strings.Repeat("[a", 5000))
	f.Add("name" + strings.Repeat(">=1,", 5000) + ">=1")
	f.Add("name; " + strings.Repeat("(", 5000) + `os_name == "a"` + strings.Repeat(")", 5000))

	// Inputs the fuzzer found that failed before they were fixed.
	f.Add("0[00_]")
	f.Add("0>1.0||*")
	f.Add("0===a||b")

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		r, err := requirement.Parse(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			if !errors.Is(err, requirement.ErrInvalidRequirement) {
				t.Fatalf("Parse(%q) error does not wrap ErrInvalidRequirement: %v", in, err)
			}
			return
		}
		if r.Name == "" {
			t.Fatalf("Parse(%q) returned no error and an empty name", in)
		}
		rendered := r.String()
		again, err := requirement.Parse(rendered)
		if err != nil {
			t.Fatalf("Parse(%q).String() = %q, which does not parse: %v", in, rendered, err)
		}
		if got := again.String(); got != rendered {
			t.Fatalf("round trip of %q: %q, then %q", in, rendered, got)
		}
		if again.Name != r.Name ||
			again.URL != r.URL ||
			!slices.Equal(again.Extras, r.Extras) ||
			again.Specifiers.String() != r.Specifiers.String() ||
			again.Marker.String() != r.Marker.String() {
			t.Fatalf("round trip of %q changed a field:\n first: %#v\nsecond: %#v", in, r, again)
		}
	})
}
