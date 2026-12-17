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
	"hash/maphash"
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

	var data []byte
	var candidates int
	if scanner, ok := archiveReader.(archiver.Scanner); ok {
		data, candidates, err = readPKGInfoInOnePassCount(scanner, fqn, !limits.SkipMetadataChecks)
	} else {
		data, candidates, err = readPKGInfoByNameCount(archiveReader, fqn, !limits.SkipMetadataChecks)
	}
	// An error comes before the candidate check. With more than one
	// candidate, the readers return an error only when the archive cannot be
	// read, for example over a size limit. Then the count can be partial.
	if err != nil {
		return nil, err
	}
	// An sdist has one PKG-INFO, at the root of the archive or in its top
	// directory (see isSDistMetadata). Before, the shallowest candidate, and
	// then the first in archive order, was read. So an sdist foo-1.0 with
	// "zzz/PKG-INFO" before "foo-1.0/PKG-INFO" gave the dependencies of the
	// first one. Two entries with the same name count as two candidates: Go
	// reads the first one, and Python reads the last one.
	//
	// SkipMetadataChecks turns off only this count: the shallowest candidate
	// is read, and then the first in archive order, as before. The location
	// rule of isSDistMetadata applies with or without it. So an sdist whose
	// only PKG-INFO is a "*.egg-info/PKG-INFO", or is deeper than the top
	// directory, has no candidate.
	if candidates > 1 && !limits.SkipMetadataChecks {
		return nil, fmt.Errorf("%w: the sdist has %d PKG-INFO files at the root or in a top directory, and must have one",
			ErrInvalidMetadata, candidates)
	}
	return data, nil
}

// readPKGInfoByName returns the contents of the PKG-INFO with the shortest
// path that holds "Metadata-Version", as twine does. It tries the candidates
// from the shallowest path down, in archive order among paths of the same
// depth, and stops at the first one that holds "Metadata-Version" or that
// fails to read.
func readPKGInfoByName(archiveReader archiver.ArchiveReader, fqn string) ([]byte, error) {
	data, _, err := readPKGInfoByNameCount(archiveReader, fqn, false)
	return data, err
}

// readPKGInfoByNameCount is readPKGInfoByName, and also returns the number of
// candidates. When onlyOne is true and there is more than one candidate, it
// returns before it reads one.
func readPKGInfoByNameCount(archiveReader archiver.ArchiveReader, fqn string, onlyOne bool) ([]byte, int, error) {
	fileNames, err := archiveReader.FileNames()
	if err != nil {
		return nil, 0, err
	}

	candidates := metadataCandidates(fileNames, isSDistMetadata)
	if onlyOne && len(candidates) > 1 {
		return nil, len(candidates), nil
	}
	// Stable, so paths of the same depth keep archive order, as in twine's
	// sorted(), and as readPKGInfoInOnePass picks.
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].depth < candidates[j].depth
	})

	data, found, err := readFirstMetadata(archiveReader, candidates)
	if err != nil {
		return nil, len(candidates), err
	}
	if !found {
		return nil, len(candidates), fmt.Errorf("no PKG-INFO in archive: %s", errtext.QuotePath(fqn))
	}
	return data, len(candidates), nil
}

// minCandidateCost is the least number of bytes that one read of
// readFirstMetadata takes from its budget. A real archive reads one candidate,
// or a few, so the cost changes nothing for it.
//
// The one-pass scan of a tar sdist does not need it: an empty candidate costs
// one entry of the pass, and the entry limit counts it.
const minCandidateCost = 4096

// metadataCandidate is an archive entry that can hold the metadata: its name
// and its depth (see pathDepth).
type metadataCandidate struct {
	name  string
	depth int
}

// metadataCandidates returns the names for which isCandidate is true, with
// their depths, in archive order.
//
// It counts the "/" of each name. Before, it split each name on "/", which
// used about 18 times the memory of a name with many slashes.
func metadataCandidates(names []string, isCandidate func(string) bool) []metadataCandidate {
	var candidates []metadataCandidate
	for _, name := range names {
		if isCandidate(name) {
			candidates = append(candidates, metadataCandidate{name: name, depth: pathDepth(name)})
		}
	}
	return candidates
}

