// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/twine
// (https://github.com/pypa/twine), Copyright (c) 2013 Donald Stufft and
// individual contributors and Copyright (c) 2015 Ian Cordasco, specifically
// its upload command's find_dists and group_wheel_files_first
// (findDistributions and groupWheelFilesFirst below), used under the Apache
// License, Version 2.0. See NOTICE for full license and copyright detail.
// Changed: translated from Python to Go; findDistributions/Parse return Go
// errors instead of raising, and glob expansion goes through filepath.Glob
// instead of Python's glob.glob.

package distribution

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/posit-dev/go-python-packaging/distribution/internal/distributions"
	"github.com/posit-dev/go-python-packaging/distribution/internal/packages"
	"github.com/posit-dev/go-python-packaging/distribution/types"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

func endsWith(str, suffix string) bool {
	return len(str) >= len(suffix) && str[len(str)-len(suffix):] == suffix
}

func groupWheelFilesFirst(files []string) []string {
	// Check if there's any wheel file
	hasWheel := false
	for _, fname := range files {
		if endsWith(fname, ".whl") {
			hasWheel = true
			break
		}
	}

	if !hasWheel {
		return files
	}

	sort.Slice(files, func(i, j int) bool {
		return endsWith(files[i], ".whl") && !endsWith(files[j], ".whl")
	})

	return files
}

func findDistributions(dists []string) ([]string, error) {
	var pkgs []string
	for _, filename := range dists {
		_, err := os.Stat(filename)
		if err == nil {
			pkgs = append(pkgs, filename)
			continue
		}

		// ⚠️ Do not expand filename as a glob pattern, as twine does for
		// its command line. Parse gets paths, not patterns: a file in a
		// directory listing that cannot be read, such as a broken symlink
		// named "[x]a-1.0-py3-none-any.whl", was expanded to another file,
		// "xa-1.0-py3-none-any.whl", which was then parsed in its place.
		return nil, fmt.Errorf("cannot find file: %s: %w", errtext.QuotePath(filename), errtext.EscapeError(err))
	}

	return groupWheelFilesFirst(pkgs), nil
}

func makePackage(filename string, signatures signatureIndex, limits distributions.Limits) (*types.PackageFile, error) {
	packageFile, err := packages.NewPackageFileWithLimits(filename, limits)
	if err != nil {
		return nil, fmt.Errorf("unable to parse %s, path may not point to a valid Python package: %w", errtext.QuotePath(filename), err)
	}

	// A signature belongs to the file at the same path with ".asc" added.
	// Before, signatures were matched by base name, so Parse("a/", "b/")
	// gave a/foo.whl the signature b/foo.whl.asc.
	if signature, exists := signatures.find(packageFile.SignedFilename); exists {
		gpgSigErr := packageFile.AddGPGSignature(signature, packageFile.SignedBaseFilename)
		if gpgSigErr != nil {
			return nil, gpgSigErr
		}
	}
	return packageFile, nil
}

// signatureIndex holds the ".asc" files that Parse got, by base name.
type signatureIndex map[string][]signatureFile

// signatureFile is a ".asc" file that Parse got, and its os.Stat.
type signatureFile struct {
	path string
	info os.FileInfo
}

// add adds the ".asc" file at path. It skips a path that os.Stat cannot read,
// such as a file that was removed after findDistributions found it.
func (idx signatureIndex) add(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	base := filepath.Base(path)
	idx[base] = append(idx[base], signatureFile{path: path, info: info})
}

// find returns the path of the ".asc" file that Parse got and that is the
// file at signedFilename. It compares the files with os.SameFile, not the
// path text. So "./d/foo.whl", "d//foo.whl", an absolute path, and a path
// through a symlink all match "d/foo.whl.asc". Only the files with the base
// name of signedFilename are compared.
func (idx signatureIndex) find(signedFilename string) (string, bool) {
	candidates := idx[filepath.Base(signedFilename)]
	if len(candidates) == 0 {
		return "", false
	}
	info, err := os.Stat(signedFilename)
	if err != nil {
		return "", false
	}
	for _, c := range candidates {
		if os.SameFile(info, c.info) {
			return c.path, true
		}
	}
	return "", false
}

func parse(dists []string, limits distributions.Limits) ([]*types.PackageFile, error) {
	dists, err := findDistributions(dists)
	if err != nil {
		return nil, fmt.Errorf("error finding distributions: %w", err)
	}

	// Separate signatures and distributions
	signatures := make(signatureIndex)
	var distros []string
	for _, d := range dists {
		if strings.HasSuffix(d, ".asc") {
			signatures.add(d)
		} else {
			distros = append(distros, d)
		}
	}

	var packageFiles []*types.PackageFile
	for _, filename := range distros {
		p, makePkgErr := makePackage(filename, signatures, limits)
		if makePkgErr != nil {
			return nil, makePkgErr
		}
		packageFiles = append(packageFiles, p)
	}

	return packageFiles, nil
}

// Parse parses the wheels and sdists at paths, with the default limits (see
// ParseWithOptions). A directory gives the files in it, not in its
// subdirectories. A path that ends in ".asc" is the GPG signature of the
// same file without ".asc".
//
// Parse checks the metadata of each file, and returns an error that wraps
// ErrInvalidMetadata when a check fails. Other values are returned as written,
// without control characters, and are not validated: a Project-URL can be
// "javascript:...". Validate and escape a value before you use it.
//
// Parse reads each file twice, for its metadata and for its digests. Do not
// let other processes write a file while Parse reads it.
func Parse(paths ...string) ([]*types.PackageFile, error) {
	return ParseWithOptions(paths)
}

// ParseWithOptions is Parse with options that change its limits. Each option
// replaces one default (see Option). ParseWithOptions returns an error before
// it reads any file if an option gives a limit of 0.
func ParseWithOptions(paths []string, opts ...Option) ([]*types.PackageFile, error) {
	limits, err := newLimits(opts)
	if err != nil {
		return nil, err
	}

	var files []string

	for _, path := range paths {
		info, fileStatErr := os.Stat(path)
		if fileStatErr != nil {
			if os.IsNotExist(fileStatErr) {
				return nil, fmt.Errorf("%s does not exist: %w", errtext.QuotePath(path), errtext.EscapeError(fileStatErr))
			}
			return nil, errtext.EscapeError(fileStatErr)
		}

		if info.IsDir() {
			dirFiles, readDirErr := os.ReadDir(path)
			if readDirErr != nil {
				return nil, errtext.EscapeError(readDirErr)
			}
			for _, entry := range dirFiles {
				// Don't recursively go in directories, only go one level deep.
				if !entry.IsDir() {
					fullPath := filepath.Join(path, entry.Name())
					files = append(files, fullPath)
				}
			}
		} else {
			files = append(files, path)
		}
	}

	if len(files) == 0 {
		return nil, errors.New("no files to parse")
	}

	return parse(files, limits)
}
