// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
)

// Benchmarks and allocation budgets for the hot paths of this package. The
// budget tests run in CI and fail on any change in allocations; the
// benchmarks are for comparing a branch with main (see CLAUDE.md,
// "Performance").

// benchRequirements are requirements of common shapes. parse and str are
// the allocation budgets of Parse and of String. The str budget of a
// requirement with a marker includes one allocation for the strings.Builder
// of the marker's String: see benchMarkers in package marker.
var benchRequirements = []struct {
	name, in   string
	parse, str float64
}{
	{name: "name only", in: "pyyaml", parse: 4, str: 1},
	// The parse counts of the rows with specifiers went down by 1 when
	// version.NewSpecifiers stopped building a slice of the "||" segments.
	{name: "version", in: "numpy>=1.20", parse: 31, str: 3},
	{name: "extras and versions", in: "requests[security,socks]>=2.8.1,==2.8.*", parse: 73, str: 5},
	{name: "marker", in: `requests>=2.8.1; python_version < "2.7"`, parse: 58, str: 7},
	{
		name:  "nested marker",
		in:    `django>=3.2,<4.0; python_version >= "3.8" and (os_name == "posix" or sys_platform == "win32")`,
		parse: 134, str: 7,
	},
	{name: "URL", in: "foo @ https://example.com/foo-1.0.tar.gz", parse: 13, str: 2},
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, r := range benchRequirements {
			if _, err := Parse(r.in); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkString(b *testing.B) {
	reqs := make([]Requirement, len(benchRequirements))
	for i, r := range benchRequirements {
		var err error
		if reqs[i], err = Parse(r.in); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, r := range reqs {
			_ = r.String()
		}
	}
}

func TestAllocBudget_Parse(t *testing.T) {
	for _, r := range benchRequirements {
		t.Run(r.name, func(t *testing.T) {
			if _, err := Parse(r.in); err != nil {
				t.Fatal(err) // the budget must not be an error path
			}
			allocbudget.Check(t, r.parse, func() { _, _ = Parse(r.in) })
		})
	}
}

func TestAllocBudget_String(t *testing.T) {
	for _, r := range benchRequirements {
		t.Run(r.name, func(t *testing.T) {
			req, err := Parse(r.in)
			if err != nil {
				t.Fatal(err)
			}
			allocbudget.Check(t, r.str, func() { _ = req.String() })
		})
	}
}
