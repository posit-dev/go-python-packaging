// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import (
	"strconv"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
)

func TestParseSPDXExpression(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		// Empty and whitespace
		{"empty string", "", nil},
		{"whitespace only", "   ", nil},

		// Simple identifiers
		{"single identifier", "MIT", []string{"MIT"}},
		{"single identifier with whitespace", "  MIT  ", []string{"MIT"}},
		{"identifier with version", "GPL-2.0-only", []string{"GPL-2.0-only"}},
		{"identifier with dots", "BSD-3-Clause", []string{"BSD-3-Clause"}},
		{"Apache license", "Apache-2.0", []string{"Apache-2.0"}},

		// Or-later (+) suffix
		{"or-later suffix converts to -or-later", "GPL-2.0+", []string{"GPL-2.0-or-later"}},
		{"LGPL or-later", "LGPL-2.1+", []string{"LGPL-2.1-or-later"}},
		{"already has -or-later suffix", "GPL-3.0-or-later", []string{"GPL-3.0-or-later"}},

		// OR expressions - disjunctive
		{"two licenses with OR", "MIT OR Apache-2.0", []string{"MIT", "Apache-2.0"}},
		{"three licenses with OR", "MIT OR Apache-2.0 OR BSD-3-Clause", []string{"MIT", "Apache-2.0", "BSD-3-Clause"}},
		{"OR is case-sensitive but we accept lowercase", "MIT or Apache-2.0", []string{"MIT", "Apache-2.0"}},

		// AND expressions - conjunctive
		{"two licenses with AND", "MIT AND Apache-2.0", []string{"MIT", "Apache-2.0"}},
		{"three licenses with AND", "MIT AND Apache-2.0 AND BSD-3-Clause", []string{"MIT", "Apache-2.0", "BSD-3-Clause"}},
		{"AND is case-sensitive but we accept lowercase", "MIT and Apache-2.0", []string{"MIT", "Apache-2.0"}},

		// WITH expressions - exceptions
		{"license with exception", "GPL-2.0-only WITH Classpath-exception-2.0", []string{"GPL-2.0-only WITH Classpath-exception-2.0"}},
		{"GPL-3.0 with exception", "GPL-3.0-or-later WITH Bison-exception-2.2", []string{"GPL-3.0-or-later WITH Bison-exception-2.2"}},
		{"WITH is case-sensitive but we accept lowercase", "GPL-2.0-only with classpath-exception-2.0", []string{"GPL-2.0-only WITH Classpath-exception-2.0"}},

		// Mixed expressions
		{"AND and OR mixed", "MIT AND Apache-2.0 OR GPL-3.0-only", []string{"MIT", "Apache-2.0", "GPL-3.0-only"}},
		{"OR with exception", "MIT OR GPL-3.0-only WITH Classpath-exception-2.0", []string{"MIT", "GPL-3.0-only WITH Classpath-exception-2.0"}},

		// Parentheses
		{"parentheses around single license", "(MIT)", []string{"MIT"}},
		{"parentheses around OR expression", "(MIT OR Apache-2.0)", []string{"MIT", "Apache-2.0"}},
		{"nested parentheses", "((MIT OR Apache-2.0) AND BSD-3-Clause)", []string{"MIT", "Apache-2.0", "BSD-3-Clause"}},
		{"complex nested expression", "(MIT AND Apache-2.0) OR (GPL-2.0-only AND BSD-3-Clause)", []string{"MIT", "Apache-2.0", "GPL-2.0-only", "BSD-3-Clause"}},
		{"precedence override with parens", "LGPL-2.1-only OR (MIT AND BSD-2-Clause)", []string{"LGPL-2.1-only", "MIT", "BSD-2-Clause"}},

		// LicenseRef
		{"LicenseRef custom license", "LicenseRef-Proprietary", []string{"LicenseRef-Proprietary"}},
		{"LicenseRef with numbers", "LicenseRef-Company-1.0", []string{"LicenseRef-Company-1.0"}},
		{"LicenseRef with standard license", "MIT OR LicenseRef-Company-License", []string{"MIT", "LicenseRef-Company-License"}},

		// DocumentRef:LicenseRef
		{"DocumentRef with LicenseRef", "DocumentRef-ext:LicenseRef-custom", []string{"DocumentRef-ext:LicenseRef-custom"}},

		// Deduplication
		{"duplicate licenses are deduplicated", "MIT AND MIT", []string{"MIT"}},
		{"duplicates across OR branches", "MIT OR MIT OR Apache-2.0", []string{"MIT", "Apache-2.0"}},

		// Real-world examples
		{"numpy-style expression", "BSD-3-Clause", []string{"BSD-3-Clause"}},
		{"dual-license expression", "Apache-2.0 OR MIT", []string{"Apache-2.0", "MIT"}},
		{"requests-style", "Apache-2.0", []string{"Apache-2.0"}},
		{"GPL with exception (common pattern)", "GPL-2.0-or-later WITH Bison-exception-2.2", []string{"GPL-2.0-or-later WITH Bison-exception-2.2"}},
		{"complex real-world", "(Apache-2.0 OR MIT) AND BSD-3-Clause", []string{"Apache-2.0", "MIT", "BSD-3-Clause"}},

		// Edge cases
		{"extra whitespace", "  MIT   OR   Apache-2.0  ", []string{"MIT", "Apache-2.0"}},
		{"mixed case operators", "MIT Or Apache-2.0", []string{"MIT", "Apache-2.0"}},

		// Non-ASCII (Unicode) whitespace separators must split like ASCII spaces.
		// NBSP (U+00A0) is multi-byte in UTF-8, so a byte-wise tokenizer would
		// misread it and fail to split the expression.
		{"NBSP-separated OR expression", "MIT OR Apache-2.0", []string{"MIT", "Apache-2.0"}},
		{"NBSP-separated AND expression", "MIT AND Apache-2.0", []string{"MIT", "Apache-2.0"}},
		{"ideographic-space-separated OR expression", "MIT　OR　Apache-2.0", []string{"MIT", "Apache-2.0"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ParseSPDXExpression(tc.in))
		})
	}
}

