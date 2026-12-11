// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// envCacheMarkers are markers with a version comparison of an environment
// value and a literal, on each side, and with each kind of result.
var envCacheMarkers = []string{
	`python_version >= "3.8"`,
	`python_version >= "3.8" and python_full_version < "3.13" and sys_platform == "linux"`,
	`"3.8" <= python_version`,
	`"3.10" > python_version`,
	`python_full_version === "3.11.4"`,
	`python_version ~= "3.10"`,
	`platform_release >= "6"`,
	`python_version != "3.11" or python_version == "2.7"`,
}

// envCacheValues are values of the version variables: versions, a value that
// is not a version, and an empty value.
var envCacheValues = []string{"3.11", "3.7", "3.12.1", "garbage", "", "3.11", "2.7", "garbage", "3.13"}

// envWith returns benchEnv with each version variable set to value.
func envWith(value string) Environment {
	env := benchEnv
	env.PythonVersion = value
	env.PythonFullVersion = value
	env.ImplementationVersion = value
	env.PlatformRelease = value
	return env
}

// A comparison parses its environment value again when the value changes.
// So a Marker that is evaluated in a series of environments gives the same
// results as a new Marker for each one, whose cache is empty.
func TestEvaluate_EnvValueCacheFollowsTheEnvironment(t *testing.T) {
	for _, in := range envCacheMarkers {
		t.Run(in, func(t *testing.T) {
			m, err := Parse(in)
			require.NoError(t, err)
			for _, value := range envCacheValues {
				env := envWith(value)
				fresh, err := Parse(in)
				require.NoError(t, err)
				wantResult, wantUnd := fresh.EvaluateUndecidable(env, nil)

				gotResult, gotUnd := m.EvaluateUndecidable(env, nil)
				assert.Equal(t, wantResult, gotResult, "value %q", value)
				assert.Equal(t, wantUnd, gotUnd, "value %q", value)
			}
		})
	}
}

// A repeated Evaluate with the same environment does not parse the
// environment values again. Found by review: before, the reviewer's marker
// took 28 allocations and 1.8 µs for each Evaluate, and "3.8" <=
// python_version took 24 and 2.6 µs.
func TestEvaluate_EnvValueCacheDoesNotAllocate(t *testing.T) {
	for _, in := range []string{
		`python_version >= "3.8" and python_full_version < "3.13" and sys_platform == "linux"`,
		`"3.8" <= python_version`,
		`python_version == "garbage" or python_full_version != "3.11.4"`,
	} {
		t.Run(in, func(t *testing.T) {
			m, err := Parse(in)
			require.NoError(t, err)
			allocbudget.Check(t, 0, func() { _ = m.Evaluate(benchEnv, nil) })
		})
	}
}

// Markers are safe for concurrent use, also when the goroutines evaluate
// them in different environments. Run it with -race.
func TestEvaluate_EnvValueCacheConcurrent(t *testing.T) {
	markers := make([]Marker, len(envCacheMarkers))
	want := make([][]bool, len(envCacheMarkers))
	for i, in := range envCacheMarkers {
		var err error
		markers[i], err = Parse(in)
		require.NoError(t, err)
		for _, value := range envCacheValues {
			fresh, err := Parse(in)
			require.NoError(t, err)
			want[i] = append(want[i], fresh.Evaluate(envWith(value), nil))
		}
	}

	// The goroutines count the wrong results and keep the first one. They do
	// not send them on a channel, which can fill and block.
	var wrong atomic.Int64
	var first atomic.Pointer[string]
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for round := range 50 {
				for i, m := range markers {
					for j := range envCacheValues {
						// Each goroutine visits the values in its own order.
						k := (j + g + round) % len(envCacheValues)
						if got := m.Evaluate(envWith(envCacheValues[k]), nil); got != want[i][k] {
							wrong.Add(1)
							msg := envCacheMarkers[i] + " with " + envCacheValues[k]
							first.CompareAndSwap(nil, &msg)
						}
					}
				}
			}
		})
	}
	wg.Wait()
	if n := wrong.Load(); n > 0 {
		t.Errorf("%d wrong results; the first: %s", n, *first.Load())
	}
}
