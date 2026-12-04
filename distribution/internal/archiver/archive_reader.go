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
)

// MaxReadSize is the most data one call returns: the contents of one entry for
// ReadFile, or the entry names of a tar archive for FileNames. Real METADATA
// and PKG-INFO files are kilobytes to a few megabytes, so this is far above
// them, but it stops a small archive that decompresses to gigabytes.
const MaxReadSize = 64 << 20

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
			return readEntry(rc, name, f.UncompressedSize64)
		}
	}
	return nil, fmt.Errorf("file not found: %s", name)
}

type tarReader struct {
	filename string
	closer   io.Closer
}

func (t *tarReader) FileNames() ([]string, error) {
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
		if size > MaxReadSize {
			return nil, fmt.Errorf("%w: entry names are over %d bytes", ErrTooLarge, MaxReadSize)
		}
		names = append(names, hdr.Name)
	}
	return names, nil
}

func (t *tarReader) ReadFile(name string) ([]byte, error) {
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
			return nil, fmt.Errorf("file not found: %s", name)
		}
		if err != nil {
			return nil, err
		}
		if hdr.Name == name {
			return readEntry(tarReader, name, uint64(max(hdr.Size, 0)))
		}
	}
}

// readEntry reads at most MaxReadSize bytes of the entry. It rejects an entry
// whose header size is over the limit before it reads anything, and the
// LimitReader stops a reader that returns more bytes than its header says.
func readEntry(r io.Reader, name string, size uint64) ([]byte, error) {
	if size > MaxReadSize {
		return nil, entryTooLarge(name)
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxReadSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxReadSize {
		return nil, entryTooLarge(name)
	}
	return data, nil
}

func entryTooLarge(name string) error {
	return fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, name, MaxReadSize)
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
