// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
)

// Benchmarks and allocation budgets for the hot paths of this package. The
// budget tests run in CI and fail on any change in allocations; the
// benchmarks are for comparing a branch with main (see CLAUDE.md,
// "Performance").

// benchVersions are versions of common shapes.
var benchVersions = []struct {
	in     string
	budget float64
}{
	{"1.0", 10},
	{"2.31.0", 14},
	{"1.0.0a1", 18},
	{"1.0.post1.dev2", 22},
	{"2!1.0+local.7", 29},
	{"1.2.3.4.5", 23},
	{" 3.11.4 ", 16},
}

// benchSpecifiers are specifier sets of common shapes. parse is the
// allocation budget of NewSpecifiers, and check the budget of checking all of
// benchCheckVersions against the set.
var benchSpecifiers = []struct {
	in           string
	parse, check float64
}{
	// Each parse count went down by 1 when the parsers stopped building a
	// slice of the "||" segments (see checkOrSegments).
	{in: ">=1.0,<2.0", parse: 42, check: 0},
	// The check count went down from 12 to 0 when newSpecifier began to find
	// the prefix of "~=" one time (see operandKey.compatLen).
	{in: "~=3.7", parse: 25, check: 0},
	{in: "==1.4.*", parse: 25, check: 34},
	{in: "!=1.5.0, >=1.0", parse: 46, check: 0},
	{in: "===foo", parse: 13, check: 0},
	{in: ">=1.0 || <0.5", parse: 46, check: 0},
}

// benchCheckVersions are the versions that the Check benchmark checks against
// each of benchSpecifiers: a release, a pre-release and a local version.
var benchCheckVersions = []string{"1.4.2", "3.1.0rc1", "1.5.0+local"}

func BenchmarkParseVersions(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, v := range benchVersions {
			if _, err := Parse(v.in); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkNewSpecifiers(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, s := range benchSpecifiers {
			if _, err := NewSpecifiers(s.in); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkSpecifiersAnd(b *testing.B) {
	left, err := NewSpecifiers(">=1.0,<2.0 || >=3.0")
	if err != nil {
		b.Fatal(err)
	}
	right, err := NewSpecifiers("!=1.5.0 || ==3.1.*")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := left.And(right); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSpecifiersCheck(b *testing.B) {
	sets, versions := parseBenchChecks(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, ss := range sets {
			for _, v := range versions {
				_ = ss.Check(v)
			}
		}
	}
}

// parseBenchChecks parses benchSpecifiers and benchCheckVersions.
func parseBenchChecks(tb testing.TB) ([]Specifiers, []Version) {
	tb.Helper()
	sets := make([]Specifiers, len(benchSpecifiers))
	for i, s := range benchSpecifiers {
		var err error
		if sets[i], err = NewSpecifiers(s.in); err != nil {
			tb.Fatal(err)
		}
	}
	versions := make([]Version, len(benchCheckVersions))
	for i, in := range benchCheckVersions {
		var err error
		if versions[i], err = Parse(in); err != nil {
			tb.Fatal(err)
		}
	}
	return sets, versions
}

func TestAllocBudget_Parse(t *testing.T) {
	for _, v := range benchVersions {
		t.Run(v.in, func(t *testing.T) {
			if _, err := Parse(v.in); err != nil {
				t.Fatal(err) // the budget must not be an error path
			}
			allocbudget.Check(t, v.budget, func() { _, _ = Parse(v.in) })
		})
	}
}

func TestAllocBudget_NewSpecifiers(t *testing.T) {
	for _, s := range benchSpecifiers {
		t.Run(s.in, func(t *testing.T) {
			if _, err := NewSpecifiers(s.in); err != nil {
				t.Fatal(err) // the budget must not be an error path
			}
			allocbudget.Check(t, s.parse, func() { _, _ = NewSpecifiers(s.in) })
		})
	}
}

func TestAllocBudget_Check(t *testing.T) {
	sets, versions := parseBenchChecks(t)
	for i, s := range benchSpecifiers {
		t.Run(s.in, func(t *testing.T) {
			allocbudget.Check(t, s.check, func() {
				for _, v := range versions {
					_ = sets[i].Check(v)
				}
			})
		})
	}
}
