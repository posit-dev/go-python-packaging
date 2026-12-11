// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/packaging
// (https://github.com/pypa/packaging), specifically
// src/packaging/version.py's letter-normalization table (the pre-release and
// post-release spelling aliases, now merged upstream into a single
// _LETTER_NORMALIZATION dict), _parse_letter_version's implicit-post-release
// branch, and _cmpkey's dev-only pre-release ranking, used under the Apache
// License, Version 2.0 (dual-licensed Apache-2.0 OR BSD-2-Clause; see NOTICE
// for full license and copyright detail).
// Changed: translated from Python to Go. The two alias maps below stay split
// into preReleaseAliases/postReleaseAliases instead of upstream's single
// merged dict, and each also carries identity entries ("a"->"a", "rc"->"rc")
// that upstream omits because its canonical spellings already match.

package version

import (
	"bytes"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/internal/pyspace"
	"github.com/rstudio/go-version/pkg/part"
)

// UpstreamPackagingSHA is the single pypa/packaging commit every citation
// comment in this package cites: pypa/packaging main, 128 commits after the
// 26.2 release, not the 26.2 release commit itself. Update it here first,
// then re-verify each citation's line range and symbol name before
// repointing the comment URLs.
const UpstreamPackagingSHA = "4eb0753dba8fcaaac8eb75463374e448f0931558"

var (
	// The compiled regular expression used to test the validity of a version.
	versionRegex *regexp.Regexp

	// Ported from pypa/packaging src/packaging/version.py, module-level
	// _LETTER_NORMALIZATION (the pre-release rows: alpha, beta, c, pre, preview).
	// Pinned: see UpstreamPackagingSHA (L53-L57 at that commit).
	// https://github.com/pypa/packaging/blob/4eb0753dba8fcaaac8eb75463374e448f0931558/src/packaging/version.py#L53-L57
	preReleaseAliases = map[string]string{
		"a":       "a",
		"alpha":   "a",
		"b":       "b",
		"beta":    "b",
		"rc":      "rc",
		"c":       "rc",
		"pre":     "rc",
		"preview": "rc",
	}

	// Ported from pypa/packaging src/packaging/version.py, module-level
	// _LETTER_NORMALIZATION (the post-release rows: rev, r).
	// Pinned: see UpstreamPackagingSHA (L58-L59 at that commit).
	// https://github.com/pypa/packaging/blob/4eb0753dba8fcaaac8eb75463374e448f0931558/src/packaging/version.py#L58-L59
	postReleaseAliases = map[string]string{
		"post": "post",
		"rev":  "post",
		"r":    "post",
	}
)

const (
	// The raw regular expression string used for testing the validity of a version.
	regex = `v?` +
		`(?:` +
		`(?:(?P<epoch>[0-9]+)!)?` + // epoch
		`(?P<release>[0-9]+(?:\.[0-9]+)*)` + // release segment
		// The pre-release spellings MUST be ordered so that no alternative is
		// preceded by one of its own prefixes: Go's regexp is leftmost-first,
		// so listing "a" before "alpha" makes "alpha" match as just "a",
		// truncating the version mid-token. pypa/packaging orders its
		// equivalent alternation the same way, for the same reason.
		`(?P<pre>[-_\.]?(?P<pre_l>(alpha|a|beta|b|preview|pre|c|rc))[-_\.]?(?P<pre_n>[0-9]+)?)?` + // pre-release
		`(?P<post>(?:-(?P<post_n1>[0-9]+))|(?:[-_\.]?(?P<post_l>post|rev|r)[-_\.]?(?P<post_n2>[0-9]+)?))?` + // post release
		`(?P<dev>[-_\.]?(?P<dev_l>dev)[-_\.]?(?P<dev_n>[0-9]+)?)?)` + // dev release
		`(?:\+(?P<local>[a-z0-9]+(?:[-_\.][a-z0-9]+)*))?` // local version`
)

