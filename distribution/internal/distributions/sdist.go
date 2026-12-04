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
	"sort"
	"strings"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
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
		data, err := archiveReader.ReadFile(candidate)
		if err != nil {
			return nil, fmt.Errorf("error reading file %s from archive: %w", candidate, err)
		}
		if bytes.Contains(data, []byte("Metadata-Version")) {
			return data, nil
		}
	}
	return nil, fmt.Errorf("no PKG-INFO in archive: %s", fqn)
}

// readPKGInfoInOnePass returns the same result as readPKGInfoByName, from one
// pass over the archive: that function stops at the first candidate, by depth
// and then archive order, that holds "Metadata-Version" or that fails to read.
// So this keeps the first such candidate of the least depth, and only its
// contents.
//
// One difference: when a tar archive has two entries with the same name,
// ReadFile reads the first one for both, but this reads each one.
func readPKGInfoInOnePass(scanner archiver.Scanner, fqn string) ([]byte, error) {
	var (
		found     bool
		bestName  string
		bestDepth int
		bestData  []byte
		bestErr   error
	)
	err := scanner.Scan(
		func(name string) bool { return strings.Contains(name, "PKG-INFO") },
		func(name string, data []byte, err error) {
			if err == nil && !bytes.Contains(data, []byte("Metadata-Version")) {
				return // the loop would try the next candidate
			}
			depth := strings.Count(name, "/") + 1
			if found && depth >= bestDepth {
				return
			}
			found, bestName, bestDepth, bestData, bestErr = true, name, depth, data, err
		},
	)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("no PKG-INFO in archive: %s", fqn)
	}
	if bestErr != nil {
		return nil, fmt.Errorf("error reading file %s from archive: %w", bestName, bestErr)
	}
	return bestData, nil
}
