// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/packaging
// (https://github.com/pypa/packaging), specifically
// src/packaging/specifiers.py's _version_split, _version_join,
// _is_not_suffix, _numeric_prefix_len, _left_pad, and the bodies of
// Specifier._compare_equal, _compare_compatible, _compare_less_than and
// _compare_greater_than, used under the Apache License, Version 2.0
// (dual-licensed Apache-2.0 OR BSD-2-Clause; see NOTICE for full license and
// copyright detail). Each ported function below carries its own upstream
// citation and, where behavior diverges, the reason.
// Changed: translated from Python to Go; error returns replace Python's
// exceptions/None-returns, and versionSplit/leftPad operate on string slices
// instead of upstream's list-comprehension-built lists.

package version

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/internal/pyspace"
)

var (
	specifierOperators = map[string]operatorFunc{
		"":    specifierEqual, // not defined in PEP 440
		"=":   specifierEqual, // not defined in PEP 440
		"==":  specifierEqual,
		"!=":  specifierNotEqual,
		">":   specifierGreaterThan,
		"<":   specifierLessThan,
		">=":  specifierGreaterThanEqual,
		"<=":  specifierLessThanEqual,
		"~=":  specifierCompatible,
		"===": specifierArbitrary,
	}

	specifierRegexp        *regexp.Regexp
	validConstraintRegexp  *regexp.Regexp
	singleConstraintRegexp *regexp.Regexp
	prefixRegexp           *regexp.Regexp
)

// orderedOperatorPatterns returns the regexp-quoted comparison operators in a
// deterministic order suitable for a regexp alternation.
//
// Go's regexp is leftmost-FIRST, not leftmost-longest, so an alternative that
// is a prefix of a later one wins the match: listing "=" before "==" makes
// "==1.0" parse with operator "=" and version "=1.0". Order longest-first, and
// keep the empty operator (which matches anything) last. Ranging over the
// specifierOperators map directly would randomize this per process.
func orderedOperatorPatterns() []string {
	// Longest-first; "" last because it matches anything.
	ordered := []string{"===", "==", "!=", "<=", ">=", "~=", "<", ">", "="}
	out := make([]string, 0, len(ordered)+1)
	for _, op := range ordered {
		if _, ok := specifierOperators[op]; !ok {
			panic("orderedOperatorPatterns: unknown operator " + op)
		}
		out = append(out, regexp.QuoteMeta(op))
	}
	if _, ok := specifierOperators[""]; ok {
		out = append(out, regexp.QuoteMeta(""))
	}
	if len(out) != len(specifierOperators) {
		panic("orderedOperatorPatterns: operator list is out of sync with specifierOperators")
	}
	return out
}

func init() {
	ops := orderedOperatorPatterns()

	// Arbitrary equality ("===") compares an opaque token, which need not be a
	// valid PEP 440 version. Give it its own branch with a non-whitespace-run
	// operand; every other operator keeps the version-shaped operand. The
	// arbitrary branch is FIRST because Go's regexp is leftmost-first and
	// "===" must not be decomposed into "==" + "=".
	const arbitraryOperand = `[^` + pyspace.Chars + `,;)]+`

	// ⚠️ The whitespace class must be Python's "\s" (pyspace.Class), not Go's
	// \s. Go's \s is [\t\n\f\r ]; packaging's pattern runs on a str, where \s
	// also matches the vertical tab, U+001C to U+001F, and Unicode whitespace
	// such as U+00A0. With a bare \s, the operator/operand separator would not
	// match "\v", so `<=  \r \f \v v1.0` was rejected while pypa/packaging
	// accepts it, and the same for `>=\u00a01.0`. versionRegex uses the same
	// class.
	const wsp = pyspace.Class

	specifierRegexp = regexp.MustCompile(
		fmt.Sprintf(
			`(?i)(?:(?P<arbitraryop>===)%[1]s*(?P<arbitrary>%[2]s)|(?P<operator>(%[3]s))%[1]s*(?P<version>%[4]s(\.\*)?))`,
			wsp,
			arbitraryOperand,
			strings.Join(ops, "|"),
			regex,
		),
	)

	// One constraint, either arbitrary equality or an operator plus a version.
	//
	// ⚠️ The operator alternation admits the EMPTY operator, so a bare version
	// ("2.0") is a valid constraint. That is deliberate and separately tracked
	// (rstudio/package-manager#18634), and it is load-bearing: PPM's
	// GET /repos/:repo/packages/:key/doc?version=<raw> passes a bare version
	// through NewRSpecifiers. Do not remove it while tightening the comma.
	constraint := fmt.Sprintf(
		`(?:===%[1]s*%[2]s|(%[3]s)%[1]s*(%[4]s(\.\*)?))`,
		wsp,
		arbitraryOperand,
		strings.Join(ops, "|"),
		regex,
	)

	// A COMMA IS REQUIRED BETWEEN CONSTRAINTS.
	//
	// This previously ended each repetition with `\s*\,?`, making the separator
	// optional, so two constraints written adjacently validated and then
	// re-rendered WITH a comma the input never contained. Combined with the
	// empty operator above, that turned "==0.1dev10.3" into the constraint
	// "==0.1dev10" plus a bare-version constraint "3", rendering
	// "==0.1dev10,3" -- a fabricated constraint boundary, the same defect class
	// as #22 by a different route.
	//
	// A trailing comma is still tolerated, deliberately: that is a separate
	// leniency from the missing separator, nothing observed depends on
	// tightening it, and narrowing one thing at a time keeps the blast radius
	// measurable.
	//
	// Go's regexp permits a capture-group name to repeat, so embedding the
	// version pattern twice needs no name stripping. Verified rather than
	// assumed -- it is the opposite of Python's rule.
	// ⚠️ The (?i) flag is REQUIRED here and was missing.
	//
	// specifierRegexp has it, this gate did not, so the two disagreed about
	// case: `==1.0a1` passed the gate and parsed, while `==1.0A1` was rejected
	// by the gate before specifierRegexp ever saw it. PEP 440 versions are
	// case-insensitive, and pypa/packaging accepts every upper-case spelling
	// (`==1.0DEV`, `==1.0ALPHA1`, `>=7.9A1`, `~=1.0.POST1`, ...). This was the
	// single largest source of conformance failures in
	// tests/test_specifiers.py's normalization table.
	validConstraintRegexp = regexp.MustCompile(
		fmt.Sprintf(`(?i)^%[1]s*(?:%[2]s%[1]s*(?:,%[1]s*%[2]s%[1]s*)*,?)?%[1]s*$`, wsp, constraint),
	)

	// EXACTLY ONE constraint, with no comma anywhere: the grammar for the
	// SINGULAR NewSpecifier.
	//
	// ⚠️ This exists because NewSpecifier must NOT borrow the set grammar above.
	// The set grammar tolerates a trailing comma on purpose, and that leniency
	// leaked straight into the singular constructor: `NewSpecifier(">=1,")` was
	// accepted and silently yielded the single specifier `>=1`, contradicting
	// NewSpecifier's own documented contract. Upstream draws the line sharply --
	// measured against packaging 26.2, `Specifier(">=1,")`, `Specifier(",>=1")`
	// and `Specifier(",")` all raise InvalidSpecifier while the corresponding
	// SpecifierSet calls all succeed.
	//
	// One rule, one copy. A singular constructor validating with the plural
	// grammar is a coupling that breaks silently whenever the plural grammar
	// moves, which is exactly how this was introduced.
	// ⚠️ Uses the same (?i) flag and the same whitespace class (wsp) as
	// validConstraintRegexp above. The two grammars are deliberately independent
	// about COMMAS and must stay identical about everything else -- if the
	// singular one were case-sensitive, `NewSpecifier("==1.0DEV")` would be
	// rejected while `NewSpecifiers("==1.0DEV")` parsed, which is a fresh version
	// of the very inconsistency splitting them was meant to remove.
	singleConstraintRegexp = regexp.MustCompile(
		fmt.Sprintf(`(?i)^%[1]s*%[2]s%[1]s*$`, wsp, constraint),
	)

	prefixRegexp = regexp.MustCompile(`^([0-9]+)((?:a|b|c|rc)[0-9]+)$`)
}

