// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// findSignature skips a ".asc" file that os.Stat cannot read, such as one
// removed after it was found.
func TestFindSignature_SkipsMissingFile(t *testing.T) {
	dir := t.TempDir()
	sig := filepath.Join(dir, "foo.whl.asc")
	require.NoError(t, os.WriteFile(sig, []byte("sig"), 0o600))
	missing := filepath.Join(dir, "missing", "foo.whl.asc")
	_, ok := findSignature(map[string][]string{"foo.whl.asc": {missing}}, sig)
	assert.False(t, ok)
}
