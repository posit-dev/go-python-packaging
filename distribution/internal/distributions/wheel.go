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
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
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

	// The candidates are all at depth 2, so they stay in archive order.
	candidates := metadataCandidates(fileNames, isWheelMetadata)

	data, found, err := readFirstMetadata(archiveReader, candidates)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("no METADATA in archive: %s", errtext.QuotePath(fqn))
	}
	return data, nil
}

// isWheelMetadata reports whether name is the METADATA file of a .dist-info
// directory at the root of a wheel, such as "foo-1.0.dist-info/METADATA".
//
// ⚠️ Before, any entry whose name contained "METADATA" was a candidate, and
// the shallowest one won: a root "METADATA" or "NOTMETADATA.txt" in a wheel
// replaced the real metadata. The wheel spec puts the metadata only in
// {name}-{version}.dist-info/METADATA, and Warehouse reads only that file.
// The check of the name and version against the file name (see
// checkFileName) catches a .dist-info directory of another project.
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
