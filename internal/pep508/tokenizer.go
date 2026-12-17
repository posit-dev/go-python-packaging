// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/packaging
// (https://github.com/pypa/packaging), specifically packaging/_tokenizer.py's
// Tokenizer, Token, ParserSyntaxError, and DEFAULT_RULES, used under the
// Apache License, Version 2.0 (dual-licensed Apache-2.0 OR BSD-2-Clause; see
// NOTICE for full license and copyright detail).
// Changed: translated from Python's re.match-at-position calls into Go's
// regexp.FindStringIndex on a byte-offset substring; DEFAULT_RULES' string
// keys become a typed Kind enum, and ParserSyntaxError becomes *SyntaxError
// returned as a Go error rather than raised.

package pep508

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/internal/pyspace"
)

// Kind identifies a lexical token kind recognized by the Tokenizer.
//
// This is pypa/packaging's DEFAULT_RULES keys (_tokenizer.py): the
// marker-grammar subset (WS, LPAREN, RPAREN, OP, BOOLOP, IN, NOT, VARIABLE,
// QUOTED_STRING, END), plus the requirement-only kinds needed by the
// requirement parser (IDENTIFIER, LBRACKET, RBRACKET, COMMA, SEMICOLON, AT,
// SPECIFIER, URL). The requirement-only kinds coexist with the marker kinds
// without any ordering conflict, since matching is parser-driven (a given
// Kind is only ever attempted where the calling grammar expects it).
type Kind int

const (
	// WS matches one or more whitespace characters.
	WS Kind = iota
	// LParen matches a literal "(".
	LParen
	// RParen matches a literal ")".
	RParen
	// OP matches a PEP 440 comparison operator. Alternatives are ordered
	// longest-first so e.g. "===" is not truncated to "==".
	OP
	// BoolOp matches the marker boolean keywords "and"/"or".
	BoolOp
	// IN matches the marker keyword "in".
	IN
	// NOT matches the marker keyword "not".
	NOT
	// Variable matches a PEP 508 environment-marker variable name,
	// including the deprecated "python_implementation" alias for
	// "platform_python_implementation". Folding the alias to its
	// canonical name is the marker parser's job, not the tokenizer's.
	Variable
	// QuotedString matches a single- or double-quoted string literal. The
	// rule is deliberately permissive and matches upstream's exactly
	// ('[^']*' / "[^"]*"), so a double-quoted string may embed unescaped
	// single quotes and vice versa, and a backslash tokenizes fine.
	// Upstream then validates the token via ast.literal_eval, i.e. Python
	// string escapes ARE meaningful on input; see decodeQuotedStringContents
	// in marker.go, which decodes and validates them.
	QuotedString
	// End matches only at the end of the source (zero-width).
	End

	// --- requirement-only kinds below: used by the requirement parser
	// (internal/pep508/requirement.go), never by the marker parser. ---

	// Identifier matches a PEP 508 "identifier" production: a package name
	// or extra name. Per packaging's IDENTIFIER rule, the ground truth for
	// this grammar (PEP 508's prose and formal grammar disagree).
	Identifier
	// LBracket matches a literal "[", opening an extras list.
	LBracket
	// RBracket matches a literal "]", closing an extras list.
	RBracket
	// Comma matches a literal ",", separating extras or specifier clauses.
	Comma
	// Semicolon matches a literal ";", introducing a "; marker" clause.
	Semicolon
	// AT matches a literal "@", introducing a "@ url" clause.
	AT
	// Specifier matches one version-specifier clause: a PEP 440
	// comparison operator followed by a version-shaped token. The raw
	// text is handed to version.NewSpecifiers for authoritative parsing
	// and validation; the tokenizer's own version-shape match need only
	// be permissive enough to bound the clause (up to the next
	// whitespace, comma, semicolon, or closing paren).
	Specifier
	// URL matches a greedy run of non-whitespace characters following
	// "@". It intentionally has no upper bound other than whitespace (not
	// even ";"), since a URL requirement's URL can itself contain a
	// semicolon (e.g. a direct-reference wheel URL with a query string);
	// PEP 508 relies on mandatory whitespace, not "no semicolons in a
	// URL", to separate a URL from a following marker clause.
	URL
)

