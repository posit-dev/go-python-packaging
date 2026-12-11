// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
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
			// Parse stops at the include of root.txt that is over the limit,
			// so the error names root.txt.
			name:    "same file included one time over the file limit",
			root:    "root.txt",
			open:    withRoot(strings.Repeat("-r leaf.txt\n", maxIncludedFiles), leafOpen),
			wantErr: `more than 10000 files are included, at "root.txt"`,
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

		{
			name:        "root file at the entry limit",
			root:        "root.txt",
			open:        withRoot(strings.Repeat("a\n", maxFlattenedEntries), nil),
			wantEntries: maxFlattenedEntries,
		},
		{
			name:    "root file one over the entry limit",
			root:    "root.txt",
			open:    withRoot(strings.Repeat("a\n", maxFlattenedEntries+1), nil),
			wantErr: `the result has more than 100000 entries, at "root.txt"`,
		},
		{
			// Includes are not entries of the result, so they do not count.
			name: "root file at the entry limit, with includes",
			root: "root.txt",
			open: withRoot(
				strings.Repeat("a\n", maxFlattenedEntries)+strings.Repeat("-r empty.txt\n", 10),
				func(string) ([]byte, error) { return nil, nil },
			),
			wantEntries: maxFlattenedEntries,
		},

		// A file with more includes than files that can still be opened is
		// over the file limit, so Parse stops at that include.
		{
			// 1 root and 9,999 includes are 10,000 opens.
			name:        "root file with includes up to the file limit",
			root:        "root.txt",
			open:        withRoot(strings.Repeat("-r empty.txt\n", maxIncludedFiles-1), func(string) ([]byte, error) { return nil, nil }),
			wantEntries: 0,
		},
		{
			name:    "root file with includes one over the file limit",
			root:    "root.txt",
			open:    withRoot(strings.Repeat("-r empty.txt\n", maxIncludedFiles), func(string) ([]byte, error) { return nil, nil }),
			wantErr: `more than 10000 files are included, at "root.txt"`,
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

	// Flatten must stop at each limit. This checks the bytes that Flatten
	// allocates, open included, not the time, because a time limit depends
	// on the speed of the machine. The largest row ("bytes at the byte
	// limit") allocates about 202 MB: open makes the 64 MiB file, and Flatten
	// decodes and reads it.
	const maxAlloc = 512 << 20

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
			var f *File
			var err error
			allocbudget.CheckMaxBytes(t, maxAlloc, func() { f, err = Flatten(tt.root, open) })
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

// Flatten stops parsing a file at the entry limit, so a large file costs
// about as much as the limit, not as much as the file. Found by review: before,
// Flatten parsed the whole root file first, and 8 MiB of "a\n" allocated
// 2.2 GB before it returned the entry error. At the byte limit of 64 MiB, this
// was about 18 GB.
func TestFlatten_LargeFileStopsAtEntryLimit(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	content := []byte(strings.Repeat("a\n", 4_000_000))
	open := func(string) ([]byte, error) { return content, nil }

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Flatten("root.txt", open)
	runtime.ReadMemStats(&after)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `the result has more than 100000 entries, at "root.txt"`)
	// Parse of 100,000 requirements allocates about 55 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(200<<20), "bytes allocated")
}

// Flatten also stops parsing a file at the include that is over the file
// limit. Before, a 20 MB file of 4 million includes made all of them first.
func TestFlatten_LargeFileStopsAtFileLimit(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	content := []byte(strings.Repeat("-r x\n", 4_000_000))
	open := func(string) ([]byte, error) { return content, nil }

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Flatten("root.txt", open)
	runtime.ReadMemStats(&after)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `more than 10000 files are included, at "root.txt"`)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(200<<20), "bytes allocated")
}

