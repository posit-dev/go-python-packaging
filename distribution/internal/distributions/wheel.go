// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/twine
// (https://github.com/pypa/twine), Copyright (c) 2013 Donald Stufft and
// individual contributors and Copyright (c) 2015 Ian Cordasco, specifically
// its Wheel class: the WHEEL_FILE_RE pattern (wheelFileRe below) and the
// read()/python_version logic that picks the shortest dist-info/METADATA
// path containing a "Metadata-Version" line, used under the Apache License,
// Version 2.0. See NOTICE for full license and copyright detail.
// Changed: translated from Python to Go; archive reading goes through this
// package's own archiver.ArchiveReader abstraction instead of Python's
// zipfile.

package distributions

import (
	"bytes"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/packagename"
	"github.com/posit-dev/go-python-packaging/wheelname"
)

var wheelFileRe = regexp.MustCompile(`^(?P<namever>(?P<name>.+?)(-(?P<ver>\d.+?))?)(?:(-(?P<build>\d.*?))?-(?P<pyver>.+?)-(?P<abi>.+?)-(?P<plat>.+?)\.whl|\.dist-info)$`)

type Wheel struct {
	BaseDistribution
	Filename     string `json:"file_name"`
	BaseFilename string `json:"base_filename"`
}

func NewWheel(filename string) (Distribution, error) {
	return NewWheelWithLimits(filename, DefaultLimits())
}

// NewWheelWithLimits is NewWheel with limits in place of DefaultLimits.
func NewWheelWithLimits(filename string, limits Limits) (Distribution, error) {
	wheel := &Wheel{}
	wheel.Filename = filename
	wheel.BaseFilename = filepath.Base(filename)
	err := wheel.extractMetadata(limits)
	if err != nil {
		return nil, err
	}
	return wheel, nil
}

func (whl *Wheel) MetadataMap() map[string][]string {
	return StructToMap(*whl)
}

func (whl *Wheel) ExtractMetadata() error {
	return whl.extractMetadata(DefaultLimits())
}

func (whl *Wheel) extractMetadata(limits Limits) error {
	data, err := whl.read(limits)
	if err != nil {
		return err
	}
	err = whl.parseWithLimits(data, limits)
	if err != nil {
		return err
	}
	return nil
}

func (whl *Wheel) read(limits Limits) ([]byte, error) {
	filename := whl.Filename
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

	fileNames, err := archiveReader.FileNames()
	if err != nil {
		return nil, err
	}

	var candidates []string
	for _, name := range fileNames {
		if isWheelMetadata(name) {
			candidates = append(candidates, name)
		}
	}
	if err := whl.checkDistInfo(candidates, limits); err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no METADATA in archive: %s", errtext.QuotePath(fqn))
	}
	data, err := archiveReader.ReadFile(candidates[0])
	if err != nil {
		return nil, fmt.Errorf("error reading file %s from archive: %w", errtext.Quote(candidates[0]), err)
	}
	if !bytes.Contains(data, []byte("Metadata-Version")) {
		return nil, fmt.Errorf("no METADATA in archive: %s", errtext.QuotePath(fqn))
	}
	return data, nil
}

// checkDistInfo returns an error that wraps ErrInvalidMetadata when the wheel
// has more than one .dist-info/METADATA file, or when the name of its
// .dist-info directory does not match the file name of the wheel.
//
// pip installs a wheel only when it has one .dist-info directory, whose name
// starts with the project name. Before, the first METADATA in archive order
// was read, so a wheel foo-1.0 with "aaa-1.0.dist-info/METADATA" before
// "foo-1.0.dist-info/METADATA" gave the dependencies of the first one, which
// pip does not read. Two entries with the same name count as two files: Go
// reads the first one, and Python reads the last one.
//
// The check of the count is always on, because pip cannot install such a
// wheel. The check of the name is off with SkipMetadataChecks, as
// checkFileName is.
func (whl *Wheel) checkDistInfo(candidates []string, limits Limits) error {
	if len(candidates) > 1 {
		return fmt.Errorf("%w: the wheel has %d .dist-info/METADATA files, and must have one",
			ErrInvalidMetadata, len(candidates))
	}
	if len(candidates) == 0 || limits.SkipMetadataChecks {
		return nil
	}
	w, err := wheelname.Parse(whl.BaseFilename)
	if err != nil {
		return nil // checkFileName returns the error for the file name
	}
	dir := strings.TrimSuffix(candidates[0], ".dist-info/METADATA")
	// The name part of a .dist-info directory has no "-" when it is escaped,
	// as the wheel spec says, but an old wheel can have one. So the name part
	// can end at any "-". distInfoNameEnd finds the one "-" where it can end.
	if i := distInfoNameEnd(dir, packagename.Normalize(w.Name)); i >= 0 && sameVersion(dir[i+1:], w.Version) {
		return nil
	}
	return fmt.Errorf("%w: the .dist-info directory %s does not match the file name",
		ErrInvalidMetadata, errtext.Quote(dir+".dist-info"))
}

// distInfoNameEnd returns the index of the "-" that ends the name part of the
// .dist-info directory dir, when that name part normalizes to normName. It
// returns -1 when there is no such "-". normName must come from a name that
// wheelname.Parse accepts, so it is ASCII and has no trailing "-".
//
// It reads dir once and calls packagename.Normalize at most once. Calling
// Normalize at each "-" took quadratic time: about 1 s for a 64 KiB name.
//
// Normalize writes one rune for each separator run and for each other rune,
// so an ASCII match of normName has exactly len(normName) of these units.
// Only one position can start a separator run after that many units.
func distInfoNameEnd(dir, normName string) int {
	units := 0
	inSep := false
	for i := 0; i < len(dir); {
		c := dir[i]
		if c == '-' || c == '_' || c == '.' {
			if !inSep {
				if units == len(normName) {
					if c == '-' && packagename.Normalize(dir[:i]) == normName {
						return i
					}
					return -1
				}
				inSep = true
				units++
			}
			i++
			continue
		}
		inSep = false
		units++
		if units > len(normName) {
			return -1
		}
		_, size := utf8.DecodeRuneInString(dir[i:])
		i += size
	}
	return -1
}

// isWheelMetadata reports whether name is the METADATA file of a .dist-info
// directory at the root of a wheel, such as "foo-1.0.dist-info/METADATA".
//
// ⚠️ Before, any entry whose name contained "METADATA" was a candidate, and
// the shallowest one won: a root "METADATA" or "NOTMETADATA.txt" in a wheel
// replaced the real metadata. The wheel spec puts the metadata only in
// {name}-{version}.dist-info/METADATA, and Warehouse reads only that file.
// checkDistInfo rejects a wheel with more than one candidate, or whose
// .dist-info directory does not match the file name.
func isWheelMetadata(name string) bool {
	dir, ok := strings.CutSuffix(name, "/METADATA")
	return ok && len(dir) > len(".dist-info") && strings.HasSuffix(dir, ".dist-info") && !strings.Contains(dir, "/")
}

func (whl *Wheel) GetPythonVersion() string {
	wheelInfo := wheelFileRe.FindStringSubmatch(whl.BaseFilename)
	if wheelInfo == nil {
		return "any"
	}

	for i, name := range wheelFileRe.SubexpNames() {
		if name == "pyver" {
			return wheelInfo[i]
		}
	}

	return "any"
}