type operatorFunc func(v Version, spec operand) bool

// operand is what an operatorFunc compares a version against: a specifier's
// operand text and, when the specifier was built by newSpecifier, facts about
// the operand that newSpecifier computed once.
type operand struct {
	text string
	// norm is the specifier's norm field: for a wildcard operand, the operand
	// without its ".*", parsed and written again with String. It is "" when it
	// is not known, and then specifierEqual parses text.
	norm string
	// key is the specifier's key field. It is the zero operandKey when it is not
	// known, and then each operator function parses text.
	key operandKey
	// cache is the specifier's cache field, or nil.
	cache *atomic.Pointer[Version]
}

// parse returns Parse(text). text is o.text, or o.text without its ".*" for a
// wildcard operand. For one specifier, the operator functions always pass the
// same text.
//
// The operator functions use the packed key when they can, and come here only
// when the operand or the version they compare cannot be packed: an epoch, a
// local label, more than six release segments, or a large number. Then parse
// keeps the parsed operand in the cache of the specifier, so the operand is
// parsed once.
//
// ⚠️ The cache is filled on first use, not by newSpecifier. A Version holds
// the release twice, plus the comparison key, so a Version in each Specifier
// made each one 7 to 9 times larger in v0.14.0. Most sets never need it, and
// keep only the empty 8-byte cell. Copies of a Specifier share the cell. Two
// goroutines can both parse on first use: each stores an equal Version.
func (o operand) parse(text string) (Version, bool) {
	if o.cache == nil {
		return parseOperand(text)
	}
	if v := o.cache.Load(); v != nil {
		return *v, true
	}
	v, ok := parseOperand(text)
	if ok {
		o.cache.Store(&v)
	}
	return v, ok
}

// packedWith returns the packed key of the public version of v and the packed
// key of the operand, when both have one. Then the operator functions compare
// the two keys, with no parse. local reports whether v has a local segment,
// which pv does not hold.
//
// The operand of a packed key has no local segment. So when pv and ov are
// equal and v has a local segment, v is greater than the operand: PEP 440
// sorts a version with a local segment after the same version without one.
// fullCompare applies this rule.
func (o operand) packedWith(v Version) (pv, ov packedKey, local, ok bool) {
	if v.publicPackable && o.key.has(operandPackable) {
		return v.packed, o.key.packed, v.local != "", true
	}
	return packedKey{}, packedKey{}, false, false
}

// fullCompare compares a whole version, with the packed key pv of its public
// version, to the packed key ov of a version with no local segment. See
// packedWith.
func fullCompare(pv, ov packedKey, local bool) int {
	c := pv.compare(ov)
	if c == 0 && local {
		return 1
	}
	return c
}

// operandKey holds the facts about an operand that Check and the pre-release
// policy use. newSpecifier computes it once, from the parse that validates the
// operand. It is much smaller than the Version that it replaces.
type operandKey struct {
	// packed is the packed comparison key of the operand, without the ".*" of
	// a wildcard. It is valid only when flags has operandPackable.
	packed packedKey
	flags  operandFlags
	// compatLen is, for "~=", the length of the prefix that the operand must
	// match: norm[:compatLen] is that prefix in canonical form, as
	// specifierEqual writes a wildcard operand. It is 0 when it is unknown,
	// and specifierCompatible works out the prefix on each call.
	//
	// It uses the padding after flags, so it does not make an operandKey or a
	// Specifier larger.
	compatLen uint32
}

// operandFlags are the facts in an operandKey.
type operandFlags uint8

const (
	// operandParsed is set when the operand parsed as a version. The other
	// flags are valid only when it is set.
	operandParsed operandFlags = 1 << iota
	// operandPackable is set when the operand has a packed key.
	operandPackable
	// operandPre is set when the operand is a pre-release.
	operandPre
	// operandPost is set when the operand is a post-release.
	operandPost
)

func (k operandKey) has(f operandFlags) bool { return k.flags&f != 0 }

// newOperandKey returns the operandKey of the parsed operand v.
func newOperandKey(v Version) operandKey {
	k := operandKey{flags: operandParsed}
	if v.packable {
		k.packed = v.packed
		k.flags |= operandPackable
	}
	if v.IsPreRelease() {
		k.flags |= operandPre
	}
	if v.IsPostRelease() {
		k.flags |= operandPost
	}
	return k
}

type Specifiers struct {
	specifiers [][]Specifier
	conf       conf
	// deduped is true when no group has two members with the same canonical
	// form. And sets it on its result, so that a later And with this set on
	// the left does not check its members against each other again. The
	// parsers do not set it: a parsed group can hold the same specifier twice.
	deduped bool
}

// Specifier is a single PEP 440 version specifier: one comparison operator
// and one operand, such as `>=1.2.3` or `===lolwat`. It is the unit
// pypa/packaging calls `Specifier`; the comma-separated set is Specifiers.
//
// The zero value is not a usable specifier. Build one with NewSpecifier, or
// read them off a Specifiers with Specifiers.List.
type Specifier struct {
	// op is the comparison operator exactly as PEP 440 spells it ("==",
	// "!=", "<", "<=", ">", ">=", "~=", "==="), or "" for the operator-less
	// bare-version form this package deliberately admits (see the
	// validConstraintRegexp comment in init).
	op string
	// operand is the right-hand side with surrounding whitespace removed and
	// the sanitizer applied. It is NOT normalized as a version: like upstream's
	// Specifier.version it is the operand as written, so `>=  v1.0  ` keeps its
	// "v" prefix.
	//
	// ⚠️ Upstream also preserves an upper-case spelling (`==1.0A1` keeps
	// `1.0A1`), but this package cannot reach that case: validConstraintRegexp
	// lacks the (?i) flag specifierRegexp has, so `==1.0A1` is rejected at
	// parse time. Tracked in rstudio/package-manager#19391.
	operand string
	// original is the specifier as matched in the input, whitespace and all.
	original string
	// norm is the operand in canonical form, computed once by newSpecifier so
	// that Equal, And and Check do not parse the operand again:
	//
	//   - for a wildcard operand, the operand without its ".*", parsed and
	//     written again with String. specifierEqual splits this text.
	//   - for "~=", the parsed operand written with String.
	//   - for the other operators except "===", the parsed operand with
	//     trailing zero release segments removed (trimmedRelease).
	//
	// It is "" for "===" and for a Specifier built by hand. When norm is the
	// same text as the start of operand, it shares the memory of operand.
	norm string
	// fn is the matching function for op.
	fn operatorFunc
	// key holds the packed comparison key of the operand and the facts that
	// Check and PreReleases use. It is the zero operandKey for "===" and for a
	// Specifier built by hand.
	//
	// ⚠️ Do not put a whole *Version here. v0.14.0 did, and a Version holds
	// the release twice, plus the comparison key, so each Specifier used 7 to
	// 9 times more memory than before. See operandCache.
	key operandKey
	// cache holds the parsed operand for the comparisons that cannot use key,
	// once one of them needs it. See operand.parse. It is nil for a Specifier
	// built by hand.
	cache *atomic.Pointer[Version]
	// pre is the pre-release policy this specifier was built with, before
	// autodetection. PreReleasesAuto means "not set"; PreReleases resolves it.
	pre PreReleases
}

