// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	distribution "github.com/posit-dev/go-python-packaging/distribution"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// optionsMetadata returns a METADATA file with extra headers after the
// required ones, and a Summary of summaryLen bytes.
func optionsMetadata(extra, summaryLen int) string {
	return "Metadata-Version: 2.1\nName: gppfixture-options\nVersion: 1.0.0\n" +
		"Summary: " + strings.Repeat("s", summaryLen) + "\n" +
		strings.Repeat("Classifier: Topic :: Utilities\n", extra)
}

// writeOptionsWheel writes a wheel with metadata, and returns its path.
func writeOptionsWheel(t *testing.T, metadata string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gppfixture_options-1.0.0-py3-none-any.whl")
	writeWheelFixture(t, path, []fixtureEntry{{name: "gppfixture_options-1.0.0.dist-info/METADATA", contents: metadata}})
	return path
}

// The header limits are defaults. ParseWithOptions can lower them or raise
// them, and Parse uses the defaults.
func TestParseWithOptions_HeaderLimits(t *testing.T) {
	// 4 required headers, so 10,001 headers in all: one over the default.
	overDefault := writeOptionsWheel(t, optionsMetadata(distribution.DefaultMaxHeaders-3, 10))
	_, err := distribution.Parse(overDefault)
	require.ErrorIs(t, err, distribution.ErrTooLarge)
	assert.Contains(t, err.Error(), "more than 10000 headers")

	got, err := distribution.ParseWithOptions([]string{overDefault}, distribution.WithMaxHeaders(20_000))
	require.NoError(t, err)
	require.Len(t, got, 1)

	small := writeOptionsWheel(t, optionsMetadata(10, 2_000))
	// A nil option changes nothing.
	_, err = distribution.ParseWithOptions([]string{small}, nil)
	require.NoError(t, err)

	_, err = distribution.ParseWithOptions([]string{small}, distribution.WithMaxHeaders(13))
	require.ErrorIs(t, err, distribution.ErrTooLarge)
	assert.Contains(t, err.Error(), "more than 13 headers")

	_, err = distribution.ParseWithOptions([]string{small}, distribution.WithMaxHeaderLen(1_024))
	require.ErrorIs(t, err, distribution.ErrTooLarge)
	assert.Contains(t, err.Error(), `header "Summary" is over 1024 bytes`)

	// The last option for a limit applies.
	_, err = distribution.ParseWithOptions([]string{small},
		distribution.WithMaxHeaderLen(1_024), distribution.WithMaxHeaderLen(4_096))
	require.NoError(t, err)
}

// When the scan of an sdist fails after it counted two PKG-INFO candidates,
// the error of the scan is returned. The scan stopped early, so the count can
// be part of the candidates. Found by review: before, the error was that the
// sdist has 2 PKG-INFO files, and errors.Is(err, ErrTooLarge) was false.
func TestParse_ScanErrorAfterTwoCandidates(t *testing.T) {
	tests := []struct {
		name      string
		opts      []distribution.Option
		truncate  bool // cut the end off the gzip stream
		wantErrIs error
		wantText  string
	}{
		{"the scan reads the whole file", nil, false, distribution.ErrInvalidMetadata, "the sdist has 2 PKG-INFO files"},
		{"over the decompression limit", []distribution.Option{distribution.WithMaxDecompressedSize(1 << 20)}, false,
			distribution.ErrTooLarge, "the passes over the archive decompress more than 1048576 bytes in all"},
		{"over the entry limit", []distribution.Option{distribution.WithMaxEntries(2)}, false,
			distribution.ErrTooLarge, "the archive has more than 2 entries"},
		{"a damaged gzip stream", nil, true, io.ErrUnexpectedEOF, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gppfixture_options-1.0.0.tar.gz")
			writeSDistFixture(t, path, []fixtureEntry{
				{name: "PKG-INFO", contents: optionsMetadata(0, 10)},
				{name: "gppfixture_options-1.0.0/PKG-INFO", contents: optionsMetadata(0, 10)},
				{name: "gppfixture_options-1.0.0/data.bin", contents: strings.Repeat("\x00", 10<<20)},
			})
			if tt.truncate {
				info, err := os.Stat(path)
				require.NoError(t, err)
				require.NoError(t, os.Truncate(path, info.Size()-64))
			}
			_, err := distribution.ParseWithOptions([]string{path}, tt.opts...)
			require.ErrorIs(t, err, tt.wantErrIs)
			assert.Contains(t, err.Error(), tt.wantText)
			if tt.wantErrIs != distribution.ErrInvalidMetadata {
				assert.NotErrorIs(t, err, distribution.ErrInvalidMetadata)
			}
		})
	}
}

