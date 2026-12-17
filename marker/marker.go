// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"sync"
	"sync/atomic"

	"github.com/posit-dev/go-python-packaging/internal/pep508"
	"github.com/posit-dev/go-python-packaging/version"
)

// Marker is a parsed PEP 508 environment marker: the part of a requirement
// after ";", such as `extra == "foo" and python_version >= "3.8"`.
//
// The zero value is the absence of a marker, and always evaluates as true.
//
// To compare two Markers, compare their String() values, not == or
// reflect.DeepEqual. A Marker holds pointers to its parsed tree and, for a
// version comparison with a literal, to a cache that Evaluate fills (see
// literalCache).
type Marker struct {
	// ast is the parsed expression tree, or nil for the zero value.
	ast pep508.Expr
	// lits holds the parsed version literals of ast. It is nil when ast has
	// no version comparison with a literal. See literalCache.
	lits *literalCache
}

// literalCache holds the parsed version literals of a marker, so that
// Evaluate parses each literal once, not on each call.
//
// Parse does not fill it. The first Evaluate makes an index of the version
// comparisons. Each comparison parses its literals the first time Evaluate
// reaches it, so a comparison that Evaluate never reaches is never parsed.
//
// Copies of a Marker share the cache. It is safe for concurrent use.
type literalCache struct {
	once sync.Once
	ast  pep508.Expr
	m    map[*pep508.CompareExpr]*parsedLiterals
}

// parsedLiterals holds the parsed literals of one version comparison. get
// fills it on its first use.
type parsedLiterals struct {
	once sync.Once
	n    *pep508.CompareExpr
	// spec is Op+Rhs parsed with version.NewSpecifier, when Rhs is a
	// literal. specOK is false when Rhs is not a literal, and specErr is true
	// when the specifier does not parse.
	spec    version.Specifier
	specOK  bool
	specErr bool
	// lhs is Lhs parsed with version.Parse, when Lhs is a literal. lhsOK is
	// false when Lhs is not a literal, and lhsErr is true when it does not
	// parse.
	lhs    version.Version
	lhsOK  bool
	lhsErr bool
	// env is the last environment value that the comparison parsed, with
	// the result. The other operand is a literal, so the comparison has one
	// environment value. See envVersion and envSpecifier.
	env atomic.Pointer[parsedEnv]
}

// parsedEnv is an environment value of a comparison, parsed: lhs when the
// value is Lhs, or spec when the value is Rhs. err is true when it does not
// parse.
type parsedEnv struct {
	value string
	lhs   version.Version
	spec  version.Specifier
	err   bool
}

// envVersion returns value, the value of Lhs in the environment, parsed with
// version.Parse. It parses only when value is not the last value parsed for
// p. Before, Evaluate parsed the environment value of each comparison on each
// call: python_version >= "3.8" and python_full_version < "3.13" took 28
// allocations and 1.8 µs for each Evaluate.
func (p *parsedLiterals) envVersion(value string) (version.Version, bool) {
	if e := p.env.Load(); e != nil && e.value == value {
		return e.lhs, !e.err
	}
	v, err := version.Parse(value)
	p.env.Store(&parsedEnv{value: value, lhs: v, err: err != nil})
	return v, err == nil
}

// envSpecifier is envVersion for value, the value of Rhs in the environment.
// It returns the operator and value parsed with version.NewSpecifier.
func (p *parsedLiterals) envSpecifier(value string) (version.Specifier, bool) {
	if e := p.env.Load(); e != nil && e.value == value {
		return e.spec, !e.err
	}
	spec, err := version.NewSpecifier(string(p.n.Op) + value)
	p.env.Store(&parsedEnv{value: value, spec: spec, err: err != nil})
	return spec, err == nil
}

// newMarker returns the Marker for ast, with a literalCache when ast needs
// one.
func newMarker(ast pep508.Expr) Marker {
	m := Marker{ast: ast}
	if ast != nil && hasVersionLiteral(ast) {
		m.lits = &literalCache{ast: ast}
	}
	return m
}