// NewSpecifiersWithSanitizer parses a given specifier and returns a new instance of Specifiers
// it sanitizes the version string before parsing it with the given function.
//
// The sanitizer gets the operand of each specifier, except an "===" operand.
// Python whitespace at the start and end of its result is removed before the
// result is validated, so the operand of the result has no surrounding
// whitespace. A nil sanitizer changes nothing.
func NewSpecifiersWithSanitizer(v string, sanitizer func(string) string, opts ...SpecifierOption) (Specifiers, error) {
	return newSpecifiers(v, sanitizer, opts...)
}

// NewRSpecifiers parses a given specifier and returns a new instance of Specifiers intended for
// working with R package versions. It uses the sanitizer as
// NewSpecifiersWithSanitizer does. A nil sanitizer changes nothing.
func NewRSpecifiers(v string, sanitizer func(string) string, opts ...SpecifierOption) (Specifiers, error) {
	return newRSpecifiers(v, sanitizer, opts...)
}

// NewSpecifiers parses a given specifier and returns a new instance of Specifiers
func NewSpecifiers(v string, opts ...SpecifierOption) (Specifiers, error) {
	return newSpecifiers(v, nil, opts...)
}

// NewSpecifiers parses a given specifier and returns a new instance of Specifiers
func newRSpecifiers(v string, sanitizer func(string) string, opts ...SpecifierOption) (Specifiers, error) {
	c := new(conf)

	// Apply options
	for _, o := range opts {
		o.apply(c)
	}

	if err := checkSpecifiersLen(v); err != nil {
		return Specifiers{}, err
	}
	groups, universal, err := checkOrSegments(v)
	if err != nil {
		return Specifiers{}, err
	}
	if universal {
		return universalSpecifiers(*c), nil
	}

	// A specifier-less group may only be the universal set when the input is a
	// single group. See parseGroup.
	allowEmpty := groups == 1

	// Read the groups one at a time, so that a long input stops at the
	// budget before it is all split. See checkOrSegments.
	budget := MaxSpecifiers
	var sss [][]Specifier
	for vv := range strings.SplitSeq(v, "||") {
		if pyspace.Trim(vv) == "*" {
			vv = ">=0.0.0"
		}
		vv = strings.ReplaceAll(vv, "-", ".")

		specs, parseErr := parseGroup(vv, sanitizer, allowEmpty, &budget)
		if parseErr != nil {
			return Specifiers{}, parseErr
		}
		sss = append(sss, specs)
	}

	return Specifiers{
		specifiers: sss,
		conf:       *c,
	}, nil

}

// NewSpecifiers parses a given specifier and returns a new instance of Specifiers
func newSpecifiers(v string, sanitizer func(string) string, opts ...SpecifierOption) (Specifiers, error) {
	c := new(conf)

	// Apply options
	for _, o := range opts {
		o.apply(c)
	}

	if err := checkSpecifiersLen(v); err != nil {
		return Specifiers{}, err
	}
	groups, universal, err := checkOrSegments(v)
	if err != nil {
		return Specifiers{}, err
	}
	if universal {
		return universalSpecifiers(*c), nil
	}

	// A specifier-less group may only be the universal set when the input is a
	// single group. See parseGroup.
	allowEmpty := groups == 1

	// Read the groups one at a time, so that a long input stops at the
	// budget before it is all split. See checkOrSegments.
	budget := MaxSpecifiers
	var sss [][]Specifier
	for vv := range strings.SplitSeq(v, "||") {
		if pyspace.Trim(vv) == "*" {
			vv = ">=0.0.0"
		}

		specs, parseErr := parseGroup(vv, sanitizer, allowEmpty, &budget)
		if parseErr != nil {
			return Specifiers{}, parseErr
		}
		sss = append(sss, specs)
	}

	return Specifiers{
		specifiers: sss,
		conf:       *c,
	}, nil

}

// MaxSpecifiers is the maximum number of specifiers in a set that
// NewSpecifiers, NewRSpecifiers and NewSpecifiersWithSanitizer parse, in all
// its OR groups. Over it, they return an error that wraps
// ErrTooManySpecifiers. Real specifier sets have a few specifiers. Without a
// limit, the memory that a parsed set uses grows with the length of the input.
//
// Specifiers.And and NewSpecifiersFrom can make larger sets. And has its own
// limits.
//
// MaxSpecifiersLen also limits a set.
const MaxSpecifiers = 1000

// MaxSpecifiersLen is the maximum length, in bytes, of a set that
// NewSpecifiers, NewRSpecifiers and NewSpecifiersWithSanitizer parse, without
// the surrounding whitespace. Over it, they return an error that wraps
// ErrTooManySpecifiers.
//
// MaxSpecifiers does not limit the length: each specifier can have about
// 65 KB, so 1,000 of them are 65 MB. The parsed specifiers are substrings of
// the input, so a parsed set keeps all of the input in memory. Real specifier
// sets are less than 1 KB. A set of 1 MiB has room for 15 specifiers of the
// maximum length.
const MaxSpecifiersLen = 1_048_576 // 1 MiB

// maxSpecifierLen is the maximum length, in bytes, of one specifier, without
// the surrounding whitespace. It is an operand of MaxVersionLen bytes, with
// room for the operator, a ".*" and whitespace. The specifier regexps read
// the whole text before Parse checks the length of the operand, and they
// take about 0.2 s for each MB. So the parsers check this length first.
//
// The parsers remove the whitespace around a specifier before they check
// this length, and they give the regexps the same text. If the regexps got
// the text with its whitespace, the whitespace would have no limit: "<1"
// with 50 MB of spaces after it took 9 s to parse.
const maxSpecifierLen = MaxVersionLen + 1024

// specifierTooLong reports whether the specifier s is longer than
// maxSpecifierLen bytes. The caller removes the whitespace around s first.
//
// A sanitizer (see NewSpecifiersWithSanitizer) changes the operand after this
// check, so this check applies to the text before the sanitizer. Parse then
// checks the operand that the sanitizer returns.
func specifierTooLong(s string) bool {
	return len(s) > maxSpecifierLen
}

