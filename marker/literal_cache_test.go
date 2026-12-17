// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"sync"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/pep508"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Evaluate parses the literals of a comparison only when it reaches it. A
// marker has no length limit, so parsing a skipped comparison costs memory
// for as long as the Marker lives.
func TestLiteralCache_SkippedComparisonNotParsed(t *testing.T) {
	m, err := Parse(`python_version >= "3.9" and python_version >= "3.10"`)
	require.NoError(t, err)
	assert.False(t, m.Evaluate(baseEnv(), nil)) // 3.8 fails the first comparison

	parsed := map[string]bool{}
	for n, p := range m.lits.m {
		parsed[n.Rhs.(pep508.Literal).Value] = p.specOK
	}
	assert.Equal(t, map[string]bool{"3.9": true, "3.10": false}, parsed)
}

// Copies of a Marker share its cache, so goroutines that evaluate copies of
// a new Marker fill it at the same time. Run it with -race.
func TestLiteralCache_ConcurrentFirstEvaluate(t *testing.T) {
	const in = `python_version >= "1!3.8" and "1!3" <= python_version`
	values := []string{"3.8", "1!3.9", "1!2", "2.7", "1!3.8"}
	want := make([]bool, len(values))
	for i, v := range values {
		env := baseEnv()
		env.PythonVersion = v
		want[i] = evalStr(t, in, env, nil)
	}

	for range 20 {
		m, err := Parse(in)
		require.NoError(t, err)
		start := make(chan struct{})
		var wg sync.WaitGroup
		got := make([]bool, 16)
		for g := range 16 {
			wg.Go(func() {
				env := baseEnv()
				env.PythonVersion = values[g%len(values)]
				c := m
				<-start
				got[g] = c.Evaluate(env, nil)
			})
		}
		close(start)
		wg.Wait()
		for g, ok := range got {
			assert.Equal(t, want[g%len(values)], ok, values[g%len(values)])
		}
	}
}
