// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import "strings"

// LicenseUnknown is the SPDX-side sentinel returned by Types when a license
// cannot be standardized. Distinct (by case) from Names's "UNKNOWN" literal.
const LicenseUnknown = "Unknown"

// TextDumpMaxLen is the length past which a free-form License field is treated
// as a license-text dump rather than a label. Packages routinely paste an
// entire license (or a 60k-character concatenation of several) into the field,
// and such a value is not a name to be classified: Types will not attempt to
// recognize one, and producers that render licenses for a listing blank it.
//
// Exported so the producers and consumers of a derived license value bind to
// one number instead of re-declaring their own and drifting apart.
const TextDumpMaxLen = 200

// Names reproduces PPM getLicense: display names via the priority ladder
// (License-Expression -> classifiers -> freeform License -> "UNKNOWN").
//
// A License-Expression that is not valid SPDX (see ParseSPDXExpression) is
// returned as written, trimmed, as one name. One that is empty, blank or over
// MaxExpressionLen is treated as missing, and Names uses the next tier.
//
// ⚠️ The result is raw text from package metadata. An invalid License-Expression
// and the classifier and free-form tiers return it as written, and it can hold any characters, such as HTML or
// terminal escape sequences. Escape it before you render it.
func Names(expression string, classifiers []string, license string) []string {
	// Priority 1: License-Expression (PEP 639 SPDX format)
	if expression = strings.TrimSpace(expression); expression != "" && len(expression) <= MaxExpressionLen {
		if lics := ParseSPDXExpression(expression); len(lics) > 0 {
			return lics
		}
		return []string{expression}
	}
	// Priority 2: Classifiers (raw names; no umbrella skip, no dedup)
	lics := GetLicensesFromPyPIClassifiers(classifiers)
	if len(lics) > 0 {
		return lics
	}
	// Priority 3: freeform License field
	if license != "" {
		return []string{license}
	}
	// Priority 4: unknown
	return []string{"UNKNOWN"}
}

// Types reproduces PPM getLicenseTypes: SPDX-id set via
// (License-Expression -> classifiers->SPDX -> freeform License -> "Unknown").
//
// The License-Expression tier returns the terms of ParseSPDXExpression. For an
// expression that is not valid SPDX, it returns the words that are license ids
// on their own, in canonical spelling, plus "Unknown" when any other word is
// present: "GPL-3.0-only OR Commercial" gives ["GPL-3.0-only", "Unknown"], so a
// caller that matches by type still sees the license but cannot take the
// package for purely permissive. "X WITH Y" is kept whole when Y is a known
// exception, and gives "X" plus "Unknown" otherwise. If no license id is found,
// or the expression is blank or over MaxExpressionLen, Types uses the next tier.
// A term with an exception is returned whole, such as
// "GPL-2.0-only WITH Classpath-exception-2.0", never as the bare license alone:
// the bare license is not what the package declared. For the same reason, "X+"
// stays "X+" when SPDX has no "X-or-later" identifier.
//
// The classifier tier matches the full classifier against the PyPI table, so
// "License :: Not Real :: MIT License" gives no type.
//
// The freeform tier is strict; see typesFromLicenseText. It runs only when the
// two structured tiers yield nothing, so it can only move a package out of
// "Unknown", never overrule a license the package declared properly.
func Types(expression string, classifiers []string, license string) []string {
	// Priority 1: License-Expression is already SPDX format
	if lics := ParseSPDXExpression(expression); len(lics) > 0 {
		return lics
	}
	if lics := salvageSPDXTerms(expression); len(lics) > 0 {
		return lics
	}
	// Priority 2: map classifiers to SPDX (umbrella skip + dedup)
	types := StandardizeLicensePyPIClassifiers(classifiers)
	if !isUnknownTypes(types) {
		return types
	}
	// Priority 3: the legacy freeform License field, when it is unambiguous.
	//
	// Only when no classifier declares a license. A License-Expression that
	// is not valid also reaches this point, when it has no license id. A
	// classifier
	// that SPDX has no identifier for still SAYS something -- "License ::
	// Other/Proprietary License" is a positive statement that the package is
	// proprietary -- and it reaches this point looking identical to a package
	// that declared no license, because both collapse to Unknown. Consulting
	// the free-form field there would let a stray "MIT" overrule an explicit
	// declaration to the contrary, which is the one outcome this derivation
	// must never produce.
	if !declaresLicenseClassifier(classifiers) {
		if fromText := typesFromLicenseText(license); len(fromText) > 0 {
			return fromText
		}
	}
	// Priority 4: unknown, as returned by the classifier tier
	return types
}

