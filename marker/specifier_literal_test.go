// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A comparison on a version-typed variable builds ONE specifier from the
// operator and the literal, as packaging's Specifier(f"{op}{rhs}") does. A
// comma or "||" in the literal makes that an invalid specifier, so packaging
// falls back to the string operators. This package used to build a specifier
// SET, which read the comma or "||" as more constraints, so the first five
// rows were true here.
//
// Each want was measured with packaging 26.2 and 26.3, with python_version
// 3.11 and python_full_version 3.11.4.
func TestEvaluate_VersionKeyLiteralIsOneSpecifier(t *testing.T) {
	env := baseEnv()
	env.PythonVersion = "3.11"
	env.PythonFullVersion = "3.11.4"
	tests := []struct {
		expr string
		want bool
	}{
		{`python_version >= "3.8,<4"`, false},
		{`python_version >= "3.8||<2"`, false},
		{`python_version >= "3.8, "`, false},
		{`python_version == "3.11,"`, false},
		{`python_full_version >= "3.8,<4"`, false},
		// Whitespace around the version is part of one specifier.
		{`python_version >= " 3.8"`, true},
		{`python_version >= "3.8 "`, true},
		{`python_version == "3.11.*"`, true},
		{`python_version >= "3.8.*"`, false},
		{`"3.8" < python_version`, true},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			assert.Equal(t, tt.want, evalStr(t, tt.expr, env, nil))
		})
	}
}
