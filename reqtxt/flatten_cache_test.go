// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sharedFile is included more than once by the tests below.
const sharedFile = "foo[a]>=1.0 --hash=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa --config-settings=k=v\n" +
	"./pkg.whl --hash=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\n" +
	"--pre\n"

// countingOpen serves files and counts the calls to open for each path.
func countingOpen(files map[string]string) (func(string) ([]byte, error), map[string]int) {
	calls := map[string]int{}
	return func(p string) ([]byte, error) {
		calls[p]++
		return []byte(files[p]), nil
	}, calls
}

// Flatten opens and parses a file once, also when it is included more than
// once, and still returns its entries for each include.
func TestFlatten_OpensEachFileOnce(t *testing.T) {
	open, calls := countingOpen(map[string]string{
		"root.txt":   "-r shared.txt\n-r sub/a.txt\n-r shared.txt\n",
		"sub/a.txt":  "-r ../shared.txt\n",
		"shared.txt": sharedFile,
	})
	f, err := Flatten("root.txt", open)
	require.NoError(t, err)

	assert.Equal(t, map[string]int{"root.txt": 1, "sub/a.txt": 1, "shared.txt": 1}, calls)
	assert.Len(t, f.Entries, 9, "the 3 entries of shared.txt, 3 times")
}

// Each include of a file gives entries that share nothing, as a second parse
// would, so that changing one entry of the result does not change another.
func TestFlatten_RepeatedIncludeEntriesAreIndependent(t *testing.T) {
	open, _ := countingOpen(map[string]string{
		"root.txt":   "-r shared.txt\n-r shared.txt\n",
		"shared.txt": sharedFile,
	})
	f, err := Flatten("root.txt", open)
	require.NoError(t, err)
	require.Len(t, f.Entries, 6)

	req1, req2 := f.Entries[0].(*RequirementEntry), f.Entries[3].(*RequirementEntry)
	unnamed1, unnamed2 := f.Entries[1].(*UnnamedEntry), f.Entries[4].(*UnnamedEntry)
	opt1, opt2 := f.Entries[2].(*OptionEntry), f.Entries[5].(*OptionEntry)
	require.NotSame(t, req1, req2)
	require.NotSame(t, unnamed1, unnamed2)
	require.NotSame(t, opt1, opt2)

	req1.Requirement.Extras[0] = "changed"
	req1.Hashes[0].Digest = "changed"
	req1.Options[0].Value = "changed"
	unnamed1.Hashes[0].Digest = "changed"
	opt1.Value = "changed"

	assert.Equal(t, []string{"a"}, req2.Requirement.Extras)
	assert.Equal(t, strings.Repeat("a", 64), req2.Hashes[0].Digest)
	assert.Equal(t, "k=v", req2.Options[0].Value)
	assert.Equal(t, strings.Repeat("b", 64), unnamed2.Hashes[0].Digest)
	assert.Equal(t, "", opt2.Value)
}

// Constraint-ness comes from each include directive, so the same file can be
// a requirement in one place and a constraint in another.
func TestFlatten_RepeatedIncludeKeepsEachConstraint(t *testing.T) {
	open, calls := countingOpen(map[string]string{
		"root.txt":   "-r shared.txt\n-c shared.txt\n-r shared.txt\n",
		"shared.txt": sharedFile,
	})
	f, err := Flatten("root.txt", open)
	require.NoError(t, err)
	require.Len(t, f.Entries, 9)
	assert.Equal(t, 1, calls["shared.txt"])

	for i, want := range []bool{false, true, false} {
		assert.Equal(t, want, f.Entries[3*i].(*RequirementEntry).Constraint, "include %d", i)
		assert.Equal(t, want, f.Entries[3*i+1].(*UnnamedEntry).Constraint, "include %d", i)
	}
}
