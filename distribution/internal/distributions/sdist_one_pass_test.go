// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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

// meta, txt and zeros give one tarEntry each, to keep table rows short.
func meta(name, pkg string) tarEntry          { return tarEntry{name: name, text: metadata(pkg)} }
func txt(name, text string) tarEntry          { return tarEntry{name: name, text: text} }
func zeros(name string, size uint64) tarEntry { return tarEntry{name: name, zeros: size} }

// readRecorder is an ArchiveReader that records the entries that are read: "Scan"
// for each call to Scan, the name of each entry that Scan reads, and
// "ReadFile " and the name for each call to ReadFile.
type readRecorder struct {
	archiver.ArchiveReader
	read []string
}

func (r *readRecorder) Scan(budget *uint64, match func(name string, size uint64) bool, visit func(name string, data []byte, err error)) error {
	r.read = append(r.read, "Scan")
	return r.ArchiveReader.Scan(budget, func(name string, size uint64) bool {
		ok := match(name, size)
		if ok {
			r.read = append(r.read, name)
		}
		return ok
	}, visit)
}

func (r *readRecorder) ReadFile(name string) ([]byte, error) {
	r.read = append(r.read, "ReadFile "+name)
	return r.ArchiveReader.ReadFile(name)
}

// openRecorded writes entries as an sdist and opens it, with a recorder over
// the reader.
func openRecorded(t *testing.T, entries []tarEntry) (string, archiver.ArchiveReader, *readRecorder) {
	t.Helper()
	path := writeSDist(t, entries)
	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reader.Close()) })
	return path, reader, &readRecorder{ArchiveReader: reader}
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