// readFirstMetadata reads the candidates in order, and returns the first one
// that holds "Metadata-Version" or fails to read. found is false when no
// candidate holds it.
//
// It reads at most archiver.MaxReadSize bytes in all the candidates, not for
// each one. Before, it could read 64 MiB for each candidate, so the work grew
// with the number of candidates. When the candidates are over the limit, the
// error wraps archiver.ErrTooLarge.
//
// Each read takes at least minCandidateCost bytes from the budget, also when
// the candidate is empty. So it reads at most 16,384 candidates. Before, an
// empty candidate took nothing, and each one costs an open of the entry:
// 200,000 empty candidates in a 29 MB wheel used 112 MB of heap.
func readFirstMetadata(r archiver.ArchiveReader, candidates []metadataCandidate) (data []byte, found bool, err error) {
	budget := uint64(archiver.MaxReadSize)
	for _, c := range candidates {
		if budget < minCandidateCost {
			return nil, true, fmt.Errorf("error reading file %s from archive: %w: the candidates read are over %d bytes in all, "+
				"with at least %d bytes for each one", errtext.Quote(c.name), archiver.ErrTooLarge, uint64(archiver.MaxReadSize), minCandidateCost)
		}
		data, err := r.ReadFileBudget(c.name, budget)
		if err != nil {
			return nil, true, fmt.Errorf("error reading file %s from archive: %w", errtext.Quote(c.name), err)
		}
		// ReadFileBudget returns at most budget bytes, and budget is at least
		// minCandidateCost, so this cannot wrap.
		budget -= max(uint64(len(data)), minCandidateCost)
		if bytes.Contains(data, []byte("Metadata-Version")) {
			return data, true, nil
		}
	}
	return nil, false, nil
}

// maxScanRead is the maximum number of bytes of PKG-INFO candidates that
// readPKGInfoInOnePass reads during its first scan. A later candidate can
// replace one the scan read, so this limits the data that the scan reads
// and then drops. Real PKG-INFO files are a few kilobytes, so they fit.
//
// When an sdist may have only one candidate, the first scan reads the first
// candidate whatever its size. See readPKGInfoInOnePassCount.
const maxScanRead = 1_048_576 // 1 MiB

// pkgInfoCandidate is a PKG-INFO candidate: its name, its depth (see
// pathDepth), and its position among the candidates in archive order.
type pkgInfoCandidate struct {
	name  string
	depth int
	order int
}

// deferredCandidate is a candidate that the first scan did not read. It keeps
// a hash of the name, not the name: a tar name can be up to 1 MiB, so the
// memory for every deferred name could be much more than the memory for the
// candidates. The second scan uses the hash only to see that the archive did
// not change.
type deferredCandidate struct {
	depth    int
	order    int
	nameHash uint64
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
	scanRead uint64
	// budget is the number of bytes that the two scans can still read, in
	// all the candidates. See readFirstMetadata.
	budget uint64
	// seed is the seed of the name hashes in deferred.
	seed maphash.Seed
	// deferred holds the candidates that the first scan did not read because
	// of maxScanRead, in archive order.
	deferred []deferredCandidate
	// next is the index in deferred of the next deferred candidate that the
	// second scan can come to.
	next int
	// onlyOne is true when an sdist with more than one candidate is an
	// error. Then the first scan reads only the first candidate, whatever
	// its size, and there is no second scan.
	onlyOne bool
}

// precedes reports whether c comes before the candidate found so far, by
// depth and then archive order, so that c can replace it.
func (st *pkgInfoScan) precedes(c pkgInfoCandidate) bool {
	return st.precedesAt(c.depth, c.order)
}

// precedesAt is precedes for a candidate with depth and order.
func (st *pkgInfoScan) precedesAt(depth, order int) bool {
	return !st.found || depth < st.best.depth || depth == st.best.depth && order < st.best.order
}