// An expression longer than MaxExpressionLen gives nil. Before, 32 MB of "("
// made a token for each one and used 1.74 GB.
func TestParseSPDXExpression_LengthLimit(t *testing.T) {
	pad := MaxExpressionLen - len("MIT OR") - len("0BSD")
	atLimit := "MIT OR" + strings.Repeat(" ", pad) + "0BSD"
	assert.Equal(t, []string{"MIT", "0BSD"}, ParseSPDXExpression(atLimit))
	assert.Nil(t, ParseSPDXExpression("MIT OR"+strings.Repeat(" ", pad+1)+"0BSD"))
	// Surrounding whitespace does not count.
	assert.Equal(t, []string{"MIT", "0BSD"}, ParseSPDXExpression("  "+atLimit+"\n"))

	parens := strings.Repeat("(", 32<<20)
	// The bound is loose because CheckMaxBytes also counts the allocations of
	// other goroutines. Without the limit, this allocated more than 1 GB.
	allocbudget.CheckMaxBytes(t, 1<<20, func() {
		assert.Nil(t, ParseSPDXExpression(parens))
	})
}

// Parentheses separate tokens but are not tokens, so nested expressions give
// the same identifiers as before.
func TestParseSPDXExpression_ParenthesesSeparate(t *testing.T) {
	assert.Equal(t, []string{"MIT", "Apache-2.0", "BSD-3-Clause"},
		ParseSPDXExpression("((MIT)OR(Apache-2.0))AND(BSD-3-Clause)"))
	assert.Nil(t, ParseSPDXExpression(strings.Repeat("(", 1000)))
}

// An expression that is not valid gives nil, as an empty one does, so Names
// and Types use the next tier. Each of these returned identifiers before.
func TestParseSPDXExpression_Invalid(t *testing.T) {
	for _, in := range []string{
		// An exception that SPDX does not publish. Commons-Clause is a
		// restriction; reporting plain MIT would state the opposite.
		"MIT WITH Commons-Clause",
		"MIT with restrictions",
		"MIT WITH",
		"MIT WITH Classpath-exception-2.0 WITH LLVM-exception",
		"(MIT) WITH Classpath-exception-2.0",
		// Syntax.
		"MIT AND",
		"OR MIT",
		") OR ( MIT",
		"(MIT",
		"MIT)",
		"MIT Apache-2.0",
		"()",
		"MIT AND AND Apache-2.0",
		// Unknown identifiers.
		"Totally-Bogus-1.0",
		"MIT OR Totally-Bogus-1.0",
		"+",
		// LicenseRef and DocumentRef with an empty or bad idstring.
		"LicenseRef-<script>alert(1)</script>",
		"LicenseRef-",
		"LicenseRef-a_b",
		"LicenseRef-x+",
		"DocumentRef-../../x:LicenseRef-y",
		"DocumentRef-:LicenseRef-y",
		"DocumentRef-x:LicenseRef-",
		"DocumentRef-x",
		// DocumentRef without a LicenseRef after the ":".
		"DocumentRef-x:Foo",
		"DocumentRef-x:MIT",
		// Nesting deeper than the limit.
		strings.Repeat("(", 33) + "MIT" + strings.Repeat(")", 33),
	} {
		t.Run(in, func(t *testing.T) {
			assert.Nil(t, ParseSPDXExpression(in))
		})
	}
}

