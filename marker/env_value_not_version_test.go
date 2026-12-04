// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// When the operator and the literal of a version comparison form a valid
// specifier, the specifier decides, as packaging's
// Specifier(f"{op}{rhs}").contains(lhs, prereleases=True) does, also when the
// other side is not a version. A value that is not a version then matches
// nothing, except under "===", which compares the text as written, ignoring
// case. Before, such a value fell back to the string operators, so the rows
// marked "changed" gave the opposite result.
//
// Each want was measured with packaging 26.2 and 26.3.
func TestEvaluate_VersionKeyValueNotAVersion(t *testing.T) {
	tests := []struct {
		expr string
		env  map[string]string
		want bool
	}{
		{`python_version != "3.11"`, map[string]string{"python_version": "garbage"}, false},                    // changed
		{`"garbage" != python_version`, map[string]string{"python_version": "3.11"}, false},                    // changed
		{`platform_release != "5.0"`, map[string]string{"platform_release": ""}, false},                        // changed
		{`platform_release != "6.1.0"`, map[string]string{"platform_release": "6.1.0-generic"}, false},         // changed
		{`python_version === "garbage"`, map[string]string{"python_version": "garbage"}, true},                 // changed
		{`python_version === "GARBAGE"`, map[string]string{"python_version": "garbage"}, true},                 // changed
		{`platform_release === "6.1.0-generic"`, map[string]string{"platform_release": "6.1.0-generic"}, true}, // changed
		{`python_full_version === "3.11.4"`, map[string]string{"python_full_version": "3.11.04"}, false},       // changed
		{`python_version === "v3.11"`, map[string]string{"python_version": "v3.11"}, true},                     // changed
		{`python_version === "3.11"`, map[string]string{"python_version": "v3.11"}, false},                     // changed
		{`python_version === "v3.11"`, map[string]string{"python_version": "3.11"}, false},
		{`"3.11" === python_version`, map[string]string{"python_version": "3.11"}, true},
		{`"garbage" === python_version`, map[string]string{"python_version": "3.11"}, false},
		{`python_version == "3.11"`, map[string]string{"python_version": "garbage"}, false},
		{`python_version ~= "3.1"`, map[string]string{"python_version": "garbage"}, false},
		{`"garbage" < python_version`, map[string]string{"python_version": "3.11"}, false},
		{`platform_release >= "5"`, map[string]string{"platform_release": "6.1.0-generic"}, false},
		// No valid specifier, so the string operators still decide.
		{`python_version >= "garbage"`, map[string]string{"python_version": "garbage"}, true},
		{`python_version != "garbage"`, map[string]string{"python_version": "garbage"}, false},
		{`python_version in "garbage3.11"`, map[string]string{"python_version": "garbage"}, true},
		{`platform_release == ""`, map[string]string{"platform_release": ""}, true},
		{`platform_release != ""`, map[string]string{"platform_release": ""}, false},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			env, err := baseEnv().With(tt.env)
			if err != nil {
				t.Fatal(err)
			}
			assert.Equal(t, tt.want, evalStr(t, tt.expr, env, nil))
		})
	}
}