// readPKGInfoInOnePass must pick the same PKG-INFO, or give the same error, as
// readPKGInfoByName, which reads the archive once to list it and again for
// each candidate. It reads a candidate only if it can replace the one found so
// far, in one Scan and never with ReadFile.
func TestReadPKGInfoInOnePass_MatchesReadByName(t *testing.T) {
	// 14 candidates of the same depth: more than sort.Slice keeps in order.
	var sameDepth []tarEntry
	for i := range 14 {
		sameDepth = append(sameDepth, meta(fmt.Sprintf("d%d/PKG-INFO", i), fmt.Sprint(i)))
	}
	const big = maxScanRead
	tooBig := uint64(archiver.MaxReadSize + 1)

	tests := []struct {
		name    string
		entries []tarEntry
		// want is the Name in the chosen PKG-INFO, if not empty.
		want string
		// wantErr is a part of the error text.
		wantErr   string
		wantErrIs error
		// wantRead, if not nil, is what readRecorder records.
		wantRead []string
	}{
		{"shallower path wins over an earlier deeper one", []tarEntry{meta("pkg/PKG-INFO", "deep"), meta("PKG-INFO", "root")}, "root", "", nil, nil},
		{"candidate without Metadata-Version is skipped", []tarEntry{txt("PKG-INFO", "not metadata"), meta("pkg/PKG-INFO", "deep")}, "deep", "", nil, nil},
		{"same depth: first in archive order", []tarEntry{meta("b/PKG-INFO", "first"), meta("a/PKG-INFO", "second")}, "first", "", nil, nil},
		{"many candidates of the same depth: first in archive order", sameDepth, "0", "", nil, nil},
		// Before, any name that held PKG-INFO was a candidate, so the shallow
		// PKG-INFO.txt won.
		{"only a PKG-INFO at the root or in a top directory is a candidate", []tarEntry{
			meta("PKG-INFO.txt", "txt"), meta("pkg/x/PKG-INFO", "deep"), meta("pkg/PKG-INFO.bak", "bak"),
			meta("pkg/NOTPKG-INFO", "not"), meta("pkg/PKG-INFO", "top"),
		}, "top", "", nil, nil},
		{"a candidate in a deeper directory is not read", []tarEntry{meta("pkg/pkg.egg-info/PKG-INFO", "deep")}, "", "no PKG-INFO in archive", nil, nil},
		{"a leading ./ does not count", []tarEntry{meta("./pkg/PKG-INFO", "dot")}, "dot", "", nil, nil},
		{"too large shallow candidate is an error", []tarEntry{zeros("PKG-INFO", tooBig), meta("pkg/PKG-INFO", "deep")},
			"", `error reading file "PKG-INFO" from archive`, archiver.ErrTooLarge, nil},
		{"too large deeper candidate is not reached", []tarEntry{zeros("pkg/PKG-INFO", tooBig), meta("PKG-INFO", "root")}, "root", "", nil, nil},
		{"no PKG-INFO", []tarEntry{txt("pkg/setup.py", "setup()")}, "", "no PKG-INFO in archive", nil, nil},
		{"no candidate holds Metadata-Version", []tarEntry{txt("pkg/PKG-INFO", "not metadata")}, "", "no PKG-INFO in archive", nil, nil},

		{"deeper candidates after a good one", []tarEntry{meta("PKG-INFO", "root"), zeros("x/PKG-INFO", 1<<20), zeros("x/PKG-INFO", 1<<20)},
			"root", "", nil, []string{"Scan", "PKG-INFO"}},
		{"candidates of the same depth after a good one", []tarEntry{meta("a/PKG-INFO", "first"), meta("b/PKG-INFO", "second")},
			"first", "", nil, []string{"Scan", "a/PKG-INFO"}},
		{"a candidate without Metadata-Version does not end the search", []tarEntry{
			txt("a/PKG-INFO", "not metadata"), meta("b/PKG-INFO", "second"), meta("c/PKG-INFO", "third"),
		}, "second", "", nil, []string{"Scan", "a/PKG-INFO", "b/PKG-INFO"}},
		{"a shallower candidate after a good one is read", []tarEntry{meta("x/PKG-INFO", "deep"), meta("PKG-INFO", "root"), meta("y/PKG-INFO", "deep2")},
			"root", "", nil, []string{"Scan", "x/PKG-INFO", "PKG-INFO"}},
		{"a deeper candidate before the root is read, a later one is not", []tarEntry{
			txt("a/PKG-INFO", largeMetadata("a", big)), txt("b/PKG-INFO", largeMetadata("b", big)), meta("PKG-INFO", "root"),
		}, "root", "", nil, []string{"Scan", "a/PKG-INFO", "PKG-INFO"}},
		{"a large shallower candidate after the one found is read", []tarEntry{meta("x/PKG-INFO", "deep"), txt("PKG-INFO", largeMetadata("root", big))},
			"", "", nil, []string{"Scan", "x/PKG-INFO", "PKG-INFO"}},
		// a/PKG-INFO is read first, in archive order; readPKGInfoByName reads
		// it after PKG-INFO.
		{"large candidates are read in archive order", []tarEntry{
			txt("a/PKG-INFO", largeMetadata("deep", big)), txt("PKG-INFO", notMetadata(big+12)), txt("b/PKG-INFO", largeMetadata("b", big)),
		}, "", "", nil, []string{"Scan", "a/PKG-INFO", "PKG-INFO"}},
		{"a large candidate that fails to read is an error", []tarEntry{zeros("a/PKG-INFO", tooBig), meta("b/PKG-INFO", "second")},
			"", `"a/PKG-INFO"`, archiver.ErrTooLarge, []string{"Scan", "a/PKG-INFO"}},
		{"a large shallower candidate is read, a large deeper one is not", []tarEntry{
			meta("a/PKG-INFO", "first"), txt("PKG-INFO", largeMetadata("root", big)), txt("b/PKG-INFO", largeMetadata("second", big)),
		}, "", "", nil, []string{"Scan", "a/PKG-INFO", "PKG-INFO"}},
		{"small candidates after a large one are read in the same scan", []tarEntry{
			txt("x/PKG-INFO", notMetadata(big)), txt("a/PKG-INFO", "not metadata"), txt("b/PKG-INFO", "not metadata"),
			meta("c/PKG-INFO", "c"), meta("d/PKG-INFO", "d"),
		}, "c", "", nil, []string{"Scan", "x/PKG-INFO", "a/PKG-INFO", "b/PKG-INFO", "c/PKG-INFO"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, reader, recorder := openRecorded(t, tt.entries)
			onePass, onePassErr := readPKGInfoInOnePass(recorder, path)
			byName, byNameErr := readPKGInfoByName(reader, path)
			assert.Equal(t, fmt.Sprint(byNameErr), fmt.Sprint(onePassErr), "same error as readPKGInfoByName")
			assert.Equal(t, string(byName), string(onePass), "same PKG-INFO as readPKGInfoByName")
			if tt.wantRead != nil {
				assert.Equal(t, tt.wantRead, recorder.read, "entries read")
			}
			if tt.wantErr != "" {
				require.Error(t, onePassErr)
				assert.Contains(t, onePassErr.Error(), tt.wantErr)
				if tt.wantErrIs != nil {
					assert.ErrorIs(t, onePassErr, tt.wantErrIs)
				}
				return
			}
			require.NoError(t, onePassErr)
			if tt.want != "" {
				assert.Equal(t, metadata(tt.want), string(onePass))
			}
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
	path := writeSDist(t, []tarEntry{meta("pkg/PKG-INFO", "root"), txt("pkg/noise.bin", string(noise))})
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data[:len(data)/2], 0o600))
	reader, err := archiver.NewArchiveReader(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, reader.Close()) }()

	_, onePassErr := readPKGInfoInOnePass(reader, path)
	_, byNameErr := readPKGInfoByName(reader, path)
	assert.Error(t, onePassErr)
	assert.Error(t, byNameErr)
}