// Version represents a single version.
type Version struct {
	epoch    part.BigInt
	release  []part.BigInt
	pre      letterNumber
	post     letterNumber
	dev      letterNumber
	local    string
	key      key
	original string

	// packed is a fixed-size integer encoding of key, valid when packable is
	// true. See packed.go. Compare uses it to order two packable versions
	// with a handful of integer comparisons instead of the allocating
	// interface-driven path through key.
	packed   packedKey
	packable bool
	// publicPackable is true when packed is the key of the public version:
	// the version without its local segment. It is true when packable is
	// true, and also for a version with a local segment whose public version
	// can be packed. The specifier operators use it: most of them compare
	// the public version, and the local segment only breaks a tie.
	publicPackable bool
}

type key struct {
	epoch   part.BigInt
	release part.Parts
	pre     part.Part
	post    part.Part
	dev     part.Part
	local   part.Part
}

func (k key) compare(o key) int {
	p1 := part.Parts{k.epoch, k.release, k.pre, k.post, k.dev, k.local}
	p2 := part.Parts{o.epoch, o.release, o.pre, o.post, o.dev, o.local}
	return p1.Compare(p2)
}

type letterNumber struct {
	letter part.String
	number part.BigInt
}

func (ln letterNumber) isNull() bool {
	return ln.letter.IsNull() && ln.number.IsNull()
}

func init() {
	// The surrounding whitespace is Python's "\s", which packaging's pattern
	// uses on a str: the vertical tab, U+001C to U+001F, and Unicode
	// whitespace such as U+00A0 and U+3000. Go's \s is only [\t\n\f\r ], so
	// a bare \s* would reject "1.0\v" and "1.0\u00a0", which packaging
	// accepts. See package pyspace.
	versionRegex = regexp.MustCompile(`(?i)^` + pyspace.Class + `*` + regex + pyspace.Class + `*$`)
}

// localVersionSeparators matches the separators PEP 440 permits inside a local
// version label. It mirrors pypa/packaging's _local_version_separators.
var localVersionSeparators = regexp.MustCompile(`[._-]`)

// normalizeLocal normalizes a local version label: PEP 440 requires "-" and
// "_" separators to be rewritten as ".", the label to be lowercased, and any
// segment consisting entirely of ASCII digits to be normalized as an integer.
//
// Normalizing the separator is not cosmetic. cmpkey splits the label on "."
// to compare it segment by segment, with numeric segments ordering above
// alphabetic ones, so an un-normalized "ubuntu-2" is treated as a single
// alphabetic segment and compared lexicographically. That makes
// "1.0+ubuntu-10" sort BELOW "1.0+ubuntu-2" -- a silent wrong answer of the
// same kind as rstudio/package-manager#19369.
//
// # Why all-digit segments have their leading zeros stripped
//
// PEP 440: "If a segment consists entirely of ASCII digits then that section
// should be considered an integer" — and its integer-normalization rule ("an
// integer version of 00 would normalize to 0") therefore reaches it. The rule's
// one carve-out is scoped to integers inside an ALPHANUMERIC local segment,
// "such as 1.0+foo0100 which is already in its normalized form", so "foo0100"
// is left exactly as it is while "007" becomes "7".
//
// That asymmetry is easy to get backwards, so note what it is NOT about:
// ordering was already correct without this, because cmpkey compares all-digit
// segments numerically either way. What it changes is the normalized STRING —
// and PEP 440 defines the "===" arbitrary-equality operator as string equality
// on that form, so without this "===1.0+7" fails to match "1.0+007" while the
// reference implementation matches it.
func normalizeLocal(local string) string {
	lowered := localVersionSeparators.ReplaceAllString(strings.ToLower(local), ".")

	segments := strings.Split(lowered, ".")
	for i, seg := range segments {
		if isASCIIDigits(seg) {
			segments[i] = strings.TrimLeft(seg, "0")
			if segments[i] == "" {
				// The segment was all zeros, which is the integer 0.
				segments[i] = "0"
			}
		}
	}
	return strings.Join(segments, ".")
}

// isASCIIDigits reports whether s is non-empty and every byte is an ASCII digit.
//
// Deliberately not unicode.IsDigit: PEP 440 says "entirely of ASCII digits", and
// admitting other Unicode digit forms here would accept labels the grammar
// rejects and hand strconv-shaped input to a numeric comparison.
func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isZero reports whether b is zero, as b.IsNull does, without its allocation.
func isZero(b part.BigInt) bool {
	bi := big.Int(b)
	return bi.Sign() == 0
}

