// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed data/spdx_licenses.json
var spdxLicenseIDsJSON []byte

// spdxLicenseIDList is the shape of data/spdx_licenses.json. Only the fields
// read here are declared; the file also carries provenance keys for humans
// (see data/gen_spdx_licenses.py).
type spdxLicenseIDList struct {
	// LicenseListVersion is the SPDX License List release the ids come from,
	// e.g. "3.28.0".
	LicenseListVersion string `json:"licenseListVersion"`
	// LicenseIDs are the non-deprecated SPDX license identifiers, sorted.
	LicenseIDs []string `json:"licenseIds"`
	// LicenseExceptionIDs are the non-deprecated SPDX exception identifiers
	// (the right-hand side of a WITH), sorted.
	LicenseExceptionIDs []string `json:"licenseExceptionIds"`
	// DeprecatedLicenseIDs are the deprecated SPDX license identifiers, such
	// as "GPL-3.0", sorted.
	DeprecatedLicenseIDs []string `json:"deprecatedLicenseIds"`
	// DeprecatedLicenseExceptionIDs are the deprecated SPDX exception
	// identifiers, sorted.
	DeprecatedLicenseExceptionIDs []string `json:"deprecatedLicenseExceptionIds"`
}

// spdxIDByFold maps a lowercased identifier to its canonical SPDX spelling.
// Folding is what lets `mit` resolve to `MIT`; the generator refuses to emit a
// pair of ids that differ only in case, so the fold is unambiguous. Only ASCII
// letters fold. See lookupFold.
var spdxIDByFold map[string]string

// spdxExceptionByFold is the same table for exception identifiers. An
// exception is never a license type by itself; it is returned only as part of
// an "X WITH exception" term.
var spdxExceptionByFold map[string]string

// spdxDeprecatedIDByFold and spdxDeprecatedExceptionByFold hold the deprecated
// identifiers. Only License-Expression reads them, as pypa/packaging does. The
// free-form License field does not: SPDX deprecated "GPL-3.0" because it does
// not say whether "or later" applies, and a guess there states a license the
// package did not grant.
var (
	spdxDeprecatedIDByFold        map[string]string
	spdxDeprecatedExceptionByFold map[string]string
)

func init() {
	buildSPDXIDDB()
}

func buildSPDXIDDB() {
	var list spdxLicenseIDList
	if err := json.Unmarshal(spdxLicenseIDsJSON, &list); err != nil {
		panic(fmt.Sprintf("license: embedded spdx_licenses.json is malformed: %v", err))
	}
	if len(list.LicenseIDs) == 0 || len(list.LicenseExceptionIDs) == 0 {
		panic("license: embedded spdx_licenses.json carries no identifiers")
	}

	if len(list.DeprecatedLicenseIDs) == 0 {
		panic("license: embedded spdx_licenses.json carries no deprecated identifiers")
	}

	spdxIDByFold = foldIDs(list.LicenseIDs)
	spdxExceptionByFold = foldIDs(list.LicenseExceptionIDs)
	spdxDeprecatedIDByFold = foldIDs(list.DeprecatedLicenseIDs)
	spdxDeprecatedExceptionByFold = foldIDs(list.DeprecatedLicenseExceptionIDs)
}

// foldIDs maps each lowercased identifier in ids to its canonical spelling.
func foldIDs(ids []string) map[string]string {
	m := make(map[string]string, len(ids))
	for _, id := range ids {
		// The Unknown sentinel must never be reachable through these tables, or
		// a free-form field spelling it would be laundered into a "detected" type
		// indistinguishable from a real derivation. The generator drops such an
		// id too; both guards are cheap and neither is allowed to be the only one.
		if asciiEqualFold(id, LicenseUnknown) {
			continue
		}
		m[strings.ToLower(id)] = id
	}
	return m
}

// asciiEqualFold is strings.EqualFold for an ASCII t. The length check stops a
// non-ASCII letter, such as the Kelvin sign, from matching an ASCII one.
func asciiEqualFold(s, t string) bool {
	return len(s) == len(t) && strings.EqualFold(s, t)
}

// lookupFold returns m[lower(s)]. The length check stops a non-ASCII letter,
// such as "İ" in "MİT", from matching (SPDX ids are ASCII).
func lookupFold(m map[string]string, s string) (string, bool) {
	id, ok := m[strings.ToLower(s)]
	return id, ok && len(id) == len(s)
}

// lookupSPDXID resolves s to its canonical SPDX license identifier, matching
// case-insensitively. ok is false when s is not a known, non-deprecated SPDX
// identifier.
//
// Only spellings SPDX publishes resolve. Aliases in common use -- "Apache 2.0",
// "MIT License", "BSD" -- deliberately do not: a table of aliases is a table of
// judgment calls about which text means which license, and getting one wrong
// attributes a license a package never granted. Callers must treat a false ok
// as "no answer", never as an invitation to guess.
func lookupSPDXID(s string) (string, bool) {
	return lookupFold(spdxIDByFold, s)
}

// lookupSPDXException resolves s to its canonical SPDX license exception
// identifier, matching case-insensitively. ok is false when s is not a known,
// non-deprecated SPDX exception identifier.
func lookupSPDXException(s string) (string, bool) {
	return lookupFold(spdxExceptionByFold, s)
}

// lookupDeprecatedSPDXID resolves s to its canonical deprecated SPDX license
// identifier, such as "GPL-3.0", matching case-insensitively.
func lookupDeprecatedSPDXID(s string) (string, bool) {
	return lookupFold(spdxDeprecatedIDByFold, s)
}

// lookupDeprecatedSPDXException resolves s to its canonical deprecated SPDX
// exception identifier, matching case-insensitively.
func lookupDeprecatedSPDXException(s string) (string, bool) {
	return lookupFold(spdxDeprecatedExceptionByFold, s)
}
