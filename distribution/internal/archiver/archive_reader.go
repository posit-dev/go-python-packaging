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
	"math"
	"os"
	"strings"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// MaxReadSize is the maximum limit on the amount of data that one call reads.
// For ReadFile, ReadFileBudget and Scan, it is the limit of each entry. For
// FileNames of a tar archive, it is the limit of all the entry names, and it
// counts 16 bytes for each name, too. Without a limit, a small archive can
// decompress to gigabytes in memory.
const MaxReadSize = 67_108_864 // 64 MiB

// ErrTooLarge is the error for data that is over a size limit. The archive
// readers return an error that wraps it when:
//   - an entry is over MaxReadSize,
//   - the entries that a caller reads are over its budget in all,
//   - the entry names of a tar archive are over MaxReadSize, or
//   - the passes over a tar archive decompress more than its limit in all.
//     See DefaultMaxDecompressedSize.
//   - an archive has more entries than its limit. See DefaultMaxEntries.
//
// Package distributions also wraps it for a METADATA or PKG-INFO file that is
// over a header limit, and package types for a GPG signature file that is too
// large. These are not about an archive, so the text of ErrTooLarge does not
// name one.
var ErrTooLarge = errors.New("data is larger than the size limit")

// DefaultMaxDecompressedSize is the default maximum limit on the amount of
// data that all the passes of one tar reader decompress together. It counts
// the entries that a pass skips, too. Without a limit, the time of a pass
// grows with the decompressed size, not with the size of the file.
//
// The passes share the limit, so it limits the work of the reader, not of
// each pass. Before, each pass had the full limit, so a reader that read the
// archive two times could decompress twice the limit.
const DefaultMaxDecompressedSize = 4_294_967_296 // 4 GiB

// DefaultMaxEntries is the default maximum number of entries in an archive.
// For a tar archive, each pass stops at the entry after the limit. For a zip
// archive, the reader counts the entries of the central directory when it
// opens the archive.
//
// Without a limit, the work of a tar pass and the memory of a zip reader grow
// with the number of entries. Each one costs about 1 KiB of decompressed data
// in a tar archive, and less than 100 bytes in a zip file, so the size limits
// allowed millions of entries. Real wheels and sdists have at most a few
// tens of thousands.
//
// ⚠️ archive/zip reads the whole central directory before the reader can
// count it, so the memory of a zip archive still grows with the size of the
// file, to about 3 times the size. The limit stops the work after that, which
// also grows with the entries. A caller that reads files that are not trusted
// must limit the size of the files itself.
const DefaultMaxEntries = 1_000_000

// ErrUnknownFormat is returned when the name of a file does not end in
// ".whl", ".zip", ".tar.gz" or ".tgz", or when a file whose name ends in
// ".whl" or ".zip" is not a zip archive. See NewArchiveReader.
//
// For a file that is not a zip archive, the error also wraps the error from
// archive/zip, such as zip.ErrFormat, which gives the cause. A zip archive
// with an unsafe entry name gives zip.ErrInsecurePath when GODEBUG has
// zipinsecurepath=0. That error does not wrap ErrUnknownFormat, because the
// file is a zip archive. A file whose name ends in ".tar.gz" or ".tgz" and
// that cannot be read gives the error from compress/gzip or archive/tar, not
// ErrUnknownFormat.
var ErrUnknownFormat = errors.New("not a known archive format")

// ArchiveReader is an interface to abstract the behavior of different archive types.
// A reader is not safe for concurrent use.
type ArchiveReader interface {
	FileNames() ([]string, error)
	ReadFile(name string) ([]byte, error)
	// ReadFileBudget is ReadFile, but it also reads at most budget bytes. A
	// caller that reads more than one entry uses it to limit the bytes that
	// it reads in all. An entry over MaxReadSize gives the error of ReadFile.
	// An entry that is not, but is over budget, gives an error that wraps
	// ErrTooLarge and says that the entries are over the limit in all.
	ReadFileBudget(name string, budget uint64) ([]byte, error)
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
	// accepts, it calls visit with the entry's contents, or with the error
	// from reading them. A visit error does not stop the scan. Scan calls
	// visit for an entry before it calls match for the next entry, so match
	// can use what visit found. Scan returns an error only if the archive
	// itself cannot be read.
	//
	// budget is the number of bytes that Scan can still read for visit, in
	// all the entries, as for ReadFileBudget. Scan decreases *budget by the
	// bytes that it reads. A caller can give the same budget to more than one
	// Scan.
	Scan(budget *uint64, match func(name string, size uint64) bool, visit func(name string, data []byte, err error)) error
}