// The decompression limit counts all of one Parse: the check of the first
// entries when the file opens, and the one pass that reads the sdist.
func TestParseWithOptions_MaxDecompressedSizeCountsThePass(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gppfixture_options-1.0.0.tar.gz")
	writeSDistFixture(t, path, []fixtureEntry{
		{name: "gppfixture_options-1.0.0/PKG-INFO", contents: optionsMetadata(0, 10)},
		{name: "PKG-INFO", contents: optionsMetadata(0, 10) + "\n" + strings.Repeat("d", 2<<20)},
		{name: "gppfixture_options-1.0.0/data.bin", contents: strings.Repeat("\x00", 4<<20)},
	})
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	gzr, err := gzip.NewReader(f)
	require.NoError(t, err)
	size, err := io.Copy(io.Discard, gzr)
	require.NoError(t, err)

	// The scan reads data.bin after both PKG-INFO files, so a limit under
	// the size stops it.
	_, err = distribution.ParseWithOptions([]string{path},
		distribution.WithoutMetadataChecks(), distribution.WithMaxDecompressedSize(uint64(size)*3/4))
	require.ErrorIs(t, err, distribution.ErrTooLarge)
	assert.Contains(t, err.Error(), "the passes over the archive decompress more than")

	// The pass and the check, which reads only the first entry, fit 3/2.
	ds, err := distribution.ParseWithOptions([]string{path},
		distribution.WithoutMetadataChecks(), distribution.WithMaxDecompressedSize(uint64(size)*3/2))
	require.NoError(t, err)
	require.Len(t, ds, 1)

	// The largest uint64 is a valid limit. It does not wrap when the reader
	// gives it to io.LimitReader, which takes an int64.
	_, err = distribution.ParseWithOptions([]string{path}, distribution.WithoutMetadataChecks(), distribution.WithMaxDecompressedSize(math.MaxUint64))
	require.NoError(t, err)
}

// The entry limit is a default that ParseWithOptions can change. It applies
// to a wheel and to a gzipped tar sdist, and a file at the limit is read.
func TestParseWithOptions_MaxEntries(t *testing.T) {
	entries := func(meta string) []fixtureEntry {
		return []fixtureEntry{
			{name: meta, contents: optionsMetadata(0, 10)},
			{name: "gppfixture_options/a.py", contents: "a"},
			{name: "gppfixture_options/b.py", contents: "b"},
		}
	}
	dir := t.TempDir()
	wheel := filepath.Join(dir, "gppfixture_options-1.0.0-py3-none-any.whl")
	writeWheelFixture(t, wheel, entries("gppfixture_options-1.0.0.dist-info/METADATA"))
	sdist := filepath.Join(dir, "gppfixture_options-1.0.0.tar.gz")
	writeSDistFixture(t, sdist, entries("gppfixture_options-1.0.0/PKG-INFO"))

	for _, path := range []string{wheel, sdist} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			_, err := distribution.Parse(path)
			require.NoError(t, err)

			// 3 entries: at the limit of 3, and over the limit of 2.
			_, err = distribution.ParseWithOptions([]string{path}, distribution.WithMaxEntries(3))
			require.NoError(t, err)
			_, err = distribution.ParseWithOptions([]string{path}, distribution.WithMaxEntries(2))
			require.ErrorIs(t, err, distribution.ErrTooLarge)
			assert.Contains(t, err.Error(), "the archive has more than 2 entries")
		})
	}
}

// A limit of 0 is an error, before any file is read.
func TestParseWithOptions_LimitMustBePositive(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.whl")
	for name, opt := range map[string]distribution.Option{
		"WithMaxDecompressedSize": distribution.WithMaxDecompressedSize(0),
		"WithMaxEntries":          distribution.WithMaxEntries(0),
		"WithMaxHeaders":          distribution.WithMaxHeaders(0),
		"WithMaxHeaderLen":        distribution.WithMaxHeaderLen(0),
	} {
		_, err := distribution.ParseWithOptions([]string{missing}, opt)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), name+" must be positive", name)
	}
}

// The check when the file opens and the pass share one count. Here both read
// a large PAX header before the first entry, so each pass fits the limit
// alone, but the two together do not.
func TestParseWithOptions_MaxDecompressedSizeCountsTheCheck(t *testing.T) {
	var tarData bytes.Buffer
	tw := tar.NewWriter(&tarData)
	meta := "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\n"
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name: "foo-1.0/PKG-INFO", Mode: 0o644, Size: int64(len(meta)), Format: tar.FormatPAX,
		PAXRecords: map[string]string{"comment": strings.Repeat("x", 1<<20-1024)},
	}))
	_, err := tw.Write([]byte(meta))
	require.NoError(t, err)
	require.NoError(t, tw.Close())

	path := filepath.Join(t.TempDir(), "foo-1.0.tar.gz")
	f, err := os.Create(path)
	require.NoError(t, err)
	gz := gzip.NewWriter(f)
	_, err = gz.Write(tarData.Bytes())
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	require.NoError(t, f.Close())

	size := uint64(tarData.Len())
	_, err = distribution.ParseWithOptions([]string{path}, distribution.WithMaxDecompressedSize(size*3/2))
	require.ErrorIs(t, err, distribution.ErrTooLarge)

	_, err = distribution.ParseWithOptions([]string{path}, distribution.WithMaxDecompressedSize(size*5/2))
	require.NoError(t, err)
}
