// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chainOpen serves a chain of files: f0.txt includes f1.txt, and so on.
// The last file, f<depth>.txt, holds one requirement.
func chainOpen(depth int) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		var n int
		if _, err := fmt.Sscanf(p, "f%d.txt", &n); err != nil {
			return nil, fmt.Errorf("unexpected path %q", p)
		}
		if n == depth {
			return []byte("foo\n"), nil
		}
		return []byte(fmt.Sprintf("-r f%d.txt\n", n+1)), nil
	}
}

// fanOutOpen serves a root file that includes n leaf files. Each leaf holds one
// requirement.
func fanOutOpen(n int) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if p != "root.txt" {
			return []byte("foo\n"), nil
		}
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "-r leaf%d.txt\n", i)
		}
		return []byte(b.String()), nil
	}
}

// treeOpen serves a tree in which each file at a depth less than depth
// includes two more files.
func treeOpen(depth int) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		d := strings.Count(p, "/")
		if d >= depth {
			return []byte("foo\n"), nil
		}
		dir := strings.TrimSuffix(p, ".txt")
		return []byte(fmt.Sprintf("-r %s/a.txt\n-r %s/b.txt\n", lastElem(dir), lastElem(dir))), nil
	}
}

// lastElem returns the last element of a slash path.
func lastElem(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func TestFlatten_Limits(t *testing.T) {
	tests := []struct {
		name string
		root string
		open func(string) ([]byte, error)
		// wantEntries is the number of entries on success.
		wantEntries int
		// wantErr is a substring of the error. Empty means no error.
		wantErr string
	}{
		{
			name:        "include chain at the depth limit",
			root:        "f0.txt",
			open:        chainOpen(maxIncludeDepth),
			wantEntries: 1,
		},
		{
			name:    "include chain one deeper than the limit",
			root:    "f0.txt",
			open:    chainOpen(maxIncludeDepth + 1),
			wantErr: `includes are nested more than 100 deep at "f101.txt"`,
		},
		{
			name:    "very long include chain",
			root:    "f0.txt",
			open:    chainOpen(1_000_000),
			wantErr: "includes are nested more than 100 deep",
		},
		{
			// The root and the leaves are exactly maxIncludedFiles files.
			name:        "fan-out at the file limit",
			root:        "root.txt",
			open:        fanOutOpen(maxIncludedFiles - 1),
			wantEntries: maxIncludedFiles - 1,
		},
		{
			name:    "fan-out one file over the limit",
			root:    "root.txt",
			open:    fanOutOpen(maxIncludedFiles),
			wantErr: "more than 10000 files are included",
		},
		{
			// Found by hand: this tree is 2,097,151 files, 20 levels deep.
			name:    "two includes per file, 20 levels deep",
			root:    "r.txt",
			open:    treeOpen(20),
			wantErr: "more than 10000 files are included",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			f, err := Flatten(tt.root, tt.open)
			assert.Less(t, time.Since(start), 5*time.Second, "Flatten stops quickly")
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, f.Entries, tt.wantEntries)
		})
	}
}