// MustParse is like Parse but panics if the version cannot be parsed.
func MustParse(v string) Version {
	ver, err := Parse(v)
	if err != nil {
		panic(err)
	}
	return ver
}

// maxNumberDigits is the maximum number of digits in one number of a version.
// Python's int() has the same default limit (Python 3.11 and later), so
// packaging rejects longer numbers too. Without a limit, math/big uses
// quadratic memory: a number of 400,000 digits allocates 350 MB.
const maxNumberDigits = 4300

// numberTooLong reports whether the regex group name of a version, with the
// matched text m, holds a number of more than maxNumberDigits digits. A local
// segment counts only if it is all digits, because packaging keeps any other
// local segment as a string.
func numberTooLong(name, m string) bool {
	switch name {
	case "epoch", "pre_n", "post_n1", "post_n2", "dev_n":
		return len(m) > maxNumberDigits
	case "release", "local":
		// A segment is no longer than m, so a short m needs no split. This
		// skips the split for every real version: Parse is called often.
		if len(m) <= maxNumberDigits {
			return false
		}
		for _, seg := range localVersionSeparators.Split(m, -1) {
			if len(seg) > maxNumberDigits && isASCIIDigits(seg) {
				return true
			}
		}
	}
	return false
}

// maxSegments is the maximum number of release segments, and the maximum
// number of local segments, in a version. Real versions have a few. Without a
// limit, Parse makes one math/big number for each segment, and Compare pads
// and compares all of them: a 1 MB version of "1.1.1..." used 231 MB.
const maxSegments = 1024

