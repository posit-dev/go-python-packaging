// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution

import (
	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/distribution/internal/distributions"
)

// Errors that Parse can wrap. Match them with errors.Is.
var (
	// ErrTooLarge means that a file is over a size limit of Parse. These
	// limits are fixed:
	//   - a METADATA or PKG-INFO candidate is larger than 64 MiB,
	//   - the candidates of one file are larger than 64 MiB in all, where
	//     each candidate that Parse reads by name counts at least 4 KiB, or
	//   - a GPG signature file is larger than 1 MiB.
	//
	// ParseWithOptions can change these limits:
	//   - the passes over a gzipped tar sdist decompress more than
	//     DefaultMaxDecompressedSize in all (see WithMaxDecompressedSize),
	//   - a wheel or an sdist has more than DefaultMaxEntries entries (see
	//     WithMaxEntries),
	//   - a METADATA or PKG-INFO file has more than DefaultMaxHeaders
	//     headers (see WithMaxHeaders), or
	//   - one of its headers is longer than DefaultMaxHeaderLen (see
	//     WithMaxHeaderLen).
	ErrTooLarge = archiver.ErrTooLarge

	// ErrInvalidMetadata means that the metadata of a file failed a check of
	// Parse:
	//   - Name is not a valid project name (PEP 508), or Version is not a
	//     valid PEP 440 version,
	//   - Name or Version has a control character that Parse removes from
	//     other values, such as NUL, ESC or DEL,
	//   - the project name and version in the file name do not match Name
	//     and Version, after PEP 503 normalization of the name,
	//   - the wheel file name is not a valid wheel file name,
	//   - the name of the .dist-info directory of a wheel does not match the
	//     file name,
	//   - an sdist has more than one PKG-INFO at its root or in a top
	//     directory,
	//   - a wheel has more than one .dist-info/METADATA file, or
	//   - the file has more than one Metadata-Version, Name or Version
	//     header, or Dynamic names one of them.
	//
	// Two entries with the same name count as two files.
	//
	// WithoutMetadataChecks turns these checks off, except the check of the
	// number of .dist-info/METADATA files in a wheel: pip cannot install such
	// a wheel.
	ErrInvalidMetadata = distributions.ErrInvalidMetadata

	// ErrUnknownArchiveFormat means that Parse cannot read a file as the
	// archive that its name gives. The name decides the format:
	//   - a wheel (.whl) or a zip sdist (.zip) must be a zip archive. If it
	//     is not, the error also wraps the error from archive/zip, such as
	//     zip.ErrFormat, which gives the cause.
	//   - a bzip2 tar sdist (.tar.bz2) cannot be read, so it always gives
	//     this error.
	//
	// A gzipped tar sdist (.tar.gz) that cannot be read gives the error from
	// compress/gzip or archive/tar, such as gzip.ErrHeader, not this error.
	// A file with any other extension gives an error that wraps no sentinel
	// error, because Parse does not read it as a distribution.
	ErrUnknownArchiveFormat = archiver.ErrUnknownFormat
)