// String renders a Kind by its packaging DEFAULT_RULES name, primarily for
// panic/error messages.
func (k Kind) String() string {
	switch k {
	case WS:
		return "WS"
	case LParen:
		return "LPAREN"
	case RParen:
		return "RPAREN"
	case OP:
		return "OP"
	case BoolOp:
		return "BOOLOP"
	case IN:
		return "IN"
	case NOT:
		return "NOT"
	case Variable:
		return "VARIABLE"
	case QuotedString:
		return "QUOTED_STRING"
	case End:
		return "END"
	case Identifier:
		return "IDENTIFIER"
	case LBracket:
		return "LBRACKET"
	case RBracket:
		return "RBRACKET"
	case Comma:
		return "COMMA"
	case Semicolon:
		return "SEMICOLON"
	case AT:
		return "AT"
	case Specifier:
		return "SPECIFIER"
	case URL:
		return "URL"
	default:
		return fmt.Sprintf("Kind(%d)", int(k))
	}
}

// Token is a single lexed token: its Kind, the exact matched source text,
// and the byte offset in the source where it begins.
//
// For QuotedString, Text retains the surrounding quote characters (matching
// packaging's Token.text, which is later sliced [1:-1] by the parser); use
// Unquoted for the string literal's value.
type Token struct {
	Kind Kind
	Text string
	Pos  int
}

// Unquoted returns a QuotedString token's value with its surrounding quote
// characters stripped. No escape processing is performed here - Unquoted
// stays a raw, tokenizer-level accessor, matching packaging's Token.text[1:-1]
// slice. Python string-literal escape decoding (\n, \\, \x41, etc.), which
// pypa/packaging performs via ast.literal_eval, happens one call away at
// Unquoted's only production call site: see decodeQuotedStringContents in
// marker.go.
func (t Token) Unquoted() string {
	if len(t.Text) < 2 {
		return t.Text
	}
	return t.Text[1 : len(t.Text)-1]
}

