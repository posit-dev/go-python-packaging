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

// A wheel must have one .dist-info/METADATA, so a wheel with more is an error
// before any candidate is read. Before, the candidates were read in archive
// order, up to archiver.MaxReadSize bytes in all.
func TestWheel_MoreThanOneCandidateIsAnError(t *testing.T) {
	// Only a .dist-info directory at the root holds a candidate.
	names := []string{"x-1.0.dist-info/METADATA", "a-1.0.dist-info/METADATA", "b-1.0.dist-info/METADATA"}
	path := writeZipOfZeros(t, "x-1.0-py3-none-any.whl", names, 30<<20)

	var err error
	allocbudget.CheckMaxBytes(t, 1<<20, func() { _, err = NewWheel(path) })
	require.ErrorIs(t, err, ErrInvalidMetadata)
	assert.Contains(t, err.Error(), "the wheel has 3 .dist-info/METADATA files")

	// The check of the count is also on with SkipMetadataChecks: pip cannot
	// install such a wheel.
	limits := DefaultLimits()
	limits.SkipMetadataChecks = true
	_, err = NewWheelWithLimits(path, limits)
	require.ErrorIs(t, err, ErrInvalidMetadata)
}

// Many empty candidates in a wheel are an error before any is read. Before,
// each one cost a read of the entry.
func TestWheel_ManyEmptyCandidatesAreAnError(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := range archiver.MaxReadSize / minCandidateCost {
		_, err := zw.Create(fmt.Sprintf("e%d.dist-info/METADATA", i))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	path := filepath.Join(t.TempDir(), "x-1.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

	_, err := NewWheel(path)
	require.ErrorIs(t, err, ErrInvalidMetadata)
	assert.Contains(t, err.Error(), "the wheel has 16384 .dist-info/METADATA files")
}

// Each candidate that a zip sdist reads takes at least minCandidateCost
// bytes of the budget, also when it is empty. So the budget has room for
// MaxReadSize/minCandidateCost candidates: a real PKG-INFO after that many
// empty ones is read, and one after one more is not. Only an sdist with
// SkipMetadataChecks reads more than one candidate.
func TestSDist_EmptyCandidatesTakeBudget(t *testing.T) {
	const reads = archiver.MaxReadSize / minCandidateCost // 16,384
	meta := "Metadata-Version: 2.1\nName: x\nVersion: 1.0\n"
	write := func(empty int) string {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for i := range empty {
			_, err := zw.Create(fmt.Sprintf("e%d/PKG-INFO", i))
			require.NoError(t, err)
		}
		// The candidates of the same depth are read in archive order, so the
		// real PKG-INFO, which comes last, is read last.
		w, err := zw.Create("x-1.0/PKG-INFO")
		require.NoError(t, err)
		_, err = w.Write([]byte(meta))
		require.NoError(t, err)
		require.NoError(t, zw.Close())
		path := filepath.Join(t.TempDir(), "x-1.0.zip")
		require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
		return path
	}

	_, err := NewSDistWithLimits(write(reads-1), skipChecks())
	require.NoError(t, err)

	_, err = NewSDistWithLimits(write(reads), skipChecks())
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"x-1.0/PKG-INFO"`)
	assert.Contains(t, err.Error(), "with at least 4096 bytes for each one")

	// With the checks on, more than one candidate is an error.
	_, err = NewSDist(write(1))
	require.ErrorIs(t, err, ErrInvalidMetadata)
}

// skipChecks returns the default limits with SkipMetadataChecks.
func skipChecks() Limits {
	limits := DefaultLimits()
	limits.SkipMetadataChecks = true
	return limits
}

// The two scans of an sdist read at most archiver.MaxReadSize bytes of
// candidates in all. Before, the second scan read each deferred candidate up
// to 64 MiB.
func TestSDist_ReadBudgetIsForAllCandidates(t *testing.T) {
	const size = 30 << 20
	// Each candidate is larger than maxScanRead, so the first scan defers it.
	// None holds Metadata-Version, so each can win.
	path := writeSDist(t, []tarEntry{
		{name: "a/PKG-INFO", zeros: size},
		{name: "b/PKG-INFO", zeros: size},
		{name: "c/PKG-INFO", zeros: size},
	})

	var err error
	allocbudget.CheckMaxBytes(t, 256<<20, func() { _, err = NewSDistWithLimits(path, skipChecks()) })
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"c/PKG-INFO"`)
	assert.Contains(t, err.Error(), "the entries read are over 67108864 bytes in all")

	// With the checks on, more than one candidate is an error.
	_, err = NewSDist(path)
	require.ErrorIs(t, err, ErrInvalidMetadata)
	assert.Contains(t, err.Error(), "the sdist has 3 PKG-INFO files")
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
	// A candidate is at the root or one directory down. The valid one is at
	// the root, so the zip read, which goes by depth, reads it first.
	names := []string{"a/PKG-INFO", "b/PKG-INFO", "PKG-INFO"}

	tarPath := writeSDist(t, []tarEntry{
		{name: names[0], zeros: junk},
		{name: names[1], zeros: junk},
		{name: names[2], text: valid},
	})
	_, err := NewSDistWithLimits(tarPath, skipChecks())
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `error reading file "PKG-INFO" from archive`)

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
	dist, err := NewSDistWithLimits(zipPath, skipChecks())
	require.NoError(t, err)
	assert.Equal(t, "x", dist.(*SDist).Name)
}

