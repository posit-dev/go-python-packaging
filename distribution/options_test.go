// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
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
	_, err = distribution.Parse(small)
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

// The decompression limit is a default that ParseWithOptions can change.
func TestParseWithOptions_MaxDecompressedSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gppfixture_options-1.0.0.tar.gz")
	writeSDistFixture(t, path, []fixtureEntry{
		{name: "gppfixture_options-1.0.0/PKG-INFO", contents: optionsMetadata(0, 10)},
		{name: "gppfixture_options-1.0.0/data.bin", contents: strings.Repeat("\x00", 2<<20)},
	})

	_, err := distribution.Parse(path)
	require.NoError(t, err)

	_, err = distribution.ParseWithOptions([]string{path}, distribution.WithMaxDecompressedSize(1<<20))
	require.ErrorIs(t, err, distribution.ErrTooLarge)
	assert.Contains(t, err.Error(), "the passes over the archive decompress more than 1048576 bytes in all")

	_, err = distribution.ParseWithOptions([]string{path}, distribution.WithMaxDecompressedSize(4<<20))
	require.NoError(t, err)

	// The largest uint64 is a valid limit. It does not wrap when the reader
	// gives it to io.LimitReader, which takes an int64.
	_, err = distribution.ParseWithOptions([]string{path}, distribution.WithMaxDecompressedSize(math.MaxUint64))
	require.NoError(t, err)
}

// When the scan of an sdist fails after it counted two PKG-INFO candidates,
// the error of the scan is returned. The scan stopped early, so the count can
// be part of the candidates. Found by review: before, the error was that the
// sdist has 2 PKG-INFO files, and errors.Is(err, ErrTooLarge) was false.
func TestParse_ScanErrorAfterTwoCandidates(t *testing.T) {
	write := func(t *testing.T) string {
		path := filepath.Join(t.TempDir(), "gppfixture_options-1.0.0.tar.gz")
		writeSDistFixture(t, path, []fixtureEntry{
			{name: "PKG-INFO", contents: optionsMetadata(0, 10)},
			{name: "gppfixture_options-1.0.0/PKG-INFO", contents: optionsMetadata(0, 10)},
			{name: "gppfixture_options-1.0.0/data.bin", contents: strings.Repeat("\x00", 10<<20)},
		})
		return path
	}

	tests := []struct {
		name string
		// damage changes the file at path before Parse reads it.
		damage    func(t *testing.T, path string)
		opts      []distribution.Option
		wantErrIs error
		wantText  string
	}{
		{
			name:      "the scan reads the whole file",
			wantErrIs: distribution.ErrInvalidMetadata,
			wantText:  "the sdist has 2 PKG-INFO files",
		},
		{
			name:      "over the decompression limit",
			opts:      []distribution.Option{distribution.WithMaxDecompressedSize(1 << 20)},
			wantErrIs: distribution.ErrTooLarge,
			wantText:  "the passes over the archive decompress more than 1048576 bytes in all",
		},
		{
			name:      "over the entry limit",
			opts:      []distribution.Option{distribution.WithMaxEntries(2)},
			wantErrIs: distribution.ErrTooLarge,
			wantText:  "the archive has more than 2 entries",
		},
		{
			name: "a damaged gzip stream",
			damage: func(t *testing.T, path string) {
				info, err := os.Stat(path)
				require.NoError(t, err)
				require.NoError(t, os.Truncate(path, info.Size()-64))
			},
			wantErrIs: io.ErrUnexpectedEOF,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := write(t)
			if tt.damage != nil {
				tt.damage(t, path)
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

// The decompression limit counts every pass of one Parse. Without the metadata
// checks, an sdist with a large PKG-INFO after a deeper candidate takes two
// passes. Before, each pass had the full limit, so this Parse decompressed
// twice the limit with no error.
func TestParseWithOptions_MaxDecompressedSizeCountsEveryPass(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gppfixture_options-1.0.0.tar.gz")
	writeSDistFixture(t, path, []fixtureEntry{
		{name: "gppfixture_options-1.0.0/PKG-INFO", contents: optionsMetadata(0, 10)},
		// A long description makes it more than 1 MiB, so the first pass
		// does not read it, and a second pass reads it.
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

	// One pass fits the limit, and two do not.
	_, err = distribution.ParseWithOptions([]string{path},
		distribution.WithoutMetadataChecks(), distribution.WithMaxDecompressedSize(uint64(size)*3/2))
	require.ErrorIs(t, err, distribution.ErrTooLarge)
	assert.Contains(t, err.Error(), "the passes over the archive decompress more than")

	// The two passes and the check when the file opens fit three times
	// the size.
	ds, err := distribution.ParseWithOptions([]string{path},
		distribution.WithoutMetadataChecks(), distribution.WithMaxDecompressedSize(uint64(size)*3))
	require.NoError(t, err)
	require.Len(t, ds, 1)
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

// A nil option changes nothing.
func TestParseWithOptions_NilOption(t *testing.T) {
	path := writeOptionsWheel(t, optionsMetadata(0, 10))
	var unset distribution.Option
	got, err := distribution.ParseWithOptions([]string{path}, unset, nil)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}