// zipReader reads a zip archive. It holds a zip.Reader and the closer of its
// data, not a zip.ReadCloser, so that a test can read an archive from memory
// with zip.NewReader.
type zipReader struct {
	*zip.Reader
	// closer closes the data of Reader: the file that zip.OpenReader opened.
	// It is nil for an archive in memory.
	closer io.Closer
	// byName maps each entry name to its first entry. find builds it on its
	// second call, so that reading n entries does not take time n squared.
	// Most callers read only one entry, and the map costs about 56 MB for
	// DefaultMaxEntries entries, so the first call does not build it.
	byName map[string]*zip.File
	// searched is true after the first call of find.
	searched bool
}

func (z *zipReader) Close() error {
	if z.closer == nil {
		return nil
	}
	return z.closer.Close()
}

// FileNames returns the names of the entries in the zip archive. Unlike the
// tar reader, it has no size limit: a zip file stores the names uncompressed,
// so they cannot be larger than the file, and zip.OpenReader already read
// them into memory.
func (z *zipReader) FileNames() ([]string, error) {
	return z.fileNames(z.File), nil
}

// fileNames returns the names of files, in order. It reads only the headers
// of files, not their data, so a test can give entries that it builds itself.
func (z *zipReader) fileNames(files []*zip.File) []string {
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
	}
	return names
}

func (z *zipReader) ReadFile(name string) ([]byte, error) {
	return z.ReadFileBudget(name, MaxReadSize)
}

func (z *zipReader) ReadFileBudget(name string, budget uint64) ([]byte, error) {
	return z.openAndReadFile(name, MaxReadSize, budget)
}

