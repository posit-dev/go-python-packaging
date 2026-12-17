// SPDX-License-Identifier: Apache-2.0 OR MIT

// Properties of the name validators: they agree with the PEP 508 parser.

package proptest

import (
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/posit-dev/go-python-packaging/extras"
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