// tokenRules mirrors pypa/packaging's _tokenizer.py DEFAULT_RULES, restricted
// to the kinds needed by the marker grammar. Each pattern is compiled once,
// at package init, and wrapped in \A so a match is only ever accepted when
// it starts at position 0 of the (position-sliced) source - see check.
//
// Rules are matched with \A against source[pos:], so a leading \b in a rule
// (BoolOp, IN, NOT, Variable, Identifier) sees the start of that slice as a
// word boundary, regardless of what precedes source[pos] in the full
// source. This is safe because every reachable pos follows either
// start-of-input or a token ending in a non-word character (WS, LParen,
// OP, QuotedString, LBracket, RBracket, Comma, Semicolon, AT, ...), so the
// synthetic boundary at the slice start always agrees with the true
// boundary in the unsliced source. Identifier (added for the requirement
// parser) was checked against this invariant when it was introduced: every
// grammar position that checks Identifier is reached only after such a
// delimiter, start-of-input, or whitespace - never directly after another
// word-character token with no separator - see
// TestIdentifier_NeverCheckedAfterWordCharWithNoBoundary in
// requirement_test.go.
var tokenRules = map[Kind]*regexp.Regexp{
	WS:     regexp.MustCompile(`\A[ \t]+`),
	LParen: regexp.MustCompile(`\A\(`),
	RParen: regexp.MustCompile(`\A\)`),
	OP:     regexp.MustCompile(`\A(?:===|==|~=|!=|<=|>=|<|>)`),
	BoolOp: regexp.MustCompile(`\A\b(?:and|or)\b`),
	IN:     regexp.MustCompile(`\A\bin\b`),
	NOT:    regexp.MustCompile(`\A\bnot\b`),
	// Longest-alternative-first: python_full_version before python_version,
	// and the platform_python_implementation forms before the bare
	// python_implementation alias, so a longer name is never truncated to
	// a shorter one that happens to prefix it.
	Variable: regexp.MustCompile(`\A\b(?:` +
		`python_full_version|python_version|` +
		`os[._]name|sys[._]platform|` +
		`platform_(?:release|system)|` +
		`platform[._](?:version|machine|python_implementation)|` +
		`python_implementation|` +
		`implementation_(?:name|version)|` +
		`extra` +
		`)\b`),
	QuotedString: regexp.MustCompile(`\A(?:'[^']*'|"[^"]*")`),
	End:          regexp.MustCompile(`\A$`),

	// --- requirement-only rules below (see the requirement-only Kind
	// constants for what each matches and why). ---

	Identifier: regexp.MustCompile(`\A\b[a-zA-Z0-9][a-zA-Z0-9._-]*\b`),
	LBracket:   regexp.MustCompile(`\A\[`),
	RBracket:   regexp.MustCompile(`\A\]`),
	Comma:      regexp.MustCompile(`\A,`),
	Semicolon:  regexp.MustCompile(`\A;`),
	AT:         regexp.MustCompile(`\A@`),
	// Specifier: an OP followed by optional whitespace and a version, split
	// by operator the way upstream packaging's specifier regex is.
	//
	// "===" is arbitrary equality: PEP 440 says its operand is an opaque
	// string that is never interpreted as a version, so it takes anything up
	// to a delimiter.
	//
	// ⚠️ EVERY OTHER OPERATOR MUST EXCLUDE THE OPERATOR CHARACTERS "<>=~", or
	// two adjacent specifiers FUSE INTO ONE TOKEN. With a single permissive
	// run of non-delimiters, "<1.5.0>=1.2.0" tokenized as one specifier whose
	// "version" was "1.5.0>=1.2.0"; version.NewSpecifiers then re-split that
	// on operators and rendered "<1.5.0,>=1.2.0", INVENTING A COMMA the input
	// never contained. PEP 508 requires a comma between specifiers and
	// upstream rejects all such inputs, so accepting them both diverged from
	// the spec and fabricated a constraint boundary.
	//
	// "!" stays admissible because a PEP 440 epoch contains one ("1!2.0").
	// That means "<1.0!=2.0" tokenizes as "<1.0!" and then fails on the
	// leftover "=2.0" rather than at the fusion point, which is a worse error
	// message for the same correct verdict.
	//
	// Whitespace is Python's "\s" (see package pyspace), not Go's \s
	// ([\t\n\f\r ]), because upstream's pattern runs on a str. Upstream allows
	// it only between the operator and the version, so "foo>=\v1.0" parses
	// there. After the version, only the WS rule ([ \t]+) applies, so
	// "foo>=1.0\v" and "foo>=1.0\u00a0" are errors. So the version run stops
	// at any Python whitespace: with Go's \s, it took the "\v" or U+00A0 into
	// the version, and package version then trimmed it, so both parsed.
	Specifier: regexp.MustCompile(
		`\A(?:===` + pyspace.Class + `*[^` + pyspace.Chars + `,;)]+|(?:==|~=|!=|<=|>=|<|>)` +
			pyspace.Class + `*[^` + pyspace.Chars + `,;)<>=~]+)`,
	),
	// URL: a greedy run of non-horizontal-whitespace characters, matching
	// upstream packaging's own URL rule ([^ \t]+) exactly - it stops only
	// at a space or tab, not at a line break. It is deliberately not
	// bounded by ";" either (see the URL Kind doc comment): a URL can
	// itself contain a semicolon (e.g. a query string), so PEP 508 relies
	// on mandatory whitespace - not a ban on ";" - to separate a URL from
	// a following "; marker" clause.
	URL: regexp.MustCompile(`\A[^ \t]+`),
}

