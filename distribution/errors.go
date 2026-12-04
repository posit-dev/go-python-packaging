// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution

import "github.com/posit-dev/go-python-packaging/distribution/internal/archiver"

// Errors that Parse can wrap. Match them with errors.Is.
var (
	// ErrTooLarge means that a METADATA or PKG-INFO candidate, or the list of
	// entry names in a tar sdist, is larger than 64 MiB, or that a GPG
	// signature file is larger than 1 MiB.
	ErrTooLarge = archiver.ErrTooLarge

	// ErrUnknownArchiveFormat means that a file is not a zip archive or a
	// gzipped tar archive.
	ErrUnknownArchiveFormat = archiver.ErrUnknownFormat
)
