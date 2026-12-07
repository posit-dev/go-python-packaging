// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// MaxReadSize is the most data one call returns: the contents of one entry for
// ReadFile, or the entry names of a tar archive for FileNames. Real METADATA
// and PKG-INFO files are kilobytes to a few megabytes, so this is far above
// them, but it stops a small archive that decompresses to gigabytes.
const MaxReadSize = 67_108_864 // 64 MiB

// ErrTooLarge is returned when an entry, or the list of entry names of a tar
// archive, is larger than MaxReadSize. Package types also wraps it for a GPG
// signature file that is too large, so its text does not name the archive.
var ErrTooLarge = errors.New("data is larger than the size limit")

// ErrUnknownFormat is returned when a file is not a zip archive or a gzipped
// tar archive.
var ErrUnknownFormat = errors.New("not a known archive format")

// ArchiveReader is an interface to abstract the behavior of different archive types.
type ArchiveReader interface {
	FileNames() ([]string, error)
	ReadFile(name string) ([]byte, error)
	Close() error
}

// Scanner is an ArchiveReader that can read the entries a caller wants in one
// pass over the archive. The tar reader is one: it must decompress the whole
// stream for FileNames and again for each ReadFile, so one pass halves the
// work or better. A zip archive can read any entry directly, so it is not.
type Scanner interface {
	ArchiveReader
	// Scan reads the archive once, in order. It calls match with the name of
	// each entry and the size from its header. For each entry that match
	// accepts, it calls visit with the entry's contents, read with the limit
	// of ReadFile, or with the error from reading them. A visit error does not
	// stop the scan. Scan calls visit for an entry before it calls match for
	// the next entry, so match can use what visit found. Scan returns an error
	// only if the archive itself cannot be read.
	Scan(match func(name string, size int64) bool, visit func(name string, data []byte, err error)) error
}

type zipReader struct {
	*zip.ReadCloser
}

// FileNames returns the names of the entries in the zip archive. Unlike the
// tar reader, it has no size limit: a zip file stores the names uncompressed,
// so they cannot be larger than the file, and zip.OpenReader has already read
// them into memory.
func (z *zipReader) FileNames() ([]string, error) {
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	return names, nil
}

func (z *zipReader) ReadFile(name string) ([]byte, error) {
	return z.readFile(name, MaxReadSize)
}

// readFile is ReadFile with limit in place of MaxReadSize, so that a test can
// use a small limit.
func (z *zipReader) readFile(name string, limit int64) ([]byte, error) {
	for _, f := range z.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer func(rc io.ReadCloser) {
				err := rc.Close()
				if err != nil {
					log.Printf("error closing reader: %v", err)
				}
			}(rc)
			return readEntry(rc, name, f.UncompressedSize64, limit)
		}
	}
	return nil, fmt.Errorf("file not found: %s", errtext.Quote(name))
}

type tarReader struct {
	filename string
	closer   io.Closer
}

// FileNames returns the names of the entries in the tar archive. Their total
// size, with 16 bytes for each name, may be at most MaxReadSize.
//
// distribution.Parse does not call FileNames for a tar archive: it reads an
// sdist with Scan, and a wheel is a zip archive. The limit is for other
// callers.
func (t *tarReader) FileNames() ([]string, error) {
	return t.fileNames(MaxReadSize)
}

// fileNames is FileNames with limit in place of MaxReadSize, so that a test can
// use a small limit.
func (t *tarReader) fileNames(limit int64) ([]string, error) {
	f, err := os.Open(t.filename)
	if err != nil {
		return nil, err
	}

	defer func(f *os.File) {
		err := f.Close()
		if err != nil {
			log.Printf("error closing file: %v", err)
		}
	}(f)

	gzr, err := gzip.NewReader(f)
	if err != nil {
		cerr := f.Close()
		if cerr != nil {
			return nil, cerr
		}
		return nil, err
	}
	tarReader := tar.NewReader(gzr)

	// Tar names can each be up to 1 MiB and compress well, so cap their total.
	// The 16 bytes per entry count the string header, which matters for many
	// short names.
	var names []string
	var size int64
	for {
		hdr, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		size += int64(len(hdr.Name)) + 16
		if size > limit {
			return nil, fmt.Errorf("%w: entry names are over %d bytes", ErrTooLarge, limit)
		}
		names = append(names, hdr.Name)
	}
	return names, nil
}

func (t *tarReader) ReadFile(name string) ([]byte, error) {
	return t.readFile(name, MaxReadSize)
}

