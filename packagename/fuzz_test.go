// SPDX-License-Identifier: Apache-2.0 OR MIT

package packagename_test

import (
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/packagename"
)

func FuzzNormalize(f *testing.F) {
	fuzzseed.Add(f, "Foo_Bar", "a.b__c", "A---B", "..foo..", "requests", "zope.interface", "Django-REST_framework")

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		got := packagename.Normalize(in)
		fuzzseed.Within(t, start, in)
		if again := packagename.Normalize(got); again != got {
			t.Fatalf("not idempotent: Normalize(%q) = %q, then %q", in, got, again)
		}
		if strings.ContainsAny(got, "_.") || strings.Contains(got, "--") {
			t.Fatalf("Normalize(%q) = %q still has separators to collapse", in, got)
		}
		if strings.ToLower(got) != got && strings.ToValidUTF8(got, "") == got {
			t.Fatalf("Normalize(%q) = %q is not lower case", in, got)
		}
	})
}