// deferredPrecedes is precedes for a deferred candidate.
func (st *pkgInfoScan) deferredPrecedes(c deferredCandidate) bool {
	return st.precedesAt(c.depth, c.order)
}

// match is the match function of the first scan.
func (st *pkgInfoScan) match(name string, size uint64) bool {
	if !isSDistMetadata(name) {
		return false
	}
	st.order++
	c := pkgInfoCandidate{name: name, depth: pathDepth(name), order: st.order}
	if st.onlyOne {
		// The data of a second candidate is not used, because the sdist is
		// an error. The scan still counts it.
		if st.order > 1 {
			return false
		}
		st.current = c
		return true
	}
	// Scan calls visit for an entry before it calls match for the next one,
	// so found and best are current.
	if !st.precedes(c) {
		return false
	}
	// scanRead is at most maxScanRead, so the subtraction cannot wrap.
	if size > maxScanRead-st.scanRead {
		st.deferred = append(st.deferred, deferredCandidate{
			depth:    c.depth,
			order:    c.order,
			nameHash: maphash.String(st.seed, name),
		})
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
func (st *pkgInfoScan) matchDeferred(name string, _ uint64) bool {
	if !isSDistMetadata(name) {
		return false
	}
	st.order++
	if st.next >= len(st.deferred) || st.deferred[st.next].order != st.order {
		return false
	}
	d := st.deferred[st.next]
	st.next++
	if d.nameHash != maphash.String(st.seed, name) || !st.deferredPrecedes(d) {
		return false // the archive changed after the first scan, or d cannot win
	}
	st.current = pkgInfoCandidate{name: name, depth: d.depth, order: d.order}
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

// readPKGInfoInOnePass returns the first candidate, by depth and then archive
// order, that holds "Metadata-Version" or fails to read, as readPKGInfoByName
// does.
//
// The first scan reads only the candidates that can replace the one found so
// far, up to maxScanRead bytes in all. A second scan reads the candidates
// that this limit left unread and that can still win. The scans read at most
// archiver.MaxReadSize bytes of candidates in all.
//
// It differs from readPKGInfoByName in two ways. It reads each tar entry,
// also when two have the same name. It reads in archive order, so a large
// deeper candidate that comes first can use the budget that a shallower one
// needs, and give an error that wraps archiver.ErrTooLarge.
func readPKGInfoInOnePass(scanner archiver.Scanner, fqn string) ([]byte, error) {
	data, _, err := readPKGInfoInOnePassCount(scanner, fqn, false)
	return data, err
}

// readPKGInfoInOnePassCount is readPKGInfoInOnePass, and also returns the
// number of candidates that the first scan found.
//
// When onlyOne is true, more than one candidate is an error that the caller
// returns, so the scan reads only the first candidate, whatever its size, in
// one scan. With more than one candidate, it returns no data and no error.
func readPKGInfoInOnePassCount(scanner archiver.Scanner, fqn string, onlyOne bool) ([]byte, int, error) {
	st := &pkgInfoScan{budget: archiver.MaxReadSize, seed: maphash.MakeSeed(), onlyOne: onlyOne}
	if err := scanner.Scan(&st.budget, st.match, st.visit); err != nil {
		return nil, st.order, err
	}
	candidates := st.order // match counts every candidate
	if onlyOne && candidates > 1 {
		return nil, candidates, nil
	}

	if slices.ContainsFunc(st.deferred, st.deferredPrecedes) {
		st.order = 0
		if err := scanner.Scan(&st.budget, st.matchDeferred, st.visit); err != nil {
			return nil, candidates, err
		}
	}

	if !st.found {
		return nil, candidates, fmt.Errorf("no PKG-INFO in archive: %s", errtext.QuotePath(fqn))
	}
	if st.bestErr != nil {
		return nil, candidates, fmt.Errorf("error reading file %s from archive: %w", errtext.Quote(st.best.name), st.bestErr)
	}
	return st.bestData, candidates, nil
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
