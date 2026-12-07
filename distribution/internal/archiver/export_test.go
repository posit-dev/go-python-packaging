// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

// TarFileNamesWithin calls FileNames of the tar reader r with limit in place
// of MaxReadSize. With a small limit, a test needs few entries.
func TarFileNamesWithin(r ArchiveReader, limit int64) ([]string, error) {
	return r.(*tarReader).fileNames(limit)
}

// ReadFileWithin calls ReadFile of r with limit in place of MaxReadSize. With
// a small limit, a test needs only small entries.
func ReadFileWithin(r ArchiveReader, name string, limit int64) ([]byte, error) {
	return r.(interface {
		readFile(name string, limit int64) ([]byte, error)
	}).readFile(name, limit)
}