// openAndReadFile finds the entry name, opens it, reads it with readFile, and
// closes it. It is ReadFileBudget with limit in place of MaxReadSize, so that
// a test can use a small limit.
func (z *zipReader) openAndReadFile(name string, limit, budget uint64) ([]byte, error) {
	f := z.find(name)
	if f == nil {
		return nil, fmt.Errorf("file not found: %s", errtext.Quote(name))
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func(rc io.ReadCloser) {
		closeErr := rc.Close()
		if closeErr != nil {
			log.Printf("error closing reader: %v", closeErr)
		}
	}(rc)
	return z.readFile(rc, name, f.UncompressedSize64, limit, budget)
}

// find returns the first entry with the supplied name, or nil. The first call
// searches the entries in order. A later call builds byName, and then uses it.
func (z *zipReader) find(name string) *zip.File {
	if !z.searched {
		z.searched = true
		for _, f := range z.File {
			if f.Name == name {
				return f
			}
		}
		return nil
	}
	if z.byName == nil {
		z.byName = make(map[string]*zip.File, len(z.File))
		for _, f := range z.File {
			// Keep the first entry of a name, as the search does.
			if _, ok := z.byName[f.Name]; !ok {
				z.byName[f.Name] = f
			}
		}
	}
	return z.byName[name]
}

// readFile returns the contents of the zip entry name from r, which gives the
// uncompressed data of the entry. size is the uncompressed size from the
// header of the entry. The caller opens and closes r, so a test can give data
// from memory and a small limit.
//
// archive/zip returns an error when the data is not the size in the header,
// but only at the end. So readFile does not trust size for the first
// allocation.
func (z *zipReader) readFile(r io.Reader, name string, size, limit, budget uint64) ([]byte, error) {
	return readEntry(r, name, size, false, limit, budget)
}

type tarReader struct {
	filename string
	closer   io.Closer
	// maxDecompressed is the most data that all the passes of the reader
	// decompress together. See DefaultMaxDecompressedSize.
	maxDecompressed uint64
	// decompressLeft is the data that the passes can still decompress. Each
	// pass decreases it, so a tarReader is not safe for concurrent use.
	decompressLeft uint64
	// maxEntries is the most entries that one pass reads. See
	// DefaultMaxEntries.
	maxEntries uint64
}

// limitedTar reads a gzipped tar archive with the limits of a tarReader: the
// decompression limit, and the entry limit. Use next, not r.Next, so that the
// entries are counted. Read the data of an entry from r.
//
// It is a value, not a pointer, so that a pass does not allocate it.
type limitedTar struct {
	r *tar.Reader
	// left is the number of entries that next can still return.
	left, max uint64
}

// newTarReader returns a tarReader for the file filename, which closer
// closes. See tarReader for the limits.
func newTarReader(filename string, closer io.Closer, maxDecompressed, maxEntries uint64) *tarReader {
	return &tarReader{
		filename:        filename,
		closer:          closer,
		maxDecompressed: maxDecompressed,
		decompressLeft:  maxDecompressed,
		maxEntries:      maxEntries,
	}
}

// newTar returns a limitedTar that reads the gzipped tar archive in gzr. Its
// decompression counts in the limit of t.
func (t *tarReader) newTar(gzr io.Reader) limitedTar {
	return limitedTar{
		r:    tar.NewReader(newDecompressLimiter(gzr, &t.decompressLeft, t.maxDecompressed)),
		left: t.maxEntries,
		max:  t.maxEntries,
	}
}

// next is tar.Reader.Next, but it returns an error that wraps ErrTooLarge for
// the entry after the limit.
func (l *limitedTar) next() (*tar.Header, error) {
	hdr, err := l.r.Next()
	if err != nil {
		return nil, err
	}
	if l.left == 0 {
		return nil, tooManyEntries(l.max)
	}
	l.left--
	return hdr, nil
}

// tooManyEntries is the error for an archive with more than max entries.
func tooManyEntries(max uint64) error {
	return fmt.Errorf("%w: the archive has more than %d entries", ErrTooLarge, max)
}

// FileNames returns the names of the entries in the tar archive. Their total
// size, with 16 bytes for each name, may be at most MaxReadSize.
//
// distribution.Parse does not call FileNames for a tar archive: it reads an
// sdist with Scan, and a wheel is a zip archive. The limit is for other
// callers.
func (t *tarReader) FileNames() ([]string, error) {
	f, err := os.Open(t.filename)
	if err != nil {
		return nil, errtext.EscapeError(err)
	}

	defer func(f *os.File) {
		closeErr := f.Close()
		if closeErr != nil {
			log.Printf("error closing file: %v", closeErr)
		}
	}(f)

	return t.fileNames(f, MaxReadSize)
}

// fileNames returns the names of the entries in r, which holds a gzipped tar
// archive. It is FileNames with limit in place of MaxReadSize. The caller
// opens and closes r, so a test can give data from memory and a small limit.
func (t *tarReader) fileNames(r io.Reader, limit uint64) ([]string, error) {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	tReader := t.newTar(gzr)

	// Tar names can each be up to 1 MiB and compress well, so cap their total.
	// The 16 bytes per entry count the string header, which matters for many
	// short names.
	var names []string
	var size uint64
	for {
		hdr, nextErr := tReader.next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return nil, nextErr
		}
		size += uint64(len(hdr.Name)) + 16
		if size > limit {
			return nil, fmt.Errorf("%w: entry names are over %d bytes", ErrTooLarge, limit)
		}
		names = append(names, hdr.Name)
	}
	return names, nil
}

func (t *tarReader) ReadFile(name string) ([]byte, error) {
	return t.ReadFileBudget(name, MaxReadSize)
}

