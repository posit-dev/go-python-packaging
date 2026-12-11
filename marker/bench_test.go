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
// Each str budget includes one allocation for the strings.Builder of String.
// The tree writes itself with the writeTo methods of Expr and Operand, and
// Go cannot keep a pointer that is given to an interface method on the stack.
// The type switches that these methods replaced kept it there, for one
// allocation less. The cost is fixed for each call: String still copies each
// byte of the marker once.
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
