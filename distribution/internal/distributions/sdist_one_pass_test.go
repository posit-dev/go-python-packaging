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
	zeros int64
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
			size = e.zeros
		}
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: size}))
		if e.zeros > 0 {
			_, err = io.CopyN(tw, zeroReader{}, e.zeros)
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
				{name: "pkg/pkg.egg-info/PKG-INFO", text: metadata("deep")},
				{name: "pkg/PKG-INFO", text: metadata("root")},
			},
			want: "root",
		},
		{
			name: "candidate without Metadata-Version is skipped",
			entries: []tarEntry{
				{name: "pkg/PKG-INFO", text: "not metadata"},
				{name: "pkg/pkg.egg-info/PKG-INFO", text: metadata("deep")},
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
			name: "any name that holds PKG-INFO is a candidate",
			entries: []tarEntry{
				{name: "pkg/x/PKG-INFO", text: metadata("deep")},
				{name: "pkg/PKG-INFO.bak", text: metadata("bak")},
			},
			want: "bak",
		},
		{
			name: "too large shallow candidate is an error",
			entries: []tarEntry{
				{name: "pkg/PKG-INFO", zeros: archiver.MaxReadSize + 1},
				{name: "pkg/x/PKG-INFO", text: metadata("deep")},
			},
			wantErr:   `error reading file "pkg/PKG-INFO" from archive`,
			wantErrIs: archiver.ErrTooLarge,
		},
		{
			name: "too large deeper candidate is not reached",
			entries: []tarEntry{
				{name: "pkg/x/PKG-INFO", zeros: archiver.MaxReadSize + 1},
				{name: "pkg/PKG-INFO", text: metadata("root")},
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

// readRecorder is a Scanner that records the entries that are read: the name
// of each entry that Scan reads, and "ReadFile " and the name for each call
// to ReadFile.
type readRecorder struct {
	archiver.Scanner
	read []string
}

func (r *readRecorder) Scan(match func(name string, size int64) bool, visit func(name string, data []byte, err error)) error {
	return r.Scanner.Scan(func(name string, size int64) bool {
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

// largeMetadata returns a PKG-INFO for name of more than size bytes.
func largeMetadata(name string, size int) string {
	return metadata(name) + strings.Repeat("\n", size)
}

// readPKGInfoInOnePass reads a candidate only if it can replace the one found
// so far, and it reads at most maxScanRead bytes of candidates in the scan. It
// reads a larger candidate after the scan, only if readPKGInfoByName would
// read it. Before, it read every candidate, so 20 deeper candidates of 32 MiB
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
			wantRead: []string{"PKG-INFO"},
		},
		{
			name: "candidates of the same depth after a good one",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: metadata("first")},
				{name: "b/PKG-INFO", text: metadata("second")},
			},
			wantRead: []string{"a/PKG-INFO"},
		},
		{
			name: "a candidate without Metadata-Version does not end the search",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: "not metadata"},
				{name: "b/PKG-INFO", text: metadata("second")},
				{name: "c/PKG-INFO", text: metadata("third")},
			},
			wantRead: []string{"a/PKG-INFO", "b/PKG-INFO"},
		},
		{
			name: "a shallower candidate after a good one is read",
			entries: []tarEntry{
				{name: "pkg/x/PKG-INFO", text: metadata("deep")},
				{name: "pkg/PKG-INFO", text: metadata("root")},
				{name: "pkg/y/PKG-INFO", text: metadata("deep2")},
			},
			wantRead: []string{"pkg/x/PKG-INFO", "pkg/PKG-INFO"},
		},
		{
			name: "large candidates of decreasing depth are not read",
			entries: []tarEntry{
				{name: "a/b/c/PKG-INFO", text: largeMetadata("c", maxScanRead)},
				{name: "a/b/PKG-INFO", text: largeMetadata("b", maxScanRead)},
				{name: "a/PKG-INFO", text: largeMetadata("a", maxScanRead)},
				{name: "PKG-INFO", text: metadata("root")},
			},
			wantRead: []string{"PKG-INFO"},
		},
		{
			name: "a large candidate before the one found is read after the scan",
			entries: []tarEntry{
				{name: "x/PKG-INFO", text: metadata("deep")},
				{name: "PKG-INFO", text: largeMetadata("root", maxScanRead)},
			},
			wantRead: []string{"x/PKG-INFO", "ReadFile PKG-INFO"},
		},
		{
			name: "large candidates after the scan are read by depth, then archive order",
			entries: []tarEntry{
				{name: "a/b/PKG-INFO", text: largeMetadata("deep", maxScanRead)},
				{name: "a/PKG-INFO", text: "not metadata" + strings.Repeat("\n", maxScanRead)},
				{name: "b/PKG-INFO", text: largeMetadata("b", maxScanRead)},
				{name: "c/PKG-INFO", text: largeMetadata("c", maxScanRead)},
			},
			wantRead: []string{"ReadFile a/PKG-INFO", "ReadFile b/PKG-INFO"},
		},
		{
			name: "the scan reads at most maxScanRead bytes in all",
			entries: []tarEntry{
				{name: "a/b/PKG-INFO", text: largeMetadata("deep", maxScanRead*3/5)},
				{name: "a/PKG-INFO", text: largeMetadata("shallow", maxScanRead*3/5)},
			},
			wantRead: []string{"a/b/PKG-INFO", "ReadFile a/PKG-INFO"},
		},
		{
			name: "a large candidate that fails to read is an error",
			entries: []tarEntry{
				{name: "a/PKG-INFO", zeros: archiver.MaxReadSize + 1},
				{name: "b/PKG-INFO", text: metadata("second")},
			},
			wantRead: []string{"b/PKG-INFO", "ReadFile a/PKG-INFO"},
		},
		{
			name: "a large candidate after the one found is not read",
			entries: []tarEntry{
				{name: "a/PKG-INFO", text: metadata("first")},
				{name: "PKG-INFO", text: largeMetadata("root", maxScanRead)},
				{name: "b/PKG-INFO", text: largeMetadata("second", maxScanRead)},
			},
			wantRead: []string{"a/PKG-INFO", "ReadFile PKG-INFO"},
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