// isUnknownTypes reports whether a derived type set says nothing but "Unknown".
// A set holding Unknown ALONGSIDE a real id (a package carrying both a mappable
// and an unmappable classifier) is not unknown: the package did declare a
// license through a structured field, and the freeform field must not be
// consulted to second-guess it.
func isUnknownTypes(types []string) bool {
	return len(types) == 1 && types[0] == LicenseUnknown
}

// declaresLicenseClassifier reports whether the package carries a "License ::"
// classifier that says something about its license.
//
// The bare "License :: OSI Approved" umbrella does not count: it names no
// license, and StandardizeLicensePyPIClassifiers already treats it as a missing
// declaration rather than an unknown one. Like that function, it matches the
// whole classifier. So "License :: Not Real :: OSI Approved" counts: it gives
// Unknown, and a free-form License must not replace it.
func declaresLicenseClassifier(classifiers []string) bool {
	for _, classifier := range classifiers {
		if strings.HasPrefix(classifier, "License ::") && normalizeClassifier(classifier) != osiApprovedUmbrella {
			return true
		}
	}
	return false
}

// typesFromLicenseText returns SPDX ids derived from the legacy free-form
// License field, or nil when the text cannot be resolved to KNOWN ids.
//
// Returning nil leaves the caller on "Unknown", which is what the field
// produced before this tier existed, so the tier can only ever move a package
// OUT of Unknown and never onto a wrong id.
//
// ⚠️ The governing rule is that ONE unrecognized token rejects the WHOLE field.
// That is what makes it impossible to derive a license from an UNRECOGNIZED
// token. It is not a guarantee that a recognized token was meant as an SPDX
// identifier: SPDX publishes ~120 single-word identifiers, several of which are
// ordinary words or company names, so a package from Intel whose License field
// reads "Intel" resolves to the Intel Open Source License. Widening what counts
// as recognized widens that exposure; weigh it against the volume the widening
// actually buys. Every token must be a published SPDX identifier or the field
// yields nothing: "3-Clause BSD License" is not an expression of known
// identifiers, and accepting the recognizable-looking part of it would
// attribute BSD-3-Clause to a package on the strength of a word.
//
// The rule also settles the ambiguous spellings without anyone having to
// adjudicate them. Bare `GPL` and `GPLv3` are not SPDX identifiers (the
// identifiers are `GPL-3.0-only`, `GPL-3.0-or-later`, ...), so they are
// rejected rather than resolved to a guessed version; bare `BSD` names a family
// with several incompatible members and is likewise rejected. Aliases in real
// use -- `Apache 2.0`, `MIT License` -- are rejected for the same reason, and
// recognizing them is a separate decision requiring per-entry human review.
//
// The token after a WITH counts. `MIT with restrictions` is a real free-form
// value, and reporting plain `MIT` for it would state the opposite of what the
// package said. So an unrecognized exception rejects the field like any other
// unrecognized token, and a known one stays in the term:
// `Apache-2.0 WITH LLVM-exception` yields that whole term, as the
// License-Expression tier does. LicenseRef terms are not accepted here: a
// reference names no license this module can recognize.
func typesFromLicenseText(text string) []string {
	t := strings.TrimSpace(text)
	if t == "" || len(t) > TextDumpMaxLen {
		return nil
	}

	// Tier 1: the whole field IS a known SPDX id (case-insensitive).
	if id, ok := lookupSPDXID(t); ok {
		return []string{id}
	}

	// Tier 2: the field is a valid SPDX expression whose every identifier is
	// known. The parser canonicalizes and dedupes, so "MIT OR mit" gives MIT.
	ids, ok := parseValidSPDXExpression(t, false)
	if !ok {
		return nil
	}
	return ids
}
