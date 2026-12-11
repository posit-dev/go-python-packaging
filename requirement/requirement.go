// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/packaging
// (https://github.com/pypa/packaging), specifically
// packaging/requirements.py's Requirement.__str__ rendering rule (the
// " ; " vs "; " marker separator, chosen so a bare ";" is never ambiguous
// with a ";" inside a URL), used under the Apache License, Version 2.0
// (dual-licensed Apache-2.0 OR BSD-2-Clause; see NOTICE for full license and
// copyright detail).
// Changed: translated from Python to Go; Parse itself is original glue over
// the already-attributed internal/pep508 parser rather than a further port.

package requirement

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/extras"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/internal/pep508"
	"github.com/posit-dev/go-python-packaging/marker"
	"github.com/posit-dev/go-python-packaging/packagename"
	"github.com/posit-dev/go-python-packaging/version"
)

// ErrInvalidRequirement is the sentinel wrapped by every error Parse
// returns, regardless of which stage of parsing failed: malformed
// requirement syntax, an invalid version specifier, and an invalid marker
// expression are all distinct underlying causes, but all satisfy
// errors.Is(err, ErrInvalidRequirement). The specific cause remains
// distinguishable in the error chain:
//
//   - malformed syntax (bad name/extras/versionspec/url grammar): the chain
//     contains a *pep508.SyntaxError, but NOT a *pep508.MarkerClauseError.
//   - invalid marker expression: the chain contains a
//     *pep508.MarkerClauseError (itself wrapping a *pep508.SyntaxError from
//     the marker grammar specifically).
//   - invalid version specifier: the chain contains neither of the above -
//     the error instead comes from package version.
var ErrInvalidRequirement = errors.New("invalid PEP 508 requirement")

// Requirement is a parsed PEP 508 dependency-specifier requirement:
//
//	name [extras] (versionspec | "@" url) [";" marker]
//
// Parse fills the fields. If you build a Requirement yourself, call Validate
// before you use String: String writes the fields without checking them.
type Requirement struct {
	// Name is the requirement's package name exactly as parsed - not
	// canonicalized. Name canonicalization is a naming concern left to
	// the caller (consistent with package wheelname's Name field).
	Name string
	// Extras are the requirement's bracketed extras, each normalized via
	// extras.Normalize. Nil if there was no "[...]" clause or it was
	// empty ("[]").
	Extras []string
	// Specifiers is the requirement's version specifier, parsed via
	// version.NewSpecifiers. It is the zero value if the requirement is
	// a URL requirement, or has no version specifier at all.
	Specifiers version.Specifiers
	// URL is the requirement's direct-reference URL ("@ url" form). Empty
	// unless that form was used.
	URL string
	// Marker is the requirement's "; marker" clause. It is the zero
	// value (always-true) if there was no such clause.
	Marker marker.Marker
}

// Parse parses s as a PEP 508 dependency-specifier requirement string:
//
//	name [extras] (versionspec | "@" url) [";" marker]
//
// Parsing drives the shared internal/pep508 tokenizer end-to-end in one
// pass (see pep508.ParseRequirement): the marker clause, if present, is
// parsed from the tokenizer's position immediately after the name/extras/
// versionspec-or-url, not by splitting the string on ";" - which would
// mishandle a URL requirement whose URL itself contains a ";".
func Parse(s string) (Requirement, error) {
	t := pep508.NewTokenizer(s)
	raw, err := pep508.ParseRequirement(t)
	if err != nil {
		var markerErr *pep508.MarkerClauseError
		if errors.As(err, &markerErr) {
			return Requirement{}, fmt.Errorf("%w: invalid marker expression: %w", ErrInvalidRequirement, err)
		}
		return Requirement{}, fmt.Errorf("%w: %w", ErrInvalidRequirement, err)
	}

	req := Requirement{
		Name: raw.Name,
		URL:  raw.URL,
	}

	if len(raw.Extras) > 0 {
		req.Extras = make([]string, len(raw.Extras))
		for i, e := range raw.Extras {
			req.Extras[i] = extras.Normalize(e)
		}
	}

	if raw.Specifier != "" {
		specs, err := parseSpecifiers(raw.Specifier)
		if err != nil {
			return Requirement{}, fmt.Errorf("%w: invalid version specifier %s: %w", ErrInvalidRequirement, errtext.Quote(raw.Specifier), err)
		}
		req.Specifiers = specs
	}

	req.Marker = marker.FromExpr(raw.Marker)

	return req, nil
}

