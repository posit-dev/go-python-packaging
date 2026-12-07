// SPDX-License-Identifier: Apache-2.0 OR MIT

// Package allocbudget checks how many times a function allocates. Only
// _test.go files import it.
//
// An allocation count does not depend on the machine or its load, unlike a
// time, so a budget test is exact and can run in normal CI. Most slowdowns
// also add allocations: each regression found in the review of PR #71 did.
package allocbudget

import (
	"math"
	"runtime"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/race"
)

// runs is the number of calls that AllocsPerRun averages over.
const runs = 20

// Check fails t unless f allocates budget times per call, within a tolerance
// of 0.1% of budget, rounded down. So a budget under 1,000 is exact.
//
// The tolerance is there because a count is not always exact: Go's maps grow
// at a point that depends on a random hash seed, so code that builds a map on
// each call can allocate one more or one fewer time from run to run. A large
// budget is a call that builds many maps or entries, and a regression there
// adds an allocation for each entry, far more than 0.1%.
//
// More allocations is a regression: find the new allocation, or raise the
// budget if the change needs it. Fewer is an improvement: lower the budget,
// so that the next regression is caught. Either way, the message gives the
// new count.
//
// Check skips under the race detector, which adds allocations of its own.
// CI also runs the tests without it.
func Check(t testing.TB, budget float64, f func()) {
	t.Helper()
	CheckWithin(t, budget, math.Floor(budget/1000), f)
}

// CheckWithin is Check with an explicit tolerance, for code whose count varies
// more than Check allows. For example, code that gets a buffer from a
// sync.Pool allocates a new one after a garbage collection empties the pool,
// which happens at no fixed point. Say why at the call.
func CheckWithin(t testing.TB, budget, tolerance float64, f func()) {
	t.Helper()
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	got := testing.AllocsPerRun(runs, f)
	switch {
	case got > budget+tolerance:
		t.Errorf("allocates %v times per call, over its budget of %v: find the new allocation, "+
			"or raise the budget to %v if it is needed", got, budget, got)
	case got < budget-tolerance:
		t.Errorf("allocates %v times per call, under its budget of %v: lower the budget to %v, "+
			"so that the next regression is caught", got, budget, got)
	}
}

// CheckMaxBytes calls f one time, and fails t if the call allocates more than
// maxBytes bytes. Use it in place of a time limit, to show that a call stops
// at a limit or takes linear time: the bytes do not depend on the speed or
// load of the machine, and the bad paths that such a test finds also allocate
// far more.
//
// The count is the change in runtime.MemStats.TotalAlloc, so it also holds
// the few bytes that other goroutines allocate during the call. Give
// maxBytes a large margin over the bytes that f allocates now, which the
// test log shows (go test -v). It is not an exact budget, as Check is.
//
// f always runs, so the test can use what f returns. Only the check skips
// under the race detector, which adds allocations of its own.
func CheckMaxBytes(t testing.TB, maxBytes uint64, f func()) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	got := after.TotalAlloc - before.TotalAlloc
	t.Logf("allocated %d bytes (limit %d)", got, maxBytes)
	if race.Enabled {
		return
	}
	if got > maxBytes {
		t.Errorf("allocated %d bytes, over the limit of %d: the code does not stop at a limit, "+
			"or it no longer takes linear time", got, maxBytes)
	}
}
