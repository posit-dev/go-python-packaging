// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hostileName is an entry name of 500 KB with a line break and an ANSI escape
// sequence. An error must not show all of it, or its control bytes as they are.
// Found by review: a 64 KB sdist with such a name gave a 1 MB error.
var hostileName = strings.Repeat("a", 500_000) + "\n\x1b[31m"

// checkErrorText checks that err is short and that it has no raw line break or
// escape byte. errtext.Quote shows at most 200 bytes of each name, quoted.
func checkErrorText(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	msg := err.Error()
	assert.Less(t, len(msg), 1000, "error length")
	assert.NotContains(t, msg, "\n", "raw line break in the error")
	assert.NotContains(t, msg, "\x1b", "raw escape byte in the error")
}

func TestSDist_EntryNameInErrorIsQuoted(t *testing.T) {
	// A candidate is a PKG-INFO at the root or in a top directory, so the
	// hostile name is the top directory.
	path := writeSDist(t, []tarEntry{{name: hostileName + "/PKG-INFO", zeros: archiver.MaxReadSize + 1}})
	_, err := NewSDist(path)
	checkErrorText(t, err)
	assert.ErrorIs(t, err, archiver.ErrTooLarge)
}

func TestWheel_EntryNameInErrorIsQuoted(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// A raw entry with no data, whose header claims more than MaxReadSize:
	// ReadFile rejects it before it reads anything.
	// A zip entry name may have at most 65,535 bytes.
	_, err := zw.CreateRaw(&zip.FileHeader{
		Name:               strings.Repeat("a", 60_000) + "\n\x1b[31m.dist-info/METADATA",
		Method:             zip.Store,
		UncompressedSize64: archiver.MaxReadSize + 1,
	})
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	path := filepath.Join(t.TempDir(), "example-1.0-py3-none-any.whl")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

	// The name of the .dist-info directory does not match the file name, so
	// the check of the name gives the error. Its text is escaped too.
	_, err = NewWheel(path)
	checkErrorText(t, err)
	assert.ErrorIs(t, err, ErrInvalidMetadata)

	limits := DefaultLimits()
	limits.SkipMetadataChecks = true
	_, err = NewWheelWithLimits(path, limits)
	checkErrorText(t, err)
	assert.ErrorIs(t, err, archiver.ErrTooLarge)
}

func TestParse_MetadataVersionInErrorIsQuoted(t *testing.T) {
	var bd BaseDistribution
	err := bd.Parse([]byte("Metadata-Version: " + strings.Repeat("9", 500_000) + "\x1b[31m\n\n"))
	checkErrorText(t, err)
	assert.Contains(t, err.Error(), "header attributes for metadata version")
}

// The header parser of net/mail quotes the whole bad line in its error. Found
// after review: a 500 KB line with no ":" gave an error of 500 KB. parse cuts
// the text, and errors.Unwrap still gives the error of net/mail.
func TestParse_MalformedHeaderLineInErrorIsCut(t *testing.T) {
	var bd BaseDistribution
	err := bd.Parse([]byte("Metadata-Version: 2.1\n" + strings.Repeat("a", 500_000) + "\x1b[31m\n\n"))
	checkErrorText(t, err)
	assert.Contains(t, err.Error(), "malformed header line")

	inner := errors.Unwrap(err)
	require.NotNil(t, inner, "the error of net/mail is in the chain")
	assert.Greater(t, len(inner.Error()), 500_000, "the error of net/mail keeps its full text")
}
