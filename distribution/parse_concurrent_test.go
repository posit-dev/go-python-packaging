// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	distribution "github.com/posit-dev/go-python-packaging/distribution"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeConcurrentFixtures writes a wheel and an sdist for each metadata
// version, and returns their paths. The versions use different header lists
// of distributions.HeaderAttrs, so the parses read more than one shared list.
func writeConcurrentFixtures(t *testing.T) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, metadataVersion := range []string{"1.0", "1.2", "2.1", "2.4", "2.6"} {
		version := fmt.Sprintf("1.0.%d", i)
		metadata := "Metadata-Version: " + metadataVersion + "\n" +
			"Name: gppfixture-concurrent\nVersion: " + version + "\n" +
			"Summary: A fixture for concurrent parses\nKeywords: a,b,c\n" +
			"Requires-Dist: gppfixture-dep>=1.0\n\nThe description.\n"

		wheel := filepath.Join(dir, "gppfixture_concurrent-"+version+"-py3-none-any.whl")
		writeWheelFixture(t, wheel, []fixtureEntry{
			{name: "gppfixture_concurrent-" + version + ".dist-info/METADATA", contents: metadata},
			{name: "gppfixture_concurrent-" + version + ".dist-info/WHEEL", contents: "Wheel-Version: 1.0\nGenerator: gppfixture\nRoot-Is-Purelib: true\nTag: py3-none-any\n"},
		})
		sdist := filepath.Join(dir, "gppfixture_concurrent-"+version+".tar.gz")
		writeSDistFixture(t, sdist, []fixtureEntry{
			{name: "gppfixture_concurrent-" + version + "/PKG-INFO", contents: metadata},
		})
		paths = append(paths, wheel, sdist)
	}
	return paths
}

// Parse can run in many goroutines at once. The parses share the header lists
// in distributions.HeaderAttrs and other package state. Under the race
// detector, this test fails if a parse writes to state that another parse
// reads. Without it, the test still checks that each concurrent parse gives
// the same result as a parse alone.
func TestParse_Concurrent(t *testing.T) {
	paths := writeConcurrentFixtures(t)

	type result struct {
		metadata map[string][]string
		sha2     string
	}
	want := make(map[string]result, len(paths))
	versions := map[string]bool{}
	for _, path := range paths {
		got, err := distribution.Parse(path)
		require.NoError(t, err, path)
		require.Len(t, got, 1)
		metadata := got[0].MetadataMap()
		require.Len(t, metadata["metadata_version"], 1, path)
		versions[metadata["metadata_version"][0]] = true
		want[path] = result{metadata: metadata, sha2: got[0].SHA2Digest}
	}
	require.Len(t, versions, 5, "the parses read the header lists of five metadata versions")

	const goroutines = 8
	const rounds = 5
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			for r := range rounds {
				// Each goroutine starts at a different file, so that
				// different files are parsed at the same time.
				for i := range paths {
					path := paths[(i+g+r)%len(paths)]
					got, err := distribution.Parse(path)
					if !assert.NoError(t, err, path) || !assert.Len(t, got, 1, path) {
						return
					}
					assert.Equal(t, want[path].metadata, got[0].MetadataMap(), path)
					assert.Equal(t, want[path].sha2, got[0].SHA2Digest, path)
				}
			}
		})
	}
	wg.Wait()
}
