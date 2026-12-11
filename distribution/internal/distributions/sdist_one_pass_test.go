// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tarEntry is one file of a test sdist: its text, or zeros bytes of zeros.
type tarEntry struct {
	name  string
	text  string
	zeros uint64
}

// zeroReader gives an endless stream of zero bytes.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// writeSDist writes a .tar.gz with entries, in order, and returns its path.
func writeSDist(t *testing.T, entries []tarEntry) string {
	t.Helper()
	var buf bytes.Buffer
	gzw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	require.NoError(t, err)
	tw := tar.NewWriter(gzw)
	for _, e := range entries {
		size := int64(len(e.text))
		if e.zeros > 0 {
			size = int64(e.zeros)
		}
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: size}))
		if e.zeros > 0 {
			_, err = io.CopyN(tw, zeroReader{}, int64(e.zeros))
		} else {
			_, err = tw.Write([]byte(e.text))
		}
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())
	path := filepath.Join(t.TempDir(), "example-1.0.tar.gz")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
	return path
}

func metadata(name string) string {
	return "Metadata-Version: 2.1\nName: " + name + "\n"
}

// readPKGInfoInOnePass must pick the same PKG-INFO as readPKGInfoByName, which
// reads the archive once to list it and again for each candidate.
func TestReadPKGInfoInOnePass_MatchesReadByName(t *testing.T) {
	// 14 candidates of the same depth: more than sort.Slice keeps in order.
	var sameDepth []tarEntry
	for i := range 14 {
		sameDepth = append(sameDepth, tarEntry{name: fmt.Sprintf("d%d/PKG-INFO", i), text: metadata(fmt.Sprint(i))})
	}

	tests := []struct {
		name    string
		entries []tarEntry
		// want is the Name in the chosen PKG-INFO. Empty means an error.
		want string
		// wantErr is a part of the error text.
		wantErr string
		// wantErrIs is an error that the error must wrap.
		wantErrIs error
	}{
		{
			name: "shallower path wins over an earlier deeper one",
			entries: []tarEntry{
				{name: "pkg/PKG-INFO", text: metadata("deep")},
				{name: "PKG-INFO", text: metadata("root")},
			},
			want: "root",
		},
		{
			name: "candidate without Metadata-Version is skipped",
			entries: []tarEntry{
				{name: "PKG-INFO", text: "not metadata"},
				{name: "pkg/PKG-INFO", text: metadata("deep")},
			},
			want: "deep",
		},
		{
			name: "same depth: first in archive order",
			entries: []tarEntry{
				{name: "b/PKG-INFO", text: metadata("first")},
				{name: "a/PKG-INFO", text: metadata("second")},
			},
			want: "first",
		},
		{
			name:    "many candidates of the same depth: first in archive order",
			entries: sameDepth,
			want:    "0",
		},
		{
			// Before, any name that held PKG-INFO was a candidate, so the
			// shallow PKG-INFO.txt won.
			name: "only a PKG-INFO at the root or in a top directory is a candidate",
			entries: []tarEntry{
				{name: "PKG-INFO.txt", text: metadata("txt")},
				{name: "pkg/x/PKG-INFO", text: metadata("deep")},
				{name: "pkg/PKG-INFO.bak", text: metadata("bak")},
				{name: "pkg/NOTPKG-INFO", text: metadata("not")},
				{name: "pkg/PKG-INFO", text: metadata("top")},
			},
			want: "top",
		},
		{
			name:    "a candidate in a deeper directory is not read",
			entries: []tarEntry{{name: "pkg/pkg.egg-info/PKG-INFO", text: metadata("deep")}},
			wantErr: "no PKG-INFO in archive",
		},
		{
			name:    "a leading ./ does not count",
			entries: []tarEntry{{name: "./pkg/PKG-INFO", text: metadata("dot")}},
			want:    "dot",
		},
		{
			name: "too large shallow candidate is an error",
			entries: []tarEntry{
				{name: "PKG-INFO", zeros: archiver.MaxReadSize + 1},
				{name: "pkg/PKG-INFO", text: metadata("deep")},
			},
			wantErr:   `error reading file "PKG-INFO" from archive`,
			wantErrIs: archiver.ErrTooLarge,
		},
		{
			name: "too large deeper candidate is not reached",
			entries: []tarEntry{
				{name: "pkg/PKG-INFO", zeros: archiver.MaxReadSize + 1},
				{name: "PKG-INFO", text: metadata("root")},
			},
			want: "root",
		},
		{
			name:    "no PKG-INFO",
			entries: []tarEntry{{name: "pkg/setup.py", text: "setup()"}},
			wantErr: "no PKG-INFO in archive",
		},
		{
			name:    "no candidate holds Metadata-Version",
			entries: []tarEntry{{name: "pkg/PKG-INFO", text: "not metadata"}},
			wantErr: "no PKG-INFO in archive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeSDist(t, tt.entries)
			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()
			scanner, ok := reader.(archiver.Scanner)
			require.True(t, ok, "a tar reader is a Scanner")

			onePass, onePassErr := readPKGInfoInOnePass(scanner, path)
			byName, byNameErr := readPKGInfoByName(reader, path)

			if tt.wantErr != "" {
				require.Error(t, onePassErr)
				require.Error(t, byNameErr)
				assert.Equal(t, byNameErr.Error(), onePassErr.Error(), "same error")
				assert.Contains(t, onePassErr.Error(), tt.wantErr)
				if tt.wantErrIs != nil {
					assert.True(t, errors.Is(onePassErr, tt.wantErrIs), "want %v", tt.wantErrIs)
				}
				return
			}
			require.NoError(t, onePassErr)
			require.NoError(t, byNameErr)
			assert.Equal(t, string(byName), string(onePass), "same PKG-INFO")
			assert.Equal(t, metadata(tt.want), string(onePass))
		})
	}
}

