// SPDX-License-Identifier: Apache-2.0 OR MIT

package wheelname

import (
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
)

// Benchmarks and allocation budgets for the hot paths of this package. The
// budget tests run in CI and fail on any change in allocations; the
// benchmarks are for comparing a branch with main (see CLAUDE.md,
// "Performance").

// benchWheels are wheel filenames of common shapes. parse and tags are the
// allocation budgets of Parse and of ParseTags.
var benchWheels = []struct {
	name, in    string
	parse, tags float64
}{
	{name: "pure Python", in: "requests-2.31.0-py3-none-any.whl", parse: 21, tags: 7},
	{
		name:  "compressed platform tag",
		in:    "numpy-1.26.4-cp312-cp312-manylinux_2_17_x86_64.manylinux2014_x86_64.whl",
		parse: 23, tags: 7,
	},
	{name: "build tag", in: "torch-2.2.0-1-cp311-cp311-win_amd64.whl", parse: 21, tags: 7},
	// Parse rejects the PEP 427 escaped version 2.5.0_cpu, so its budget is
	// the error path. ParseTags reads it.
	{name: "escaped local version", in: "torch-2.5.0_cpu-cp312-cp312-linux_x86_64.whl", parse: 15, tags: 7},
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, w := range benchWheels {
			_, _ = Parse(w.in)
		}
	}
}

func BenchmarkParseTags(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, w := range benchWheels {
			if _, err := ParseTags(w.in); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestAllocBudget_Parse(t *testing.T) {
	for _, w := range benchWheels {
		t.Run(w.name, func(t *testing.T) {
			allocbudget.Check(t, w.parse, func() { _, _ = Parse(w.in) })
		})
	}
}

func TestAllocBudget_ParseTags(t *testing.T) {
	for _, w := range benchWheels {
		t.Run(w.name, func(t *testing.T) {
			if _, err := ParseTags(w.in); err != nil {
				t.Fatal(err) // the budget must not be an error path
			}
			allocbudget.Check(t, w.tags, func() { _, _ = ParseTags(w.in) })
		})
	}
}
