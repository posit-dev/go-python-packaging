// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/race"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chainOpen serves a chain of files: f0.txt includes f1.txt, and so on.
// The last file, f<depth>.txt, holds one requirement.
func chainOpen(depth int) func(string) ([]byte, error) {
	return includeChainOpen(depth, "-r", 1)
}

// includeChainOpen is like chainOpen, but each file includes the next file
// count times, with the include option directive.
func includeChainOpen(depth int, directive string, count int) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		var n int
		if _, err := fmt.Sscanf(p, "f%d.txt", &n); err != nil {
			return nil, fmt.Errorf("unexpected path %q", p)
		}
		if n == depth {
			return []byte("foo\n"), nil
		}
		return []byte(strings.Repeat(fmt.Sprintf("%s f%d.txt\n", directive, n+1), count)), nil
	}
}

// withRoot serves text as root.txt, and every other file from open.
func withRoot(text string, open func(string) ([]byte, error)) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if p == "root.txt" {
			return []byte(text), nil
		}
		return open(p)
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

// leafOpen serves every file as one requirement.
func leafOpen(string) ([]byte, error) {
	return []byte("foo\n"), nil
}

// chainOrLeafOpen serves leaf.txt as one requirement, and every other file
// from chainOpen(depth).
func chainOrLeafOpen(depth int) func(string) ([]byte, error) {
	chain := chainOpen(depth)
	return func(p string) ([]byte, error) {
		if p == "leaf.txt" {
			return leafOpen(p)
		}
		return chain(p)
	}
}

// linesOpen serves every file as n lines, each one requirement.
func linesOpen(n int) func(string) ([]byte, error) {
	return func(string) ([]byte, error) {
		return []byte(strings.Repeat("foo\n", n)), nil
	}
}

