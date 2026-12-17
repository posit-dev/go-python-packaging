// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParseSPDXExpression parses an SPDX license expression and returns its
// license terms, in canonical spelling. It follows the SPDX License Expression
// syntax (https://spdx.github.io/spdx-spec/v2.3/SPDX-license-expressions/)
// and the rules of PEP 639:
//
//   - Simple: "MIT" -> ["MIT"]
//   - Case: "mit" -> ["MIT"] (identifiers are matched case-insensitively)
//   - OR (disjunctive): "MIT OR Apache-2.0" -> ["MIT", "Apache-2.0"]
//   - AND (conjunctive): "MIT AND Apache-2.0" -> ["MIT", "Apache-2.0"]
//   - WITH (exception): "GPL-3.0-only WITH Classpath-exception-2.0" ->
//     ["GPL-3.0-only WITH Classpath-exception-2.0"]
//   - Or-later (+): "GPL-2.0+" -> ["GPL-2.0-or-later"]
//   - Custom: "LicenseRef-Proprietary" -> ["LicenseRef-Proprietary"]
//   - Nested: "(MIT OR Apache-2.0) AND BSD-3-Clause" -> ["MIT", "Apache-2.0", "BSD-3-Clause"]
//
// A term with a WITH exception is returned whole, never as the bare license:
// "X WITH Y" is a different grant from "X", and reporting "X" alone would
// state a license the package did not declare.
//
// ParseSPDXExpression returns nil when the expression is not valid. That is
// the same result as for an empty expression, so Names and Types go on to the
// next source of license data. An expression is not valid when:
//
//   - its syntax is wrong, such as "MIT AND", ") OR ( MIT", or "MIT Apache-2.0";
//   - a license identifier is not an identifier of the SPDX License List (see
//     data/spdx_licenses.json), such as "Totally-Bogus-1.0";
//   - the identifier after WITH is not an SPDX exception, such as
//     "MIT WITH Commons-Clause" or "MIT with restrictions";
//   - a LicenseRef or DocumentRef part is empty or has a character other than
//     A-Z, a-z, 0-9, '.' and '-';
//   - parentheses nest more than 32 levels.
//
// Like pypa/packaging, ParseSPDXExpression accepts deprecated SPDX
// identifiers, such as "GPL-3.0" and "LGPL-2.1", and returns them as written
// in SPDX spelling. It does not change a deprecated identifier to a current
// one: "GPL-3.0" does not say whether "or later" applies, so no current
// identifier means the same. The exception is a deprecated identifier that
// ends in "+", such as "GPL-2.0+": like any "X+", it gives the X-or-later
// identifier, where pypa/packaging returns "GPL-2.0+". A caller that accepts
// only current identifiers must check the terms itself.
//
// "X+" gives "X-or-later" when SPDX has that identifier. Otherwise it gives
// "X+", as pypa/packaging does: "Apache-2.0+" -> ["Apache-2.0+"]. "+" is not
// allowed after a LicenseRef.
//
// "X-or-later+" gives "X-or-later", in any letter case: the "+" adds nothing
// to "or later". So "GPL-2.0-or-later+" -> ["GPL-2.0-or-later"], where
// pypa/packaging returns "GPL-2.0-or-later+".
//
// The SPDX specification requires upper-case AND, OR, and WITH. Like
// pypa/packaging, this parser also accepts them in lower and mixed case.
//
// Case is ignored only for ASCII letters. SPDX identifiers are ASCII, so an
// identifier with a non-ASCII letter, such as "MİT", is not valid.
//
// An expression of more than MaxExpressionLen bytes, after surrounding
// whitespace is removed, gives nil. Real expressions are short.
func ParseSPDXExpression(expr string) []string {
	terms, _ := parseValidSPDXExpression(expr, spdxExpressionField)
	return terms
}

// MaxExpressionLen is the maximum length, in bytes, of an SPDX expression that
// ParseSPDXExpression parses. The value of License-Expression comes from
// METADATA, and without a limit, 32 MB of "(" used 1.74 GB.
const MaxExpressionLen = 65_536 // 64 KiB

// maxExpressionDepth is the maximum depth of nested parentheses in an SPDX
// expression. A deeper expression is not valid. Real expressions nest one or
// two levels; the limit stops deep recursion in the parser.
const maxExpressionDepth = 32

