// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// canonicalSPDXSimple validates one simple expression and returns its
// canonical spelling. Each row gives the result for the License-Expression
// rules and for the free-form License rules. "" means that the word is not
// valid.
func TestCanonicalSPDXSimple(t *testing.T) {
	tests := []struct {
		word     string
		expr     string // with spdxExpressionField
		freeForm string // with spdxFreeFormField
	}{
		// A current identifier, matched without regard to ASCII case.
		{"MIT", "MIT", "MIT"},
		{"mit", "MIT", "MIT"},
		{"APACHE-2.0", "Apache-2.0", "Apache-2.0"},
		{"GPL-2.0-only", "GPL-2.0-only", "GPL-2.0-only"},

		// A deprecated identifier is valid only in License-Expression, and
		// is not changed to a current one.
		{"GPL-3.0", "GPL-3.0", ""},
		{"lgpl-2.1", "LGPL-2.1", ""},

		// "+" with an X-or-later identifier gives that identifier, with both
		// rules. "GPL-2.0+" is also a deprecated identifier of its own.
		{"GPL-2.0+", "GPL-2.0-or-later", "GPL-2.0-or-later"},
		{"lgpl-2.1+", "LGPL-2.1-or-later", "LGPL-2.1-or-later"},
		{"GPL-2.0-or-later+", "GPL-2.0-or-later", "GPL-2.0-or-later"},

		// "+" without an X-or-later identifier stays "+" in
		// License-Expression, and is not valid in the free-form field.
		{"GPL-2.0-only+", "GPL-2.0-only+", ""},
		{"apache-2.0+", "Apache-2.0+", ""},
		{"eCos-2.0+", "eCos-2.0+", ""}, // a deprecated identifier

		// "+" needs a known identifier before it, and only one "+".
		{"+", "", ""},
		{"MIT++", "", ""},
		{"Totally-Bogus-1.0+", "", ""},

		// A reference is valid only in License-Expression. Its prefixes get
		// the canonical case, and the rest is kept as written.
		{"LicenseRef-Proprietary", "LicenseRef-Proprietary", ""},
		{"licenseref-Foo.1", "LicenseRef-Foo.1", ""},
		{"DocumentRef-a:LicenseRef-b", "DocumentRef-a:LicenseRef-b", ""},
		{"documentref-a:licenseref-b", "DocumentRef-a:LicenseRef-b", ""},

		// A reference with an empty or bad idstring, or with "+".
		{"LicenseRef-", "", ""},
		{"LicenseRef-a_b", "", ""},
		{"LicenseRef-x+", "", ""},
		{"DocumentRef-x", "", ""},
		{"DocumentRef-:LicenseRef-y", "", ""},
		{"DocumentRef-x:LicenseRef-", "", ""},
		{"DocumentRef-x:MIT", "", ""},
		{"DocumentRef-../x:LicenseRef-y", "", ""},

		// Not an identifier.
		{"", "", ""},
		{"Totally-Bogus-1.0", "", ""},
		{"MİT", "", ""},          // a non-ASCII letter
		{"MIT-or-later", "", ""}, // SPDX has no such identifier
		// An exception identifier is not a license.
		{"Classpath-exception-2.0", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.word, func(t *testing.T) {
			for _, r := range []struct {
				name  string
				rules spdxRules
				want  string
			}{
				{"License-Expression", spdxExpressionField, tt.expr},
				{"free-form", spdxFreeFormField, tt.freeForm},
			} {
				got, ok := canonicalSPDXSimple(tt.word, r.rules)
				assert.Equal(t, r.want != "", ok, "%s: ok", r.name)
				assert.Equal(t, r.want, got, "%s: term", r.name)
			}
		})
	}
}

// Each field of spdxRules controls one kind of term, and only that kind.
func TestCanonicalSPDXSimple_EachRule(t *testing.T) {
	tests := []struct {
		rules spdxRules
		word  string
		want  string
	}{
		{spdxRules{allowRefs: true}, "LicenseRef-x", "LicenseRef-x"},
		{spdxRules{allowRefs: true}, "GPL-3.0", ""},
		{spdxRules{allowRefs: true}, "MIT+", ""},

		{spdxRules{allowDeprecated: true}, "GPL-3.0", "GPL-3.0"},
		{spdxRules{allowDeprecated: true}, "LicenseRef-x", ""},
		{spdxRules{allowDeprecated: true}, "MIT+", ""},

		{spdxRules{allowPlus: true}, "MIT+", "MIT+"},
		{spdxRules{allowPlus: true}, "LicenseRef-x", ""},
		// The base of "X+" must still pass the other rules.
		{spdxRules{allowPlus: true}, "eCos-2.0+", ""},
		{spdxRules{allowPlus: true, allowDeprecated: true}, "eCos-2.0+", "eCos-2.0+"},
	}
	for _, tt := range tests {
		got, ok := canonicalSPDXSimple(tt.word, tt.rules)
		assert.Equal(t, tt.want != "", ok, "%+v %q: ok", tt.rules, tt.word)
		assert.Equal(t, tt.want, got, "%+v %q: term", tt.rules, tt.word)
	}
}
