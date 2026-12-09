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
		if _, err := os.Stat(filename); err == nil {
			pkgs = append(pkgs, filename)
			continue
		}

		files, err := filepath.Glob(filename)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("cannot find file (or expand pattern): %s", filename)
		}

		pkgs = append(pkgs, files...)
	}

	return groupWheelFilesFirst(pkgs), nil
}

func makePackage(filename string, signatures map[string]string, limits distributions.Limits) (*types.PackageFile, error) {
	packageFile, err := packages.NewPackageFileWithLimits(filename, limits)
	if err != nil {
		return nil, fmt.Errorf("unable to parse %s, path may not point to a valid Python package: %w", filename, err)
	}

	signedName := packageFile.SignedBaseFilename
	if signature, exists := signatures[signedName]; exists {
		gpgSigErr := packageFile.AddGPGSignature(signature, signedName)
		if gpgSigErr != nil {
			return nil, gpgSigErr
		}
	}
	return packageFile, nil
}

func parse(dists []string, limits distributions.Limits) ([]*types.PackageFile, error) {
	dists, err := findDistributions(dists)
	if err != nil {
		return nil, fmt.Errorf("error finding distributions: %v", err)
	}

	// Initialize maps for signatures and a slice for distributions
	signatures := make(map[string]string)
	var distros []string

	// Separate signatures and distributions
	for _, d := range dists {
		base := filepath.Base(d)
		if strings.HasSuffix(d, ".asc") {
			signatures[base] = d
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

// Parse parses the wheels and sdists at paths, with the default limits. A
// path that is a directory gives the files in it, but not in its
// subdirectories. See ParseWithOptions to change the limits.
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
				return nil, fmt.Errorf("%s does not exist: %v", path, fileStatErr)
			}
			return nil, fileStatErr
		}

		if info.IsDir() {
			dirFiles, readDirErr := os.ReadDir(path)
			if readDirErr != nil {
				return nil, readDirErr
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