// extraForString returns a normalized extra in a form that parses again. An
// extra name cannot end with "-", so a trailing "-" (from an input such as
// "foo_") is written as "_", which normalizes back to the same extra.
func extraForString(e string) string {
	if strings.HasSuffix(e, "-") {
		return e[:len(e)-1] + "_"
	}
	return e
}

// String renders r in canonical PEP 508 requirement syntax.
//
// Parse(r.String()) yields an equivalent Requirement when r comes from Parse,
// or when r.Validate returns nil. String does not check the fields, so for
// other values that is not true: a Name such as "foo; os_name == 'nt'" writes
// a marker, and a Name or URL with a newline writes the newline. Call Validate
// first on a Requirement that is not from Parse.
//
// A specifier with the operator "" or "=" (which version.NewSpecifiers
// accepts for a bare version such as "1.0") is written with "==", the PEP 440
// operator with the same meaning.
func (r Requirement) String() string {
	var b strings.Builder
	b.WriteString(r.Name)

	if len(r.Extras) > 0 {
		b.WriteString("[")
		for i, e := range r.Extras {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(extraForString(e))
		}
		b.WriteString("]")
	}

	switch {
	case r.URL != "":
		// In a requirements file, " #" starts a comment and " -" starts the
		// options, so a URL that starts with "#" or "-" follows "@" directly.
		if strings.HasPrefix(r.URL, "#") || strings.HasPrefix(r.URL, "-") {
			b.WriteString(" @")
		} else {
			b.WriteString(" @ ")
		}
		b.WriteString(r.URL)
	default:
		writeSpecifiers(&b, r.Specifiers)
	}

	if !r.Marker.IsEmpty() {
		// pypa/packaging renders "; " normally but " ; " when a URL is
		// present, because a bare ";" immediately after a URL would be
		// ambiguous - a URL may itself contain ";". Match that exactly.
		if r.URL != "" {
			b.WriteString(" ; ")
		} else {
			b.WriteString("; ")
		}
		b.WriteString(r.Marker.String())
	}

	return b.String()
}

// Validate returns an error that wraps ErrInvalidRequirement when String
// cannot write r so that Parse reads back an equivalent Requirement. Call it
// on a Requirement that you build, before you use its String.
//
// Validate checks that:
//
//   - Name is a valid project name (see packagename.Validate).
//   - Each extra is a valid extra name (see extras.Validate).
//   - URL is valid UTF-8, has no whitespace, no control characters and no
//     format characters such as U+202E, and net/url can parse it.
//   - r does not have both a URL and version specifiers.
//   - The string of Marker is valid UTF-8 and has no control characters,
//     no format characters such as U+202E, and no whitespace other than
//     the ASCII space. A marker literal can hold them, and String would
//     write them as they are.
//   - Specifiers has at most one OR-group. PEP 508 has no "||".
//   - Specifiers has the pre-release policy that the requirement string
//     gives it. A string cannot carry a policy such as
//     version.WithPreRelease(true), so Parse gives the policy that PEP 440
//     derives from the specifiers.
//   - Parse(r.String()) gives the same Name, extras (after normalization),
//     URL, specifiers, and marker.
//
// Validate is stricter than Parse. It rejects these values, which Parse
// accepts and String writes back:
//
//   - a name or extra that ends with "_", such as "foo_". pypa/packaging
//     accepts it, but PEP 508 does not allow it.
//   - a URL that net/url cannot parse, such as "https://h/%zz.whl" or
//     "git+ssh://git@github.com:org/repo.git". pypa/packaging accepts any URL
//     text.
//   - a URL that is not valid UTF-8, or that has a character that is not
//     printable, such as ESC, "\r", U+0085, U+202E or a no-break space.
//   - a marker with a character that is not printable, such as a tab in a
//     literal.
func (r Requirement) Validate() error {
	if err := packagename.Validate(r.Name); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRequirement, err)
	}
	for _, e := range r.Extras {
		if err := extras.Validate(e); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidRequirement, err)
		}
	}
	if r.URL != "" {
		if err := validateURL(r.URL); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidRequirement, err)
		}
		if r.Specifiers.Len() > 0 {
			return fmt.Errorf("%w: a requirement cannot have both a URL and version specifiers", ErrInvalidRequirement)
		}
	}
	if err := validateMarker(r.Marker.String()); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRequirement, err)
	}
	if n := r.Specifiers.NumGroups(); n > 1 {
		return fmt.Errorf("%w: version specifiers %s have %d OR-groups, and PEP 508 cannot write more than one",
			ErrInvalidRequirement, errtext.Quote(r.Specifiers.String()), n)
	}

	s := r.String()
	back, err := Parse(s)
	if err != nil {
		return fmt.Errorf("%w: the requirement string %s does not parse: %w", ErrInvalidRequirement, errtext.Quote(s), err)
	}
	if err := sameAs(r, back); err != nil {
		return fmt.Errorf("%w: the requirement string %s does not parse back to the same requirement: %w",
			ErrInvalidRequirement, errtext.Quote(s), err)
	}
	return nil
}

