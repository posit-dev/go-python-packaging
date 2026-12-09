// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"archive/zip"
	"io"
)

// TarFileNamesWithin returns the entry names of the gzipped tar archive in r,
// as FileNames does, but with limit in place of MaxReadSize and with
// maxDecompressed as the decompression limit. With a small limit, a test needs
// few entries. r can hold data from memory, so a test needs no file.
func TarFileNamesWithin(r io.Reader, limit, maxDecompressed uint64) ([]string, error) {
	t := &tarReader{maxDecompressed: maxDecompressed, maxEntries: DefaultMaxEntries}
	return t.fileNames(r, limit)
}

// ZipReadFileWithin finds, opens and reads the entry name in the zip archive
// in r, which holds size bytes, as ReadFileBudget does, but with limit in
// place of MaxReadSize. With a small limit, a test needs only small entries.
// r can hold data from memory, so a test needs no file.
func ZipReadFileWithin(r io.ReaderAt, size int64, name string, limit, budget uint64) ([]byte, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	z := &zipReader{Reader: zr}
	return z.openAndReadFile(name, limit, budget)
}

// ZipReadEntryWithin returns the contents of the zip entry name from r, as
// ReadFileBudget does after it opens the entry, but with limit in place of
// MaxReadSize. size is the uncompressed size from the header of the entry. r
// can be any reader, so a test needs no zip archive.
func ZipReadEntryWithin(r io.Reader, name string, size, limit, budget uint64) ([]byte, error) {
	z := &zipReader{}
	return z.readFile(r, name, size, limit, budget)
}

// TarReadFileWithin returns the contents of the entry name in the gzipped tar
// archive in r, as ReadFileBudget does, but with limit in place of
// MaxReadSize and with maxDecompressed as the decompression limit. With a
// small limit, a test needs only small entries. r can hold data from memory,
// so a test needs no file.
func TarReadFileWithin(r io.Reader, name string, limit, budget, maxDecompressed uint64) ([]byte, error) {
	t := &tarReader{maxDecompressed: maxDecompressed, maxEntries: DefaultMaxEntries}
	return t.readFile(r, name, limit, budget)
}

// TarScanWithin reads the gzipped tar archive in r as Scan does, but with
// limit in place of MaxReadSize and with maxDecompressed as the decompression
// limit. With a small limit, a test needs only small entries. r can hold data
// from memory, so a test needs no file.
func TarScanWithin(r io.Reader, limit uint64, budget *uint64, maxDecompressed uint64, match func(name string, size uint64) bool, visit func(name string, data []byte, err error)) error {
	t := &tarReader{maxDecompressed: maxDecompressed, maxEntries: DefaultMaxEntries}
	return t.scan(r, limit, budget, match, visit)
}

// ZipReaderFrom returns a zip reader for the zip archive in r, which holds
// size bytes, as NewArchiveReader does for a file. Its Close does nothing.
func ZipReaderFrom(r io.ReaderAt, size int64) (ArchiveReader, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	return &zipReader{Reader: zr}, nil
}

// ZipFileNamesOf returns the names of files, as FileNames does for the
// entries of a zip archive. files can be entries that a test builds itself,
// so a test needs no zip archive.
func ZipFileNamesOf(files []*zip.File) []string {
	z := &zipReader{}
	return z.fileNames(files)
}