func (t *tarReader) ReadFileBudget(name string, budget uint64) ([]byte, error) {
	f, err := os.Open(t.filename)
	if err != nil {
		return nil, errtext.EscapeError(err)
	}

	defer func(f *os.File) {
		closeErr := f.Close()
		if closeErr != nil {
			log.Printf("error closing file: %v", closeErr)
		}
	}(f)

	return t.readFile(f, name, MaxReadSize, budget)
}

// readFile returns the contents of the entry name in r, which holds a gzipped
// tar archive. It is ReadFileBudget with limit in place of MaxReadSize. The
// caller opens and closes r, so a test can give data from memory and a small
// limit.
func (t *tarReader) readFile(r io.Reader, name string, limit, budget uint64) ([]byte, error) {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	tReader := t.newTar(gzr)

	for {
		hdr, nextErr := tReader.next()
		if nextErr == io.EOF {
			return nil, fmt.Errorf("file not found: %s", errtext.Quote(name))
		}
		if nextErr != nil {
			return nil, nextErr
		}
		if hdr.Name == name {
			return readEntry(tReader.r, name, uint64(max(hdr.Size, 0)), true, limit, budget)
		}
	}
}

// Scan implements Scanner. An entry that is too large does not stop the scan:
// tar.Reader skips the rest of an entry when Next is called.
func (t *tarReader) Scan(budget *uint64, match func(name string, size uint64) bool, visit func(name string, data []byte, err error)) error {
	f, err := os.Open(t.filename)
	if err != nil {
		return errtext.EscapeError(err)
	}
	defer func(f *os.File) {
		closeErr := f.Close()
		if closeErr != nil {
			log.Printf("error closing file: %v", closeErr)
		}
	}(f)

	return t.scan(f, MaxReadSize, budget, match, visit)
}

// scan reads r, which holds a gzipped tar archive, as Scan does. It is Scan
// with limit in place of MaxReadSize. The caller opens and closes r, so a
// test can give data from memory and a small limit.
func (t *tarReader) scan(
	r io.Reader,
	limit uint64,
	budget *uint64,
	matchFn func(name string, size uint64) bool,
	visitFn func(name string, data []byte, err error),
) error {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tReader := t.newTar(gzr)
	for {
		hdr, nextErr := tReader.next()
		if nextErr == io.EOF {
			return nil
		}
		if nextErr != nil {
			return nextErr
		}
		// archive/tar rejects a header with a negative size, so max changes
		// nothing. It keeps the conversion safe if that changes.
		size := uint64(max(hdr.Size, 0))
		if matchFn(hdr.Name, size) {
			data, readErr := readEntry(tReader.r, hdr.Name, size, true, limit, *budget)
			// readEntry returns at most *budget bytes, so this cannot wrap.
			*budget -= uint64(len(data))
			visitFn(hdr.Name, data, readErr)
		}
	}
}

// decompressLimiter returns an error that wraps ErrTooLarge when more than
// *left bytes are read from r. More than one limiter can share left, so that
// the passes over one archive share a limit. limit is the limit of all the
// passes, for the error. See DefaultMaxDecompressedSize.
type decompressLimiter struct {
	r     io.Reader
	left  *uint64
	limit uint64
}

func newDecompressLimiter(r io.Reader, left *uint64, limit uint64) *decompressLimiter {
	return &decompressLimiter{r: r, left: left, limit: limit}
}

func (l *decompressLimiter) Read(p []byte) (int, error) {
	if *l.left == 0 {
		// Read one byte more, to tell an archive of exactly the limit from
		// a larger one.
		var b [1]byte
		if n, err := l.r.Read(b[:]); n == 0 {
			return 0, err
		}
		return 0, fmt.Errorf("%w: the passes over the archive decompress more than %d bytes in all", ErrTooLarge, l.limit)
	}
	if uint64(len(p)) > *l.left {
		p = p[:*l.left]
	}
	n, err := l.r.Read(p)
	// n is at most len(p), which is at most *l.left, so this cannot wrap.
	*l.left -= uint64(n)
	return n, err
}

