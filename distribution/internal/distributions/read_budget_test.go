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

// writeZip writes entries as a zip archive named file, in order, and returns
// its path. Entries of zeros are deflated, others stored.
func writeZip(t *testing.T, file string, entries []tarEntry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestSpeed)
	})
	for _, e := range entries {
		hdr, data := &zip.FileHeader{Name: e.name, Method: zip.Store}, io.Reader(strings.NewReader(e.text))
		if e.zeros > 0 {
			hdr.Method, data = zip.Deflate, io.LimitReader(zeroReader{}, int64(e.zeros))
		}
		w, err := zw.CreateHeader(hdr)
		require.NoError(t, err)
		_, err = io.Copy(w, data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	path := filepath.Join(t.TempDir(), file)
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
	return path
}

// writeTarOrZip writes entries as a .tar.gz or a .zip sdist.
var writeTarOrZip = map[string]func(t *testing.T, entries []tarEntry) string{
	"tar": writeSDist,
	"zip": func(t *testing.T, entries []tarEntry) string { return writeZip(t, "x-1.0.zip", entries) },
}

// A wheel must have one .dist-info/METADATA, so a wheel with more is an error
// before any candidate is read. Before, the candidates were read in archive
// order, up to archiver.MaxReadSize bytes in all.
func TestWheel_MoreThanOneCandidateIsAnError(t *testing.T) {
	// Only a .dist-info directory at the root holds a candidate.
	path := writeZip(t, "x-1.0-py3-none-any.whl", []tarEntry{
		zeros("x-1.0.dist-info/METADATA", 30<<20), zeros("a-1.0.dist-info/METADATA", 30<<20), zeros("b-1.0.dist-info/METADATA", 30<<20),
	})

	var err error
	allocbudget.CheckMaxBytes(t, 1<<20, func() { _, err = NewWheel(path) })
	require.ErrorIs(t, err, ErrInvalidMetadata)
	assert.Contains(t, err.Error(), "the wheel has 3 .dist-info/METADATA files")

	// The check of the count is also on with SkipMetadataChecks: pip cannot
	// install such a wheel.
	_, err = NewWheelWithLimits(path, skipChecks())
	require.ErrorIs(t, err, ErrInvalidMetadata)
}

// emptyEntries returns n empty entries named by format.
func emptyEntries(format string, n int) []tarEntry {
	entries := make([]tarEntry, n)
	for i := range entries {
		entries[i] = txt(fmt.Sprintf(format, i), "")
	}
	return entries
}

// Many empty candidates in a wheel are an error before any is read. Before,
// each one cost a read of the entry.
func TestWheel_ManyEmptyCandidatesAreAnError(t *testing.T) {
	path := writeZip(t, "x-1.0-py3-none-any.whl", emptyEntries("e%d.dist-info/METADATA", archiver.MaxReadSize/4096))
	_, err := NewWheel(path)
	require.ErrorIs(t, err, ErrInvalidMetadata)
	assert.Contains(t, err.Error(), "the wheel has 16384 .dist-info/METADATA files")
}

// Each candidate that a zip sdist reads takes at least 4096
// bytes of the budget, also when it is empty. So the budget has room for
// MaxReadSize/4096 candidates: a real PKG-INFO after that many
// empty ones is read, and one after one more is not. Only an sdist with
// SkipMetadataChecks reads more than one candidate.
func TestSDist_EmptyCandidatesTakeBudget(t *testing.T) {
	const reads = archiver.MaxReadSize / 4096 // 16,384
	// The candidates of the same depth are read in archive order, so the real
	// PKG-INFO, which comes last, is read last.
	write := func(empty int) string {
		return writeZip(t, "x-1.0.zip", append(emptyEntries("e%d/PKG-INFO", empty), meta("x-1.0/PKG-INFO", "x")))
	}

	_, err := NewSDistWithLimits(write(reads-1), skipChecks())
	require.NoError(t, err)

	_, err = NewSDistWithLimits(write(reads), skipChecks())
	require.ErrorIs(t, err, archiver.ErrTooLarge)
	assert.Contains(t, err.Error(), `"x-1.0/PKG-INFO"`)
	assert.Contains(t, err.Error(), "over 67108864 bytes in all")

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

// The scans of a tar or zip sdist read at most archiver.MaxReadSize bytes of
// candidates in all. Before, the second scan of a tar read each deferred
// candidate up to 64 MiB.
func TestSDist_ReadBudgetIsForAllCandidates(t *testing.T) {
	// Each candidate is larger than maxScanRead, so the first scan defers it.
	// None holds Metadata-Version, so each can win.
	entries := []tarEntry{zeros("a/PKG-INFO", 30<<20), zeros("b/PKG-INFO", 30<<20), zeros("c/PKG-INFO", 30<<20)}
	for format, write := range writeTarOrZip {
		t.Run(format, func(t *testing.T) {
			path := write(t, entries)
			var err error
			allocbudget.CheckMaxBytes(t, 256<<20, func() { _, err = NewSDistWithLimits(path, skipChecks()) })
			require.ErrorIs(t, err, archiver.ErrTooLarge)
			assert.Contains(t, err.Error(), `"c/PKG-INFO"`)
			assert.Contains(t, err.Error(), "over 67108864 bytes in all")

			// With the checks on, more than one candidate is an error.
			_, err = NewSDist(path)
			require.ErrorIs(t, err, ErrInvalidMetadata)
			assert.Contains(t, err.Error(), "the sdist has 3 PKG-INFO files")
		})
	}
}

// A tar and a zip sdist both spend the budget in archive order, so deeper
// junk candidates before the root PKG-INFO give the same error in both.
// This records the trade-off of one pass, so that a change to it is
// deliberate.
func TestSDist_ReadBudgetOrderSameForTarAndZip(t *testing.T) {
	// The valid PKG-INFO is larger than the budget left after one junk
	// candidate.
	valid := "Metadata-Version: 2.1\nName: x\nVersion: 1.0\n\n" + strings.Repeat("body text\n", 1_600_000)
	entries := []tarEntry{zeros("a/PKG-INFO", 50<<20), zeros("b/PKG-INFO", 50<<20), txt("PKG-INFO", valid)}
	for format, write := range writeTarOrZip {
		t.Run(format, func(t *testing.T) {
			_, err := NewSDistWithLimits(write(t, entries), skipChecks())
			require.ErrorIs(t, err, archiver.ErrTooLarge)
			assert.Contains(t, err.Error(), `error reading file "PKG-INFO" from archive`)
		})
	}
}

// The metadata may have at most DefaultMaxHeaders headers, and a header other
// than Description may have at most DefaultMaxHeaderLen bytes.
func TestParse_HeaderLimits(t *testing.T) {
	const head = "Metadata-Version: 2.1\nName: x\nVersion: 1.0\n"
	long := strings.Repeat("a", DefaultMaxHeaderLen)
	tests := []struct{ name, data, wantErr string }{
		{"headers at the limit", head + strings.Repeat("Requires-Dist: a\n", DefaultMaxHeaders-3), ""},
		{"headers over the limit", head + strings.Repeat("Requires-Dist: a\n", DefaultMaxHeaders-2), "more than 10000 headers"},
		{"header at the limit", head + "Summary: " + long[len("Summary: "):] + "\n", ""},
		{"header over the limit", head + "Summary: " + long + "\n", `header "Summary" is over 1048576 bytes`},
		{"continuation lines count", head + "Summary: a\n" + strings.Repeat(" y\n", DefaultMaxHeaderLen/2), `header "Summary" is over 1048576 bytes`},
		{"Description has no limit", head + "Description: " + strings.Repeat("a ", DefaultMaxHeaderLen) + "\n", ""},
		// A space before the ":" ends the headers, as in Python's email
		// parser, so the line starts the body, which has no limit.
		{"Description with a space before the colon is in the body", head + "Description : " + long + "\n", ""},
		// A name made of other printable ASCII is a header, so it has the
		// limit. Only "Description" has no limit.
		{"Description- has the limit", head + "Description-: " + long + "\n", `header "Description-" is over 1048576 bytes`},
		// A lone "\r" ends a line, so each line is a header of its own.
		{"headers over the limit with CR line ends", head + strings.Repeat("Requires-Dist: a\r", DefaultMaxHeaders-2), "more than 10000 headers"},
		{"the body has no limit", head + "\n" + strings.Repeat("Requires-Dist: a\n", DefaultMaxHeaders), ""},
		{"CRLF line ends", strings.ReplaceAll(head, "\n", "\r\n") + "\r\n" + strings.Repeat("a: b\r\n", DefaultMaxHeaders), ""},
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

	// A value of many words allocates once, not a slice element per word.
	words := strings.Repeat("a ", 1<<20)
	allocbudget.CheckMaxBytes(t, 4<<20, func() { collapseLeadingWS("Summary", words) })
}
