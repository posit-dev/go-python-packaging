// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/twine
// (https://github.com/pypa/twine), Copyright (c) 2013 Donald Stufft and
// individual contributors and Copyright (c) 2015 Ian Cordasco, specifically
// its SDist class's read() logic that picks the shortest PKG-INFO path
// containing a "Metadata-Version" line, used under the Apache License,
// Version 2.0. See NOTICE for full license and copyright detail.
// Changed: translated from Python to Go; archive reading goes through this
// package's own archiver.ArchiveReader abstraction instead of Python's
// tarfile/zipfile.

package distributions

import (
	"bytes"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

type SDist struct {
	BaseDistribution
	Filename string `json:"file_name"`
}

func NewSDist(filename string) (Distribution, error) {
	return NewSDistWithLimits(filename, DefaultLimits())
}

// NewSDistWithLimits is NewSDist with limits in place of DefaultLimits.
func NewSDistWithLimits(filename string, limits Limits) (Distribution, error) {
	sdist := &SDist{}
	sdist.Filename = filename
	err := sdist.extractMetadata(limits)
	if err != nil {
		return nil, err
	}
	return sdist, nil
}

func (sd *SDist) MetadataMap() map[string][]string {
	return StructToMap(*sd)
}

func (sd *SDist) ExtractMetadata() error {
	return sd.extractMetadata(DefaultLimits())
}

func (sd *SDist) extractMetadata(limits Limits) error {
	data, err := sd.read(limits)
	if err != nil {
		return err
	}
	err = sd.parseWithLimits(data, limits)
	if err != nil {
		return err
	}
	return nil
}

func (sd *SDist) read(limits Limits) ([]byte, error) {
	filename := sd.Filename
	fqn, err := filepath.Abs(filepath.Clean(filename))
	if err != nil {
		return nil, fmt.Errorf("error normalizing path: %w", err)
	}

	archiveReader, err := archiver.NewArchiveReaderWithLimit(fqn, limits.MaxDecompressedSize, limits.MaxEntries)
	if err != nil {
		return nil, fmt.Errorf("error getting archive: %w", err)
	}
	defer func(archiveReader archiver.ArchiveReader) {
		closeErr := archiveReader.Close()
		if closeErr != nil {
			log.Printf("error closing reader: %v", closeErr)
		}
	}(archiveReader) // Ensure the archive is closed after reading

	data, candidates, err := readPKGInfoInOnePassCount(archiveReader, fqn, !limits.SkipMetadataChecks)
	// An error comes before the candidate check. With more than one
	// candidate, the readers return an error only when the archive cannot be
	// read, for example over a size limit. Then the count can be partial.
	if err != nil {
		return nil, err
	}
	// An sdist has one PKG-INFO, at the root of the archive or in its top
	// directory (see isSDistMetadata). Two entries with the same name count
	// as two candidates: Go reads the first one, and Python the last one.
	// SkipMetadataChecks turns off only this count.
	if candidates > 1 && !limits.SkipMetadataChecks {
		return nil, fmt.Errorf("%w: the sdist has %d PKG-INFO files at the root or in a top directory, and must have one",
			ErrInvalidMetadata, candidates)
	}
	return data, nil
}

// pkgInfoCandidate is a PKG-INFO candidate: its name, its depth (see
// pathDepth), and its position among the candidates in archive order.
type pkgInfoCandidate struct {
	name  string
	depth int
	order int
}

// pkgInfoScan is the state of the scan in readPKGInfoInOnePassCount.
type pkgInfoScan struct {
	found    bool
	best     pkgInfoCandidate
	bestData []byte
	bestErr  error
	current  pkgInfoCandidate
	order    int
	// onlyOne is true when an sdist with more than one candidate is an
	// error. Then the scan reads only the first candidate.
	onlyOne bool
}

// match reads a candidate only if it can replace the one found so far, by
// depth and then archive order. Scan calls visit for an entry before it calls
// match for the next one, so found and best are current.
func (st *pkgInfoScan) match(name string, _ uint64) bool {
	if !isSDistMetadata(name) {
		return false
	}
	st.order++
	c := pkgInfoCandidate{name: name, depth: pathDepth(name), order: st.order}
	if st.onlyOne && st.order > 1 {
		return false // the sdist is an error; the scan only counts it
	}
	if st.found && (c.depth > st.best.depth || c.depth == st.best.depth && c.order > st.best.order) {
		return false
	}
	st.current = c
	return true
}

// visit keeps the candidate that holds "Metadata-Version" or fails to read.
func (st *pkgInfoScan) visit(_ string, data []byte, err error) {
	if err == nil && !bytes.Contains(data, []byte("Metadata-Version")) {
		return
	}
	st.found, st.best, st.bestData, st.bestErr = true, st.current, data, err
}

// readPKGInfoInOnePassCount returns the shallowest PKG-INFO candidate, then
// the first in archive order, that holds "Metadata-Version" or fails to read,
// as twine does, in one pass over the archive. It also returns the number of
// candidates. When onlyOne is true, it reads only the first candidate, and
// with more than one returns no data and no error.
//
// The candidates read share one budget of archiver.MaxReadSize bytes, in
// archive order. So a large deeper candidate that comes first can use the
// budget that a shallower one needs, and give an error that wraps
// archiver.ErrTooLarge.
func readPKGInfoInOnePassCount(r archiver.ArchiveReader, fqn string, onlyOne bool) ([]byte, int, error) {
	st := &pkgInfoScan{onlyOne: onlyOne}
	budget := uint64(archiver.MaxReadSize)
	if err := r.Scan(&budget, st.match, st.visit); err != nil {
		return nil, st.order, err
	}
	if onlyOne && st.order > 1 {
		return nil, st.order, nil
	}
	if !st.found {
		return nil, st.order, fmt.Errorf("no PKG-INFO in archive: %s", errtext.QuotePath(fqn))
	}
	if st.bestErr != nil {
		return nil, st.order, fmt.Errorf("error reading file %s from archive: %w", errtext.Quote(st.best.name), st.bestErr)
	}
	return st.bestData, st.order, nil
}

// isSDistMetadata reports whether name is the PKG-INFO file of an sdist: at
// the root of the archive, or in a directory at the root, such as
// "foo-1.0/PKG-INFO". A leading "./", which some tar tools write, does not
// count.
//
// A "*.egg-info/PKG-INFO" is not a candidate: it is the setuptools copy, and
// an sdist without a top directory has it next to the real "PKG-INFO".
//
// ⚠️ Before, any entry whose name contained "PKG-INFO" was a candidate, and
// the shallowest one won: a "PKG-INFO.txt", or a PKG-INFO in a vendored
// project, could replace the real metadata. The sdist spec puts PKG-INFO in
// the top directory, {name}-{version}/PKG-INFO. SDist.read rejects an sdist
// with more than one candidate, and the check of the name and version
// against the file name (see checkFileName) catches a PKG-INFO of another
// project.
//
// SkipMetadataChecks does not change this rule. It turns off only the
// checks of SDist.read and checkFileName.
func isSDistMetadata(name string) bool {
	name = strings.TrimPrefix(name, "./")
	if name == "PKG-INFO" {
		return true
	}
	dir, ok := strings.CutSuffix(name, "/PKG-INFO")
	return ok && dir != "" && dir != "." && dir != ".." && !strings.Contains(dir, "/") &&
		!strings.HasSuffix(dir, ".egg-info")
}

// pathDepth returns the number of parts in the archive path name, as
// readPKGInfoByName counts them.
func pathDepth(name string) int {
	// A leading "./" does not count, as in isSDistMetadata. Before, it made
	// "./foo-1.0/PKG-INFO" deeper than "x/PKG-INFO".
	return strings.Count(strings.TrimPrefix(name, "./"), "/") + 1
}