// parseValidSPDXExpression validates expr and returns its canonical license
// terms, without duplicates. ok is false when expr is empty or not valid.
//
// rules says which terms are valid. See spdxRules.
func parseValidSPDXExpression(expr string, rules spdxRules) (terms []string, ok bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" || len(expr) > MaxExpressionLen {
		return nil, false
	}
	p := spdxParser{s: expr, rules: rules}
	p.next()
	if !p.parseOr(0) || p.tok != spdxEOF {
		return nil, false
	}
	return p.terms, true
}

// spdxRules says which terms an SPDX expression can contain.
type spdxRules struct {
	// allowRefs accepts LicenseRef- and DocumentRef- terms.
	allowRefs bool
	// allowDeprecated accepts deprecated SPDX license and exception
	// identifiers, such as "GPL-3.0".
	allowDeprecated bool
	// allowPlus accepts "X+" when SPDX has no "X-or-later" identifier, and
	// returns it as "X+".
	allowPlus bool
}

var (
	// spdxExpressionField is the rules for the License-Expression field. It
	// accepts references, deprecated identifiers and "X+", as pypa/packaging
	// does.
	spdxExpressionField = spdxRules{allowRefs: true, allowDeprecated: true, allowPlus: true}
	// spdxFreeFormField is the rules for the free-form License field. A
	// reference names no license that this module can recognize, a
	// deprecated identifier such as "GPL-3.0" is ambiguous, and "X+" is not
	// an SPDX identifier, so the field accepts none of them.
	spdxFreeFormField = spdxRules{}
)

type spdxTokKind int

const (
	spdxEOF spdxTokKind = iota
	spdxLParen
	spdxRParen
	spdxAND
	spdxOR
	spdxWITH
	spdxWord
)

// spdxParser is a recursive-descent parser for the SPDX grammar:
//
//	or-expr   = and-expr *( OR and-expr )
//	and-expr  = term *( AND term )
//	term      = "(" or-expr ")" / simple [ WITH exception-id ]
//	simple    = license-id ["+"] / ["DocumentRef-" idstring ":"] "LicenseRef-" idstring
//
// It reads tokens from s one at a time and keeps no token list, so memory use
// does not grow with the number of tokens.
type spdxParser struct {
	s     string
	pos   int
	tok   spdxTokKind
	word  string // the text of the current token when tok is spdxWord
	rules spdxRules
	terms []string
	// seen holds each term in terms, after there are more than
	// maxScanTerms terms. See addTerm.
	seen map[string]struct{}
}

// next reads the next token. Tokens are separated by Unicode white space and
// by parentheses.
func (p *spdxParser) next() {
	for p.pos < len(p.s) {
		r, size := utf8.DecodeRuneInString(p.s[p.pos:])
		if !unicode.IsSpace(r) {
			break
		}
		p.pos += size
	}
	if p.pos >= len(p.s) {
		p.tok = spdxEOF
		return
	}
	switch p.s[p.pos] {
	case '(':
		p.pos++
		p.tok = spdxLParen
		return
	case ')':
		p.pos++
		p.tok = spdxRParen
		return
	}
	start := p.pos
	for p.pos < len(p.s) {
		r, size := utf8.DecodeRuneInString(p.s[p.pos:])
		if r == '(' || r == ')' || unicode.IsSpace(r) {
			break
		}
		p.pos += size
	}
	p.word = p.s[start:p.pos]
	switch {
	case asciiEqualFold(p.word, "AND"):
		p.tok = spdxAND
	case asciiEqualFold(p.word, "OR"):
		p.tok = spdxOR
	case asciiEqualFold(p.word, "WITH"):
		p.tok = spdxWITH
	default:
		p.tok = spdxWord
	}
}

func (p *spdxParser) parseOr(depth int) bool {
	if !p.parseAnd(depth) {
		return false
	}
	for p.tok == spdxOR {
		p.next()
		if !p.parseAnd(depth) {
			return false
		}
	}
	return true
}

func (p *spdxParser) parseAnd(depth int) bool {
	if !p.parseTerm(depth) {
		return false
	}
	for p.tok == spdxAND {
		p.next()
		if !p.parseTerm(depth) {
			return false
		}
	}
	return true
}

func (p *spdxParser) parseTerm(depth int) bool {
	switch p.tok {
	case spdxLParen:
		if depth >= maxExpressionDepth {
			return false
		}
		p.next()
		if !p.parseOr(depth + 1) {
			return false
		}
		if p.tok != spdxRParen {
			return false
		}
		p.next()
		return true
	case spdxWord:
		term, ok := canonicalSPDXSimple(p.word, p.rules)
		if !ok {
			return false
		}
		p.next()
		if p.tok == spdxWITH {
			p.next()
			if p.tok != spdxWord {
				return false
			}
			exc, ok := lookupSPDXException(p.word)
			if !ok && p.rules.allowDeprecated {
				exc, ok = lookupDeprecatedSPDXException(p.word)
			}
			if !ok {
				return false
			}
			term += " WITH " + exc
			p.next()
		}
		p.addTerm(term)
		return true
	default:
		return false
	}
}

