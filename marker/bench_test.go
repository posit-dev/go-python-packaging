// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
)

// Benchmarks and allocation budgets for the hot paths of this package. The
// budget tests run in CI and fail on any change in allocations; the
// benchmarks are for comparing a branch with main (see CLAUDE.md,
// "Performance").

// benchMarkers are markers of common shapes. parse, str and eval are the
// allocation budgets of Parse, String and Evaluate.
//
// Changes from main:
//   - The parse budgets of the markers with a version comparison went up by
//     1 (20 to 21, and 44 to 45). The allocation is the literalCache that
//     newMarker makes. In return, their eval budgets went down from 36 to 0.
//     The other markers make no literalCache. If they made one, the parse
//     budgets of "nested" and "literal with both quotes" would go up by 1.
//   - String writes the whole marker into one strings.Builder. So the str
//     budgets went down for markers with more than one comparison (5 to 2,
//     and 8 to 2), and stayed at 2 for one comparison. "literal with both
//     quotes" went up from 3 to 4: its escaped value is still a string of its
//     own, and the Builder is one more allocation. Go cannot keep the Builder
//     on the stack, because String gives a pointer to it to an interface
//     method (writeTo).
//
// The eval budgets are for a repeated Evaluate with the same environment.
// The first Evaluate of a Marker parses its version literals and the
// environment values that they are compared with. Later calls parse an
// environment value again only when it changed. See parsedLiterals.env.
var benchMarkers = []struct {
	name, in         string
	parse, str, eval float64
}{
	{name: "one comparison", in: `python_version >= "3.8"`, parse: 21, str: 2, eval: 0},
	{name: "and", in: `python_version >= "3.8" and os_name == "posix"`, parse: 45, str: 2, eval: 0},
	{
		name:  "nested",
		in:    `extra == "test" or (platform_machine == 'x86_64' and implementation_name == "cpython")`,
		parse: 77, str: 2, eval: 2,
	},
	{name: "literal with both quotes", in: `platform_version == "it's \x22quoted\x22"`, parse: 21, str: 4, eval: 0},
}

// benchEnv is a CPython 3.11 environment on Linux.
var benchEnv = Environment{
	OsName:                       "posix",
	SysPlatform:                  "linux",
	PlatformMachine:              "x86_64",
	PlatformPythonImplementation: "CPython",
	PlatformRelease:              "6.1.0",
	PlatformSystem:               "Linux",
	PlatformVersion:              "#1 SMP",
	PythonVersion:                "3.11",
	PythonFullVersion:            "3.11.4",
	ImplementationName:           "cpython",
	ImplementationVersion:        "3.11.4",
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, m := range benchMarkers {
			if _, err := Parse(m.in); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkString(b *testing.B) {
	markers := parseBenchMarkers(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, m := range markers {
			_ = m.String()
		}
	}
}

func BenchmarkEvaluate(b *testing.B) {
	markers := parseBenchMarkers(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, m := range markers {
			_ = m.Evaluate(benchEnv, []string{"test"})
		}
	}
}

func parseBenchMarkers(tb testing.TB) []Marker {
	tb.Helper()
	markers := make([]Marker, len(benchMarkers))
	for i, m := range benchMarkers {
		var err error
		if markers[i], err = Parse(m.in); err != nil {
			tb.Fatal(err)
		}
	}
	return markers
}

func TestAllocBudget_Parse(t *testing.T) {
	parseBenchMarkers(t) // each input must parse, so the budget is not an error path
	for _, m := range benchMarkers {
		t.Run(m.name, func(t *testing.T) {
			allocbudget.Check(t, m.parse, func() { _, _ = Parse(m.in) })
		})
	}
}

func TestAllocBudget_String(t *testing.T) {
	markers := parseBenchMarkers(t)
	for i, m := range benchMarkers {
		t.Run(m.name, func(t *testing.T) {
			allocbudget.Check(t, m.str, func() { _ = markers[i].String() })
		})
	}
}

func TestAllocBudget_Evaluate(t *testing.T) {
	markers := parseBenchMarkers(t)
	extras := []string{"test"}
	for i, m := range benchMarkers {
		t.Run(m.name, func(t *testing.T) {
			allocbudget.Check(t, m.eval, func() { _ = markers[i].Evaluate(benchEnv, extras) })
		})
	}
}