// errTooManySpecifiers returns the error for a set with more than
// MaxSpecifiers specifiers.
func errTooManySpecifiers() error {
	return fmt.Errorf("improper constraint: %w: more than %d", ErrTooManySpecifiers, MaxSpecifiers)
}

// checkSpecifiersLen returns an error that wraps ErrTooManySpecifiers when the
// set v, without the whitespace around it, is longer than MaxSpecifiersLen
// bytes. It reads v only when v is longer than the limit.
func checkSpecifiersLen(v string) error {
	if len(v) > MaxSpecifiersLen && len(pyspace.Trim(v)) > MaxSpecifiersLen {
		return fmt.Errorf(
			"improper constraint: %s: %w: longer than %d bytes",
			errtext.Cut(v),
			ErrTooManySpecifiers,
			MaxSpecifiersLen,
		)
	}
	return nil
}

// checkOrSegments checks the segments that the "||" OR operator separates in
// the input, and returns the number of segments.
//
// It does not return the segments. A caller reads them with
// strings.SplitSeq(v, "||"), one at a time, and stops when the specifier
// budget is used. Before, the whole input was split first: 57 MB of "1||"
// allocated 307 MB before the budget stopped it. This function allocates
// nothing unless it returns an error.
//
// universal is true when the ENTIRE input is empty or whitespace, which is the
// one and only way to get a set that constrains nothing. In that case groups
// is 0 and the caller must not parse anything.
//
// ⚠️ An empty "||" segment is an ERROR, not the universal set.
//
// This is the whole point of the function, and it is worth being explicit about
// why, because the obvious-looking alternative is a silent, invisible failure.
// "||" is an OR, and Check admits a version if ANY group matches; a group with
// no specifiers in it matches everything. So if ">=1||" were allowed to parse
// as `>=1 OR (nothing)`, the trailing typo would not narrow the constraint or
// raise an error -- it would DISABLE it, and ">=1||" would admit 0.1. The R
// entry point shares this path and is what PPM uses for R version constraints,
// so the visible symptom would be "the wrong versions were allowed", with
// nothing logged and nothing failing.
//
// A leading, trailing or doubled "||" is therefore rejected. Note that this is
// specifically about the "||" boundary: comma handling inside a group is a
// separate question, decided in parseGroup.
func checkOrSegments(v string) (groups int, universal bool, err error) {
	if pyspace.Trim(v) == "" {
		return 0, true, nil
	}

	for segment := range strings.SplitSeq(v, "||") {
		if pyspace.Trim(segment) == "" {
			return 0, false, fmt.Errorf(
				"improper constraint: empty || segment in %s (a leading, trailing or doubled || is not allowed)",
				errtext.Quote(v),
			)
		}
		groups++
	}
	return groups, false, nil
}

// universalSpecifiers returns the set that constrains nothing: exactly one
// AND-group, containing no specifiers.
//
// It is spelled as one EMPTY group rather than as zero groups so that the two
// readings of "no constraints" cannot drift apart -- Check treats zero groups
// and an empty group the same way, and both mean "admits every version" (see
// Check, and rstudio/package-manager#19366).
func universalSpecifiers(c conf) Specifiers {
	return Specifiers{
		specifiers: [][]Specifier{nil},
		conf:       c,
	}
}

// NewSpecifier parses a single PEP 440 version specifier, such as `>=1.2.3`.
//
// It is the singular counterpart to NewSpecifiers and mirrors upstream's
// `Specifier(spec, prereleases=...)` constructor.
//
// A COMMA is rejected outright, in any position — `">=1,<2"`, `">=1,"`,
// `",>=1"` and `","` are all errors. A comma is set punctuation and has no
// meaning inside one specifier, and upstream agrees: measured against
// packaging 26.2, `Specifier` raises `InvalidSpecifier` for every one of those
// while the corresponding `SpecifierSet` calls all succeed. Pass a set to
// NewSpecifiers instead.
//
// Whitespace is permitted and stripped (`">= 1.0"`, `">=  v1.0  "`), and a bare
// version with no operator is accepted as this package's deliberate extension
// for the R path (see the validConstraintRegexp comment in init).
func NewSpecifier(s string, opts ...SpecifierOption) (Specifier, error) {
	c := new(conf)
	for _, o := range opts {
		o.apply(c)
	}

	// Validate against the SINGLE-constraint grammar, not the set grammar, so
	// that NewSpecifier(">=1,<2") is an error rather than a silent ">=1" with the
	// rest dropped on the floor -- and so that a comma is rejected outright
	// rather than inherited from the set grammar's deliberate trailing-comma
	// leniency. See singleConstraintRegexp.
	//
	// specifierRegexp is unanchored (Specifiers scans with it), so a bare
	// FindStringSubmatch would happily match a prefix; the anchored grammar is
	// what makes the whole input have to be one specifier.
	//
	// The length check and the regexps get the same text, without the
	// surrounding whitespace. See maxSpecifierLen.
	s = pyspace.Trim(s)
	if specifierTooLong(s) {
		return Specifier{}, fmt.Errorf("improper specifier: %s: longer than %d bytes", errtext.Cut(s), maxSpecifierLen)
	}
	if !singleConstraintRegexp.MatchString(s) {
		return Specifier{}, fmt.Errorf("improper specifier: %s", errtext.Cut(s))
	}
	// Belt and braces: the anchored grammar already guarantees one constraint, so
	// this only fires if the grammar and the scanner ever disagree about where a
	// constraint ends. Cheap, and the failure it would catch is a silent wrong
	// parse rather than an error.
	found := specifierRegexp.FindAllString(s, -1)
	if len(found) != 1 {
		return Specifier{}, fmt.Errorf("improper specifier: %s", errtext.Cut(s))
	}

	return newSpecifier(found[0], nil, *c, new(atomic.Pointer[Version]))
}