// A stream that breaks after the PKG-INFO is still an error, as when the
// whole archive was listed first.
func TestReadPKGInfoInOnePass_BrokenStream(t *testing.T) {
	// Random bytes do not compress, so cutting the archive in half cuts
	// into this entry, after the PKG-INFO.
	noise := make([]byte, 256<<10)
	_, err := rand.NewChaCha8([32]byte{1}).Read(noise)
	require.NoError(t, err)
	path := writeSDist(t, []tarEntry{
		{name: "pkg/PKG-INFO", text: metadata("root")},
		{name: "pkg/noise.bin", text: string(noise)},
	})
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data[:len(data)/2], 0o600))

	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, reader.Close())
	}()
	_, onePassErr := readPKGInfoInOnePass(reader.(archiver.Scanner), path)
	_, byNameErr := readPKGInfoByName(reader, path)
	assert.Error(t, onePassErr)
	assert.Error(t, byNameErr)
}

// readRecorder is a Scanner that records the entries that are read: "Scan"
// for each call to Scan, the name of each entry that Scan reads, and
// "ReadFile " and the name for each call to ReadFile.
type readRecorder struct {
	archiver.Scanner
	read []string
}

func (r *readRecorder) Scan(budget *uint64, match func(name string, size uint64) bool, visit func(name string, data []byte, err error)) error {
	r.read = append(r.read, "Scan")
	return r.Scanner.Scan(budget, func(name string, size uint64) bool {
		ok := match(name, size)
		if ok {
			r.read = append(r.read, name)
		}
		return ok
	}, visit)
}

func (r *readRecorder) ReadFile(name string) ([]byte, error) {
	r.read = append(r.read, "ReadFile "+name)
	return r.Scanner.ReadFile(name)
}

// notMetadata returns a PKG-INFO candidate of exactly size bytes that does
// not hold "Metadata-Version".
func notMetadata(size int) string {
	const text = "not metadata"
	return text + strings.Repeat("\n", size-len(text))
}

// largeMetadata returns a PKG-INFO for name of more than size bytes.
func largeMetadata(name string, size int) string {
	return metadata(name) + strings.Repeat("\n", size)
}