// Identifiers are canonicalized: matched without regard to case and returned
// in the spelling SPDX publishes, then deduplicated.
func TestParseSPDXExpression_Canonical(t *testing.T) {
	cases := []struct{ in, want string }{
		{"mit", "MIT"},
		{"APACHE-2.0", "Apache-2.0"},
		{"licenseref-Foo.1", "LicenseRef-Foo.1"},
		{"documentref-a:licenseref-b", "DocumentRef-a:LicenseRef-b"},
		{"gpl-2.0-only WITH CLASSPATH-EXCEPTION-2.0", "GPL-2.0-only WITH Classpath-exception-2.0"},
		// "+" gives the -or-later id when SPDX has one. See
		// TestParseSPDXExpression_OrLater.
		{"GPL-2.0-or-later+", "GPL-2.0-or-later"},
		{"apache-2.0+", "Apache-2.0+"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			assert.Equal(t, []string{tc.want}, ParseSPDXExpression(tc.in))
		})
	}
	assert.Equal(t, []string{"MIT"}, ParseSPDXExpression("MIT OR mit"))
	nested := strings.Repeat("(", 32) + "MIT" + strings.Repeat(")", 32)
	assert.Equal(t, []string{"MIT"}, ParseSPDXExpression(nested))
}

// hasSuffixFold is strings.HasSuffix with ASCII letters matched in any case.
// Only A-Z and a-z fold: other bytes, such as "@" and "`" (which differ by
// the same 0x20 as a letter and its capital), and non-ASCII letters must
// match exactly.
func TestHasSuffixFold(t *testing.T) {
	tests := []struct {
		name, s, suffix string
		want            bool
	}{
		// Matches.
		{name: "same text", s: "-or-later", suffix: "-or-later", want: true},
		{name: "lower case", s: "GPL-2.0-or-later", suffix: "-or-later", want: true},
		{name: "upper case", s: "GPL-2.0-OR-LATER", suffix: "-or-later", want: true},
		{name: "mixed case", s: "gpl-2.0-Or-LaTeR", suffix: "-or-later", want: true},
		{name: "upper-case suffix", s: "gpl-2.0-or-later", suffix: "-OR-LATER", want: true},
		{name: "empty suffix", s: "MIT", suffix: "", want: true},
		{name: "both empty", s: "", suffix: "", want: true},
		{name: "digits and punctuation match exactly", s: "Apache-2.0", suffix: "-2.0", want: true},

		// No match.
		{name: "suffix not at the end", s: "GPL-2.0-or-later+", suffix: "-or-later", want: false},
		{name: "one letter differs", s: "GPL-2.0-or-latex", suffix: "-or-later", want: false},
		{name: "no hyphen", s: "GPL-2.0or-later", suffix: "-or-later", want: false},
		{name: "s shorter than suffix", s: "or-later", suffix: "-or-later", want: false},
		{name: "empty s", s: "", suffix: "a", want: false},
		{name: "digit differs", s: "Apache-2.0", suffix: "-2.1", want: false},
		{name: "@ is not a capital `", s: "a@", suffix: "`", want: false},
		{name: "[ is not a capital {", s: "a[", suffix: "{", want: false},
		{name: "Kelvin sign is not k", s: "ab\u212a", suffix: "k", want: false},
		{name: "non-ASCII letters do not fold", s: "ab\u00e9", suffix: "\u00c9", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasSuffixFold(tt.s, tt.suffix), "hasSuffixFold(%q, %q)", tt.s, tt.suffix)
		})
	}
}

