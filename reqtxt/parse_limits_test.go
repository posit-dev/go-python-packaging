// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"runtime"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/race"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A File from Parse may have at most maxParseEntries entries. Every kind of
// entry counts, includes too.
func TestParse_EntryLimit(t *testing.T) {
	tests := []struct {
		name        string
		content     string
		opts        []ParseOption
		wantEntries int
		wantErr     string
	}{
		{name: "requirements at the limit", content: strings.Repeat("a\n", maxParseEntries), wantEntries: maxParseEntries},
		{
			name:    "requirements one over the limit",
			content: strings.Repeat("a\n", maxParseEntries+1),
			wantErr: "line 100001: the file has more than 100000 entries",
		},
		{
			name:    "includes count",
			content: strings.Repeat("a\n", maxParseEntries) + "-r x.txt\n",
			wantErr: "line 100001: the file has more than 100000 entries",
		},
		{
			name:    "option lines count",
			content: strings.Repeat("--pre\n", maxParseEntries+1),
			wantErr: "line 100001: the file has more than 100000 entries",
		},
		{
			// Comments and blank lines are not entries. The error gives the
			// physical line.
			name:    "comments do not count",
			content: "# comment\n\n" + strings.Repeat("a\n", maxParseEntries+1),
			wantErr: "line 100003: the file has more than 100000 entries",
		},
		{
			name:    "with WithEnv",
			content: strings.Repeat("${A}\n", maxParseEntries+1),
			opts:    []ParseOption{WithEnv(func(string) (string, bool) { return "a", true })},
			wantErr: "line 100001: the file has more than 100000 entries",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.content, tt.opts...)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, f.Entries, tt.wantEntries)
		})
	}
}

// Parse stops at the entry limit, so a large file costs about as much as the
// limit, not as much as the file. Found by review: 8 MiB of "a\n" allocated
// 2.2 GB, with no limit.
func TestParse_LargeFileStopsAtEntryLimit(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector adds allocations")
	}
	content := strings.Repeat("a\n", 4_000_000)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Parse(content)
	runtime.ReadMemStats(&after)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "the file has more than 100000 entries")
	// Parse of 100,000 requirements allocates about 55 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(200<<20), "bytes allocated")
}