// readFile is ReadFile with limit in place of MaxReadSize, so that a test can
// use a small limit.
func (t *tarReader) readFile(name string, limit int64) ([]byte, error) {
	f, err := os.Open(t.filename)
	if err != nil {
		return nil, err
	}

	defer func(f *os.File) {
		err := f.Close()
		if err != nil {
			log.Printf("error closing file: %v", err)
		}
	}(f)

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tarReader := tar.NewReader(gzr)

	for {
		hdr, err := tarReader.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("file not found: %s", errtext.Quote(name))
		}
		if err != nil {
			return nil, err
		}
		if hdr.Name == name {
			return readEntry(tarReader, name, uint64(max(hdr.Size, 0)), limit)
		}
	}
}

// Scan implements Scanner. An entry that is too large does not stop the scan:
// tar.Reader skips the rest of an entry when Next is called.
func (t *tarReader) Scan(match func(name string, size int64) bool, visit func(name string, data []byte, err error)) error {
	f, err := os.Open(t.filename)
	if err != nil {
		return err
	}
	defer func(f *os.File) {
		err := f.Close()
		if err != nil {
			log.Printf("error closing file: %v", err)
		}
	}(f)

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tarReader := tar.NewReader(gzr)
	for {
		hdr, err := tarReader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if match(hdr.Name, hdr.Size) {
			data, err := readEntry(tarReader, hdr.Name, uint64(max(hdr.Size, 0)), MaxReadSize)
			visit(hdr.Name, data, err)
		}
	}
}

// readEntry reads at most limit bytes of the entry. It rejects an entry whose
// header size is over the limit before it reads anything, and the LimitReader
// stops a reader that returns more bytes than its header says. The callers
// give MaxReadSize as the limit. Only a test gives a smaller one.
func readEntry(r io.Reader, name string, size uint64, limit int64) ([]byte, error) {
	if size > uint64(limit) {
		return nil, entryTooLarge(name, limit)
	}
	data, err := readAllSized(io.LimitReader(r, limit+1), min(size, maxPreallocSize))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, entryTooLarge(name, limit)
	}
	return data, nil
}

// maxPreallocSize is the most that readEntry allocates before it reads. A
// zip header's size is not checked until the data is read, so a header that
// claims 64 MiB for a small entry must not allocate 64 MiB. Real METADATA and
// PKG-INFO files are smaller than this, so most reads allocate once.
const maxPreallocSize = 1_048_576 // 1 MiB

// readAllSized is io.ReadAll with a first buffer of size+1 bytes, where size
// is the expected length of r. With the right size, it allocates once: the
// extra byte lets the read that finds EOF fit without growing the buffer. If
// r is longer, the buffer grows as in io.ReadAll.
func readAllSized(r io.Reader, size uint64) ([]byte, error) {
	b := make([]byte, 0, size+1)
	for {
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err == io.EOF {
			return b, nil
		}
		if err != nil {
			return b, err
		}
		if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
	}
}

func entryTooLarge(name string, limit int64) error {
	return fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, errtext.Quote(name), limit)
}

func (t *tarReader) Close() error {
	return t.closer.Close()
}

func NewArchiveReader(fqn string) (ArchiveReader, error) {
	_, err := os.Stat(fqn)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no such file: %s", fqn)
	} else if err != nil {
		return nil, err
	}

	if r, err := zip.OpenReader(fqn); err == nil {
		return &zipReader{r}, nil
	}

	f, err := os.Open(fqn)
	if err != nil {
		return nil, err
	}

	// check if file is a gzipped tarball
	if strings.HasSuffix(fqn, ".tar.gz") || strings.HasSuffix(fqn, ".tgz") {
		gzr, err := gzip.NewReader(f)
		if err != nil {
			cerr := f.Close()
			if cerr != nil {
				log.Printf("error closing file: %v", cerr)
			}
			return nil, err
		}
		r := tar.NewReader(gzr)
		err = tarReadCheck(r)
		if err != nil {
			cerr := f.Close()
			if cerr != nil {
				log.Printf("error closing file: %v", cerr)
			}
			return nil, err
		}
		return &tarReader{fqn, f}, nil
	}

	err = f.Close()
	if err != nil {
		log.Printf("error closing file: %v", err)
	}
	return nil, fmt.Errorf("%w: %s", ErrUnknownFormat, fqn)
}

// tarReadCheck will attempt to read a header from the tar.Reader to
// determine if it is a valid tar file. It will return nil if it can read
// a header successfully; otherwise, it will return an error.
func tarReadCheck(r *tar.Reader) error {
	_, err := r.Next()
	return err
}