// "X+" gives the X-or-later identifier when SPDX has one. Otherwise
// License-Expression keeps "X+", as pypa/packaging does, and the free-form
// License field gives no type. Before, "X+" gave X, so "GPL-2.0-only+" gave
// "GPL-2.0-only", the opposite of what it says.
func TestParseSPDXExpression_OrLater(t *testing.T) {
	cases := []struct {
		in string
		// want is the result of ParseSPDXExpression.
		want []string
		// wantFreeForm is the result of typesFromLicenseText.
		wantFreeForm []string
	}{
		// SPDX has an X-or-later identifier.
		{"GPL-2.0+", []string{"GPL-2.0-or-later"}, []string{"GPL-2.0-or-later"}},
		{"lgpl-2.1+", []string{"LGPL-2.1-or-later"}, []string{"LGPL-2.1-or-later"}},
		{"GPL-2.0-or-later+", []string{"GPL-2.0-or-later"}, []string{"GPL-2.0-or-later"}},
		// The "-or-later" suffix is matched in any case, as the identifier
		// is. Before, these kept the "+", and the free-form field gave no
		// type.
		{"GPL-2.0-OR-LATER+", []string{"GPL-2.0-or-later"}, []string{"GPL-2.0-or-later"}},
		{"gpl-2.0-Or-Later+", []string{"GPL-2.0-or-later"}, []string{"GPL-2.0-or-later"}},

		// SPDX has no X-or-later identifier.
		{"GPL-2.0-only+", []string{"GPL-2.0-only+"}, nil},
		{"Apache-2.0+", []string{"Apache-2.0+"}, nil},
		{"mit+", []string{"MIT+"}, nil},
		{"MIT+ OR Apache-2.0", []string{"MIT+", "Apache-2.0"}, nil},
		{"MIT OR MIT+", []string{"MIT", "MIT+"}, nil},
		{"GPL-2.0-only+ WITH Classpath-exception-2.0", []string{"GPL-2.0-only+ WITH Classpath-exception-2.0"}, nil},
		// A deprecated identifier. The free-form field rejects it anyway.
		{"eCos-2.0+", []string{"eCos-2.0+"}, nil},

		// Not valid.
		{"+", nil, nil},
		{"MIT++", nil, nil},
		{"Totally-Bogus-1.0+", nil, nil},
		{"LicenseRef-x+", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			assert.Equal(t, tc.want, ParseSPDXExpression(tc.in), "ParseSPDXExpression")
			assert.Equal(t, tc.wantFreeForm, typesFromLicenseText(tc.in), "typesFromLicenseText")

			wantTypes := tc.wantFreeForm
			if wantTypes == nil {
				wantTypes = []string{LicenseUnknown}
			}
			assert.Equal(t, wantTypes, Types("", nil, tc.in), "Types with only the License field")
		})
	}
}

// Like pypa/packaging, License-Expression accepts deprecated SPDX identifiers
// and returns them in SPDX spelling. It does not change one to a current
// identifier, because no current identifier means the same.
func TestParseSPDXExpression_Deprecated(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"GPL-3.0", []string{"GPL-3.0"}},
		{"lgpl-2.1", []string{"LGPL-2.1"}},
		{"MIT OR GPL-2.0", []string{"MIT", "GPL-2.0"}},
		{"wxWindows AND eCos-2.0", []string{"wxWindows", "eCos-2.0"}},
		{"GPL-2.0-with-classpath-exception", []string{"GPL-2.0-with-classpath-exception"}},
		// A deprecated exception, and a deprecated license with a current one.
		{"LGPL-2.1-only WITH nokia-qt-exception-1.1", []string{"LGPL-2.1-only WITH Nokia-Qt-exception-1.1"}},
		{"GPL-2.0 WITH Classpath-exception-2.0", []string{"GPL-2.0 WITH Classpath-exception-2.0"}},
		// A deprecated id that ends in "+" gives the current -or-later id, as
		// before.
		{"GPL-2.0+", []string{"GPL-2.0-or-later"}},
		{"lgpl-3.0+", []string{"LGPL-3.0-or-later"}},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			assert.Equal(t, tc.want, ParseSPDXExpression(tc.in))
		})
	}
}

// The free-form License field does not accept a LicenseRef or DocumentRef
// term, alone or in an expression: a reference names no license that this
// module can recognize. License-Expression accepts the same values.
func TestTypesFromLicenseText_RejectsRefs(t *testing.T) {
	for _, in := range []string{
		"LicenseRef-Proprietary",
		"MIT OR LicenseRef-Proprietary",
		"DocumentRef-ext:LicenseRef-custom",
	} {
		t.Run(in, func(t *testing.T) {
			assert.Nil(t, typesFromLicenseText(in))
			assert.Equal(t, []string{LicenseUnknown}, Types("", nil, in))
			assert.NotNil(t, ParseSPDXExpression(in))
		})
	}
}

// The free-form License field does not accept a deprecated identifier, alone
// or in an expression: "GPL-3.0" does not say whether "or later" applies.
func TestTypesFromLicenseText_RejectsDeprecated(t *testing.T) {
	for _, in := range []string{
		"GPL-3.0",
		"lgpl-2.1",
		"MIT OR GPL-2.0",
		"LGPL-2.1-only WITH Nokia-Qt-exception-1.1",
	} {
		t.Run(in, func(t *testing.T) {
			assert.Nil(t, typesFromLicenseText(in))
		})
	}
}

