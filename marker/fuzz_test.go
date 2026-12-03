// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker_test

import (
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/marker"
)

func FuzzParse(f *testing.F) {
	fuzzseed.Add(f,
		`python_version >= "3.8"`,
		`extra == "foo" and python_version >= "3.8"`,
		`os_name == "nt" or (sys_platform == "linux" and platform_machine == "x86_64")`,
		`python_full_version ~= "3.10.0"`,
		`"3.8" <= python_version`,
		`implementation_name === "cpython"`,
		`platform_release in "5.15"`,
		`'linux' not in sys_platform`,
		`extra == 'Foo_Bar'`,
		`python_version > '3' and python_version < '4' or os_name != 'posix'`,
		`(python_version == "2.7")`,
		`dependency_groups == "dev"`,
		`os_name == '"'`,
		`os_name == "'"`,
	)
	// Deep nesting and long chains. Nesting at the 100-level limit parses, and
	// deeper nesting returns an error (rstudio/package-manager#23020). The
	// 2M-level crash input is in nesting_test.go, not here, to keep fuzzing fast.
	f.Add(strings.Repeat("(", 100) + `os_name == "a"` + strings.Repeat(")", 100))
	f.Add(strings.Repeat("(", 5000) + `os_name == "a"` + strings.Repeat(")", 5000))
	f.Add(strings.Repeat(`os_name == "a" and `, 5000) + `os_name == "a"`)
	f.Add(strings.Repeat(`os_name == "a" or `, 5000) + `os_name == "a"`)
	f.Add(`os_name == "` + strings.Repeat("x", 1<<16) + `"`)

	// Inputs the fuzzer found that failed before they were fixed.
	f.Add(`extra!="\\"`)

	// String() wrote the invalid UTF-8 byte as U+FFFD, so the value changed.
	// The fuzzer did not find this input, because the check was too weak.
	f.Add("os_name == \"a\xffb\"")

	// String() merges a group into a parent group with the same operator. The
	// round-trip check must not fail on this.
	f.Add(`os_name == "a" or (os_name == "b" or os_name == "c")`)
	f.Add(`(os_name == "a" and os_name == "b") and os_name == "c"`)

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		m, err := marker.Parse(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			return
		}
		rendered := m.String()
		if rendered == "" {
			t.Fatalf("Parse(%q) returned no error and an empty marker", in)
		}
		again, err := marker.Parse(rendered)
		if err != nil {
			t.Fatalf("Parse(%q).String() = %q, which does not parse: %v", in, rendered, err)
		}
		if got := again.String(); got != rendered {
			t.Fatalf("round trip of %q: %q, then %q", in, rendered, got)
		}
		// Comparing the two String() outputs is not sufficient. When String()
		// changes a value, the changed value is in both outputs. SameTree
		// compares the unexported parsed trees.
		if !marker.SameTree(again, m) {
			t.Fatalf("Parse(%q).String() = %q, which parses to a different marker", in, rendered)
		}
		env := marker.Environment{}
		if a, b := m.Evaluate(env, []string{"foo"}), again.Evaluate(env, []string{"foo"}); a != b {
			t.Fatalf("Evaluate differs after round trip of %q: %v, then %v", in, a, b)
		}
		_, _ = m.EvaluateUndecidable(env, nil)
	})
}