// When an sdist may have only one candidate, readPKGInfoInOnePassCount reads
// the first candidate whatever its size, and never scans the archive a second
// time. Before, a real sdist with a PKG-INFO of more than maxScanRead bytes,
// such as one with a long description, took two scans: twice the time, and
// twice the decompression.
func TestReadPKGInfoInOnePassCount_OnlyOne(t *testing.T) {
	long := largeMetadata("example", 2<<20)
	const p = "example-1.0/PKG-INFO"
	scanP := []string{"Scan", p}
	tests := []struct {
		name           string
		entries        []tarEntry
		wantRead       []string
		wantData       string
		wantCandidates int
		wantErr        string
	}{
		{"a PKG-INFO with a long description", []tarEntry{txt(p, long), zeros("example-1.0/filler", 1<<20)}, scanP, long, 1, ""},
		{"a small PKG-INFO", []tarEntry{meta(p, "example")}, scanP, metadata("example"), 1, ""},
		{"a PKG-INFO over archiver.MaxReadSize", []tarEntry{zeros(p, archiver.MaxReadSize+1)}, scanP, "", 1, archiver.ErrTooLarge.Error()},
		{"a PKG-INFO without Metadata-Version", []tarEntry{txt(p, notMetadata(2<<20))}, scanP, "", 1, "no PKG-INFO in archive"},
		{"no candidates", []tarEntry{txt("example-1.0/setup.py", "x")}, []string{"Scan"}, "", 0, "no PKG-INFO in archive"},
		// The second candidate makes the sdist an error, so the scan does not
		// read it, and there is no second scan.
		{"a large candidate after the first", []tarEntry{meta("x/PKG-INFO", "deep"), txt("PKG-INFO", long)}, []string{"Scan", "x/PKG-INFO"}, "", 2, ""},
		{"a large first candidate", []tarEntry{txt("a/PKG-INFO", long), meta("PKG-INFO", "root"), meta("b/PKG-INFO", "b")},
			[]string{"Scan", "a/PKG-INFO"}, "", 3, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, _, recorder := openRecorded(t, tt.entries)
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

// When two tar entries have the same name, each one is read itself: the scan
// never reads a candidate by name.
func TestReadPKGInfoInOnePass_DuplicateNames(t *testing.T) {
	notMeta := txt("a/PKG-INFO", "not metadata")
	tooBig := zeros("a/PKG-INFO", archiver.MaxReadSize+1)
	aa := []string{"Scan", "a/PKG-INFO", "a/PKG-INFO"}
	a := []string{"Scan", "a/PKG-INFO"}

	tests := []struct {
		name    string
		entries []tarEntry
		// want is the Name in the chosen PKG-INFO. Empty means an error.
		want      string
		wantErr   string
		wantErrIs error
		wantRead  []string
	}{
		{"the second holds Metadata-Version", []tarEntry{notMeta, meta("a/PKG-INFO", "second")}, "second", "", nil, aa},
		{"both hold Metadata-Version", []tarEntry{meta("a/PKG-INFO", "first"), meta("a/PKG-INFO", "second")}, "first", "", nil, a},
		{"neither holds Metadata-Version", []tarEntry{notMeta, notMeta}, "", "no PKG-INFO in archive", nil, aa},
		{"the first fails to read", []tarEntry{tooBig, meta("a/PKG-INFO", "second")}, "", `error reading file "a/PKG-INFO" from archive`, archiver.ErrTooLarge, a},
		{"the second fails to read, after the first holds Metadata-Version", []tarEntry{meta("a/PKG-INFO", "first"), tooBig}, "first", "", nil, a},
		{"a shallower candidate before them wins", []tarEntry{meta("PKG-INFO", "root"), notMeta, meta("a/PKG-INFO", "second")},
			"root", "", nil, []string{"Scan", "PKG-INFO"}},
		{"a shallower candidate after them wins", []tarEntry{notMeta, meta("a/PKG-INFO", "second"), meta("PKG-INFO", "root")},
			"root", "", nil, []string{"Scan", "a/PKG-INFO", "a/PKG-INFO", "PKG-INFO"}},
		{"duplicates at the root", []tarEntry{txt("PKG-INFO", "not metadata"), meta("PKG-INFO", "second")},
			"second", "", nil, []string{"Scan", "PKG-INFO", "PKG-INFO"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, _, recorder := openRecorded(t, tt.entries)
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
			assert.Equal(t, metadata(tt.want), string(got))
		})
	}
}
