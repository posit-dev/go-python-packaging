// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/twine
// (https://github.com/pypa/twine), Copyright (c) 2013 Donald Stufft and
// individual contributors and Copyright (c) 2015 Ian Cordasco, specifically
// its DIST_EXTENSIONS mapping and distribution-type/Python-version guessing
// logic (DistExtensions and NewDistributionMetadataWithLimits below), used
// under the Apache License, Version 2.0. See NOTICE for full license and
// copyright detail.
// Changed: translated from Python to Go; returns a Go error instead of
// raising. getFullExtension is a local helper with no twine counterpart,
// needed because Go has no os.path.splitext equivalent for multi-dot
// extensions like ".tar.gz".

package distributions

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/packagename"
	"github.com/posit-dev/go-python-packaging/version"
	"github.com/posit-dev/go-python-packaging/wheelname"
)

var DistExtensions = map[string]string{
	".whl":     "bdist_wheel",
	".tar.bz2": "sdist",
	".tar.gz":  "sdist",
	".zip":     "sdist",

	// TODO maybe eventually add support for other distribution extensions
	// ".exe":     "bdist_wininst",
	// ".egg":     "bdist_egg",
}

func getFullExtension(filename string) string {
	parts := strings.Split(filename, ".")
	if len(parts) < 2 {
		return ""
	}

	// Check for tar.gz, tar.bz2, etc.
	if parts[len(parts)-1] == "gz" || parts[len(parts)-1] == "bz2" {
		if len(parts) < 3 {
			return "." + parts[len(parts)-1]
		}
		return "." + parts[len(parts)-2] + "." + parts[len(parts)-1]
	}

	return "." + parts[len(parts)-1]
}

// NewDistributionMetadataWithLimits reads the metadata of the wheel or sdist
// at filename, within limits. The extension of filename decides the type of
// distribution (see DistExtensions). It returns the metadata, the Python
// version ("source" for an sdist) and the type of distribution.
func NewDistributionMetadataWithLimits(filename string, limits Limits) (Distribution, string, string, error) {
	var metadata Distribution
	var fileType string

	for ext, dt := range DistExtensions {
		if getFullExtension(filename) == ext {
			fileType = dt
			break
		}
	}

	if fileType == "" {
		return nil, "", "", errors.New("unknown distribution format: " + errtext.QuotePath(filepath.Base(filename)))
	}

	var err error
	switch fileType {
	case "bdist_wheel":
		metadata, err = NewWheelWithLimits(filename, limits)
	case "sdist":
		metadata, err = NewSDistWithLimits(filename, limits)
	default:
		return nil, "", "", errors.New("invalid distribution type: " + fileType)
		// TODO maybe eventually add support for other distribution extensions
		// "bdist_wininst": WinInst,
		// "bdist_egg":     BDist,
	}
	if err != nil {
		return nil, "", "", fmt.Errorf("invalid distribution file: %s: %w", errtext.QuotePath(filepath.Base(filename)), err)
	}

	// If this encounters a metadata version it doesn't support, it may give us
	// back empty metadata. At the very least, we should have a name and version,
	// which could also be empty if, for example, a MANIFEST.in doesn't include
	// setup.cfg.
	if metadata.GetName() == "" || metadata.GetVersion() == "" {
		return nil, "", "", errors.New("metadata is missing required fields")
	}
	if !limits.SkipMetadataChecks {
		if err := checkFileName(filepath.Base(filename), fileType, metadata.GetName(), metadata.GetVersion()); err != nil {
			return nil, "", "", fmt.Errorf("invalid distribution file: %s: %w", errtext.QuotePath(filepath.Base(filename)), err)
		}
	}

	var pythonVersion string
	switch fileType {
	// TODO maybe eventually add support for other distribution extensions
	// case "bdist_egg":
	case "bdist_wheel", "bdist_wininst":
		pythonVersion = metadata.GetPythonVersion()
	default:
		pythonVersion = "source" // Updated in twine 6.1.0
	}

	return metadata, pythonVersion, fileType, nil
}

// checkFileName returns an error that wraps ErrInvalidMetadata when the
// project name and version in the file name base do not match name and
// version from the metadata. Names match after PEP 503 normalization, and
// versions match when they are equal as PEP 440 versions, so "Foo_Bar" and
// "foo-bar", or "1.0" and "1.0.0", match. Warehouse rejects a mismatch.
func checkFileName(base, fileType, name, ver string) error {
	want, err := version.Parse(ver)
	if err != nil {
		return fmt.Errorf("%w: Version %s is not a valid version: %w", ErrInvalidMetadata, errtext.Quote(ver), err)
	}
	normName := packagename.Normalize(name)

	switch fileType {
	case "bdist_wheel":
		w, err := wheelname.ParseTags(base)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidMetadata, err)
		}
		if packagename.Normalize(w.Name) == normName && wheelVersionIs(base, want) {
			return nil
		}
	default:
		// An sdist is {name}-{version}{extension}. A name and an old
		// version can both hold "-"; only one "-" can end the name.
		stem := strings.TrimSuffix(base, getFullExtension(base))
		if i := nameEnd(stem, normName); i >= 0 && sameVersion(stem[i+1:], want) {
			return nil
		}
	}
	return fmt.Errorf("%w: the file name does not match the metadata Name %s and Version %s",
		ErrInvalidMetadata, errtext.Quote(name), errtext.Quote(ver))
}

// sameVersion reports whether s is a valid PEP 440 version equal to want.
func sameVersion(s string, want version.Version) bool {
	v, err := version.Parse(s)
	return err == nil && v.Equal(want)
}

// wheelVersionIs reports whether the version in base, a wheel file name that
// wheelname.ParseTags accepts, is want. A wheel escapes the "+" of a local
// version as "_", so "1.0_cpu" is also read as "1.0+cpu". "_" is also a
// separator ("1.0_post1_cpu"), so each "_" is tried as the escaped "+".
func wheelVersionIs(base string, want version.Version) bool {
	v := strings.Split(base, "-")[1]
	if sameVersion(v, want) {
		return true
	}
	for i := range len(v) {
		if v[i] == '_' && sameVersion(v[:i]+"+"+v[i+1:], want) {
			return true
		}
	}
	return false
}
