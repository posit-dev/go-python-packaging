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
// Evaluate parses each literal once, not on each call. The first Evaluate
// indexes the comparisons, and each comparison parses its literals the first
// time Evaluate reaches it. Copies of a Marker share the cache, and it is safe
// for concurrent use.
type literalCache struct {
	once sync.Once
	ast  pep508.Expr
	m    map[*pep508.CompareExpr]*parsedLiterals
}

// parsedLiterals holds the parsed literals of one version comparison. specOK
// and lhsOK say which side is a literal; specErr and lhsErr say that it did
// not parse.
type parsedLiterals struct {
	once    sync.Once
	n       *pep508.CompareExpr
	spec    version.Specifier
	specOK  bool
	specErr bool
	lhs     version.Version
	lhsOK   bool
	lhsErr  bool
	// env is the last environment value of the other operand, parsed, so
	// repeated Evaluate calls with one environment parse it once.
	env atomic.Pointer[parsedEnv]
}

// parsedEnv is an environment value of a comparison, parsed as lhs (when it
// is Lhs) or as spec (when it is Rhs). err is true when it does not parse.
type parsedEnv struct {
	value string
	lhs   version.Version
	spec  version.Specifier
	err   bool
}

// envParsed returns value parsed as a version (Lhs) or a specifier (Rhs). It
// parses only when value is not the last value parsed for p.
func (p *parsedLiterals) envParsed(value string, rhs bool) *parsedEnv {
	if e := p.env.Load(); e != nil && e.value == value {
		return e
	}
	e := &parsedEnv{value: value}
	var err error
	if rhs {
		e.spec, err = version.NewSpecifier(string(p.n.Op) + value)
	} else {
		e.lhs, err = version.Parse(value)
	}
	e.err = err != nil
	p.env.Store(e)
	return e
}

// newMarker returns the Marker for ast, with a literalCache when ast needs
// one.
func newMarker(ast pep508.Expr) Marker {
	m := Marker{ast: ast}
	if ast != nil && !walkVersionLiterals(ast, func(*pep508.CompareExpr) bool { return false }) {
		m.lits = &literalCache{ast: ast}
	}
	return m
}

// walkVersionLiterals calls f for each comparison of e that tryVersionCompare
// reaches with a literal on one side, until f returns false. It returns false
// when f did.
func walkVersionLiterals(e pep508.Expr, f func(*pep508.CompareExpr) bool) bool {
	switch n := e.(type) {
	case *pep508.BoolExpr:
		for _, operand := range n.Operands {
			if !walkVersionLiterals(operand, f) {
				return false
			}
		}
	case *pep508.CompareExpr:
		_, lhsLit := n.Lhs.(pep508.Literal)
		_, rhsLit := n.Rhs.(pep508.Literal)
		if (lhsLit || rhsLit) && isVersionComparison(n) {
			return f(n)
		}
	}
	return true
}

// get returns the parsed literals of n, or nil when n has none. It parses
// the literals of n on the first call for n, so a comparison that Evaluate
// skips is never parsed.
func (c *literalCache) get(n *pep508.CompareExpr) *parsedLiterals {
	if c == nil {
		return nil
	}
	c.once.Do(func() {
		c.m = make(map[*pep508.CompareExpr]*parsedLiterals)
		walkVersionLiterals(c.ast, func(n *pep508.CompareExpr) bool {
			c.m[n] = &parsedLiterals{n: n}
			return true
		})
	})
	p := c.m[n]
	if p != nil {
		p.once.Do(p.parse)
	}
	return p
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
