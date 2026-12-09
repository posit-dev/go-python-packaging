// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeZipOfZeros writes a zip archive with an entry of size zero bytes for
// each name.
func writeZipOfZeros(t *testing.T, file string, names []string, size uint64) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestSpeed)
	})
	for _, name := range names {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		require.NoError(t, err)
		_, err = io.CopyN(w, zeroReader{}, int64(size))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	path := filepath.Join(t.TempDir(), file)
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
	return path
}

// A wheel reads at most archiver.MaxReadSize bytes of METADATA candidates in
// all, not for each candidate.
func TestWheel_ReadBudgetIsForAllCandidates(t *testing.T) {
	names := []string{"x-1.0.dist-info/METADATA", "a/x-1.0.dist-info/METADATA", "b/x-1.0.dist-info/METADATA"}
	path := writeZipOfZeros(t, "x-1.0-py3-none-any.whl", names, 30<<20)

	var err error
	// The first two candidates read 60 MiB, in buffers of about 160 MiB in
	// all. The third is over the budget before it is read.
	allocbudget.CheckMaxBytes(t, 256<<20, func() { _, err = NewWheel(path) })
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"b/x-1.0.dist-info/METADATA"`)
	assert.Contains(t, err.Error(), "the entries read are over 67108864 bytes in all")
}

// Each candidate that a wheel reads takes at least minCandidateCost bytes of
// the budget, also when it is empty. So the budget has room for
// MaxReadSize/minCandidateCost candidates: a real METADATA after that many
// empty ones is read, and one after one more is not.
func TestWheel_EmptyCandidatesTakeBudget(t *testing.T) {
	const reads = archiver.MaxReadSize / minCandidateCost // 16,384
	meta := "Metadata-Version: 2.1\nName: x\nVersion: 1.0\n"
	write := func(empty int) string {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for i := range empty {
			_, err := zw.Create(fmt.Sprintf("e%d.dist-info/METADATA", i))
			require.NoError(t, err)
		}
		// The real METADATA is deeper, so it is read last.
		w, err := zw.Create("x-1.0.dist-info/x/METADATA")
		require.NoError(t, err)
		_, err = w.Write([]byte(meta))
		require.NoError(t, err)
		require.NoError(t, zw.Close())
		path := filepath.Join(t.TempDir(), "x-1.0-py3-none-any.whl")
		require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
		return path
	}

	_, err := NewWheel(write(reads - 1))
	require.NoError(t, err)

	_, err = NewWheel(write(reads))
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"x-1.0.dist-info/x/METADATA"`)
	assert.Contains(t, err.Error(), "with at least 4096 bytes for each one")
}

