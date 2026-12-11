// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"strings"
	"sync"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Evaluate parses the version literals of a marker once, on its first call.
// Before, it parsed them on each call: a 1 MB literal cost 0.74 s and 228 MB
// for each call.
//
// A literal on the left is kept as a parsed version. A literal on the right
// is kept as a version.Specifier, which keeps a packed key of its operand.
// An operand that cannot be packed (an epoch, a local label, more than six
// release segments, or a large number) is parsed again by each Check: the
// digit and segment limits of version.Parse bound that cost.
func TestEvaluate_ParsesLiteralsOnce(t *testing.T) {
	long := "4." + strings.TrimSuffix(strings.Repeat("1.", 1000), ".")
	m, err := Parse(`"` + long + `" > python_version and python_full_version < "4.0"`)
	require.NoError(t, err)
	require.True(t, m.Evaluate(benchEnv, nil))

	// The first call filled the cache, so later calls parse only the
	// environment values. A comparison with the 1,001 segments of the long
	// version still pads them, about 20 KB for each call. A parse of the long
	// literal allocates about 200 KB more for each call.
	allocbudget.CheckMaxBytes(t, 64<<20, func() {
		for range 1000 {
			m.Evaluate(benchEnv, nil)
		}
	})
}

// The cache gives the same answers as a parse on each call, for valid and
// invalid literals, on either side, and for "===".
func TestEvaluate_CacheMatchesNoCache(t *testing.T) {
	markers := []string{
		`python_version >= "3.8"`,
		`"3.8" <= python_version`,
		`python_version >= "3.8,<4"`,
		`python_version == "garbage"`,
		`python_full_version === "3.11.4"`,
		`python_version ~= "3.1"`,
		`python_version in "3.10 3.11"`,
		`platform_release >= ""`,
		`"garbage" < python_version`,
		`python_version > "3.10" or os_name == "nt"`,
	}
	envs := []Environment{benchEnv, {PythonVersion: "garbage"}, {PythonVersion: "3.7", PythonFullVersion: "3.7.0"}}
	for _, in := range markers {
		m, err := Parse(in)
		require.NoError(t, err, in)
		uncached := m
		uncached.lits = nil
		for _, env := range envs {
			got, gotUnd := m.EvaluateUndecidable(env, nil)
			want, wantUnd := uncached.EvaluateUndecidable(env, nil)
			assert.Equal(t, want, got, "%s in %+v", in, env)
			assert.Equal(t, wantUnd, gotUnd, "%s in %+v", in, env)
		}
	}
}

// Each comparison parses its literals the first time that Evaluate reaches
// it. A comparison after a false "and" operand, or after a true "or"
// operand, is not parsed. Before, the first Evaluate parsed every literal
// of the marker.
func TestEvaluate_ParsesOnlyReachedLiterals(t *testing.T) {
	long := strings.TrimSuffix(strings.Repeat("1.", 1000), ".")
	m, err := Parse(`(os_name == "nt" and python_version > "` + long + `")` +
		` or python_version >= "3.8"` +
		` or python_full_version < "` + long + `"`)
	require.NoError(t, err)

	// os_name is "posix", so the first "and" stops before its version
	// comparison, and the "or" stops after "3.8".
	require.True(t, m.Evaluate(benchEnv, nil))

	parsed := map[string]bool{}
	for n, p := range m.lits.m {
		parsed[n.String()] = p.specOK || p.lhsOK
	}
	assert.Equal(t, map[string]bool{
		`python_version > "` + long + `"`:      false,
		`python_version >= "3.8"`:              true,
		`python_full_version < "` + long + `"`: false,
	}, parsed)
}

// A marker that has no version literal needs no cache.
func TestParse_NoCacheWithoutVersionLiteral(t *testing.T) {
	for _, in := range []string{`os_name == "posix"`, `extra == "test"`, `python_version == platform_release`} {
		m, err := Parse(in)
		require.NoError(t, err)
		assert.Nil(t, m.lits, in)
	}
}

// Copies of a Marker share the cache, and the first Evaluate can run in more
// than one goroutine at a time. Run with -race.
func TestEvaluate_CacheIsSafeForConcurrentUse(t *testing.T) {
	m, err := Parse(`python_version >= "3.8" and python_full_version < "4"`)
	require.NoError(t, err)
	var wg sync.WaitGroup
	for range 8 {
		c := m
		wg.Go(func() {
			assert.True(t, c.Evaluate(benchEnv, nil))
		})
	}
	wg.Wait()
}

// String writes a nested marker into one buffer. Before, each level built its
// own string and the level above copied it, so the bytes allocated were the
// length of the input times the depth: about 143 bytes for each input byte
// at the depth limit.
func TestString_NestedMarkerIsLinear(t *testing.T) {
	in := `os_name == "` + strings.Repeat("x", 1<<20) + `"`
	for range 49 {
		in = `os_name == "a" and (os_name == "b" or (` + in + `))`
	}
	m, err := Parse(in)
	require.NoError(t, err)
	var got string
	allocbudget.CheckMaxBytes(t, 4<<20, func() { got = m.String() })
	again, err := Parse(got)
	require.NoError(t, err)
	assert.Equal(t, got, again.String())
}

// The documented way to compare Markers, String(), does not change when a
// Marker is evaluated.
func TestMarkerComparisonByString(t *testing.T) {
	a, err := Parse(`python_version >= "3.8"`)
	require.NoError(t, err)
	b, err := Parse(`python_version >= "3.8"`)
	require.NoError(t, err)
	a.Evaluate(benchEnv, nil)
	assert.Equal(t, a.String(), b.String())
}
