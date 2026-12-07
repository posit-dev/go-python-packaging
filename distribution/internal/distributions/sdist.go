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
	"slices"
	"sort"
	"strings"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

type SDist struct {
	BaseDistribution
	Filename string `json:"file_name"`
}

func NewSDist(filename string) (Distribution, error) {
	sdist := &SDist{}
	sdist.Filename = filename
	err := sdist.ExtractMetadata()
	if err != nil {
		return nil, err
	}
	return sdist, nil
}

func (sd *SDist) MetadataMap() map[string][]string {
	return StructToMap(*sd)
}

func (sd *SDist) ExtractMetadata() error {
	data, err := sd.read()
	if err != nil {
		return err
	}
	err = sd.Parse(data)
	if err != nil {
		return err
	}
	return nil
}

func (sd *SDist) read() ([]byte, error) {
	filename := sd.Filename
	fqn, err := filepath.Abs(filepath.Clean(filename))
	if err != nil {
		return nil, fmt.Errorf("error normalizing path: %w", err)
	}

	archiveReader, err := archiver.NewArchiveReader(fqn)
	if err != nil {
		return nil, fmt.Errorf("error getting archive: %w", err)
	}
	defer func(archiveReader archiver.ArchiveReader) {
		err := archiveReader.Close()
		if err != nil {
			log.Printf("error closing reader: %v", err)
		}
	}(archiveReader) // Ensure the archive is closed after reading

	if scanner, ok := archiveReader.(archiver.Scanner); ok {
		return readPKGInfoInOnePass(scanner, fqn)
	}
	return readPKGInfoByName(archiveReader, fqn)
}

// readPKGInfoByName returns the contents of the PKG-INFO with the shortest
// path that holds "Metadata-Version", as twine does. It tries the candidates
// from the shallowest path down, in archive order among paths of the same
// depth, and stops at the first one that holds "Metadata-Version" or that
// fails to read.
func readPKGInfoByName(archiveReader archiver.ArchiveReader, fqn string) ([]byte, error) {
	fileNames, err := archiveReader.FileNames()
	if err != nil {
		return nil, err
	}

	var tuples [][]string
	for _, name := range fileNames {
		if strings.Contains(name, "PKG-INFO") {
			tuples = append(tuples, strings.Split(name, "/"))
		}
	}

	// Stable, so paths of the same depth keep archive order, as in twine's
	// sorted(), and as readPKGInfoInOnePass picks.
	sort.SliceStable(tuples, func(i, j int) bool {
		return len(tuples[i]) < len(tuples[j])
	})

	for _, path := range tuples {
		candidate := strings.Join(path, "/")
		data, readErr := archiveReader.ReadFile(candidate)
		if readErr != nil {
			return nil, fmt.Errorf("error reading file %s from archive: %w", errtext.Quote(candidate), readErr)
		}
		if bytes.Contains(data, []byte("Metadata-Version")) {
			return data, nil
		}
	}
	return nil, fmt.Errorf("no PKG-INFO in archive: %s", fqn)
}

// maxScanRead is the maximum number of bytes of PKG-INFO candidates that
// readPKGInfoInOnePass reads during its first scan. A later candidate can
// replace one the scan read, so this limits the data that the scan reads
// and then drops. Real PKG-INFO files are a few kilobytes, so they fit.
const maxScanRead = 1_048_576 // 1 MiB

// pkgInfoCandidate is a PKG-INFO candidate: its name, its depth (see
// pathDepth), and its position among the candidates in archive order.
type pkgInfoCandidate struct {
	name  string
	depth int
	order int
}

// pkgInfoScan is the state of the scans in readPKGInfoInOnePass. It is one
// struct, not separate variables, so the scans allocate it once.
type pkgInfoScan struct {
	found    bool
	best     pkgInfoCandidate
	bestData []byte
	bestErr  error
	current  pkgInfoCandidate
	order    int
	scanRead int64
	// deferred holds the candidates that the first scan did not read because
	// of maxScanRead, in archive order.
	deferred []pkgInfoCandidate
	// next is the index in deferred of the next deferred candidate that the
	// second scan can come to.
	next int
}

// precedes reports whether c comes before the candidate found so far, by
// depth and then archive order, so that c can replace it.
func (st *pkgInfoScan) precedes(c pkgInfoCandidate) bool {
	return !st.found || c.depth < st.best.depth || c.depth == st.best.depth && c.order < st.best.order
}

// match is the match function of the first scan.
func (st *pkgInfoScan) match(name string, size int64) bool {
	if !strings.Contains(name, "PKG-INFO") {
		return false
	}
	st.order++
	c := pkgInfoCandidate{name: name, depth: pathDepth(name), order: st.order}
	// Scan calls visit for an entry before it calls match for the next one,
	// so found and best are current.
	if !st.precedes(c) {
		return false
	}
	size = max(size, 0)
	if size > maxScanRead-st.scanRead {
		st.deferred = append(st.deferred, c)
		return false
	}
	st.scanRead += size
	st.current = c
	return true
}

// matchDeferred is the match function of the second scan. It finds the
// deferred candidates by their position among the candidates, not by name,
// so that each tar entry is read itself also when two entries have the same
// name. It accepts a deferred candidate only if it can replace the one found
// so far.
func (st *pkgInfoScan) matchDeferred(name string, _ int64) bool {
	if !strings.Contains(name, "PKG-INFO") {
		return false
	}
	st.order++
	if st.next >= len(st.deferred) || st.deferred[st.next].order != st.order {
		return false
	}
	c := st.deferred[st.next]
	st.next++
	if c.name != name || !st.precedes(c) {
		return false // the archive changed after the first scan, or c cannot win
	}
	st.current = c
	return true
}

// visit is the visit function of both scans.
func (st *pkgInfoScan) visit(_ string, data []byte, err error) {
	if err == nil && !bytes.Contains(data, []byte("Metadata-Version")) {
		return // the loop would try the next candidate
	}
	// match and matchDeferred accept only a candidate that replaces best.
	st.found, st.best, st.bestData, st.bestErr = true, st.current, data, err
}

// readPKGInfoInOnePass returns the same result as readPKGInfoByName: the first
// candidate, by depth and then archive order, that holds "Metadata-Version"
// or fails to read. It reads a normal sdist in one pass, and any sdist in two
// passes at most.
//
// The first scan reads only candidates that can replace the one found so
// far, up to maxScanRead bytes in all. A second scan reads, in archive order,
// the candidates that this limit left unread and that can still win. It can
// read a candidate that readPKGInfoByName skips, but it reads each entry at
// most once.
//
// One difference: when a tar archive has two entries with the same name,
// readPKGInfoByName reads the first one for both, but this reads each one.
func readPKGInfoInOnePass(scanner archiver.Scanner, fqn string) ([]byte, error) {
	st := &pkgInfoScan{}
	if err := scanner.Scan(st.match, st.visit); err != nil {
		return nil, err
	}

	if slices.ContainsFunc(st.deferred, st.precedes) {
		st.order = 0
		if err := scanner.Scan(st.matchDeferred, st.visit); err != nil {
			return nil, err
		}
	}

	if !st.found {
		return nil, fmt.Errorf("no PKG-INFO in archive: %s", fqn)
	}
	if st.bestErr != nil {
		return nil, fmt.Errorf("error reading file %s from archive: %w", errtext.Quote(st.best.name), st.bestErr)
	}
	return st.bestData, nil
}

// pathDepth returns the number of parts in the archive path name, as
// readPKGInfoByName counts them.
func pathDepth(name string) int {
	return strings.Count(name, "/") + 1
}