// withFlattenLimits replaces the entry and option limits of Parse with three
// limits: one for the entries other than IncludeEntry, one for the includes,
// and one for the per-requirement options and hashes. Flatten replaces
// errTooManyEntries, errTooManyIncludes and errTooManyOptions with its own
// errors.
func TestParse_WithFlattenLimits(t *testing.T) {
	hash := " --hash=sha256:" + strings.Repeat("a", 64)
	tests := []struct {
		name    string
		content string
		limits  flattenLimits
		wantErr error
	}{
		{name: "at both limits", content: "a\n-r x.txt\nb\n", limits: flattenLimits{entries: 2, includes: 1}},
		{name: "one entry over", content: "a\nb\nc\n", limits: flattenLimits{entries: 2, includes: 9}, wantErr: errTooManyEntries},
		{name: "one include over", content: "-r x.txt\n-c y.txt\n", limits: flattenLimits{entries: 9, includes: 1}, wantErr: errTooManyIncludes},
		{name: "includes do not count as entries", content: "a\n-r x.txt\n-c y.txt\n", limits: flattenLimits{entries: 1, includes: 2}},
		{name: "limits of 0 and no entries", content: "# comment\n", limits: flattenLimits{}},
		{name: "option lines count as entries", content: "--pre\na\n", limits: flattenLimits{entries: 1}, wantErr: errTooManyEntries},
		{name: "at the option limit", content: "a" + hash + " -Ca=\nb -Cb=\n", limits: flattenLimits{entries: 9, includes: 9, options: 3}},
		{name: "one option over", content: "a" + hash + " -Ca=\nb -Cb=\n", limits: flattenLimits{entries: 9, includes: 9, options: 2}, wantErr: errTooManyOptions},
		{name: "hashes count as options", content: "a" + hash + "\n", limits: flattenLimits{entries: 9}, wantErr: errTooManyOptions},
		{name: "options of an unnamed entry count", content: "./a.whl -Ca=\n", limits: flattenLimits{entries: 9}, wantErr: errTooManyOptions},
		{name: "option lines do not count as options", content: "--pre\n-i https://x\n", limits: flattenLimits{entries: 2}},
		{
			// Flatten has its own limits, so the limit of Parse does not apply.
			name:    "more than maxParseEntries",
			content: strings.Repeat("a\n", maxParseEntries) + "-r x.txt\n",
			limits:  flattenLimits{entries: maxParseEntries, includes: 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.content, withFlattenLimits(tt.limits))
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			unlimited, err := Parse(tt.content, withFlattenLimits(flattenLimits{entries: 1 << 30, includes: 1 << 30, options: 1 << 30}))
			require.NoError(t, err)
			assert.Equal(t, unlimited.Entries, f.Entries, "same entries as with no limit")
		})
	}
}

// optionLines returns n lines, each a requirement with maxLineOptions
// per-requirement options.
func optionLines(n int) string {
	return strings.Repeat("foo"+strings.Repeat(" -Ca=", maxLineOptions)+"\n", n)
}

// The per-requirement options and hashes of a file have a limit, because
// maxLineOptions limits only one line, and maxParseEntries does not count
// them. Found by review: before, 133 lines of 99,999 options (63 MiB) gave
// 13.3 million options, allocated 5.3 GiB and kept 0.9 GiB, with no error.
func TestParse_OptionLimit(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	atLimit := optionLines(maxParseOptions / maxLineOptions)
	f, err := Parse(atLimit)
	require.NoError(t, err)
	options := 0
	for _, e := range f.Entries {
		options += entryOptions(e)
	}
	assert.Equal(t, maxParseOptions, options)

	// Parse stops at the line that is over the limit, so the rest of the
	// file costs nothing. The 10 lines before it allocate about 400 MB.
	huge := atLimit + optionLines(123)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = Parse(huge)
	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, ErrInvalidRequirementsFile)
	assert.Contains(t, err.Error(), "line 11: the file has more than 1000000 per-requirement options and hashes")
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<30), "bytes allocated")
}

// Flatten counts the per-requirement options of a file again for each include
// of the file, as it counts the entries.
func TestFlatten_OptionLimitCountsEachInclude(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	// 600,000 options: one include is under the limit, and two are over it.
	opts := []byte(optionLines(6))
	open := func(string) ([]byte, error) { return opts, nil }

	f, err := Flatten("root.txt", withRoot("-r opts.txt\n", open))
	require.NoError(t, err)
	assert.Len(t, f.Entries, 6)

	_, err = Flatten("root.txt", withRoot("-r opts.txt\n-c opts.txt\n", open))
	require.ErrorIs(t, err, ErrInvalidRequirementsFile)
	assert.Contains(t, err.Error(), `the result has more than 1000000 per-requirement options and hashes, at "opts.txt"`)
}