// validateURL checks the URL of a requirement. A requirement string ends the
// URL at whitespace, so the URL cannot have whitespace. It cannot have control
// characters or format characters such as U+202E, so that String does not
// write them.
func validateURL(u string) error {
	if !utf8.ValidString(u) {
		return fmt.Errorf("URL %s is not valid UTF-8", errtext.Quote(u))
	}
	for _, c := range u {
		// strconv.IsPrint is false for control characters, for format
		// characters such as U+202E, and for all whitespace except the
		// ASCII space.
		if c == ' ' || !strconv.IsPrint(c) {
			return fmt.Errorf("URL %s has whitespace or a character that is not printable", errtext.Quote(u))
		}
	}
	if _, err := url.Parse(u); err != nil {
		return fmt.Errorf("URL %s does not parse: %w", errtext.Quote(u), newURLParseError(err))
	}
	return nil
}

// urlParseError is an error from url.Parse, with a message of limited
// length. The message of a *url.Error has the whole URL, and its cause can
// have a long part of it, as in "invalid port". So the message is only the
// cause, cut by errtext.Cut. Unwrap returns the error from url.Parse.
type urlParseError struct {
	msg string
	err error
}

func newURLParseError(err error) error {
	cause := err
	if ue, ok := errors.AsType[*url.Error](err); ok {
		cause = ue.Err
	}
	return &urlParseError{msg: errtext.Cut(cause.Error()), err: err}
}

func (e *urlParseError) Error() string {
	return e.msg
}

func (e *urlParseError) Unwrap() error {
	return e.err
}

// validateMarker checks m, the string of the marker of a requirement. A
// marker literal can hold any character, such as ESC or U+202E (which
// reverses the text after it on a screen). String writes the marker as it is,
// so the marker must not have them, for the same reason the URL must not.
func validateMarker(m string) error {
	if !utf8.ValidString(m) {
		return fmt.Errorf("marker %s is not valid UTF-8", errtext.Quote(m))
	}
	for _, c := range m {
		// strconv.IsPrint is false for control characters, for format
		// characters such as U+202E, and for all whitespace except the
		// ASCII space. A marker has ASCII spaces between its parts.
		if !strconv.IsPrint(c) {
			return fmt.Errorf("marker %s has a control character or another character that is not printable", errtext.Quote(m))
		}
	}
	return nil
}

// sameAs returns an error when back, from Parse(r.String()), is not
// equivalent to r.
func sameAs(r, back Requirement) error {
	if back.Name != r.Name {
		return fmt.Errorf("name %s is read as %s", errtext.Quote(r.Name), errtext.Quote(back.Name))
	}
	if len(back.Extras) != len(r.Extras) {
		return fmt.Errorf("%d extras are read as %d", len(r.Extras), len(back.Extras))
	}
	for i, e := range r.Extras {
		if back.Extras[i] != extras.Normalize(e) {
			return fmt.Errorf("extra %s is read as %s", errtext.Quote(e), errtext.Quote(back.Extras[i]))
		}
	}
	if back.URL != r.URL {
		return fmt.Errorf("URL %s is read as %s", errtext.Quote(r.URL), errtext.Quote(back.URL))
	}
	if err := sameSpecifiers(r.Specifiers, back.Specifiers); err != nil {
		return err
	}
	if m, bm := r.Marker.String(), back.Marker.String(); bm != m {
		return fmt.Errorf("marker %s is read as %s", errtext.Quote(m), errtext.Quote(bm))
	}
	return nil
}

