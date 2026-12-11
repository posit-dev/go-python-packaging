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

// A 500 KB line with no ":" gave net/mail's error "malformed header line",
// with the whole line in it. Now the line starts the body, as in Python's
// email parser, so it is the description and there is no error.
func TestParse_LongLineWithNoColonStartsTheBody(t *testing.T) {
	var bd BaseDistribution
	line := strings.Repeat("a", 500_000) + "\x1b[31m"
	err := bd.Parse([]byte("Metadata-Version: 2.1\nName: x\nVersion: 1.0\n" + line + "\n\n"))
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("a", 500_000)+"[31m\n\n", bd.Description, "control characters are removed")
}

// The header parser of net/mail quotes the whole bad line in its error. parse
// cuts the text with cutError, and errors.Unwrap still gives the error of
// net/mail. headerBlock gives net/mail only lines that it reads, so this
// test makes the error itself.
func TestCutError(t *testing.T) {
	inner := errors.New("malformed header line: " + strings.Repeat("a", 500_000) + "\x1b[31m")
	err := cutError{inner}
	assert.Less(t, len(err.Error()), 1000)
	assert.Contains(t, err.Error(), "malformed header line")
	assert.NotContains(t, err.Error(), "\x1b")
	assert.Same(t, inner, errors.Unwrap(err))
}
