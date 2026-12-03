// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"reflect"

	"github.com/posit-dev/go-python-packaging/internal/pep508"
)

// SameTree reports whether a and b have the same parsed tree, with the same
// literal values. String() writes `a or (b or c)` as `a or b or c`, so a
// round trip can merge a group into a parent group with the same operator.
// The grouping does not change, so SameTree merges these groups before it
// compares the trees. Only the tests can use SameTree.
func SameTree(a, b Marker) bool {
	return reflect.DeepEqual(mergeSameOp(a.ast), mergeSameOp(b.ast))
}

// mergeSameOp returns a copy of e in which each *pep508.BoolExpr operand with
// the same operator as its parent is merged into the parent.
func mergeSameOp(e pep508.Expr) pep508.Expr {
	b, ok := e.(*pep508.BoolExpr)
	if !ok {
		return e
	}
	merged := &pep508.BoolExpr{Op: b.Op}
	for _, operand := range b.Operands {
		operand = mergeSameOp(operand)
		if inner, ok := operand.(*pep508.BoolExpr); ok && inner.Op == b.Op {
			merged.Operands = append(merged.Operands, inner.Operands...)
		} else {
			merged.Operands = append(merged.Operands, operand)
		}
	}
	return merged
}
