// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution

import (
	"fmt"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/distribution/internal/distributions"
)

// The default limits of Parse and ParseWithOptions. They are far above the
// values of real wheels and sdists. Each limit stops an input whose cost
// would otherwise grow with no bound. When a file is over a limit, the error
// wraps ErrTooLarge.
const (
	// DefaultMaxDecompressedSize is the most data, in bytes, that Parse
	// decompresses from one gzipped tar sdist, in all its passes over the
	// file together. The count includes the entries that a pass skips. Parse
	// reads an sdist in one pass. With WithoutMetadataChecks, it can read an
	// sdist with more than one PKG-INFO candidate in two passes.
	DefaultMaxDecompressedSize = archiver.DefaultMaxDecompressedSize // 4 GiB

	// DefaultMaxEntries is the maximum number of entries in a wheel or an
	// sdist. Each pass over a gzipped tar sdist stops at the entry after the
	// limit. For a zip archive, Parse counts the entries of the central
	// directory when it opens the file.
	//
	// archive/zip reads the whole central directory before Parse can count
	// it, so the memory of a zip archive grows with the size of the file, to
	// about 3 times the size. When the files are not trusted, limit their
	// size before you call Parse.
	DefaultMaxEntries = archiver.DefaultMaxEntries // 1,000,000

	// DefaultMaxHeaders is the maximum number of headers in a METADATA or
	// PKG-INFO file.
	DefaultMaxHeaders = distributions.DefaultMaxHeaders // 10,000

	// DefaultMaxHeaderLen is the maximum length, in bytes, of one header of a
	// METADATA or PKG-INFO file, with its continuation lines. A Description
	// header has no limit of its own, because metadata before version 2.1
	// puts the whole description there.
	DefaultMaxHeaderLen = distributions.DefaultMaxHeaderLen // 1 MiB
)

// Option changes one limit or check of ParseWithOptions. When two options change the
// same limit, the last one applies.
type Option func(*config)

// config is the configuration that the options of ParseWithOptions change.
type config struct {
	limits distributions.Limits
}

// WithMaxDecompressedSize sets the most data, in bytes, that Parse
// decompresses from one gzipped tar sdist, in all its passes together, in
// place of DefaultMaxDecompressedSize. n must not be 0.
func WithMaxDecompressedSize(n uint64) Option {
	return func(c *config) { c.limits.MaxDecompressedSize = n }
}

// WithMaxEntries sets the maximum number of entries in a wheel or an sdist, in
// place of DefaultMaxEntries. n must not be 0.
func WithMaxEntries(n uint64) Option {
	return func(c *config) { c.limits.MaxEntries = n }
}

// WithoutMetadataChecks turns off the checks that return ErrInvalidMetadata:
// the checks that Name is a valid project name and Version a valid PEP 440
// version, that they match the file name, that the file has one
// Metadata-Version, Name and Version header that Dynamic does not name, that
// the .dist-info directory of a wheel matches the file name, and that an
// sdist has one PKG-INFO candidate. A wheel with more than one
// .dist-info/METADATA file is still an error.
//
// The option does not change where Parse looks for the PKG-INFO of an sdist:
// only at the root of the archive or in a top directory, such as
// foo-1.0/PKG-INFO. An sdist whose only PKG-INFO is elsewhere, such as in a
// *.egg-info directory, is still an error. With the option, an sdist with
// more than one such PKG-INFO gives the shallowest one, and then the first in
// archive order.
//
// Use it only for files that are known to be good, such as old releases whose
// versions are not PEP 440 versions. Without the checks, a file can give any
// project name and version, and a Name such as ".." reaches SafeName.
func WithoutMetadataChecks() Option {
	return func(c *config) { c.limits.SkipMetadataChecks = true }
}

// WithMaxHeaders sets the maximum number of headers in a METADATA or PKG-INFO
// file, in place of DefaultMaxHeaders. n must not be 0.
func WithMaxHeaders(n uint64) Option {
	return func(c *config) { c.limits.MaxHeaders = n }
}

// WithMaxHeaderLen sets the maximum length, in bytes, of one header of a
// METADATA or PKG-INFO file, in place of DefaultMaxHeaderLen. n must not be
// 0. A Description header has no limit.
func WithMaxHeaderLen(n uint64) Option {
	return func(c *config) { c.limits.MaxHeaderLen = n }
}

// newLimits returns the default limits, changed by opts. It returns an error
// for a limit of 0. A zero limit would reject every file, which is almost
// always a mistake.
func newLimits(opts []Option) (distributions.Limits, error) {
	c := config{limits: distributions.DefaultLimits()}
	for _, o := range opts {
		// A nil option changes nothing, so that a caller can build the list
		// with an option that it sets only sometimes.
		if o != nil {
			o(&c)
		}
	}
	l := c.limits
	switch {
	case l.MaxDecompressedSize == 0:
		return l, fmt.Errorf("distribution: WithMaxDecompressedSize must be positive, not %d", l.MaxDecompressedSize)
	case l.MaxEntries == 0:
		return l, fmt.Errorf("distribution: WithMaxEntries must be positive, not %d", l.MaxEntries)
	case l.MaxHeaders == 0:
		return l, fmt.Errorf("distribution: WithMaxHeaders must be positive, not %d", l.MaxHeaders)
	case l.MaxHeaderLen == 0:
		return l, fmt.Errorf("distribution: WithMaxHeaderLen must be positive, not %d", l.MaxHeaderLen)
	}
	return l, nil
}