// readEntry reads at most limit bytes of the entry, and at most budget bytes.
// It rejects an entry whose header size is over either before it reads
// anything, and the LimitReader stops a reader that returns more bytes than
// its header says. The callers give MaxReadSize as the limit. Only a test
// gives a smaller one.
//
// exact says that size is the true size of the entry, as for a tar entry:
// tar.Reader gives exactly hdr.Size bytes. Then readEntry allocates the whole
// entry before it reads. Otherwise it allocates at most maxPreallocSize
// first.
func readEntry(r io.Reader, name string, size uint64, exact bool, limit, budget uint64) ([]byte, error) {
	if size > limit {
		return nil, entryTooLarge(name, limit)
	}
	if size > budget {
		return nil, overBudget(name)
	}
	prealloc := size
	if !exact {
		prealloc = min(size, maxPreallocSize)
	}
	data, err := readAllSized(io.LimitReader(r, limitReaderSize(min(limit, budget))), prealloc, size)
	if err != nil {
		return nil, err
	}
	if uint64(len(data)) > limit {
		return nil, entryTooLarge(name, limit)
	}
	if uint64(len(data)) > budget {
		return nil, overBudget(name)
	}
	return data, nil
}

// limitReaderSize returns the size to give io.LimitReader so that a read of
// more than n bytes can be found: n+1. io.LimitReader takes an int64, so a
// value of math.MaxInt64 or more gives math.MaxInt64. No reader can give
// that much data, so the cap changes nothing.
func limitReaderSize(n uint64) int64 {
	if n >= math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n) + 1
}

// maxPreallocSize is the most that readEntry allocates before it reads. A
// zip header's size is not checked until the data is read, so a header that
// claims 64 MiB for a small entry must not allocate 64 MiB. Real METADATA and
// PKG-INFO files are smaller than this, so most reads allocate once.
const maxPreallocSize = 1_048_576 // 1 MiB

// readAllSized is io.ReadAll with a first buffer of prealloc+1 bytes. size is
// the expected length of r. With prealloc equal to size, it allocates once:
// the extra byte lets the read that finds EOF fit without growing the buffer.
// A tar entry uses this, because its header size is exact.
//
// When the buffer is full, it doubles it, but not past size+1. It does not
// grow to size+1 at once: a zip header can claim a larger size than its data,
// and archive/zip finds that only at the end, so the buffers must stay in
// proportion to the bytes read. When r is as long as size says, the buffers
// are at most about three times size in all. Before, it grew as append does,
// by about a quarter for a large buffer, with many more copies.
func readAllSized(r io.Reader, prealloc, size uint64) ([]byte, error) {
	b := make([]byte, 0, prealloc+1)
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
			grow := uint64(cap(b)) * 2
			if want := size + 1; want > uint64(cap(b)) && want < grow {
				grow = want
			}
			nb := make([]byte, len(b), grow)
			copy(nb, b)
			b = nb
		}
	}
}

func entryTooLarge(name string, limit uint64) error {
	return fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, errtext.Quote(name), limit)
}

// overBudget is the error for an entry that is not over the limit itself, but
// that the caller's budget does not have room for.
func overBudget(name string) error {
	return fmt.Errorf("%w: with %s, the entries read are over %d bytes in all", ErrTooLarge, errtext.Quote(name), uint64(MaxReadSize))
}

func (t *tarReader) Close() error {
	return t.closer.Close()
}

// NewArchiveReader opens the zip or gzipped tar archive fqn, with
// DefaultMaxDecompressedSize as the limit of a tar archive. The name of fqn
// decides the format: a name that ends in ".whl" or ".zip" is read as a zip
// archive, and a name that ends in ".tar.gz" or ".tgz" as a gzipped tar
// archive. Any other name gives ErrUnknownFormat, and the file is not read.
func NewArchiveReader(fqn string) (ArchiveReader, error) {
	return NewArchiveReaderWithLimit(fqn, DefaultMaxDecompressedSize, DefaultMaxEntries)
}

