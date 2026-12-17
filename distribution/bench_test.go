// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	distribution "github.com/posit-dev/go-python-packaging/distribution"
	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/require"
)

// Benchmarks and allocation budgets for Parse. The budget tests run in CI
// and fail on any change in allocations; the benchmarks are for comparing a
// branch with main (see CLAUDE.md, "Performance").

const benchMetadata = "Metadata-Version: 2.1\nName: example\nVersion: 1.0\nSummary: An example\n" +
	"Requires-Dist: requests>=2.8.1\nRequires-Dist: numpy; python_version >= \"3.8\"\n"

// benchSource is the random contents of n source files of size bytes each.
// Random bytes do not compress, so the archive is as large as a real one.
func benchSource(n, size int) [][]byte {
	rng := rand.NewChaCha8([32]byte{7})
	files := make([][]byte, n)
	for i := range files {
		files[i] = make([]byte, size)
		_, _ = rng.Read(files[i])
	}
	return files
}

// writeBenchSDist writes a 3 MB .tar.gz sdist whose PKG-INFO comes after
// its 200 source files, as some build tools write it.
func writeBenchSDist(tb testing.TB) string {
	tb.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	add := func(name string, data []byte) {
		require.NoError(tb, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}))
		_, err := tw.Write(data)
		require.NoError(tb, err)
	}
	for i, data := range benchSource(200, 16<<10) {
		add(fmt.Sprintf("example-1.0/src/mod%d.py", i), data)
	}
	add("example-1.0/PKG-INFO", []byte(benchMetadata))
	require.NoError(tb, tw.Close())
	require.NoError(tb, gzw.Close())
	path := filepath.Join(tb.TempDir(), "example-1.0.tar.gz")
	require.NoError(tb, os.WriteFile(path, buf.Bytes(), 0o600))
	return path
}

// writeBenchWheel writes a 3 MB wheel with 200 source files.
func writeBenchWheel(tb testing.TB) string {
	tb.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		require.NoError(tb, err)
		_, err = w.Write(data)
		require.NoError(tb, err)
	}
	for i, data := range benchSource(200, 16<<10) {
		add(fmt.Sprintf("example/mod%d.py", i), data)
	}
	add("example-1.0.dist-info/METADATA", []byte(benchMetadata))
	add("example-1.0.dist-info/WHEEL", []byte("Wheel-Version: 1.0\nRoot-Is-Purelib: true\nTag: py3-none-any\n"))
	require.NoError(tb, zw.Close())
	path := filepath.Join(tb.TempDir(), "example-1.0-py3-none-any.whl")
	require.NoError(tb, os.WriteFile(path, buf.Bytes(), 0o600))
	return path
}

// benchPackages are the files that Parse reads. budget is its allocation
// budget for each.
//
// The metadata checks (see ErrInvalidMetadata) add about 35 allocations: they
// parse the Version, and parse the file name with wheelname.Parse or try each
// "-" of an sdist name. The check of the .dist-info directory name of a wheel
// adds 27 more: it parses the file name again, and normalizes two names.
var benchPackages = []struct {
	name   string
	write  func(testing.TB) string
	budget float64
}{
	{name: "sdist", write: writeBenchSDist, budget: 2785},
	// The wheel count went down by 4 when the zip reader stopped building a
	// map of the entry names for the first lookup (see zipReader.find).
	{name: "wheel", write: writeBenchWheel, budget: 996},
}

func BenchmarkParse(b *testing.B) {
	for _, p := range benchPackages {
		b.Run(p.name, func(b *testing.B) {
			path := p.write(b)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := distribution.Parse(path); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestAllocBudget_Parse(t *testing.T) {
	for _, p := range benchPackages {
		t.Run(p.name, func(t *testing.T) {
			path := p.write(t)
			_, err := distribution.Parse(path)
			require.NoError(t, err, "the budget must not be an error path")
			// archive/zip and compress/flate keep decompressors in a
			// sync.Pool, so a garbage collection can add or save an
			// allocation: the count moves by up to 1 or 2.
			allocbudget.CheckWithin(t, p.budget, 2, func() { _, _ = distribution.Parse(path) })
		})
	}
}
