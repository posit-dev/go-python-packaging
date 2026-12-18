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
// A WITH term is returned whole: "X WITH Y" is a different grant from "X".
//
// It returns nil, as for an empty expression, when the expression is not
// valid: bad syntax ("MIT AND", "MIT Apache-2.0"); an identifier or WITH
// exception not on the SPDX lists (see data/), including any with a non-ASCII
// letter; an empty LicenseRef or DocumentRef, or one with a character outside
// [A-Za-z0-9.-]; nesting over 32 levels; or over MaxExpressionLen bytes after
// trimming.
//
// Like pypa/packaging, it accepts deprecated identifiers ("GPL-3.0") as
// written, and AND, OR and WITH in any case. Unlike it, "X+" and
// "X-or-later+" give "X-or-later" when SPDX has that identifier
// ("GPL-2.0+" -> "GPL-2.0-or-later"); otherwise "X+" stays ("Apache-2.0+").
// "+" is not allowed after a LicenseRef. A caller that accepts only current
// identifiers must check the terms itself.
func ParseSPDXExpression(expr string) []string {
	terms, _ := parseValidSPDXExpression(expr, true)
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
// lenient is true for License-Expression, which accepts LicenseRef terms,
// deprecated ids and "X+" as pypa/packaging does. The free-form License field
// accepts none of them.
func parseValidSPDXExpression(expr string, lenient bool) (terms []string, ok bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" || len(expr) > MaxExpressionLen {
		return nil, false
	}
	p := spdxParser{s: expr, lenient: lenient}
	p.next()
	if !p.parseOr(0) || p.tok != spdxEOF {
		return nil, false
	}
	return p.terms, true
}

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
	s       string
	pos     int
	tok     spdxTokKind
	word    string // the text of the current token when tok is spdxWord
	lenient bool
	terms   []string
	seen    map[string]struct{}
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
		term, ok := canonicalSPDXSimple(p.word, p.lenient)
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
			if !ok && p.lenient {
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

// addTerm appends term unless it is already present. Terms are canonical, so
// "MIT OR mit" gives one term.
func (p *spdxParser) addTerm(term string) {
	if p.seen == nil {
		p.seen = make(map[string]struct{})
	}
	if _, ok := p.seen[term]; !ok {
		p.seen[term] = struct{}{}
		p.terms = append(p.terms, term)
	}
}

// canonicalSPDXSimple validates one simple expression -- a license identifier
// with an optional "+", or a LicenseRef -- and returns its canonical spelling.
func canonicalSPDXSimple(word string, lenient bool) (string, bool) {
	if hasPrefixFold(word, "LicenseRef-") || hasPrefixFold(word, "DocumentRef-") {
		if !lenient {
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
		if !lenient {
			return "", false
		}
		id, ok := lookupLicenseID(base, lenient)
		if !ok {
			return "", false
		}
		return id + "+", true
	}
	return lookupLicenseID(word, lenient)
}

// lookupLicenseID resolves s to a current SPDX license identifier, or to a
// deprecated one when lenient.
func lookupLicenseID(s string, lenient bool) (string, bool) {
	if id, ok := lookupSPDXID(s); ok {
		return id, true
	}
	if lenient {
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

// salvageSPDXTerms returns the license terms written in expr, which is not a
// valid expression: each word that is a license id on its own, in canonical
// spelling and without duplicates, and "X WITH Y" whole when Y is a known
// exception, or X alone when Y is unknown. Operators and parentheses are
// skipped. A word that is not a license id, or an unknown exception, adds
// LicenseUnknown, so the result never looks more permissive than what was
// declared. A license id written as the exception is kept as a term. It
// returns nil when no license id is found.
func salvageSPDXTerms(expr string) []string {
	expr = strings.TrimSpace(expr)
	if len(expr) > MaxExpressionLen {
		return nil
	}
	p := spdxParser{s: expr, lenient: true}
	unknown := false
	p.next()
	for p.tok != spdxEOF {
		if p.tok != spdxWord {
			unknown = unknown || p.tok == spdxWITH // WITH with no license before it
			p.next()
			continue
		}
		term, ok := canonicalSPDXSimple(p.word, true)
		p.next()
		if p.tok == spdxWITH {
			p.next()
			exc, known := "", false
			if p.tok == spdxWord {
				if exc, known = lookupSPDXException(p.word); !known {
					exc, known = lookupDeprecatedSPDXException(p.word)
				}
			}
			if known {
				term += " WITH " + exc
				p.next()
			} else {
				// Keep the license and flag the exception. An unknown word stays for
				// the loop, so a license id written as an exception is still kept.
				unknown = true
			}
		}
		if ok {
			p.addTerm(term)
		} else {
			unknown = true
		}
	}
	if len(p.terms) == 0 {
		return nil
	}
	if unknown {
		p.addTerm(LicenseUnknown)
	}
	return p.terms
}