// The candidates of a zip sdist share the budget too.
func TestReadPKGInfoByName_ReadBudgetIsForAllCandidates(t *testing.T) {
	path := writeZipOfZeros(t, "x-1.0.zip", []string{"a/PKG-INFO", "b/PKG-INFO", "c/PKG-INFO"}, 30<<20)
	_, err := NewSDistWithLimits(path, skipChecks())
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
		// A space before the ":" ends the headers, as in Python's email
		// parser, so the line starts the body, which has no limit.
		{
			name: "Description with a space before the colon is in the body",
			data: head + "Description : " + strings.Repeat("a", DefaultMaxHeaderLen) + "\n",
		},
		// A name made of other printable ASCII is a header, so it has the
		// limit. Only "Description" has no limit.
		{
			name:    "Description- has the limit",
			data:    head + "Description-: " + strings.Repeat("a", DefaultMaxHeaderLen) + "\n",
			wantErr: `header "Description-" is over 1048576 bytes`,
		},
		// A lone "\r" ends a line, so each line is a header of its own.
		{
			name:    "headers over the limit with CR line ends",
			data:    head + strings.Repeat("Requires-Dist: a\r", DefaultMaxHeaders-2),
			wantErr: "more than 10000 headers",
		},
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

// The body replaces the value of a Description header only when the body is
// not empty, as in pkginfo. Before, an empty body replaced it with "".
func TestParse_DescriptionHeaderAndBody(t *testing.T) {
	const head = "Metadata-Version: 1.1\nName: x\nVersion: 1.0\n"
	tests := []struct{ name, data, want string }{
		{"header and no body", head + "Description: hello world\n", "hello world"},
		{"header and an empty body", head + "Description: hello world\n\n", "hello world"},
		{"header and a body", head + "Description: hello world\n\nthe body\n", "the body\n"},
		{"body only", head + "\nthe body\n", "the body\n"},
		{"neither", head, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bd BaseDistribution
			require.NoError(t, bd.Parse([]byte(tt.data)))
			assert.Equal(t, tt.want, bd.Description)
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
	// collapseLeadingWS also removes control characters that are not
	// whitespace, which the old code kept. So the model removes them first.
	stripped := func(header, txt string) string {
		if strings.ToLower(header) == "description" || strings.ToLower(header) == "license" {
			return stripControl(txt, isStrippedFromText)
		}
		return stripControl(txt, isStrippedFromHeader)
	}
	values := []string{
		"", " ", "a", " a ", "a  b\tc", "a\nb", " a \n  b ", "\xff \xfe", "a\u00a0b\u3000c", "a\u2028b", "a\u0085b\vc",
		"        indented\n        more\n  less", "\n\n a \n\n", "x\r\ny",
		"a\x00b", "\x1b[31mred\x1b[0m", "a\x7fb\u009bc", "\xff\x00\xfe",
	}
	for _, header := range []string{"Summary", "Description", "License", "description"} {
		for _, v := range values {
			assert.Equal(t, old(header, stripped(header, v)), collapseLeadingWS(header, v), "%s: %q", header, v)
		}
	}

	// The removed characters, for a header and for a text that keeps lines.
	assert.Equal(t, "ab [31mred[0m", collapseLeadingWS("Summary", "a\x00b \x1b[31mred\x1b[0m"))
	assert.Equal(t, "a\tb\nc", collapseLeadingWS("Description", "a\tb\x00\nc\x7f"))
	assert.Equal(t, "\xff\xfe", stripControl("\xff\x00\xfe", isStrippedFromHeader), "invalid bytes are kept")

	// A value of many words allocates once. Before, it made a slice element
	// for each word.
	words := strings.Repeat("a ", 1<<20)
	allocbudget.CheckMaxBytes(t, 4<<20, func() { collapseLeadingWS("Summary", words) })
}