// maxScanTerms is the number of terms that addTerm looks through one by one.
// Real expressions have a few terms, and a scan of them does not allocate.
// After this many terms, addTerm uses a map, so that an expression with
// thousands of different terms does not take quadratic time.
const maxScanTerms = 16

// addTerm appends term unless it is already present. Terms are canonical, so
// "MIT OR mit" gives one term. The terms stay in the order of the expression.
func (p *spdxParser) addTerm(term string) {
	if p.seen != nil {
		if _, ok := p.seen[term]; ok {
			return
		}
		p.seen[term] = struct{}{}
		p.terms = append(p.terms, term)
		return
	}
	for _, t := range p.terms {
		if t == term {
			return
		}
	}
	p.terms = append(p.terms, term)
	if len(p.terms) > maxScanTerms {
		p.seen = make(map[string]struct{}, 2*len(p.terms))
		for _, t := range p.terms {
			p.seen[t] = struct{}{}
		}
	}
}

// canonicalSPDXSimple validates one simple expression -- a license identifier
// with an optional "+", or a LicenseRef -- and returns its canonical spelling.
func canonicalSPDXSimple(word string, rules spdxRules) (string, bool) {
	if hasPrefixFold(word, "LicenseRef-") || hasPrefixFold(word, "DocumentRef-") {
		if !rules.allowRefs {
			return "", false
		}
		return canonicalSPDXRef(word)
	}
	if base, plus := strings.CutSuffix(word, "+"); plus {
		// Per SPDX, "GPL-2.0+" means "GPL-2.0-or-later". SPDX deprecated
		// "GPL-2.0", so look up the -or-later form first. This also gives the
		// current identifier for a deprecated one that ends in "+", such as
		// "GPL-2.0+".
		//
		// A base that already ends in "-or-later" is looked up as it is, so
		// "GPL-2.0-or-later+" gives "GPL-2.0-or-later". The suffix is matched
		// in any case, as the identifier is.
		orLater := base
		if !hasSuffixFold(base, "-or-later") {
			orLater += "-or-later"
		}
		if id, ok := lookupSPDXID(orLater); ok {
			return id, true
		}
		// Keep the "+": X alone would drop "or later", and "GPL-2.0-only+"
		// would become its opposite.
		if !rules.allowPlus {
			return "", false
		}
		id, ok := lookupLicenseID(base, rules)
		if !ok {
			return "", false
		}
		return id + "+", true
	}
	return lookupLicenseID(word, rules)
}

// lookupLicenseID resolves s to a current SPDX license identifier, or to a
// deprecated one when rules allows it.
func lookupLicenseID(s string, rules spdxRules) (string, bool) {
	if id, ok := lookupSPDXID(s); ok {
		return id, true
	}
	if rules.allowDeprecated {
		return lookupDeprecatedSPDXID(s)
	}
	return "", false
}

// canonicalSPDXRef validates "LicenseRef-x" or "DocumentRef-x:LicenseRef-y"
// and returns it with the prefixes in canonical case. Each x and y must be a
// non-empty SPDX idstring: A-Z, a-z, 0-9, '.' and '-'.
func canonicalSPDXRef(word string) (string, bool) {
	doc := ""
	if hasPrefixFold(word, "DocumentRef-") {
		docID, rest, found := strings.Cut(word[len("DocumentRef-"):], ":")
		if !found || !isSPDXIDString(docID) {
			return "", false
		}
		doc = "DocumentRef-" + docID + ":"
		word = rest
	}
	if !hasPrefixFold(word, "LicenseRef-") {
		return "", false
	}
	ref := word[len("LicenseRef-"):]
	if !isSPDXIDString(ref) {
		return "", false
	}
	return doc + "LicenseRef-" + ref, true
}

// isSPDXIDString reports whether s is a non-empty SPDX idstring.
func isSPDXIDString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		alnum := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
		if !alnum && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

// hasPrefixFold reports whether s starts with prefix, when the case of ASCII
// letters is ignored.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && asciiEqualFold(s[:len(prefix)], prefix)
}

// hasSuffixFold is strings.HasSuffix, with ASCII letters matched in any case.
func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && asciiEqualFold(s[len(s)-len(suffix):], suffix)
}