// readPKGInfoInOnePass reads a candidate only if it can replace the one found
// so far, and it reads at most maxScanRead bytes of candidates in the first
// scan. It reads the other candidates that can replace the one found in one
// second scan, never with ReadFile, so it decompresses the archive at most
// twice. Before, it read every candidate, so 20 deeper candidates of 32 MiB
// after the root PKG-INFO allocated 3.7 GB, and so did 20 candidates of
// 32 MiB in order of decreasing depth.
func TestReadPKGInfoInOnePass_ReadsOnlyCandidatesThatCanWin(t *testing.T) {
	tests := []struct {
		name     string
		entries  []tarEntry
		wantRead []string
	}{
		{
			name: "deeper candidates after a good one",
			entries: []tarEntry{
				{name: "PKG-INFO", text: metadata("root")},
				{name: "x/PKG-INFO", zeros: 1 << 20},
				{name: "x/PKG-INFO", zeros: 1 << 20},
			},
			wantRead: []string{"Scan", "PKG-INFO"},
		},
		{
			name: "candidates of the same depth after a good one",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: metadata("first")},
				{name: "b/PKG-INFO", text: metadata("second")},
			},
			wantRead: []string{"Scan", "a/PKG-INFO"},
		},
		{
			name: "a candidate without Metadata-Version does not end the search",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: "not metadata"},
				{name: "b/PKG-INFO", text: metadata("second")},
				{name: "c/PKG-INFO", text: metadata("third")},
			},
			wantRead: []string{"Scan", "a/PKG-INFO", "b/PKG-INFO"},
		},
		{
			name: "a shallower candidate after a good one is read",
			entries: []tarEntry{
				{name: "x/PKG-INFO", text: metadata("deep")},
				{name: "PKG-INFO", text: metadata("root")},
				{name: "y/PKG-INFO", text: metadata("deep2")},
			},
			wantRead: []string{"Scan", "x/PKG-INFO", "PKG-INFO"},
		},
		{
			name: "large deeper candidates before the root are not read",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: largeMetadata("a", maxScanRead)},
				{name: "b/PKG-INFO", text: largeMetadata("b", maxScanRead)},
				{name: "PKG-INFO", text: metadata("root")},
			},
			wantRead: []string{"Scan", "PKG-INFO"},
		},
		{
			name: "a large candidate before the one found is read in a second scan",
			entries: []tarEntry{
				{name: "x/PKG-INFO", text: metadata("deep")},
				{name: "PKG-INFO", text: largeMetadata("root", maxScanRead)},
			},
			wantRead: []string{"Scan", "x/PKG-INFO", "Scan", "PKG-INFO"},
		},
		{
			// The second scan reads a/PKG-INFO, which readPKGInfoByName
			// reads after PKG-INFO, because it comes first in the archive.
			name: "large candidates are read in archive order in one second scan",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: largeMetadata("deep", maxScanRead)},
				{name: "PKG-INFO", text: "not metadata" + strings.Repeat("\n", maxScanRead)},
				{name: "b/PKG-INFO", text: largeMetadata("b", maxScanRead)},
			},
			wantRead: []string{"Scan", "Scan", "a/PKG-INFO", "PKG-INFO"},
		},
		{
			name: "the scan reads at most maxScanRead bytes in all",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: largeMetadata("deep", maxScanRead*3/5)},
				{name: "PKG-INFO", text: largeMetadata("shallow", maxScanRead*3/5)},
			},
			wantRead: []string{"Scan", "a/PKG-INFO", "Scan", "PKG-INFO"},
		},
		{
			name: "a large candidate that fails to read is an error",
			entries: []tarEntry{
				{name: "a/PKG-INFO", zeros: archiver.MaxReadSize + 1},
				{name: "b/PKG-INFO", text: metadata("second")},
			},
			wantRead: []string{"Scan", "b/PKG-INFO", "Scan", "a/PKG-INFO"},
		},
		{
			name: "a large candidate after the one found is not read",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: metadata("first")},
				{name: "PKG-INFO", text: largeMetadata("root", maxScanRead)},
				{name: "b/PKG-INFO", text: largeMetadata("second", maxScanRead)},
			},
			wantRead: []string{"Scan", "a/PKG-INFO", "Scan", "PKG-INFO"},
		},
		{
			name: "small candidates after maxScanRead is spent take one second scan",
			entries: []tarEntry{
				{name: "x/PKG-INFO", text: notMetadata(maxScanRead)},
				{name: "a/PKG-INFO", text: "not metadata"},
				{name: "b/PKG-INFO", text: "not metadata"},
				{name: "c/PKG-INFO", text: metadata("c")},
				{name: "d/PKG-INFO", text: metadata("d")},
			},
			wantRead: []string{"Scan", "x/PKG-INFO", "Scan", "a/PKG-INFO", "b/PKG-INFO", "c/PKG-INFO"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeSDist(t, tt.entries)
			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()
			recorder := &readRecorder{Scanner: reader.(archiver.Scanner)}

			onePass, onePassErr := readPKGInfoInOnePass(recorder, path)
			byName, byNameErr := readPKGInfoByName(reader, path)
			assert.Equal(t, fmt.Sprint(byNameErr), fmt.Sprint(onePassErr), "same error as readPKGInfoByName")
			assert.Equal(t, string(byName), string(onePass), "same PKG-INFO as readPKGInfoByName")
			assert.Equal(t, tt.wantRead, recorder.read, "entries read")
		})
	}
}