// NewArchiveReaderWithLimit is NewArchiveReader with maxDecompressed in place
// of DefaultMaxDecompressedSize, and maxEntries in place of
// DefaultMaxEntries. Neither must be 0: a limit of 0 rejects every archive
// that has data.
func NewArchiveReaderWithLimit(fqn string, maxDecompressed, maxEntries uint64) (ArchiveReader, error) {
	_, err := os.Stat(fqn)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no such file: %s", errtext.QuotePath(fqn))
	} else if err != nil {
		return nil, errtext.EscapeError(err)
	}

	switch {
	case strings.HasSuffix(fqn, ".whl") || strings.HasSuffix(fqn, ".zip"):
		return openZip(fqn, maxEntries)
	case strings.HasSuffix(fqn, ".tar.gz") || strings.HasSuffix(fqn, ".tgz"):
		return openTarGz(fqn, maxDecompressed, maxEntries)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownFormat, errtext.QuotePath(fqn))
	}
}

// openZip opens fqn as a zip archive. The returned reader closes the file. An
// archive with more than maxEntries entries is an error that wraps
// ErrTooLarge. See DefaultMaxEntries.
func openZip(fqn string, maxEntries uint64) (ArchiveReader, error) {
	f, err := os.Open(fqn)
	if err != nil {
		return nil, errtext.EscapeError(err)
	}
	fi, err := f.Stat()
	if err != nil {
		closeFile(f)
		return nil, errtext.EscapeError(err)
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err == nil {
		if uint64(len(zr.File)) > maxEntries {
			closeFile(f)
			return nil, fmt.Errorf("%s: %w", errtext.QuotePath(fqn), tooManyEntries(maxEntries))
		}
		return &zipReader{Reader: zr, closer: f}, nil
	}
	closeFile(f)
	// zip.NewReader returns zip.ErrInsecurePath for an archive with an unsafe
	// entry name when GODEBUG has zipinsecurepath=0. The file is a zip
	// archive, so the error is not ErrUnknownFormat.
	if errors.Is(err, zip.ErrInsecurePath) {
		return nil, fmt.Errorf("%s: %w", errtext.QuotePath(fqn), err)
	}
	// The zip error gives the cause, such as zip.ErrFormat for a file that is
	// not a zip archive, or for a damaged one.
	return nil, fmt.Errorf("%w: %s: %w", ErrUnknownFormat, errtext.QuotePath(fqn), err)
}

// openTarGz opens fqn as a gzipped tar archive, and checks that it can read
// the first tar header. Each later pass opens the file again by name, so the
// returned reader keeps the file open only to close it.
func openTarGz(fqn string, maxDecompressed, maxEntries uint64) (ArchiveReader, error) {
	f, err := os.Open(fqn)
	if err != nil {
		return nil, errtext.EscapeError(err)
	}
	gzr, err := gzip.NewReader(f)
	if err != nil {
		closeFile(f)
		return nil, err
	}
	// The check is a pass too, so it counts in the same limit. One Next call
	// reads all the PAX and GNU long-name headers before an entry, and each
	// one can hold 1 MiB that compresses well. Without the limit, a small file
	// can make this check decompress many GB before a later pass stops it.
	t := newTarReader(fqn, f, maxDecompressed, maxEntries)
	err = tarReadCheck(tar.NewReader(newDecompressLimiter(gzr, &t.decompressLeft, maxDecompressed)))
	if err != nil {
		closeFile(f)
		return nil, err
	}
	return t, nil
}

// closeFile closes f after an error, and logs an error from Close. The caller
// returns the first error, which is more useful.
func closeFile(f *os.File) {
	closeErr := f.Close()
	if closeErr != nil {
		log.Printf("error closing file: %v", closeErr)
	}
}

// tarReadCheck will attempt to read a header from the tar.Reader to
// determine if it is a valid tar file. It will return nil if it can read
// a header successfully; otherwise, it will return an error.
func tarReadCheck(r *tar.Reader) error {
	_, err := r.Next()
	return err
}