// The two scans of an sdist read at most archiver.MaxReadSize bytes of
// candidates in all. Before, the second scan read each deferred candidate up
// to 64 MiB.
func TestSDist_ReadBudgetIsForAllCandidates(t *testing.T) {
	const size = 30 << 20
	// Each candidate is larger than maxScanRead, so the first scan defers it.
	// Each is shallower than the one before, so each can win.
	path := writeSDist(t, []tarEntry{
		{name: "a/b/c/PKG-INFO", zeros: size},
		{name: "a/b/PKG-INFO", zeros: size},
		{name: "a/PKG-INFO", zeros: size},
	})

	var err error
	allocbudget.CheckMaxBytes(t, 256<<20, func() { _, err = NewSDist(path) })
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"a/PKG-INFO"`)
	assert.Contains(t, err.Error(), "the entries read are over 67108864 bytes in all")
}

// The scans of a tar sdist spend the budget in archive order, and
// readPKGInfoByName, which reads a zip sdist, spends it by depth. So the same
// entries can give the metadata in a zip sdist and an error in a tar sdist.
// See readPKGInfoInOnePass. This test records the difference, so that a
// change to it is deliberate.
func TestSDist_ReadBudgetOrderDiffersFromZip(t *testing.T) {
	const junk = 50 << 20
	// The valid PKG-INFO is larger than maxScanRead, so the first scan
	// defers it, and larger than the budget that is left after one junk
	// candidate.
	valid := "Metadata-Version: 2.1\nName: x\nVersion: 1.0\n\n" + strings.Repeat("body text\n", 1_600_000)
	names := []string{"x-1.0/a/b/PKG-INFO", "x-1.0/a/PKG-INFO", "x-1.0/PKG-INFO"}

	tarPath := writeSDist(t, []tarEntry{
		{name: names[0], zeros: junk},
		{name: names[1], zeros: junk},
		{name: names[2], text: valid},
	})
	_, err := NewSDist(tarPath)
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"x-1.0/PKG-INFO"`)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i, name := range names {
		w, createErr := zw.Create(name)
		require.NoError(t, createErr)
		data := io.LimitReader(zeroReader{}, junk)
		if i == 2 {
			data = strings.NewReader(valid)
		}
		_, err = io.Copy(w, data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	zipPath := filepath.Join(t.TempDir(), "x-1.0.zip")
	require.NoError(t, os.WriteFile(zipPath, buf.Bytes(), 0o600))
	dist, err := NewSDist(zipPath)
	require.NoError(t, err)
	assert.Equal(t, "x", dist.(*SDist).Name)
}

// The candidates of a zip sdist share the budget too.
func TestReadPKGInfoByName_ReadBudgetIsForAllCandidates(t *testing.T) {
	path := writeZipOfZeros(t, "x-1.0.zip", []string{"a/PKG-INFO", "b/PKG-INFO", "c/PKG-INFO"}, 30<<20)
	_, err := NewSDist(path)
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"c/PKG-INFO"`)
}

// The metadata may have at most DefaultMaxHeaders headers, and a header other
// than Description may have at most DefaultMaxHeaderLen bytes.
func TestParse_HeaderLimits(t *testing.T) {
	const head = "Metadata-Version: 2.1\nName: x\nVersion: 1.0\n"
	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{name: "headers at the limit", data: head + strings.Repeat("Requires-Dist: a\n", DefaultMaxHeaders-3)},
		{name: "headers over the limit", data: head + strings.Repeat("Requires-Dist: a\n", DefaultMaxHeaders-2), wantErr: "more than 10000 headers"},
		{name: "header at the limit", data: head + "Summary: " + strings.Repeat("a", DefaultMaxHeaderLen-len("Summary: ")) + "\n"},
		{name: "header over the limit", data: head + "Summary: " + strings.Repeat("a", DefaultMaxHeaderLen) + "\n", wantErr: `header "Summary" is over 1048576 bytes`},
		{
			name:    "continuation lines count",
			data:    head + "Summary: a\n" + strings.Repeat(" y\n", DefaultMaxHeaderLen/2),
			wantErr: `header "Summary" is over 1048576 bytes`,
		},
		{name: "Description has no limit", data: head + "Description: " + strings.Repeat("a ", DefaultMaxHeaderLen) + "\n"},
		{name: "the body has no limit", data: head + "\n" + strings.Repeat("Requires-Dist: a\n", DefaultMaxHeaders)},
		{name: "CRLF line ends", data: strings.ReplaceAll(head, "\n", "\r\n") + "\r\n" + strings.Repeat("a: b\r\n", DefaultMaxHeaders)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bd BaseDistribution
			err := bd.Parse([]byte(tt.data))
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

// collapseLeadingWS gives the same result as the implementation it replaced,
// which split on whitespace and joined the parts.
func TestCollapseLeadingWS_SameAsSplitAndJoin(t *testing.T) {
	old := func(header, txt string) string {
		if strings.ToLower(header) == "description" || strings.ToLower(header) == "license" {
			lines := strings.Split(strings.TrimSpace(txt), "\n")
			for i, line := range lines {
				if strings.HasPrefix(line, "        ") {
					lines[i] = line[8:]
				}
			}
			return strings.Join(lines, "\n")
		}
		return strings.Join(strings.FieldsFunc(txt, func(r rune) bool {
			return unicode.IsSpace(r) && r != '\n'
		}), " ")
	}
	values := []string{
		"", " ", "a", " a ", "a  b\tc", "a\nb", " a \n  b ", "\xff \xfe", "a\u00a0b\u3000c", "a\u2028b", "a\u0085b\vc",
		"        indented\n        more\n  less", "\n\n a \n\n", "x\r\ny",
	}
	for _, header := range []string{"Summary", "Description", "License", "description"} {
		for _, v := range values {
			assert.Equal(t, old(header, v), collapseLeadingWS(header, v), "%s: %q", header, v)
		}
	}

	// A value of many words allocates once. Before, it made a slice element
	// for each word.
	words := strings.Repeat("a ", 1<<20)
	allocbudget.CheckMaxBytes(t, 4<<20, func() { collapseLeadingWS("Summary", words) })
}
