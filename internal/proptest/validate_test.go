// SPDX-License-Identifier: Apache-2.0 OR MIT

// Properties of the name validators and of the error-text escaping. They
// check that the validators agree with the PEP 508 parser, and that no
// control character gets into an error message.

package proptest

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"

	"github.com/posit-dev/go-python-packaging/extras"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/packagename"
	"github.com/posit-dev/go-python-packaging/requirement"
)

// nameLike generates short strings of name characters, with the separators
// often at the start and the end, where the rules differ.
func nameLike() *rapid.Generator[string] {
	return rapid.StringOfN(rapid.SampledFrom([]rune("aZ09._-")), 1, 8, -1)
}

// A name that packagename.Validate accepts is a requirement by itself, and
// Parse keeps it as written. A name that Parse reads in full is valid, except
// for one known difference: like pypa/packaging, whose name pattern ends with
// "\b", Parse accepts a name that ends in "_", such as "a_". PEP 508 and
// Validate do not.
func TestProperty_ProjectNameValidateAgreesWithParse(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		name := nameLike().Draw(t, "name")
		valid := packagename.Validate(name) == nil

		r, err := requirement.Parse(name)
		parsedWhole := err == nil && r.Name == name
		if parsedWhole && !valid && strings.HasSuffix(name, "_") {
			return
		}
		if valid != parsedWhole {
			t.Fatalf("packagename.Validate(%q) valid=%v, but Parse gave %+v, %v", name, valid, r, err)
		}
		if valid {
			if err := r.Validate(); err != nil {
				t.Fatalf("Validate of %q: %v", name, err)
			}
		}
	})
}

// An extra that extras.Validate accepts parses in a requirement, and Parse
// returns it normalized. An extra that Validate rejects does not parse, except
// an extra that ends in "_", for the reason given for project names above.
func TestProperty_ExtraValidateAgreesWithParse(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		extra := nameLike().Draw(t, "extra")
		valid := extras.Validate(extra) == nil

		r, err := requirement.Parse("foo[" + extra + "]")
		if err == nil && !valid && strings.HasSuffix(extra, "_") {
			return
		}
		if valid != (err == nil) {
			t.Fatalf("extras.Validate(%q) valid=%v, but Parse gave %v", extra, valid, err)
		}
		if valid && (len(r.Extras) != 1 || r.Extras[0] != extras.Normalize(extra)) {
			t.Fatalf("Parse(foo[%s]) extras = %q, want [%q]", extra, r.Extras, extras.Normalize(extra))
		}
	})
}

// anyText generates strings of any bytes, including invalid UTF-8, mixed with
// control characters and printable runes.
func anyText() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.String(),
		rapid.Map(rapid.SliceOf(rapid.Byte()), func(b []byte) string { return string(b) }),
		rapid.StringOf(rapid.SampledFrom([]rune("a \u00e9\x00\x1b\x7f\u0085\u009b\u2028\ufffd\t\n"))),
		// ASCII only: Escape checks ASCII text byte by byte, before it looks
		// at any rune.
		rapid.StringOf(rapid.SampledFrom([]rune("a \x00\x1b\x7f\t"))),
	)
}

// checkPrintable fails when s is not valid UTF-8 or has a rune that is not
// printable. strconv.IsPrint is false for control characters and for all
// whitespace except the ASCII space.
func checkPrintable(t *rapid.T, what, in, s string) {
	if !utf8.ValidString(s) {
		t.Fatalf("%s(%q) = %q is not valid UTF-8", what, in, s)
	}
	for _, r := range s {
		if !strconv.IsPrint(r) {
			t.Fatalf("%s(%q) = %q has the rune %U", what, in, s, r)
		}
	}
}

// Escape and Cut never return a control character or invalid UTF-8, so input
// in an error message cannot change a terminal or a log. Escape returns a
// printable string as it is.
func TestProperty_ErrorTextIsPrintable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := anyText().Draw(t, "s")
		// Cut cuts only a string longer than errtext.MaxLen, so repeat s
		// past it some of the time.
		if s != "" && rapid.Bool().Draw(t, "long") {
			s = strings.Repeat(s, errtext.MaxLen/len(s)+2)
		}
		esc := errtext.Escape(s)
		checkPrintable(t, "Escape", s, esc)
		checkPrintable(t, "Cut", s, errtext.Cut(s))

		printable := utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) < 0
		if printable && esc != s {
			t.Fatalf("Escape(%q) = %q, want the input", s, esc)
		}
	})
}