// commentOpen serves every file as one comment line of size bytes, with no
// line break. The file has no entries.
func commentOpen(size int) func(string) ([]byte, error) {
	return func(string) ([]byte, error) {
		b := bytes.Repeat([]byte("x"), size)
		b[0] = '#'
		return b, nil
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

		// Each include of the same file opens it again, and counts again.
		{
			// The root and the includes are exactly maxIncludedFiles opens.
			name:        "same file included up to the file limit",
			root:        "root.txt",
			open:        withRoot(strings.Repeat("-r leaf.txt\n", maxIncludedFiles-1), leafOpen),
			wantEntries: maxIncludedFiles - 1,
		},
		{
			name:    "same file included one time over the file limit",
			root:    "root.txt",
			open:    withRoot(strings.Repeat("-r leaf.txt\n", maxIncludedFiles), leafOpen),
			wantErr: `more than 10000 files are included, at "leaf.txt"`,
		},
		{
			// 13 levels of files are 8,191 opens and 4,096 entries.
			name:        "each file includes the next file twice, under the file limit",
			root:        "f0.txt",
			open:        includeChainOpen(12, "-r", 2),
			wantEntries: 4096,
		},
		{
			// 41 levels of files are 2^41 - 1 opens without the limit.
			name:    "each file includes the next file twice, 40 levels deep",
			root:    "f0.txt",
			open:    includeChainOpen(40, "-r", 2),
			wantErr: "more than 10000 files are included",
		},

		// The depth is the number of includes on the current path, not the
		// number of includes so far.
		{
			// root.txt, then f1.txt to f100.txt, two times.
			name:        "same chain included twice at the depth limit",
			root:        "root.txt",
			open:        withRoot("-r f1.txt\n-r f1.txt\n", chainOpen(maxIncludeDepth)),
			wantEntries: 2,
		},

		// A "-c" include counts the same as a "-r" include.
		{
			name:        "constraint chain at the depth limit",
			root:        "f0.txt",
			open:        includeChainOpen(maxIncludeDepth, "-c", 1),
			wantEntries: 1,
		},
		{
			name:    "constraint chain one deeper than the limit",
			root:    "f0.txt",
			open:    includeChainOpen(maxIncludeDepth+1, "-c", 1),
			wantErr: `includes are nested more than 100 deep at "f101.txt"`,
		},

		// Both limits at the same time. The 100 files of the chain count
		// toward the file limit.
		{
			// 1 root, 100 chain files and 9,899 leaves are 10,000 opens.
			name: "chain at the depth limit, and leaves up to the file limit",
			root: "root.txt",
			open: withRoot(
				"-r f1.txt\n"+strings.Repeat("-r leaf.txt\n", maxIncludedFiles-1-maxIncludeDepth),
				chainOrLeafOpen(maxIncludeDepth),
			),
			wantEntries: 1 + maxIncludedFiles - 1 - maxIncludeDepth,
		},
		{
			name: "chain at the depth limit, and leaves one over the file limit",
			root: "root.txt",
			open: withRoot(
				"-r f1.txt\n"+strings.Repeat("-r leaf.txt\n", maxIncludedFiles-maxIncludeDepth),
				chainOrLeafOpen(maxIncludeDepth),
			),
			wantErr: `more than 10000 files are included, at "leaf.txt"`,
		},

		// The entries of the result. An include of the same file adds its
		// entries again.
		{
			// 100 includes of a file with 1,000 requirements.
			name:        "entries at the entry limit",
			root:        "root.txt",
			open:        withRoot(strings.Repeat("-r big.txt\n", 100), linesOpen(1000)),
			wantEntries: maxFlattenedEntries,
		},
		{
			name:    "entries one over the entry limit",
			root:    "root.txt",
			open:    withRoot("foo\n"+strings.Repeat("-r big.txt\n", 100), linesOpen(1000)),
			wantErr: `the result has more than 100000 entries, at "big.txt"`,
		},
		{
			// Found by review: 32 KB of files gave 10 million entries and
			// 8 GB of allocations under the file limit.
			name:    "same file of 5,000 requirements included 2,000 times",
			root:    "root.txt",
			open:    withRoot(strings.Repeat("-r big.txt\n", 2000), linesOpen(5000)),
			wantErr: "the result has more than 100000 entries",
		},

		// The bytes read. An include of the same file reads it again.
		{
			// The 11-byte root and the comment file are exactly
			// maxIncludedBytes bytes.
			name:        "bytes at the byte limit",
			root:        "root.txt",
			open:        withRoot("-r big.txt\n", commentOpen(maxIncludedBytes-11)),
			wantEntries: 0,
		},
		{
			name:    "bytes one over the byte limit",
			root:    "root.txt",
			open:    withRoot("-r big.txt\n", commentOpen(maxIncludedBytes-10)),
			wantErr: `included files are more than 67108864 bytes in total, at "big.txt"`,
		},
		{
			// No entries, but 10 GB to parse without the byte limit.
			name:    "same 1 MiB comment file included up to the file limit",
			root:    "root.txt",
			open:    withRoot(strings.Repeat("-r big.txt\n", maxIncludedFiles-1), commentOpen(1<<20)),
			wantErr: "included files are more than 67108864 bytes in total",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// When Flatten does not obey the file limit, open returns an
			// error after the limit. Then the test fails quickly, and does
			// not run until the test timeout.
			opens := 0
			open := func(p string) ([]byte, error) {
				opens++
				if opens > maxIncludedFiles {
					return nil, fmt.Errorf("test opened more than %d files", maxIncludedFiles)
				}
				return tt.open(p)
			}
			start := time.Now()
			f, err := Flatten(tt.root, open)
			// The race detector makes the code much slower (see package race).
			if !race.Enabled {
				assert.Less(t, time.Since(start), 5*time.Second, "Flatten stops quickly")
			}
			assert.LessOrEqual(t, opens, maxIncludedFiles, "Flatten opens at most maxIncludedFiles files")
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
