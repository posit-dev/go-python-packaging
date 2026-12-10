// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/packaging
// (https://github.com/pypa/packaging), specifically packaging/utils.py's
// parse_wheel_filename, used under the Apache License, Version 2.0
// (dual-licensed Apache-2.0 OR BSD-2-Clause; see NOTICE for full license and
// copyright detail).
// Changed: translated from Python's regex-based filename split into Go's
// strings.Split/CutSuffix; parse_wheel_filename raises InvalidWheelFilename,
// this returns (WheelFilename, error) instead.

package wheelname

import (
	"errors"
	"fmt"
	"strings"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/tags"
	"github.com/posit-dev/go-python-packaging/version"
)

var ErrInvalidWheelFilename = errors.New("invalid wheel filename")

type WheelFilename struct {
	// Name is the project name from the filename, in lower case. It is not
	// PEP 503 normalized: "Foo.Bar" gives "foo.bar", not "foo-bar", and
	// "foo_bar" stays "foo_bar". Use packagename to normalize it before you
	// compare it with another name.
	Name    string
	Version version.Version
	Build   string
	Tags    []tags.Tag
}

// WheelTags is Parse's result without the version: the fields a PEP 425
// compatibility decision actually needs. It is a distinct type rather than a
// WheelFilename with an empty Version, so a caller cannot read a zero version
// and mistake it for a real one.
type WheelTags struct {
	// Name is as WheelFilename.Name: lower case, not PEP 503 normalized.
	Name  string
	Build string
	Tags  []tags.Tag
}

// Parse parses a wheel filename, as packaging's parse_wheel_filename does. It
// returns an error that wraps ErrInvalidWheelFilename if the project name is
// not valid (see validProjectName): it is empty, has a character other than
// an ASCII letter or digit, "_" or ".", does not start and end with an ASCII
// letter or digit, or has "__".
func Parse(filename string) (WheelFilename, error) {
	w, verStr, err := parseExceptVersion(filename)
	if err != nil {
		return WheelFilename{}, err
	}
	// Parsed as-is. PEP 427 escaping is NOT losslessly invertible -- both
	// 2.5.0+post1_cpu and 2.5.0_post1+cpu parse from the escaped
	// 2.5.0_post1_cpu, and only the second is right -- so un-escaping here would
	// return a plausible wrong version with no error. Callers that want the tags
	// of such a wheel should use ParseTags.
	ver, err := version.Parse(verStr)
	if err != nil {
		return WheelFilename{}, fmt.Errorf("wheel %s: version: %w", errtext.Quote(filename), err)
	}
	return WheelFilename{Name: w.Name, Version: ver, Build: w.Build, Tags: w.Tags}, nil
}

// ParseTags is Parse without the version requirement, for callers that want a
// wheel's compatibility tags. The version segment is not parsed and not
// returned; every other field is validated exactly as Parse validates it.
//
// This exists because the version contributes nothing to a PEP 425 tag, yet a
// version that fails PEP 440 made Parse discard tags it had already read
// successfully. PEP 427 escapes a local version's "+" to "_", so a legal
// 1.0+cpu reaches disk as 1.0_cpu and does not parse.
func ParseTags(filename string) (WheelTags, error) {
	w, _, err := parseExceptVersion(filename)
	return w, err
}

// validProjectName reports whether name, the first field of a wheel filename,
// is a valid escaped project name. PEP 427 escapes a run of characters other
// than letters, digits and "." to one "_", so the field of a valid PEP 508
// name has only ASCII letters and digits, "_" and ".", and starts and ends
// with a letter or digit. "__" is not allowed, as in packaging.
//
// This is stricter than packaging's parse_wheel_filename, which allows any
// Python word character ("\w", which includes non-ASCII letters) and ".",
// so it accepts names such as "..", "_foo", "foo_" and "café". None of these
// is a valid PEP 508 project name. requirement.Parse still accepts a name
// that ends in "_", such as "foo_", as pypa/packaging does, so a requirement
// can name a wheel that this function rejects.
func validProjectName(name string) bool {
	if name == "" || strings.Contains(name, "__") {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		alnum := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
		if alnum {
			continue
		}
		if i == 0 || i == len(name)-1 || (c != '_' && c != '.') {
			return false
		}
	}
	return true
}

// parseExceptVersion splits and validates everything but the version, returning
// the unparsed version string alongside. Both entry points go through it so they
// cannot disagree about what a wheel filename is.
func parseExceptVersion(filename string) (WheelTags, string, error) {
	base, ok := strings.CutSuffix(filename, ".whl")
	if !ok {
		return WheelTags{}, "", fmt.Errorf("%w: missing .whl suffix", ErrInvalidWheelFilename)
	}
	parts := strings.Split(base, "-")
	if len(parts) != 5 && len(parts) != 6 {
		return WheelTags{}, "", fmt.Errorf("%w: expected 5 or 6 dash fields, got %d", ErrInvalidWheelFilename, len(parts))
	}
	if parts[0] == "" {
		return WheelTags{}, "", fmt.Errorf("%w: empty name", ErrInvalidWheelFilename)
	}
	if !validProjectName(parts[0]) {
		return WheelTags{}, "", fmt.Errorf("%w: invalid project name %s", ErrInvalidWheelFilename, errtext.Quote(parts[0]))
	}
	name := strings.ToLower(parts[0])
	verStr := parts[1]
	var build string
	tagStart := 2
	if len(parts) == 6 {
		build = parts[2]
		if build == "" || build[0] < '0' || build[0] > '9' {
			return WheelTags{}, "", fmt.Errorf("%w: build tag %s must start with a digit", ErrInvalidWheelFilename, errtext.Quote(build))
		}
		tagStart = 3
	}
	tagComponent := strings.Join(parts[tagStart:tagStart+3], "-")
	tg, err := tags.ParseTag(tagComponent)
	if err != nil {
		return WheelTags{}, "", fmt.Errorf("wheel %s: tag: %w", errtext.Quote(filename), err)
	}
	return WheelTags{Name: name, Build: build, Tags: tg}, verStr, nil
}

// CompareBuildTags orders PEP 427 build tags; absent ("") sorts first; present
// tags compare by (leading-int, remaining-string). Non-digit-led input is
// treated as numeric part 0 (total, never panics). The leading number may be
// of any size.
func CompareBuildTags(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	an, ar := splitBuild(a)
	bn, br := splitBuild(b)
	if c := compareDigits(an, bn); c != 0 {
		return c
	}
	switch {
	case ar < br:
		return -1
	case ar > br:
		return 1
	default:
		return 0
	}
}

// splitBuild returns the leading digits of s, without leading zeros, and the
// rest of s. No digits, or only zeros, gives "" for the number 0.
func splitBuild(s string) (digits, rest string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return strings.TrimLeft(s[:i], "0"), s[i:]
}

// compareDigits compares two numbers written as digits with no leading zeros.
// It does not convert them to int, so a number of any size compares correctly.
func compareDigits(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}