// When an sdist may have only one candidate, readPKGInfoInOnePassCount reads
// the first candidate whatever its size, and never scans the archive a second
// time. Before, a real sdist with a PKG-INFO of more than maxScanRead bytes,
// such as one with a long description, took two scans: twice the time, and
// twice the decompression.
func TestReadPKGInfoInOnePassCount_OnlyOne(t *testing.T) {
	long := largeMetadata("example", 2<<20)
	tests := []struct {
		name           string
		entries        []tarEntry
		wantRead       []string
		wantData       string
		wantCandidates int
		wantErr        string
	}{
		{
			name: "a PKG-INFO with a long description",
			entries: []tarEntry{
				{name: "example-1.0/PKG-INFO", text: long},
				{name: "example-1.0/filler", zeros: 1 << 20},
			},
			wantRead:       []string{"Scan", "example-1.0/PKG-INFO"},
			wantData:       long,
			wantCandidates: 1,
		},
		{
			name:           "a small PKG-INFO",
			entries:        []tarEntry{{name: "example-1.0/PKG-INFO", text: metadata("example")}},
			wantRead:       []string{"Scan", "example-1.0/PKG-INFO"},
			wantData:       metadata("example"),
			wantCandidates: 1,
		},
		{
			name:           "a PKG-INFO over archiver.MaxReadSize",
			entries:        []tarEntry{{name: "example-1.0/PKG-INFO", zeros: archiver.MaxReadSize + 1}},
			wantRead:       []string{"Scan", "example-1.0/PKG-INFO"},
			wantCandidates: 1,
			wantErr:        archiver.ErrTooLarge.Error(),
		},
		{
			name:           "a PKG-INFO without Metadata-Version",
			entries:        []tarEntry{{name: "example-1.0/PKG-INFO", text: notMetadata(2 << 20)}},
			wantRead:       []string{"Scan", "example-1.0/PKG-INFO"},
			wantCandidates: 1,
			wantErr:        "no PKG-INFO in archive",
		},
		{
			name:     "no candidates",
			entries:  []tarEntry{{name: "example-1.0/setup.py", text: "x"}},
			wantRead: []string{"Scan"},
			wantErr:  "no PKG-INFO in archive",
		},
		{
			// The second candidate makes the sdist an error, so the scan
			// does not read it, and there is no second scan.
			name: "a large candidate after the first",
			entries: []tarEntry{
				{name: "x/PKG-INFO", text: metadata("deep")},
				{name: "PKG-INFO", text: long},
			},
			wantRead:       []string{"Scan", "x/PKG-INFO"},
			wantCandidates: 2,
		},
		{
			name: "a large first candidate",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: long},
				{name: "PKG-INFO", text: metadata("root")},
				{name: "b/PKG-INFO", text: metadata("b")},
			},
			wantRead:       []string{"Scan", "a/PKG-INFO"},
			wantCandidates: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeSDist(t, tt.entries)
			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()
			recorder := &readRecorder{Scanner: reader.(archiver.Scanner)}

			data, candidates, err := readPKGInfoInOnePassCount(recorder, path, true)
			assert.Equal(t, tt.wantRead, recorder.read, "entries read")
			assert.Equal(t, tt.wantCandidates, candidates, "candidates")
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantData, string(data))
		})
	}
}