// hasVersionLiteral reports whether e has a version comparison with a
// literal operand: a comparison that tryVersionCompare reaches, where one
// side is a literal.
func hasVersionLiteral(e pep508.Expr) bool {
	switch n := e.(type) {
	case *pep508.BoolExpr:
		for _, operand := range n.Operands {
			if hasVersionLiteral(operand) {
				return true
			}
		}
	case *pep508.CompareExpr:
		_, lhsLit := n.Lhs.(pep508.Literal)
		_, rhsLit := n.Rhs.(pep508.Literal)
		return (lhsLit || rhsLit) && isVersionComparison(n)
	}
	return false
}

// get returns the parsed literals of n, or nil when n has none. It parses
// the literals of n on the first call for n.
func (c *literalCache) get(n *pep508.CompareExpr) *parsedLiterals {
	if c == nil {
		return nil
	}
	c.once.Do(func() {
		c.m = make(map[*pep508.CompareExpr]*parsedLiterals)
		c.index(c.ast)
	})
	p := c.m[n]
	if p == nil {
		return nil
	}
	p.once.Do(p.parse)
	return p
}

// index adds an empty entry to c.m for each version comparison of e that has
// a literal operand. It parses nothing.
func (c *literalCache) index(e pep508.Expr) {
	switch n := e.(type) {
	case *pep508.BoolExpr:
		for _, operand := range n.Operands {
			c.index(operand)
		}
	case *pep508.CompareExpr:
		_, lhsLit := n.Lhs.(pep508.Literal)
		_, rhsLit := n.Rhs.(pep508.Literal)
		if (lhsLit || rhsLit) && isVersionComparison(n) {
			c.m[n] = &parsedLiterals{n: n}
		}
	}
}

// parse parses the literal operands of p.n.
func (p *parsedLiterals) parse() {
	if rhs, ok := p.n.Rhs.(pep508.Literal); ok {
		spec, err := version.NewSpecifier(string(p.n.Op) + rhs.Value)
		p.spec, p.specOK, p.specErr = spec, true, err != nil
	}
	if lhs, ok := p.n.Lhs.(pep508.Literal); ok {
		v, err := version.Parse(lhs.Value)
		p.lhs, p.lhsOK, p.lhsErr = v, true, err != nil
	}
}

// Parse parses s - the marker text with no leading ";" - as a complete PEP
// 508 marker expression.
//
// An empty or whitespace-only s is a syntax error, matching packaging's
// behavior for Marker(""): a marker expression always requires at least one
// comparison. To represent "no marker clause", use the zero-value Marker
// rather than calling Parse.
func Parse(s string) (Marker, error) {
	t := pep508.NewTokenizer(s)
	ast, err := pep508.ParseFullMarker(t)
	if err != nil {
		return Marker{}, err
	}
	return newMarker(ast), nil
}

// FromExpr wraps an already-parsed internal marker expression into a
// Marker. It is the seam the requirement/ parser uses to build the Marker
// for a requirement's "; marker" clause without re-lexing: requirement/
// drives the shared internal/pep508 tokenizer end-to-end itself (parsing
// the marker clause mid-stream via pep508.ParseMarker), so it already has a
// pep508.Expr in hand and has no need - and, since Marker.ast is
// unexported, no ability - to go through Parse's string-based entry point.
//
// A nil expr yields the zero-value "always true" Marker, matching what
// Parse returns for the absence of a "; marker" clause.
func FromExpr(e pep508.Expr) Marker {
	return newMarker(e)
}

// IsEmpty reports whether m is the zero-value "always true" marker - i.e.
// there is no marker clause to evaluate at all, as opposed to a parsed
// marker expression that merely evaluates to true in some environment.
func (m Marker) IsEmpty() bool {
	return m.ast == nil
}

// String renders m in canonical PEP 508 marker syntax; Parse(m.String())
// yields an equivalent marker. The zero-value marker renders as "".
func (m Marker) String() string {
	if m.ast == nil {
		return ""
	}
	return m.ast.String()
}
