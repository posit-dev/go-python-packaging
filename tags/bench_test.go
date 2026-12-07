// SPDX-License-Identifier: Apache-2.0 OR MIT

package tags

import (
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
)

// Benchmarks and allocation budgets for the hot paths of this package. The
// budget tests run in CI and fail on any change in allocations; the
// benchmarks are for comparing a branch with main (see CLAUDE.md,
// "Performance").

// benchTags are tags of common shapes. budget is the allocation budget of
// ParseTag.
var benchTags = []struct {
	name, in string
	budget   float64
}{
	{name: "single", in: "py3-none-any", budget: 5},
	{name: "compressed platform", in: "cp312-cp312-manylinux_2_17_x86_64.manylinux2014_x86_64", budget: 5},
	{name: "compressed interpreter", in: "cp38.cp39.cp310-abi3-manylinux_2_17_x86_64.manylinux2014_x86_64", budget: 5},
}

func BenchmarkParseTag(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, tag := range benchTags {
			if _, err := ParseTag(tag.in); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestAllocBudget_ParseTag(t *testing.T) {
	for _, tag := range benchTags {
		t.Run(tag.name, func(t *testing.T) {
			if _, err := ParseTag(tag.in); err != nil {
				t.Fatal(err) // the budget must not be an error path
			}
			allocbudget.Check(t, tag.budget, func() { _, _ = ParseTag(tag.in) })
		})
	}
}