// parseGroup parses one AND-group: specifiers separated by commas.
//
// ⚠️ parseGroup must never return an empty group for a blank input. An empty
// group matches every version, so in an OR it makes the whole set universal:
// that is how ">=1||" once admitted 0.1. parseGroup returns an error for a
// group with no items, unless allowEmpty is true (a single-group input only).
//
// parseGroup removes the whitespace around each item and drops the blank items,
// so ",>=1" and ">=1,,<2" parse. The items that remain must match validConstraintRegexp,
// so ">=1<2" is still an error.
//
// ⚠️ parseGroup takes no conf on purpose: the pre-release policy belongs to the
// set, not its members, as in packaging's SpecifierSet. budget is the number of
// specifiers that the set can still have. parseGroup decreases it for each item,
// before it parses the item. Over the budget, it returns an error that wraps
// ErrTooManySpecifiers. sanitizer, if it is not nil, changes each operand.
func parseGroup(vv string, sanitizer func(string) string, allowEmpty bool, budget *int) ([]Specifier, error) {
	// Drop blank comma-separated items, as upstream does.
	items := make([]string, 0, min(strings.Count(vv, ",")+1, *budget+1))
	for item := range strings.SplitSeq(vv, ",") {
		// The length check and the regexps get the same text, without the
		// surrounding whitespace. See maxSpecifierLen.
		item = pyspace.Trim(item)
		if item == "" {
			continue
		}
		if *budget <= 0 {
			return nil, errTooManySpecifiers()
		}
		if specifierTooLong(item) {
			return nil, fmt.Errorf("improper constraint: %s: a specifier is longer than %d bytes", errtext.Cut(vv), maxSpecifierLen)
		}
		*budget--
		items = append(items, item)
	}

	if len(items) == 0 {
		if !allowEmpty {
			return nil, fmt.Errorf(
				"improper constraint: %s has no constraints in it (an empty || segment is not allowed)", errtext.Quote(vv))
		}
		// Every item was blank, so the whole input is punctuation: the
		// universal set, matching SpecifierSet(",").
		return nil, nil
	}

	normalized := strings.Join(items, ",")
	if !validConstraintRegexp.MatchString(normalized) {
		return nil, fmt.Errorf("improper constraint: %s", errtext.Cut(vv))
	}

	found := specifierRegexp.FindAllString(normalized, -1)
	if found == nil {
		found = append(found, pyspace.Trim(normalized))
	}

	specs := make([]Specifier, 0, len(found))
	caches := make([]atomic.Pointer[Version], len(found))
	for i, single := range found {
		s, err := newSpecifier(single, sanitizer, conf{}, &caches[i])
		if err != nil {
			return nil, err
		}
		specs = append(specs, s)
	}
	return specs, nil
}

// newSpecifier parses the specifier s. cache is the cell for its parsed
// operand (see operand.parse): parseGroup allocates the cells of a group in
// one slice.
//
// sanitizer, if it is not nil, changes the operand before it is validated.
// Its result is trimmed of Python whitespace, as the specifier grammar trims
// the operand, so that String never writes whitespace around the operand.
func newSpecifier(s string, sanitizer func(s string) string, c conf, cache *atomic.Pointer[Version]) (Specifier, error) {
	m := specifierRegexp.FindStringSubmatch(s)
	if m == nil {
		return Specifier{}, fmt.Errorf("improper specifier: %s", errtext.Cut(s))
	}

	operator := m[specifierRegexp.SubexpIndex("operator")]
	version := m[specifierRegexp.SubexpIndex("version")]
	if arbitrary := m[specifierRegexp.SubexpIndex("arbitrary")]; arbitrary != "" {
		// Arbitrary equality: the operand is an opaque token, used verbatim.
		operator = m[specifierRegexp.SubexpIndex("arbitraryop")]
		version = arbitrary
	} else if sanitizer != nil {
		version = pyspace.Trim(sanitizer(version))
	}

	spec := Specifier{
		op:       operator,
		operand:  version,
		original: s,
		fn:       specifierOperators[operator],
		pre:      c.preReleases,
	}
	if operator != "===" {
		v, err := validate(operator, version)
		if err != nil {
			return Specifier{}, err
		}
		spec.key = newOperandKey(v)
		spec.norm = canonicalOperand(operator, version, v)
		spec.cache = cache
		if operator == "~=" {
			spec.key.compatLen = compatibleLen(version, spec.norm)
		}
	}
	return spec, nil
}

// canonicalOperand returns the norm field of a specifier with the operator
// op, the operand text operand, and the parsed operand v. See Specifier.norm.
//
// When the canonical form is the same text as the start of operand, it
// returns that part of operand, with no allocation. Then norm uses no memory
// of its own. This is true for most operands: "1", "1.0" (norm "1"),
// "2.31.0".
func canonicalOperand(op, operand string, v Version) string {
	n := v.trimmedLen()
	if strings.HasSuffix(operand, ".*") || op == "~=" {
		// Trailing zeros are load-bearing for the compatible operator:
		// `~=1.18` and `~=1.18.0` accept different version sets.
		n = len(v.release)
	}
	var buf [64]byte
	b := v.appendString(buf[:0], n)
	if len(b) <= len(operand) && string(b) == operand[:len(b)] {
		return operand[:len(b)]
	}
	return string(b)
}

// validate checks that version is a valid operand for operator, and returns
// it parsed, without the ".*" of a wildcard.
func validate(operator, version string) (Version, error) {
	hasWildcard := false
	if strings.HasSuffix(version, ".*") {
		hasWildcard = true
		version = strings.TrimSuffix(version, ".*")
	}
	v, err := Parse(version)
	if err != nil {
		// err already shows the version text.
		return Version{}, fmt.Errorf("version parse error: %w", err)
	}

	switch operator {
	case "", "=", "==", "!=":
		// ⚠️ The PRE-release arm was missing. This guard checked dev, post and
		// local but never pre, so `==1.0a1.*` and `!=2.0a1.*` were wrongly
		// ACCEPTED while pypa/packaging rejects them. PEP 440 does not allow a
		// wildcard alongside any of the four, and a prefix match against a
		// pre-release is meaningless: the wildcard covers the release segment,
		// which is where the pre-release marker would have to sit.
		if hasWildcard && (!v.pre.isNull() || !v.dev.isNull() || !v.post.isNull() || v.local != "") {
			return Version{}, errors.New(
				"the (non)equality operators don't allow to use a wild card and a pre, dev, post, or local version together",
			)
		}
	case "~=":
		if hasWildcard {
			return Version{}, errors.New("a wild card is not allowed")
		} else if len(v.release) < 2 {
			return Version{}, errors.New("the compatible operator requires at least two digits in the release segment")
		} else if v.local != "" {
			return Version{}, errors.New("local versions cannot be specified")
		}
	default:
		if hasWildcard {
			return Version{}, errors.New("a wild card is not allowed")
		} else if v.local != "" {
			return Version{}, errors.New("local versions cannot be specified")
		}
	}
	return v, nil
}

// Check tests if a version satisfies all the specifiers.
//
// # An empty set of specifiers admits EVERY version
//
// PEP 508 makes a requirement's version specifier optional, and a requirement
// without one accepts any version. The canonical spelling of that is an empty
// specifier set: pypa/packaging parses `flask` to a `SpecifierSet(”)` of length
// zero that contains every version, epochs and pre-releases included.
//
// So "no constraint" means "all versions", not "no versions". Reading it the
// other way inverts every gate built on it — a caller filtering candidates
// against an unconstrained set would discard all of them, and would be told the
// package is unsatisfiable rather than unconstrained.
//
// Note that andCheck below already returns true for an empty AND-group, for the
// same reason: a conjunction over no constraints is vacuously true. Zero
// OR-groups is the same statement one level up, and the two must agree.
// Check is pure MATCHING: it ignores the pre-release policy entirely and asks
// only whether v satisfies the operators. Use Contains for the PEP 440
// selection semantics, where the policy applies.
func (ss Specifiers) Check(v Version) bool {
	if len(ss.specifiers) == 0 {
		return true
	}

	for _, s := range ss.specifiers {
		if andCheck(v, s) {
			return true
		}
	}

	return false
}