// Every deprecated identifier in the embedded list resolves in
// License-Expression, and no deprecated identifier is also a current one.
func TestDeprecatedSPDXIDs(t *testing.T) {
	assert.NotEmpty(t, spdxDeprecatedIDByFold)
	assert.NotEmpty(t, spdxDeprecatedExceptionByFold)
	for fold, id := range spdxDeprecatedIDByFold {
		_, current := spdxIDByFold[fold]
		assert.False(t, current, "%s is in both lists", id)
		got := ParseSPDXExpression(id)
		if strings.HasSuffix(id, "+") {
			assert.Equal(t, []string{strings.TrimSuffix(id, "+") + "-or-later"}, got)
			continue
		}
		assert.Equal(t, []string{id}, got)
	}
	for fold, id := range spdxDeprecatedExceptionByFold {
		_, current := spdxExceptionByFold[fold]
		assert.False(t, current, "%s is in both lists", id)
		assert.Equal(t, []string{"MIT WITH " + id}, ParseSPDXExpression("MIT WITH "+id))
	}
}

// SPDX identifiers are ASCII, so an identifier with a non-ASCII letter does
// not match. Before, strings.ToLower changed U+0130 (İ) to "i" and U+212A (the
// Kelvin sign) to "k", so "MİT" resolved to MIT.
func TestParseSPDXExpression_NonASCIIDoesNotFold(t *testing.T) {
	const (
		dottedI = "\u0130" // U+0130, İ
		kelvin  = "\u212a" // U+212A, the Kelvin sign
	)
	for _, in := range []string{
		"M" + dottedI + "T OR " + dottedI + "SC",
		"M" + dottedI + "T",
		"Baekmu" + kelvin,
		"Apache-2.0 WITH LLVM-except" + dottedI + "on",
		// A deprecated identifier and a deprecated exception.
		"GPL-2.0-w" + dottedI + "th-classpath-exception",
		"LGPL-2.1-only WITH Nokia-Qt-except" + dottedI + "on-1.1",
	} {
		t.Run(in, func(t *testing.T) {
			assert.Nil(t, ParseSPDXExpression(in))
			assert.Nil(t, typesFromLicenseText(in))
			assert.Equal(t, []string{LicenseUnknown}, Types("", nil, in))
		})
	}
	// ASCII letters still fold.
	assert.Equal(t, []string{"MIT", "ISC"}, ParseSPDXExpression("mit or isc"))
	assert.Equal(t, []string{"Baekmuk"}, Types("", nil, "BAEKMUK"))
	assert.Equal(t, []string{"Apache-2.0 WITH LLVM-exception"}, ParseSPDXExpression("apache-2.0 with llvm-EXCEPTION"))
	assert.Equal(t, []string{"LicenseRef-x"}, ParseSPDXExpression("licenseref-x"))
}

// An expression with many different terms keeps their order and drops
// repeats, before and after addTerm changes from a scan to a map.
func TestParseSPDXExpression_ManyTerms(t *testing.T) {
	var b strings.Builder
	var want []string
	for i := 0; b.Len() < MaxExpressionLen-100; i++ {
		term := "LicenseRef-" + strconv.Itoa(i)
		want = append(want, term)
		if i > 0 {
			b.WriteString(" OR ")
		}
		b.WriteString(term)
		// Repeat an earlier term: some from before the change to a map,
		// some from after it.
		if i > 0 {
			b.WriteString(" AND LicenseRef-" + strconv.Itoa(i/2))
		}
		if i%7 == 0 {
			b.WriteString(" OR licenseref-" + strconv.Itoa(i))
		}
	}
	in := b.String()
	assert.Greater(t, len(want), 1000)
	assert.Equal(t, want, ParseSPDXExpression(in))

	// The parser uses a map for an expression with many terms. Before, it
	// scanned all terms for each new term, and a 64 KiB expression took about
	// 20 ms.
	p := spdxParser{s: in, rules: spdxExpressionField}
	p.next()
	assert.True(t, p.parseOr(0))
	assert.Len(t, p.seen, len(want))

	// A short expression does not make the map.
	p = spdxParser{s: "MIT OR Apache-2.0 OR MIT", rules: spdxExpressionField}
	p.next()
	assert.True(t, p.parseOr(0))
	assert.Nil(t, p.seen)
	assert.Equal(t, []string{"MIT", "Apache-2.0"}, p.terms)
}
