// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
)

// A file cannot hide a dependency from this module that pip sees, or show
// one that pip does not see. pip reads headers with Python's email parser.
func TestParse_DependenciesSameAsPip(t *testing.T) {
	const head = "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\n"
	tests := []struct {
		name string
		data string
		want []string
	}{
		{"lone CR before Requires-Dist", head + "Summary: x\rRequires-Dist: evil\n", []string{"evil"}},
		{"space before a colon ends the headers", head + "X : y\nRequires-Dist: evil\n", nil},
		{"continuation after a From line", head + "Requires-Dist: evil\nFrom x\n ; python_version < '0'\n\nbody", []string{"evil"}},
		{"whitespace line at the end", head + "Requires-Dist: evil\n ", []string{"evil"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bd BaseDistribution
			require.NoError(t, bd.Parse([]byte(tt.data)))
			assert.Equal(t, tt.want, bd.RequiresDist)
		})
	}
}

// Lines that the parse skips still count toward MaxHeaders, and a skipped
// continuation line does not count toward the header before it.
func TestParse_SkippedLinesHaveTheLimits(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxHeaders = 2
	limits.MaxHeaderLen = 40
	for _, in := range []string{"A: 1\nFrom x\nFrom y\n", "A: 1\n:x\n:y\n"} {
		_, _, err := parse(in, limits)
		require.ErrorIs(t, err, archiver.ErrTooLarge, "%q", in)
	}

	limits.MaxHeaders = 100
	in := "Summary: " + strings.Repeat("s", 30) + strings.Repeat("\nFrom x\n "+strings.Repeat("y", 30), 20)
	msg, _, err := parse(in+"\n\n", limits)
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("s", 30), msg.Header.Get("Summary"))
}

// descriptionText copies the body only when the rest of the file is more than
// the body and more than maxUnusedKept bytes.
func TestDescriptionText(t *testing.T) {
	for _, tt := range []struct {
		header, body int
		wantCopy     bool
	}{
		{maxUnusedKept, 10, false},
		{maxUnusedKept + 1, 10, true},
		{1 << 20, 4 << 20, false},
	} {
		data := strings.Repeat("h", tt.header) + strings.Repeat("b", tt.body)
		body := data[tt.header:]
		got := descriptionText(body, data)
		assert.Equal(t, body, got)
		assert.Equal(t, tt.wantCopy, unsafe.StringData(got) != unsafe.StringData(body), "header %d, body %d", tt.header, tt.body)
	}
}

// headerBlock skips the lines that Python's email parser skips. A last From
// line, not the first, goes back to the body.
func TestHeaderBlock_SkippedLines(t *testing.T) {
	for _, tt := range []struct{ data, block, body string }{
		{"Name: foo\nFrom x\n\nb", "Name: foo\n\n", "From x\nb"},
		{"Name: foo\n:bad\n cont\nVersion: 1\n\nb", "Name: foo\nVersion: 1\n\n", "b"},
	} {
		block, body, err := headerBlock(tt.data, DefaultLimits())
		require.NoError(t, err)
		assert.Equal(t, tt.block, block, "%q", tt.data)
		assert.Equal(t, tt.body, body, "%q", tt.data)
	}
}
