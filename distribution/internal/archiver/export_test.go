// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

// TarFileNamesWithin calls FileNames of the tar reader r with limit in place
// of MaxReadSize. With a small limit, a test needs few entries.
func TarFileNamesWithin(r ArchiveReader, limit int64) ([]string, error) {
	return r.(*tarReader).fileNames(limit)
}