// Tokenizer performs context-sensitive lexing over a PEP 508 source string.
// It holds a single-token lookahead: callers ask whether the current
// position matches a given Kind (check), then read it, mirroring
// packaging's Tokenizer class. There is no whole-input pre-scan, since the
// set of valid token kinds at a given position is determined by the caller
// (the marker or requirement parser), not by a single global grammar.
type Tokenizer struct {
	source string
	pos    int
	next   *Token
	// depth counts the marker "(" groups that are open now.
	depth int
}

// NewTokenizer returns a Tokenizer positioned at the start of source.
func NewTokenizer(source string) *Tokenizer {
	return &Tokenizer{source: source}
}

// check reports whether the rule for kind matches at the current position.
// On a successful non-peeking check, the matched token is cached and must
// be consumed via read before another check is made (panics otherwise,
// mirroring packaging's assert).
func (t *Tokenizer) check(kind Kind) bool {
	return t.checkOrPeek(kind, false)
}

// peek is like check, but never caches the match: the position is
// unaffected and the same (or a different) kind may be checked again
// immediately after.
func (t *Tokenizer) peek(kind Kind) bool {
	return t.checkOrPeek(kind, true)
}

func (t *Tokenizer) checkOrPeek(kind Kind, peek bool) bool {
	if t.next != nil {
		panic(fmt.Sprintf("pep508: cannot check %s, already have pending token %s %q", kind, t.next.Kind, t.next.Text))
	}
	re, ok := tokenRules[kind]
	if !ok {
		panic(fmt.Sprintf("pep508: unknown token kind %s", kind))
	}

	// re is anchored with \A, so a non-nil match always starts at index 0
	// of source[pos:] - i.e., exactly at the current position.
	loc := re.FindStringIndex(t.source[t.pos:])
	if loc == nil {
		return false
	}
	if !peek {
		t.next = &Token{Kind: kind, Text: t.source[t.pos : t.pos+loc[1]], Pos: t.pos}
	}
	return true
}

// expect requires that kind matches at the current position, reading and
// returning the token if so. Otherwise, it returns a *SyntaxError whose
// message is "Expected " + expected, positioned at the current (unmoved)
// position.
func (t *Tokenizer) expect(kind Kind, expected string) (Token, error) {
	if !t.check(kind) {
		return Token{}, t.NewSyntaxError("Expected " + expected)
	}
	return t.read(), nil
}

// read consumes and returns the token cached by the most recent successful
// (non-peeking) check, advancing the position past it. It panics if no
// token is pending, mirroring packaging's assert next_token is not None.
func (t *Tokenizer) read() Token {
	if t.next == nil {
		panic("pep508: read called with no pending token; check must succeed first")
	}
	tok := *t.next
	t.pos += len(tok.Text)
	t.next = nil
	return tok
}

// consume reads past kind if it matches at the current position, discarding
// the token; it is a no-op (returning false) otherwise. It is used to skip
// optional tokens such as WS.
func (t *Tokenizer) consume(kind Kind) bool {
	if t.check(kind) {
		t.read()
		return true
	}
	return false
}

// SyntaxError reports that the source could not be tokenized/parsed
// correctly at a given span. It mirrors packaging's ParserSyntaxError,
// including its message/source/marker-line rendering (a run of spaces,
// then tildes spanning [Start,End), then a caret), so error output points
// at the offending span the same way packaging's does.
type SyntaxError struct {
	Msg    string
	Source string
	Start  int
	End    int
}

// Limits on the source text that Error shows. A source of at most
// maxErrorSource bytes is shown in full. A longer source is cut to
// errorContext bytes on each side of the error span, and the span is cut to
// maxErrorSpan bytes, so one bad line cannot make a very large message.
const (
	maxErrorSource = 1024
	errorContext   = 80
	maxErrorSpan   = 80
)