// Flatten stops parsing a file at the line that is over the option limit.
func TestFlatten_LargeFileStopsAtOptionLimit(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	content := []byte(optionLines(133))
	open := func(string) ([]byte, error) { return content, nil }

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Flatten("root.txt", open)
	runtime.ReadMemStats(&after)

	require.ErrorIs(t, err, ErrInvalidRequirementsFile)
	assert.Contains(t, err.Error(), `the result has more than 1000000 per-requirement options and hashes, at "root.txt"`)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<30), "bytes allocated")
}

// Flatten counts the bytes that ${NAME} expansion adds in maxIncludedBytes,
// also for each later include of a file that it parsed once. Without this,
// each of 10,000 included files could add maxEnvExpansion bytes.
func TestFlatten_EnvExpansionCountsInByteLimit(t *testing.T) {
	value := strings.Repeat("x", 15<<20) // 15 MiB
	lookup := func(string) (string, bool) { return value, true }

	tests := []struct {
		name     string
		includes int
		wantErr  string
	}{
		// 4 × 15 MiB is under 64 MiB.
		{name: "four includes", includes: 4},
		// 5 × 15 MiB is over 64 MiB, although the raw files are small.
		{name: "five includes", includes: 5, wantErr: `included files are more than 67108864 bytes in total, at "a.txt"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			open := withRoot(strings.Repeat("-r a.txt\n", tt.includes), func(string) ([]byte, error) {
				return []byte("${A}\n"), nil
			})
			f, err := Flatten("root.txt", open, WithEnv(lookup))
			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.Len(t, f.Entries, tt.includes)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// When Flatten has less than maxEnvExpansion left under maxIncludedBytes, an
// expansion over what is left is a byte-limit error, not an expansion error.
func TestFlatten_EnvExpansionOverBytesLeft(t *testing.T) {
	value := strings.Repeat("x", 10<<20) // 10 MiB
	lookup := func(string) (string, bool) { return value, true }
	// The root is 60 MiB of comment, so 4 MiB are left for a.txt.
	root := "-r a.txt\n#" + strings.Repeat("c", 60<<20) + "\n"
	open := withRoot(root, func(string) ([]byte, error) { return []byte("${A}\n"), nil })

	_, err := Flatten("root.txt", open, WithEnv(lookup))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `included files are more than 67108864 bytes in total, at "a.txt"`)
}

// Flatten counts the expanded size of a file in maxIncludedBytes, so a line
// that expansion makes shorter gives bytes back to the lines after it. Before,
// the bytes left under maxIncludedBytes counted only the lines that grow, so
// a file under the limit after expansion gave the byte-limit error.
func TestFlatten_ByteLimitCountsShorterLines(t *testing.T) {
	name := strings.Repeat("S", 1021) // ${name} is 1,024 bytes.
	lookup := func(n string) (string, bool) {
		switch n {
		case name:
			return "a", true
		case "B":
			return strings.Repeat("b", 5<<20), true // 5 MiB
		case "C":
			return strings.Repeat("c", 7<<20), true // 7 MiB
		}
		return "", false
	}
	// 58 MiB of comment, then a line of 2 MiB that expansion makes about
	// 2 MiB shorter. So 4 MiB are left before expansion, and about 6 MiB
	// after the second line.
	shrink := "--index-url " + strings.Repeat("${"+name+"}", 2048) + "\n"
	root := "#" + strings.Repeat("c", 58<<20) + "\n" + shrink

	// 5 MiB more: the expanded file is about 63 MiB, under the limit.
	f, err := Flatten("root.txt", withRoot(root+"--extra-index-url ${B}\n", nil), WithEnv(lookup))
	require.NoError(t, err)
	assert.Len(t, f.Entries, 2)

	// 7 MiB more: the expanded file is about 65 MiB, over the limit.
	_, err = Flatten("root.txt", withRoot(root+"--extra-index-url ${C}\n", nil), WithEnv(lookup))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `included files are more than 67108864 bytes in total, at "root.txt"`)
}