// Check reports whether v satisfies this single specifier's operator. Like
// Specifiers.Check it is pure matching, with no pre-release selection.
func (s Specifier) Check(v Version) bool {
	if s.fn == nil {
		// A zero-value Specifier constrains nothing, for the same reason an
		// empty Specifiers admits every version.
		return true
	}
	return s.fn(v, operand{text: s.operand, norm: s.norm, key: s.key, cache: s.cache})
}

// Operator returns the comparison operator as PEP 440 spells it: "==", "!=",
// "<", "<=", ">", ">=", "~=" or "===".
//
// It returns "" for the operator-less bare-version form, which PEP 440 does
// not define and upstream rejects; this package admits it deliberately for the
// R constraint path (see the validConstraintRegexp comment in init).
func (s Specifier) Operator() string { return s.op }

// Version returns the specifier's operand as written, with surrounding
// whitespace removed: `NewSpecifier(">=  v1.0  ").Version()` is "v1.0", not
// "1.0". Like upstream, the operand is normalized when it is compared, not when
// it is stored.
//
// ⚠️ Upstream demonstrates this with case as well (`Specifier("== 1.0A1").version`
// is `1.0A1`). That example does not work here: `==1.0A1` is rejected at parse
// time because validConstraintRegexp lacks the (?i) flag. See
// rstudio/package-manager#19391.
func (s Specifier) Version() string { return s.operand }

// Original returns the specifier exactly as it appeared in the input,
// whitespace included.
func (s Specifier) Original() string { return s.original }

// String returns the normalized form: the operator immediately followed by the
// operand, with the whitespace PEP 440 permits between them removed. So
// `NewSpecifier("< 2").String()` is "<2", matching upstream's `str()`.
func (s Specifier) String() string {
	return s.op + s.operand
}

// String returns the string format of the specifiers.
//
// Each specifier is rendered normalized (see Specifier.String), so
// `NewSpecifiers("< 2").String()` is "<2".
//
// ⚠️ Input order is preserved. Upstream's SpecifierSet.__str__ sorts its
// members, so `SpecifierSet(">=1,<2")` renders as "<2,>=1"; this package
// renders ">=1,<2". That divergence is deliberate and left in place: the
// OR-of-ANDs shape this type carries for the R path (`a || b`) has no upstream
// counterpart to sort within, and reordering would churn Requirement.String
// for no conformance gain.
func (ss Specifiers) String() string {
	var ssStr []string
	for _, orS := range ss.specifiers {
		var sstr []string
		for _, andS := range orS {
			sstr = append(sstr, andS.String())
		}
		ssStr = append(ssStr, strings.Join(sstr, ","))
	}

	return strings.Join(ssStr, "||")
}

// Len returns the number of specifiers in the set, matching upstream's
// `len(SpecifierSet)`. For a set carrying more than one OR-group (the R-only
// `||` syntax, which upstream has no equivalent for) it is the total across
// every group.
func (ss Specifiers) Len() int {
	n := 0
	for _, group := range ss.specifiers {
		n += len(group)
	}
	return n
}

// NumGroups returns the number of OR-groups in the set: 1 for a set parsed
// from text with no "||", and more for an OR such as `">=2||<1"`. It returns 0
// for the zero value. A PEP 508 requirement string cannot write more than one
// group, so package requirement uses it to reject such a set.
func (ss Specifiers) NumGroups() int {
	return len(ss.specifiers)
}

// List returns the individual specifiers, flattened across OR-groups in input
// order. It is the iteration upstream gets from `iter(SpecifierSet)`.
//
// ⚠️ List is for ITERATION, not for SEMANTICS. It discards the OR-of-ANDs
// structure, so `">=1||<2"` and `">=1,<2"` flatten to the same two members
// while meaning opposite things: the first admits every version, the second
// admits only their intersection. Anything that decides whether two sets are
// the same, or what a set matches, must walk the groups instead — see
// orGroups, Equal and matchAll. Deciding a predicate from a flattened List is
// how Equal came to report `">=1||<2"` equal to `">=1,<2"`, and how And came
// to collapse `(A||B) AND C` into `A AND B AND C`.
func (ss Specifiers) List() []Specifier {
	out := make([]Specifier, 0, ss.Len())
	for _, group := range ss.specifiers {
		out = append(out, group...)
	}
	return out
}

func andCheck(v Version, specifiers []Specifier) bool {
	for _, c := range specifiers {
		if !c.Check(v) {
			return false
		}
	}
	return true
}

// versionSplit splits a version string into the components prefix matching and
// the compatible operator compare, ported from pypa/packaging 26.2's
// _version_split.
//
// Two details are load-bearing and were both missing from the earlier
// hand-rolled version:
//
//   - The EPOCH is split off on "!" and becomes the first component, defaulting
//     to "0". Without it, `2` and `0!2` split to different lengths and
//     `==0!2.*` failed to match `2` even though they are the same version.
//   - A release-plus-pre-release run in one dot-segment ("2rc1") is split into
//     two components ("2", "rc1"), so that a pre-release behaves as its own
//     segment for prefix purposes.
//
// The result is for comparison only; joining it back with versionJoin does not
// necessarily reproduce the input.
func versionSplit(version string) []string {
	var result []string

	// rpartition on "!": everything before the LAST "!" is the epoch.
	epoch := "0"
	rest := version
	if i := strings.LastIndex(version, "!"); i >= 0 {
		if version[:i] != "" {
			epoch = version[:i]
		}
		rest = version[i+1:]
	}
	result = append(result, epoch)

	for _, item := range strings.Split(rest, ".") {
		if m := prefixRegexp.FindStringSubmatch(item); m != nil {
			result = append(result, m[1:]...)
		} else {
			result = append(result, item)
		}
	}
	return result
}

// versionJoin rebuilds a version string from a versionSplit result, ported from
// pypa/packaging 26.2's _version_join. The first component is the epoch.
func versionJoin(components []string) string {
	if len(components) == 0 {
		return ""
	}
	return components[0] + "!" + strings.Join(components[1:], ".")
}

// isNotSuffix reports whether a versionSplit component is part of the release
// segment rather than a pre/post/dev suffix. Ported from pypa/packaging 26.2's
// _is_not_suffix; it is the predicate the compatible operator uses to find
// where the release segment ends.
//
// ⚠️ THE LIST OMITS "c" ON PURPOSE. DO NOT ADD IT.
//
// PEP 440 defines `c` as an alias for `rc`, so omitting it looks like an
// oversight, and its consequence looks like a bug: `~=1.0c1` derives a narrower
// prefix than `~=1.0rc1`, so `1.1` satisfies the second and not the first. But
// that is exactly what the reference implementation does, measured:
//
//	packaging 26.2:  SpecifierSet("~=1.0c1").contains("1.1")   -> False
//	                 SpecifierSet("~=1.0rc1").contains("1.1")  -> True
//
// The asymmetry comes from a mismatch between two upstream tables, not from
// this port: `_prefix_regex` DOES include `c` (so `0c1` is split into `0` + `c1`)
// while `_is_not_suffix` does NOT (so the resulting `c1` counts as release
// rather than suffix). `c` is the only alias in that gap -- `alpha` and `beta`
// are caught incidentally because this is a PREFIX match and they begin with
// "a" and "b", while `pre`, `preview`, `r` and `rev` never match
// `_prefix_regex` and so stay whole.
//
// Two fixes were measured and both make conformance WORSE:
//
//   - adding "c" here changes `~=1.0c1` away from the reference;
//   - normalizing the operand through the parser before deriving the prefix
//     (the structural fix, which specifierEqual legitimately uses) turns 0
//     divergences into 6, additionally breaking `~=1.0.pre1`, `~=1.0.preview1`,
//     `~=1.0.r1`, `~=1.0.rev1` and `~=1.0.c1`, because upstream derives the
//     prefix from the RAW operand text and those forms do not match
//     `_prefix_regex` un-normalized.
//
// ⚠️ Upstream's own test suite does not exercise `c` under `~=`, so the ported
// conformance tables stay green either way. The 410-row sweep in
// alias_conformance_test.go is what holds this, and it is the only thing that
// does.
func isNotSuffix(segment string) bool {
	for _, prefix := range []string{"dev", "a", "b", "rc", "post"} {
		if strings.HasPrefix(segment, prefix) {
			return false
		}
	}
	return true
}