func (e *SyntaxError) Error() string {
	source, start, end := e.Source, e.Start, e.End
	if len(source) > maxErrorSource {
		source, start, end = errorWindow(source, start, end)
	}
	source, start, end = escapeSource(source, start, end)
	width := max(end-start, 0)
	marker := strings.Repeat(" ", max(start, 0)) + strings.Repeat("~", width) + "^"
	return e.Msg + "\n" + source + "\n" + marker
}

// escapeSource returns source with its control characters escaped as
// errtext.Escape escapes them, so a source cannot write a raw newline or a
// terminal escape sequence into the error text. It also returns start and
// end moved to the same characters in the escaped text, so the marker line
// still points at the span. A position before the source or after its end
// keeps its distance from that edge.
func escapeSource(source string, start, end int) (string, int, int) {
	escaped := errtext.Escape(source)
	if len(escaped) == len(source) {
		// Escaping always makes the text longer, so nothing was escaped.
		return source, start, end
	}
	pos := func(p int) int {
		if p <= 0 {
			return p
		}
		if p >= len(source) {
			return len(escaped) + p - len(source)
		}
		return len(errtext.Escape(source[:runeEdge(source, p)]))
	}
	return escaped, pos(start), pos(end)
}

// runeEdge returns p, or the end of the character that p is inside when p is
// inside a valid multi-byte character. A byte that is not valid UTF-8 is a
// character of its own. 0 < p < len(source).
func runeEdge(source string, p int) int {
	for lo := p - 1; lo >= 0 && lo > p-utf8.UTFMax; lo-- {
		if utf8.RuneStart(source[lo]) {
			r, size := utf8.DecodeRuneInString(source[lo:])
			if (r != utf8.RuneError || size > 1) && lo+size > p {
				return lo + size
			}
			return p
		}
	}
	return p
}

// errorWindow returns the part of source around the span [start, end), with
// "..." where text was cut, and the span's position in that part.
func errorWindow(source string, start, end int) (string, int, int) {
	start = min(max(start, 0), len(source))
	end = min(max(end, start), len(source), start+maxErrorSpan)

	lo := max(start-errorContext, 0)
	hi := min(end+errorContext, len(source))
	// Do not cut a multi-byte character in two. A character is at most
	// utf8.UTFMax bytes, so each edge moves at most utf8.UTFMax-1 bytes. If
	// there is no character start in that range, the bytes are not valid
	// UTF-8 and the cut splits no character. Without this limit, a long run
	// of continuation bytes moves an edge to the end of the source.
	for i := 0; i < utf8.UTFMax-1 && lo < start && !utf8.RuneStart(source[lo]); i++ {
		lo++
	}
	for i := 0; i < utf8.UTFMax-1 && hi < len(source) && !utf8.RuneStart(source[hi]); i++ {
		hi++
	}

	prefix, suffix := "", ""
	if lo > 0 {
		prefix = "..."
	}
	if hi < len(source) {
		suffix = "..."
	}
	shift := len(prefix) - lo
	return prefix + source[lo:hi] + suffix, start + shift, end + shift
}

// NewSyntaxError builds a *SyntaxError for message at the tokenizer's
// current position (a zero-width span), mirroring a bare call to
// packaging's Tokenizer.raise_syntax_error(message).
//
// Exported (rather than kept alongside the unexported check/expect/read/
// consume methods) so the marker and requirement parsers - which live in
// this package but are handed a *Tokenizer constructed by their public
// wrapper packages - have a stable, documented way to raise it.
func (t *Tokenizer) NewSyntaxError(message string) *SyntaxError {
	return t.NewSyntaxErrorAt(message, t.pos, t.pos)
}

// NewSyntaxErrorAt is like NewSyntaxError but with an explicit [start, end)
// span, mirroring packaging's Tokenizer.raise_syntax_error(message,
// span_start=..., span_end=...) - used e.g. to point at the opening "(" of
// an unclosed parenthesized expression rather than at the current position.
func (t *Tokenizer) NewSyntaxErrorAt(message string, start, end int) *SyntaxError {
	return &SyntaxError{Msg: message, Source: t.source, Start: start, End: end}
}
