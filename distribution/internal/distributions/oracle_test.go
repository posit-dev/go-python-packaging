// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"bytes"
	"fmt"
	"sort"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// maxScanRead is the size that the test candidates are built around.
const maxScanRead = 1 << 20

// readPKGInfoInOnePass is readPKGInfoInOnePassCount with any number of
// candidates.
func readPKGInfoInOnePass(r archiver.ArchiveReader, fqn string) ([]byte, error) {
	data, _, err := readPKGInfoInOnePassCount(r, fqn, false)
	return data, err
}

// readPKGInfoByName is the reference that readPKGInfoInOnePass must agree
// with: twine's pick of the shortest PKG-INFO path that holds
// "Metadata-Version", reading each candidate by name.
func readPKGInfoByName(r archiver.ArchiveReader, fqn string) ([]byte, error) {
	names, err := r.FileNames()
	if err != nil {
		return nil, err
	}
	var candidates []string
	for _, n := range names {
		if isSDistMetadata(n) {
			candidates = append(candidates, n)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return pathDepth(candidates[i]) < pathDepth(candidates[j]) })
	for _, c := range candidates {
		data, err := r.ReadFile(c)
		if err != nil {
			return nil, fmt.Errorf("error reading file %s from archive: %w", errtext.Quote(c), err)
		}
		if bytes.Contains(data, []byte("Metadata-Version")) {
			return data, nil
		}
	}
	return nil, fmt.Errorf("no PKG-INFO in archive: %s", errtext.QuotePath(fqn))
}
