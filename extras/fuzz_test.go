// SPDX-License-Identifier: Apache-2.0 OR MIT

package extras_test

import (
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/extras"
	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/packagename"
)

func FuzzNormalize(f *testing.F) {
	fuzzseed.Add(f, "Foo_Bar", "a.b__c", "A---B", "..foo..", "tests", "Dev.Extra_Name", "Security")

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		got := extras.Normalize(in)
		fuzzseed.Within(t, start, in)
		if again := extras.Normalize(got); again != got {
			t.Fatalf("not idempotent: Normalize(%q) = %q, then %q", in, got, again)
		}
		if p := packagename.Normalize(in); p != got {
			t.Fatalf("extras.Normalize(%q) = %q but packagename.Normalize = %q", in, got, p)
		}
		if strings.ContainsAny(got, "_.") || strings.Contains(got, "--") {
			t.Fatalf("Normalize(%q) = %q still has separators to collapse", in, got)
		}
	})
}