// When two tar entries have the same name, each one is read, whether or not
// an earlier candidate spent maxScanRead. Before, the first scan read each
// one, but a deferred candidate was read with ReadFile, which reads the first
// entry of that name for both.
func TestReadPKGInfoInOnePass_DuplicateNames(t *testing.T) {
	// afterSpent puts entries after a candidate that spends maxScanRead, so
	// that the first scan defers them and the second scan reads them.
	afterSpent := func(entries ...tarEntry) []tarEntry {
		return append([]tarEntry{{name: "x/PKG-INFO", text: notMetadata(maxScanRead)}}, entries...)
	}
	notMeta := tarEntry{name: "a/PKG-INFO", text: "not metadata"}

	tests := []struct {
		name    string
		entries []tarEntry
		// want is the Name in the chosen PKG-INFO. Empty means an error.
		want string
		// wantErr is a part of the error text.
		wantErr string
		// wantErrIs is an error that the error must wrap.
		wantErrIs error
		wantRead  []string
	}{
		{
			name:     "the second holds Metadata-Version, in the first scan",
			entries:  []tarEntry{notMeta, {name: "a/PKG-INFO", text: metadata("second")}},
			want:     "second",
			wantRead: []string{"Scan", "a/PKG-INFO", "a/PKG-INFO"},
		},
		{
			name:     "the second holds Metadata-Version, in the second scan",
			entries:  afterSpent(notMeta, tarEntry{name: "a/PKG-INFO", text: metadata("second")}),
			want:     "second",
			wantRead: []string{"Scan", "x/PKG-INFO", "Scan", "a/PKG-INFO", "a/PKG-INFO"},
		},
		{
			name: "both hold Metadata-Version, in the first scan",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: metadata("first")},
				{name: "a/PKG-INFO", text: metadata("second")},
			},
			want:     "first",
			wantRead: []string{"Scan", "a/PKG-INFO"},
		},
		{
			name: "both hold Metadata-Version, in the second scan",
			entries: afterSpent(
				tarEntry{name: "a/PKG-INFO", text: metadata("first")},
				tarEntry{name: "a/PKG-INFO", text: metadata("second")},
			),
			want:     "first",
			wantRead: []string{"Scan", "x/PKG-INFO", "Scan", "a/PKG-INFO"},
		},
		{
			name:     "only the last of three holds Metadata-Version, in the second scan",
			entries:  afterSpent(notMeta, notMeta, tarEntry{name: "a/PKG-INFO", text: metadata("third")}),
			want:     "third",
			wantRead: []string{"Scan", "x/PKG-INFO", "Scan", "a/PKG-INFO", "a/PKG-INFO", "a/PKG-INFO"},
		},
		{
			name:     "only the second is deferred",
			entries:  []tarEntry{notMeta, {name: "a/PKG-INFO", text: largeMetadata("second", maxScanRead)}},
			want:     "second",
			wantRead: []string{"Scan", "a/PKG-INFO", "Scan", "a/PKG-INFO"},
		},
		{
			name: "only the first is deferred",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: largeMetadata("first", maxScanRead)},
				{name: "a/PKG-INFO", text: metadata("second")},
			},
			want:     "first",
			wantRead: []string{"Scan", "a/PKG-INFO", "Scan", "a/PKG-INFO"},
		},
		{
			name:     "neither holds Metadata-Version, in the first scan",
			entries:  []tarEntry{notMeta, notMeta},
			wantErr:  "no PKG-INFO in archive",
			wantRead: []string{"Scan", "a/PKG-INFO", "a/PKG-INFO"},
		},
		{
			name:     "neither holds Metadata-Version, in the second scan",
			entries:  afterSpent(notMeta, notMeta),
			wantErr:  "no PKG-INFO in archive",
			wantRead: []string{"Scan", "x/PKG-INFO", "Scan", "a/PKG-INFO", "a/PKG-INFO"},
		},
		{
			name: "the first fails to read",
			entries: []tarEntry{
				{name: "a/PKG-INFO", zeros: archiver.MaxReadSize + 1},
				{name: "a/PKG-INFO", text: metadata("second")},
			},
			wantErr:   `error reading file "a/PKG-INFO" from archive`,
			wantErrIs: archiver.ErrTooLarge,
			wantRead:  []string{"Scan", "a/PKG-INFO", "Scan", "a/PKG-INFO"},
		},
		{
			name: "the second fails to read, after the first holds Metadata-Version",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: metadata("first")},
				{name: "a/PKG-INFO", zeros: archiver.MaxReadSize + 1},
			},
			want:     "first",
			wantRead: []string{"Scan", "a/PKG-INFO"},
		},
		{
			name: "a shallower candidate before them wins",
			entries: []tarEntry{
				{name: "PKG-INFO", text: metadata("root")},
				notMeta,
				{name: "a/PKG-INFO", text: metadata("second")},
			},
			want:     "root",
			wantRead: []string{"Scan", "PKG-INFO"},
		},
		{
			name: "a shallower candidate after them wins",
			entries: []tarEntry{
				notMeta,
				{name: "a/PKG-INFO", text: metadata("second")},
				{name: "PKG-INFO", text: metadata("root")},
			},
			want:     "root",
			wantRead: []string{"Scan", "a/PKG-INFO", "a/PKG-INFO", "PKG-INFO"},
		},
		{
			name: "duplicates at the root",
			entries: []tarEntry{
				{name: "PKG-INFO", text: "not metadata"},
				{name: "PKG-INFO", text: metadata("second")},
			},
			want:     "second",
			wantRead: []string{"Scan", "PKG-INFO", "PKG-INFO"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeSDist(t, tt.entries)
			reader, err := archiver.NewArchiveReader(path)
			require.NoError(t, err)
			defer func() {
				require.NoError(t, reader.Close())
			}()
			recorder := &readRecorder{Scanner: reader.(archiver.Scanner)}

			got, err := readPKGInfoInOnePass(recorder, path)
			assert.Equal(t, tt.wantRead, recorder.read, "entries read")
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				if tt.wantErrIs != nil {
					assert.ErrorIs(t, err, tt.wantErrIs)
				}
				return
			}
			require.NoError(t, err)
			// largeMetadata pads with newlines, so compare without them.
			assert.Equal(t, strings.TrimRight(metadata(tt.want), "\n"), strings.TrimRight(string(got), "\n"))
		})
	}
}