// numericPrefixLen counts the leading all-digit components of a versionSplit
// result. Ported from pypa/packaging 26.2's _numeric_prefix_len.
func numericPrefixLen(split []string) int {
	count := 0
	for _, segment := range split {
		if !isASCIIDigits(segment) {
			break
		}
		count++
	}
	return count
}

// leftPad pads a versionSplit result with "0" components until it has
// targetNumericLen numeric components, preserving any suffix components.
// Ported from pypa/packaging 26.2's _left_pad.
//
// ⚠️ The padding is inserted AFTER the numeric prefix and BEFORE the suffix,
// which is what the earlier padVersion got wrong: it padded only to the other
// side's length and reassembled the two halves symmetrically, so `2` compared
// against the spec `2.0.0.*` was never widened to three numeric components and
// the prefix match failed.
func leftPad(split []string, targetNumericLen int) []string {
	numericLen := numericPrefixLen(split)
	padNeeded := targetNumericLen - numericLen
	if padNeeded <= 0 {
		return split
	}
	out := make([]string, 0, len(split)+padNeeded)
	out = append(out, split[:numericLen]...)
	for i := 0; i < padNeeded; i++ {
		out = append(out, "0")
	}
	out = append(out, split[numericLen:]...)
	return out
}

//-------------------------------------------------------------------
// Specifier functions
//-------------------------------------------------------------------

// parseOperand parses a matching operand, reporting failure instead of
// panicking.
//
// The comparison functions below used to call MustParse at six sites. Every
// one of them was, at the time, only reachable with an operand the specifier
// grammar had already validated, so none could actually panic through the
// public API — but "unreachable" was a property of the CALLERS, not of these
// functions, and it stopped being true the moment a new caller appeared. The
// exported Specifier type is exactly that new caller: it can be built inside
// this package with any operand at all, and Filter drives these functions
// directly. A panic on the matching path of a library that parses
// remote-supplied requirement strings is not a landmine worth keeping for the
// sake of two fewer lines.
//
// A failed parse means "this comparison cannot be made", which yields no
// match. It cannot mean "match", because that would admit versions on the
// strength of an operand nobody could interpret.
func parseOperand(s string) (Version, bool) {
	v, err := Parse(s)
	if err != nil {
		return Version{}, false
	}
	return v, true
}

func specifierCompatible(prospective Version, spec operand) bool {
	// Compatible releases have an equivalent combination of >= and ==. That is that ~=2.2 is equivalent to >=2.2,==2.*.
	// This allows us to implement this in terms of the other specifiers instead of implementing it ourselves.
	// The only thing we need to do is construct the other specifiers.
	if !specifierGreaterThanEqual(prospective, spec) {
		return false
	}
	if spec.key.compatLen > 0 {
		return prefixMatch(prospective, spec.norm[:spec.key.compatLen])
	}
	prefix, ok := compatiblePrefix(spec.text)
	if !ok {
		return false
	}
	return specifierEqual(prospective, operand{text: prefix + ".*"})
}

// compatiblePrefix returns the prefix that a version must match for the "~="
// operand text, without the ".*", as pypa/packaging 26.2's
// _compare_compatible makes it. It is not in canonical form. ok is false when
// the epoch text is a suffix, as in "dev!1".
func compatiblePrefix(text string) (prefix string, ok bool) {
	// Keep the components before the first suffix (dev, a, b, rc, post), then
	// remove the last one. So "1.0a1" gives "0!1", not "0!1.0".
	var prefixElements []string
	for _, s := range versionSplit(text) {
		if !isNotSuffix(s) {
			break
		}
		prefixElements = append(prefixElements, s)
	}
	// versionSplit puts the epoch first, so the list is empty only when the
	// epoch is a suffix. Without this check, [:len-1] panics.
	if len(prefixElements) == 0 {
		return "", false
	}

	return versionJoin(prefixElements[:len(prefixElements)-1]), true
}

// compatibleLen returns the compatLen of a "~=" specifier with the operand
// text and the norm field norm. See operandKey.compatLen.
//
// When the canonical prefix is the start of norm, Check uses that part of
// norm and does not work out the prefix again. Check then compares with the
// same text as before, so the result does not change.
func compatibleLen(text, norm string) uint32 {
	if text == norm {
		return canonicalCompatibleLen(norm)
	}
	return parsedCompatibleLen(text, norm)
}

// canonicalCompatibleLen returns compatibleLen for an operand in canonical
// form, with no allocation. In canonical form, the prefix is the epoch and the
// release without its last segment: the text before the last "." of the
// release. TestCompatibleLen shows that it agrees with parsedCompatibleLen.
func canonicalCompatibleLen(norm string) uint32 {
	start := strings.IndexByte(norm, '!') + 1
	end := start
	for end < len(norm) && (norm[end] == '.' || isDigit(norm[end])) {
		end++
	}
	// A "." after the release starts a post-release or a dev-release.
	release := strings.TrimSuffix(norm[start:end], ".")
	dot := strings.LastIndexByte(release, '.')
	if dot < 0 {
		return 0
	}
	return uint32(start + dot)
}

// parsedCompatibleLen returns compatibleLen for any operand. It works out the
// prefix as specifierCompatible does, and parses it. It returns 0 when the
// canonical prefix is not the start of norm. For example, the prefix of
// "v1.0" is "0!v1", which does not parse.
func parsedCompatibleLen(text, norm string) uint32 {
	prefix, ok := compatiblePrefix(text)
	if !ok {
		return 0
	}
	v, ok := parseOperand(prefix)
	if !ok {
		return 0
	}
	p := v.String()
	if len(p) >= len(norm) || norm[:len(p)] != p {
		return 0
	}
	return uint32(len(p))
}