// sameSpecifiers returns an error when back, the specifiers that Parse read
// from the string that String wrote for ss, are not the same as ss: the same
// specifiers in the same order, and the same pre-release policy for the set
// and for each specifier that has one.
func sameSpecifiers(ss, back version.Specifiers) error {
	list, backList := ss.List(), back.List()
	if len(backList) != len(list) {
		return fmt.Errorf("%d version specifiers are read as %d", len(list), len(backList))
	}
	for i, s := range list {
		want := operatorForString(s.Operator()) + s.Version()
		if got := backList[i].String(); got != want {
			return fmt.Errorf("version specifier %s is read as %s", errtext.Quote(want), errtext.Quote(got))
		}
		// PreReleasesAuto here means the policy is not set and cannot be
		// derived, as for "1.0.*" with the operator "". Written as "==1.0.*",
		// it derives Exclude, which also does not offer pre-releases.
		if p, bp := s.PreReleases(), backList[i].PreReleases(); p != version.PreReleasesAuto && bp != p {
			return fmt.Errorf("version specifier %s has the pre-release policy %v, and a requirement string cannot carry it (it is read as %v)",
				errtext.Quote(want), p, bp)
		}
	}
	if p, bp := ss.PreReleases(), back.PreReleases(); bp != p {
		return fmt.Errorf("version specifiers %s have the pre-release policy %v, and a requirement string cannot carry it (it is read as %v)",
			errtext.Quote(ss.String()), p, bp)
	}
	return nil
}

// writeSpecifiers writes ss as String writes it.
//
// A set with more than one OR-group cannot be written in PEP 508. It is
// written with "||", as ss.String writes it, and Validate rejects it.
func writeSpecifiers(b *strings.Builder, ss version.Specifiers) {
	if ss.NumGroups() > 1 {
		b.WriteString(ss.String())
		return
	}
	for i, s := range ss.List() {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(operatorForString(s.Operator()))
		b.WriteString(s.Version())
	}
}

// operatorForString returns op as String writes it: "==" for the operators ""
// and "=", which PEP 508 does not have and which mean "==" in package version.
func operatorForString(op string) string {
	if op == "" || op == "=" {
		return "=="
	}
	return op
}

// parseSpecifiers parses spec, the clauses of a version specifier that the
// tokenizer joined with ",", as one AND-group.
//
// version.NewSpecifiers reads "||" as an OR of groups. That is an extension of
// package version, not PEP 508: packaging rejects "foo>1.0||*", and reads
// "foo===a||b" as one "===" specifier with the operand "a||b". With
// NewSpecifiers alone, Parse accepted the first, rejected the second, and
// String() could write an OR that did not parse back. So when spec has "||",
// parseSpecifiers parses each clause with version.NewSpecifier. Without "||",
// NewSpecifiers makes one group from the same clauses, with fewer
// allocations.
//
// Both paths stop at version.MaxSpecifiers specifiers. A requirement with more
// is an error that wraps version.ErrTooManySpecifiers.
func parseSpecifiers(spec string) (version.Specifiers, error) {
	if !strings.Contains(spec, "||") {
		return version.NewSpecifiers(spec)
	}
	n := strings.Count(spec, ",") + 1
	if n > version.MaxSpecifiers {
		return version.Specifiers{}, fmt.Errorf("improper constraint: %w: more than %d", version.ErrTooManySpecifiers, version.MaxSpecifiers)
	}
	specs := make([]version.Specifier, 0, n)
	for rest, more := spec, true; more; {
		var clause string
		clause, rest, more = strings.Cut(rest, ",")
		s, err := version.NewSpecifier(clause)
		if err != nil {
			return version.Specifiers{}, err
		}
		specs = append(specs, s)
	}
	return version.NewSpecifiersFrom(specs), nil
}