// tooLong returns an error when v has a number of more than maxNumberDigits
// digits, or more than maxSegments release or local segments. It reads v
// once, before the regexp does. Then a very long number or a very long
// release stops quickly, and the regexp does not read it.
//
// tooLong returns an error only for a v that Parse rejects anyway: a digit
// run before the "+" is always a number, and an all-digit local segment is
// always a number. A digit run in a local segment that also has letters is
// text, not a number, so it has no limit.
func tooLong(v string) error {
	public, local, _ := strings.Cut(v, "+")

	// A dot between two digits separates two release segments. The other
	// dots of a version have a letter on one side, as in "1.0.post.1". So
	// this counts the dots of the release exactly, and text that is not a
	// version, such as a run of dots, does not get this error.
	dots, run := 0, 0
	for i := 0; i < len(public); i++ {
		c := public[i]
		if isDigit(c) {
			run++
			if run > maxNumberDigits {
				return fmt.Errorf("malformed version: %s: a number has more than %d digits", errtext.Cut(v), maxNumberDigits)
			}
			continue
		}
		run = 0
		if c == '.' && i > 0 && i+1 < len(public) && isDigit(public[i-1]) && isDigit(public[i+1]) {
			dots++
			if dots > maxSegments-1 {
				return errTooManySegments(v)
			}
		}
	}

	if local == "" {
		return nil
	}
	segments, run, allDigits := 1, 0, true
	for i := 0; i <= len(local); i++ {
		if i == len(local) || !isLocalChar(local[i]) {
			if allDigits && run > maxNumberDigits {
				return fmt.Errorf("malformed version: %s: a number has more than %d digits", errtext.Cut(v), maxNumberDigits)
			}
			// A separator counts only between two segments, so text that is
			// not a local label does not get this error.
			if i > 0 && i+1 < len(local) && isLocalSeparator(local[i]) && isLocalChar(local[i-1]) && isLocalChar(local[i+1]) {
				segments++
				if segments > maxSegments {
					return errTooManySegments(v)
				}
			}
			run, allDigits = 0, true
			continue
		}
		run++
		if local[i] < '0' || local[i] > '9' {
			allDigits = false
		}
	}
	return nil
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// isLocalChar reports whether c can be in a local segment.
func isLocalChar(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// isLocalSeparator reports whether c separates two local segments.
func isLocalSeparator(c byte) bool {
	return c == '.' || c == '_' || c == '-'
}

func errTooManySegments(v string) error {
	return fmt.Errorf("malformed version: %s: more than %d segments", errtext.Cut(v), maxSegments)
}

// MaxVersionLen is the maximum length, in bytes, of a version that Parse
// parses. Real versions are a few bytes. A version with every number at the
// 4,300-digit limit is about 30 KB, so it fits.
//
// The digit and segment limits do not limit the length: 1,024 segments of
// 4,300 digits are 4.4 MB, and the text of a local segment that has letters
// has no limit of its own. The time of the regular expression grows with the
// length, about 0.27 s for each MB.
const MaxVersionLen = 65_536 // 64 KiB

// Parse parses the given version and returns a new Version. It returns an
// error if a number in v has more than 4,300 digits, if v has more than
// 1,024 release segments or more than 1,024 local segments, or if v is
// longer than MaxVersionLen bytes.
//
// The digit and segment errors come first, so that a version that has both
// problems gets the error that names its cause. tooLong reads v once, and
// allocates nothing, so a long v costs little before the length error.
func Parse(v string) (Version, error) {
	return parse(v, MaxVersionLen)
}

// derivedMargin is how far past MaxVersionLen a derived version can go.
// postBase, publicVersion and earliestPreRelease re-parse a canonical form
// that is at most 2, 7 and 12 bytes longer than their input ("c" -> "rc0",
// "r" -> ".post0", added ".dev0"). See TestDerivedVersions_AtLengthLimit.
const derivedMargin = 64

// parseDerived parses s, which is derived from a Version that Parse accepted,
// with a length limit of MaxVersionLen+derivedMargin.
func parseDerived(s string) (Version, bool) {
	v, err := parse(s, MaxVersionLen+derivedMargin)
	if err != nil {
		return Version{}, false
	}
	return v, true
}

// parse is Parse with a length limit of maxLen bytes.
func parse(v string, maxLen int) (Version, error) {
	if err := tooLong(v); err != nil {
		return Version{}, err
	}
	if len(v) > maxLen {
		return Version{}, fmt.Errorf("malformed version: %s: longer than %d bytes", errtext.Cut(v), maxLen)
	}
	matches := versionRegex.FindStringSubmatch(v)
	if matches == nil {
		return Version{}, fmt.Errorf("malformed version: %s", errtext.Cut(v))
	}

	var epoch, preN, postN, devN part.BigInt
	var preL, postL, devL part.String
	var release []part.BigInt
	var local string
	var err error

	for i, name := range versionRegex.SubexpNames() {
		m := matches[i]
		if m == "" {
			continue
		}
		if numberTooLong(name, m) {
			return Version{}, fmt.Errorf("malformed version: %s: a number has more than %d digits", errtext.Cut(v), maxNumberDigits)
		}

		switch name {
		case "epoch":
			epoch, err = part.NewBigInt(m)
		case "release":
			for _, str := range strings.Split(m, ".") {
				val, err := part.NewBigInt(str)
				if err != nil {
					return Version{}, fmt.Errorf("error parsing version: %w", err)
				}

				release = append(release, val)
			}
		case "pre_l":
			preL = part.String(preReleaseAliases[strings.ToLower(m)])
		case "pre_n":
			preN, err = part.NewBigInt(m)
		case "post_l":
			postL = part.String(postReleaseAliases[strings.ToLower(m)])
		case "post_n1", "post_n2":
			// Ported from pypa/packaging src/packaging/version.py,
			// _parse_letter_version's implicit-post-release branch.
			// Pinned: see UpstreamPackagingSHA (L1141-L1144 at that commit).
			// https://github.com/pypa/packaging/blob/4eb0753dba8fcaaac8eb75463374e448f0931558/src/packaging/version.py#L1141-L1144
			if postL == "" {
				postL = "post"
			}
			postN, err = part.NewBigInt(m)
		case "dev_l":
			devL = part.String(strings.ToLower(m))
		case "dev_n":
			devN, err = part.NewBigInt(m)
		case "local":
			local = normalizeLocal(m)
		}
		if err != nil {
			return Version{}, fmt.Errorf("failed to parse version (%s): %w", errtext.Cut(v), err)
		}
	}

	pre := letterNumber{
		letter: preL,
		number: preN,
	}
	post := letterNumber{
		letter: postL,
		number: postN,
	}
	dev := letterNumber{
		letter: devL,
		number: devN,
	}

	// Pack the public version. A version with a local segment is not
	// packable, but its public version can be. See publicPackable.
	packed, publicPackable := packVersion(epoch, release, pre, post, dev, "")
	packable := publicPackable && local == ""

	return Version{
		epoch:    epoch,
		release:  release,
		pre:      pre,
		post:     post,
		dev:      dev,
		local:    local,
		key:      cmpkey(epoch, release, pre, post, dev, local),
		original: v,
		packed:   packed,
		packable: packable,

		publicPackable: publicPackable,
	}, nil
}

// Ported from pypa/packaging src/packaging/version.py's _cmpkey.
// Pinned: see UpstreamPackagingSHA (L1178 at that commit).
// https://github.com/pypa/packaging/blob/4eb0753dba8fcaaac8eb75463374e448f0931558/src/packaging/version.py#L1178
func cmpkey(epoch part.BigInt, release []part.BigInt, pre, post, dev letterNumber, local string) key {
	// Each segment that is absent becomes an infinity, and only a present one
	// is built as Parts: boxing a letter and a number into Parts allocates
	// three times, which Parse would pay for every absent segment of every
	// version and then throw away.
	k := key{
		epoch: epoch,
		local: part.NegativeInfinity,
	}

	// Remove trailing zeros. This is what part.Parts.Normalize does, without
	// boxing the zeros it removes or copying the slice a second time.
	n := len(release)
	for n > 0 && isZero(release[n-1]) {
		n--
	}
	k.release = part.BigIntSliceToParts(release[:n])

	// Ported from pypa/packaging src/packaging/version.py, _cmpkey's
	// dev-only / no-pre-release rank assignment.
	// Pinned: see UpstreamPackagingSHA (L1230-L1234 at that commit).
	// https://github.com/pypa/packaging/blob/4eb0753dba8fcaaac8eb75463374e448f0931558/src/packaging/version.py#L1230-L1234
	switch {
	case pre.isNull() && post.isNull() && !dev.isNull():
		k.pre = part.NegativeInfinity
	case pre.isNull():
		k.pre = part.Infinity
	default:
		k.pre = part.Parts{pre.letter, pre.number}
	}

	// Versions without a post segment should sort before those with one.
	if post.isNull() {
		k.post = part.NegativeInfinity
	} else {
		k.post = part.Parts{post.letter, post.number}
	}

	// Versions without a development segment should sort after those with one.
	if dev.isNull() {
		k.dev = part.Infinity
	} else {
		k.dev = part.Parts{dev.letter, dev.number}
	}

	// Versions with a local segment need that segment parsed to implement the sorting rules in PEP440.
	//   - Alpha numeric segments sort before numeric segments
	//   - Alpha numeric segments sort lexicographically
	//   - Numeric segments sort numerically
	//   - Shorter versions sort before longer versions when the prefixes match exactly
	if local != "" {
		var parts part.Parts
		for _, l := range strings.Split(local, ".") {
			if p, err := part.NewBigInt(l); err == nil {
				parts = append(parts, p)
			} else {
				parts = append(parts, part.NewPreString(l))
			}
		}
		k.local = parts
	}

	return k
}

// Compare compares this version to another version. This
// returns -1, 0, or 1 if this version is smaller, equal,
// or larger than the other version, respectively.
func (v Version) Compare(other Version) int {
	return compareVersions(&v, &other)
}

// compareVersions is Compare's whole implementation, on pointers. Version is
// a large struct (~392 bytes), so internal callers that already hold two
// Versions in a slice -- SortedVersions.Less above all, which sits inside
// sort's O(n log n) comparison loop -- go through this directly rather than
// copying both structs per comparison just to read a 33-byte packed key.
// It never writes through either pointer; that read-only property is what
// keeps a parsed Version safely shareable across goroutines (see padParts).
func compareVersions(v, other *Version) int {
	// The packed fast path: when both versions carry a packed key, a few
	// integer comparisons decide the whole ordering. The packed key is a
	// complete encoding of the comparison key for packable versions -- see
	// packed.go -- so this needs no fallback tie-break.
	if v.packable && other.packable {
		return v.packed.compare(other.packed)
	}

	// There is deliberately NO String()==String() equality fast path here.
	// It rendered both sides to fresh strings on every call -- two
	// bytes.Buffer round trips through fmt -- and with the packed path in
	// place it could only ever serve pairs where at least one side is
	// unpackable. For those pairs the key comparison below returns 0 for
	// exactly the same inputs, without the two allocations. Removing it was
	// measured alone (against go-pyresolver's resolver benchmark, production
	// snapshot) at 1.18-1.51x warm, and is pure simplification once the
	// packed key exists.

	// ⚠️ An uninitialized Version cannot go through key comparison at all. Its
	// key's pre/post/dev/local are NIL Part interfaces, and go-version's
	// Parts.IsAny ranges over the elements calling p.IsAny() with no nil check
	// (part/list.go:101), so merely asking whether the Parts is "any"
	// dereferences nil. That call sits at part/list.go:54, before any element
	// is compared, and only on the *argument* side -- which is exactly why
	// real.Compare(Version{}) crashed while Version{}.Compare(real) returned
	// -1 perfectly well. The asymmetry was the tell that this is not about
	// release lengths.
	//
	// Decide from the release segment instead. Parse cannot produce an empty
	// release, so an empty one means an uninitialized Version: it sorts below
	// every real version, and two of them are equal.
	switch {
	case len(v.release) == 0 && len(other.release) == 0:
		return 0
	case len(v.release) == 0:
		return -1
	case len(other.release) == 0:
		return 1
	}

	k1 := v.key
	k2 := other.key

	// Pad both release segments to the longer of the two, so an absent
	// trailing segment compares as zero and 1.2 equals 1.2.0.
	//
	// ⚠️ The second line padded k2 to its OWN length, which is a no-op, where
	// it means the longer of the two. For two parsed versions key.compare
	// tolerates the unequal lengths that left behind and still returns the
	// right answer -- verified across ten pairs with differing segment counts
	// in both directions -- so the defect was latent rather than wrong.
	//
	// It stopped being latent for a zero-value Version, whose release is nil:
	// real.Compare(Version{}) dereferenced a nil part and crashed while
	// Version{}.Compare(real) returned -1, because only the k1 side was ever
	// actually padded. That asymmetry is the tell.
	// ⚠️ padParts, not Parts.Padding. go-version v0.0.2's Parts.Normalize
	// reslices (ret = ret[:i]) leaving len < cap, and Parts.Padding appends
	// into that spare capacity IN PLACE -- so a by-value copy of a Version
	// shares a backing array with its original, and two goroutines comparing
	// copies of the same version race on it. Padding into a fresh slice makes
	// Compare read-only on both receivers, which is what lets a Version be
	// shared across goroutines.
	n := max(len(k1.release), len(k2.release))
	k1.release = padParts(k1.release, n)
	k2.release = padParts(k2.release, n)

	return k1.compare(k2)
}

// padParts returns parts extended with part.Zero to size elements, never
// writing through parts' own backing array. See the caller for why appending
// in place (Parts.Padding) is a data race.
func padParts(parts part.Parts, size int) part.Parts {
	if len(parts) >= size {
		return parts
	}
	padded := make(part.Parts, size)
	copy(padded, parts)
	for i := len(parts); i < size; i++ {
		padded[i] = part.Zero
	}
	return padded
}

// Equal tests if two versions are equal.
func (v Version) Equal(o Version) bool {
	return v.Compare(o) == 0
}

// GreaterThan tests if this version is greater than another version.
func (v Version) GreaterThan(o Version) bool {
	return v.Compare(o) > 0
}

// GreaterThanOrEqual tests if this version is greater than or equal to another version.
func (v Version) GreaterThanOrEqual(o Version) bool {
	return v.Compare(o) >= 0
}

// LessThan tests if this version is less than another version.
func (v Version) LessThan(o Version) bool {
	return v.Compare(o) < 0
}

// LessThanOrEqual tests if this version is less than or equal to another version.
func (v Version) LessThanOrEqual(o Version) bool {
	return v.Compare(o) <= 0
}

// String returns the full version string included pre-release
// and metadata information.
func (v Version) String() string {
	var buf [64]byte
	return string(v.appendString(buf[:0], len(v.release)))
}

// appendString appends v.String() to b, with only the first n release
// segments. String passes all of them, and trimmedRelease passes fewer.
//
// It writes each number with strconv when it fits a uint64, so it allocates
// only when b is too small. newSpecifier uses it to compare an operand with
// its canonical form without an allocation.
func (v Version) appendString(b []byte, n int) []byte {
	// Epoch
	if v.epoch.Compare(part.Zero) == 1 {
		b = appendBigInt(b, v.epoch)
		b = append(b, '!')
	}

	// Release segment
	//
	// ⚠️ A zero-value Version has no release segments, and indexing release[0]
	// unconditionally made every rendering path panic on one. Parse cannot
	// produce an empty release -- the grammar requires `[0-9]+` -- so an empty
	// one always means an uninitialized Version is being rendered, and the
	// empty string cannot collide with any version Parse accepts.
	//
	// A panicking String method is worse than most panics, because fmt
	// *recovers* it: `fmt.Errorf("%s", v)` yields a message containing
	// "%!s(PANIC=String method: ...)" and reports no error, so the bug is
	// swallowed at exactly the call sites most likely to hit it. A direct call
	// crashes instead. (Compare() historically called String() as its fast
	// path, which is how this one line once made all six comparison methods
	// panic as well; that fast path is gone, but the guard here still matters
	// for every direct rendering call.)
	for i, r := range v.release[:n] {
		if i > 0 {
			b = append(b, '.')
		}
		b = appendBigInt(b, r)
	}

	// Pre-release
	if !v.pre.isNull() {
		b = append(b, v.pre.letter...)
		b = appendBigInt(b, v.pre.number)
	}

	// Post-release
	if !v.post.isNull() {
		b = append(b, ".post"...)
		b = appendBigInt(b, v.post.number)
	}

	// Development release
	if !v.dev.isNull() {
		b = append(b, ".dev"...)
		b = appendBigInt(b, v.dev.number)
	}

	// Local version segment
	if v.local != "" {
		b = append(b, '+')
		b = append(b, v.local...)
	}

	return b
}

// appendBigInt appends the decimal form of x to b, as x.String() does.
func appendBigInt(b []byte, x part.BigInt) []byte {
	bi := big.Int(x)
	if bi.IsUint64() {
		return strconv.AppendUint(b, bi.Uint64(), 10)
	}
	return bi.Append(b, 10)
}

// BaseVersion returns the base version
func (v Version) BaseVersion() string {
	var buf bytes.Buffer

	// Epoch
	if v.epoch.Compare(part.Zero) == 1 {
		fmt.Fprintf(&buf, "%s!", v.epoch.String())
	}

	// Release segment. See String() for why an empty release is rendered as
	// nothing rather than indexed into.
	writeRelease(&buf, v.release)

	return buf.String()
}

// writeRelease renders a dot-joined release segment, or nothing at all when
// there are no segments. Shared by String and BaseVersion so the two cannot
// drift on the empty case, which is how only one of them getting a guard would
// leave the other panicking.
func writeRelease(buf *bytes.Buffer, release []part.BigInt) {
	for i, r := range release {
		if i > 0 {
			buf.WriteByte('.')
		}
		buf.WriteString(r.String())
	}
}

// Original returns the original parsed version as-is, including any
// potential whitespace, `v` prefix, etc.
func (v Version) Original() string {
	return v.original
}

// Local returns the local version
func (v Version) Local() string {
	return v.local
}

// Public returns the public version
func (v Version) Public() string {
	return strings.SplitN(v.String(), "+", 2)[0]
}

// publicVersion returns the version without its local segment, as
// Parse(v.Public()) does. A version with no local segment is its own public
// version, so publicVersion returns it without the parse. ok is false for a
// zero-value Version, which has no public version.
func (v Version) publicVersion() (Version, bool) {
	if v.local == "" && len(v.release) > 0 {
		return v, true
	}
	return parseDerived(v.Public())
}

// IsPreRelease reports whether this is a pre-release: it has a pre-release
// segment (a1, b2, rc3) or a dev segment.
//
// ⚠️ This is a property of the version, and nothing else may override it. A
// pre-release policy (see PreReleases) decides whether a pre-release is
// *offered* as a candidate; it does not make a pre-release stop being one. An
// earlier version of this package let WithPreRelease(true) flip this method to
// false, which silently disabled the operator-level guards in the comparison
// functions below and made `<2` match `2.0.dev1` — a result pypa/packaging
// 26.2 rejects under every pre-release policy.
func (v Version) IsPreRelease() bool {
	return !v.pre.isNull() || !v.dev.isNull()
}

// postBase returns the version this one is a post-release of: the same version
// with its post, dev and local segments dropped. Ported from pypa/packaging
// 26.2's _post_base.
//
//	1.0.post1       -> 1.0
//	1.0a1.post0     -> 1.0a1
//	1.0.post0.dev1  -> 1.0
//
// It is derived by re-parsing the rendered prefix rather than by editing the
// struct, because the comparison key is precomputed at Parse time and a
// hand-edited copy would carry a key describing the version it used to be.
func (v Version) postBase() (Version, bool) {
	var buf bytes.Buffer
	if v.epoch.Compare(part.Zero) == 1 {
		fmt.Fprintf(&buf, "%s!", v.epoch)
	}
	writeRelease(&buf, v.release)
	if !v.pre.isNull() {
		fmt.Fprintf(&buf, "%s%s", v.pre.letter, v.pre.number)
	}
	return parseDerived(buf.String())
}

// earliestPreRelease returns the earliest pre-release of this version: the same
// version with dev set to 0 and the local segment dropped. Ported from
// pypa/packaging 26.2's _earliest_prerelease.
//
//	1.2         -> 1.2.dev0
//	1.2.post1   -> 1.2.post1.dev0
//
// It is the lower bound of "a pre-release of V", which is what PEP 440's "<V
// MUST NOT allow a pre-release of the specified version" actually means. See
// specifierLessThan.
func (v Version) earliestPreRelease() (Version, bool) {
	var buf bytes.Buffer
	if v.epoch.Compare(part.Zero) == 1 {
		fmt.Fprintf(&buf, "%s!", v.epoch)
	}
	writeRelease(&buf, v.release)
	if !v.pre.isNull() {
		fmt.Fprintf(&buf, "%s%s", v.pre.letter, v.pre.number)
	}
	if !v.post.isNull() {
		fmt.Fprintf(&buf, ".post%s", v.post.number)
	}
	buf.WriteString(".dev0")
	return parseDerived(buf.String())
}

// trimmedRelease renders the version like String, but with trailing zero
// components dropped from the release segment (always keeping at least one),
// which is the canonical form upstream's canonicalize_version produces via
// _TrimmedRelease. Used by Specifier equality.
func (v Version) trimmedRelease() string {
	var buf [64]byte
	return string(v.appendString(buf[:0], v.trimmedLen()))
}

// trimmedLen returns the number of release segments that trimmedRelease
// writes: all of them, less the trailing zeros, but at least one.
func (v Version) trimmedLen() int {
	i := len(v.release)
	for i > 1 && isZero(v.release[i-1]) {
		i--
	}
	return i
}

// IsPostRelease returns if it is a post-release
func (v Version) IsPostRelease() bool {
	return !v.post.isNull()
}

type SortedVersions []Version

func (s SortedVersions) Len() int {
	return len(s)
}
func (s SortedVersions) Less(i, j int) bool {
	// Compare through pointers: this sits inside sort's comparison loop, and
	// going through the value-receiver methods would copy four ~392-byte
	// structs per comparison to read 33 bytes of packed key.
	return compareVersions(&s[i], &s[j]) < 0
}
func (s SortedVersions) Swap(i, j int) {
	s[i], s[j] = s[j], s[i]
}