func specifierEqual(prospective Version, spec operand) bool {
	// We need special logic to handle prefix matching. Ported from
	// pypa/packaging 26.2's Specifier._compare_equal.
	if strings.HasSuffix(spec.text, ".*") {
		// The operand goes through Parse first so that its normalized form
		// (leading zeros, separator spellings, letter case) is what gets
		// split -- otherwise `==1.01.*` and `==1.1.*` would split differently.
		specText := spec.norm
		if specText == "" {
			specVersion, ok := spec.parse(strings.TrimSuffix(spec.text, ".*"))
			if !ok {
				return false
			}
			specText = specVersion.String()
		}
		return prefixMatch(prospective, specText)
	}

	// The operand of a packed key has no local segment, so the general path
	// below compares the public version of prospective. pv is that key.
	if pv, ov, _, ok := spec.packedWith(prospective); ok {
		return pv == ov
	}

	specVersion, ok := spec.parse(spec.text)
	if !ok {
		return false
	}
	if specVersion.local == "" {
		public, ok := prospective.publicVersion()
		if !ok {
			return false
		}
		prospective = public
	}

	return specVersion.Equal(prospective)
}

// prefixMatch reports whether prospective matches the wildcard operand
// specText + ".*". specText is in canonical form, as Version.String writes it.
func prefixMatch(prospective Version, specText string) bool {
	// In the case of prefix matching we want to ignore the local segment.
	public, ok := prospective.publicVersion()
	if !ok {
		return false
	}
	prospective = public

	// Split the spec out by bangs and dots, pretending there is an implicit
	// dot between a release segment and a pre-release segment.
	splitSpec := versionSplit(specText)
	specNumericLen := numericPrefixLen(splitSpec)

	splitProspective := versionSplit(prospective.String())

	// Pad BEFORE shortening. Padding the prospective version up to the
	// spec's numeric width first is what lets `2` match `==2.0.0.*`: it
	// becomes ["0","2","0","0"], which then truncates to the spec exactly.
	// Truncating first would have thrown away the room the padding needs.
	paddedProspective := leftPad(splitProspective, specNumericLen)

	// Shorten the prospective version to the spec's length, so that the
	// question becomes whether the spec is a prefix of it.
	if len(paddedProspective) > len(splitSpec) {
		paddedProspective = paddedProspective[:len(splitSpec)]
	}

	return slices.Equal(paddedProspective, splitSpec)
}

func specifierNotEqual(prospective Version, spec operand) bool {
	return !specifierEqual(prospective, spec)
}

func specifierLessThan(prospective Version, spec operand) bool {
	// The packed path does the same steps as the general path below, on the
	// packed keys. See the comments there.
	if pv, ov, local, ok := spec.packedWith(prospective); ok {
		if fullCompare(pv, ov, local) >= 0 {
			return false
		}
		if !spec.key.has(operandPre) && prospective.IsPreRelease() &&
			fullCompare(pv, ov.earliestPreRelease(), local) >= 0 {
			return false
		}
		return true
	}

	// Convert our spec to a Version instance, since we'll want to work with it as a version.
	s, ok := spec.parse(spec.text)
	if !ok {
		return false
	}

	// Check to see if the prospective version is less than the spec version.
	// If it's not we can short circuit and just return False now instead of doing extra unneeded work.
	if !prospective.LessThan(s) {
		return false
	}

	// PEP 440: "<V MUST NOT allow a pre-release of the specified version unless
	// the specified version is itself a pre-release."
	//
	// ⚠️ This guard is MATCHING, not candidate selection: no pre-release policy
	// turns it off. `<3.1` does not contain `3.1.dev0` even with
	// PreReleasesInclude, which is what pypa/packaging 26.2 does.
	//
	// ⚠️ "a pre-release OF the specified version" is a lower bound, not a
	// shared base version. The earlier `sameBaseVersion` test was far too
	// broad: for the spec `1.0.post1` it treated `1.0.dev0` as a pre-release of
	// it, because both have base version 1.0 -- but `1.0.dev0` is a pre-release
	// of `1.0`, not of `1.0.post1`, and upstream accepts it. Comparing against
	// the EARLIEST pre-release of the spec draws the boundary where PEP 440
	// puts it.
	if !s.IsPreRelease() && prospective.IsPreRelease() {
		earliest, ok := s.earliestPreRelease()
		if ok && prospective.GreaterThanOrEqual(earliest) {
			return false
		}
	}
	return true
}

func specifierGreaterThan(prospective Version, spec operand) bool {
	// The packed path does the same steps as the general path below, on the
	// packed keys. See the comments there.
	if pv, ov, local, ok := spec.packedWith(prospective); ok {
		if fullCompare(pv, ov, local) <= 0 {
			return false
		}
		// pv.postBase is the key of prospective.postBase, without a parse.
		if !spec.key.has(operandPost) && prospective.IsPostRelease() && pv.postBase() == ov {
			return false
		}
		// pv is the key of the public version of prospective.
		if local && pv == ov {
			return false
		}
		return true
	}

	// Convert our spec to a Version instance, since we'll want to work with it as a version.
	s, ok := spec.parse(spec.text)
	if !ok {
		return false
	}

	// Check to see if the prospective version is greater than the spec version.
	// If it's not we can short circuit and just return False now instead of doing extra unneeded work.
	if !prospective.GreaterThan(s) {
		return false
	}

	// PEP 440: ">V MUST NOT allow a post-release of the specified version unless
	// the specified version is itself a post-release."
	//
	// ⚠️ Matching, not candidate selection. See specifierLessThan.
	//
	// ⚠️ "a post-release OF the specified version" means the version this one is
	// a post-release of IS the spec, exactly. The earlier `sameBaseVersion` test
	// was too broad: for the spec `1.0a1` it excluded `1.0.post0`, because both
	// have base version 1.0 -- but `1.0.post0` is a post-release of `1.0`, not
	// of `1.0a1`, and upstream accepts it.
	if !s.IsPostRelease() && prospective.IsPostRelease() {
		if base, ok := prospective.postBase(); ok && base.Equal(s) {
			return false
		}
	}

	// PEP 440: ">V MUST NOT match a local version of the specified version."
	//
	// ⚠️ A "local version of V" is one whose PUBLIC part equals V -- pre, post
	// and dev segments included. `sameBaseVersion` discarded those, so `>1.0a1`
	// wrongly rejected `1.0a2+local`: same base version 1.0, but a different
	// public version, and upstream matches it.
	if prospective.local != "" {
		public, ok := prospective.publicVersion()
		if ok && public.Equal(s) {
			return false
		}
	}
	return true
}

func specifierArbitrary(prospective Version, spec operand) bool {
	return strings.EqualFold(prospective.String(), spec.text)
}

func specifierLessThanEqual(prospective Version, spec operand) bool {
	// pv is the key of the public version of prospective.
	if pv, ov, _, ok := spec.packedWith(prospective); ok {
		return pv.compare(ov) <= 0
	}
	p, pok := prospective.publicVersion()
	s, sok := spec.parse(spec.text)
	if !pok || !sok {
		return false
	}
	return p.LessThanOrEqual(s)
}

func specifierGreaterThanEqual(prospective Version, spec operand) bool {
	// pv is the key of the public version of prospective.
	if pv, ov, _, ok := spec.packedWith(prospective); ok {
		return pv.compare(ov) >= 0
	}
	p, pok := prospective.publicVersion()
	s, sok := spec.parse(spec.text)
	if !pok || !sok {
		return false
	}
	return p.GreaterThanOrEqual(s)
}
