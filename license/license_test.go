// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNamesAndTypes(t *testing.T) {
	cases := []struct {
		name        string
		expression  string
		classifiers []string
		license     string
		wantNames   []string
		wantTypes   []string
	}{
		{
			name: "expression-wins", expression: "MIT OR Apache-2.0",
			classifiers: []string{"License :: OSI Approved :: BSD License"}, license: "ignored",
			wantNames: []string{"MIT", "Apache-2.0"}, wantTypes: []string{"MIT", "Apache-2.0"},
		},
		{
			name: "classifiers-second", classifiers: []string{"License :: OSI Approved :: BSD License"},
			wantNames: []string{"BSD License"}, wantTypes: []string{"BSD-3-Clause"},
		},
		{
			name:        "names-vs-types-classifiers",
			classifiers: []string{"License :: OSI Approved", "License :: OSI Approved :: BSD License", "License :: OSI Approved :: BSD License"},
			wantNames:   []string{"OSI Approved", "BSD License", "BSD License"},
			wantTypes:   []string{"BSD-3-Clause"},
		},
		{
			// A classifier that trove-classifiers added recently. Found by
			// review: before it was in the table, the types were Unknown.
			name: "new-classifier", classifiers: []string{"License :: OSI Approved :: Zero-Clause BSD (0BSD)"}, license: "0BSD",
			wantNames: []string{"Zero-Clause BSD (0BSD)"}, wantTypes: []string{"0BSD"},
		},
		{
			name: "freeform-third", license: "My Custom License 1.0",
			wantNames: []string{"My Custom License 1.0"}, wantTypes: []string{"Unknown"},
		},
		{
			// An unknown exception keeps the license and adds Unknown: never the
			// bare license, and never the classifiers instead.
			name: "unknown-exception-keeps-the-license", expression: "MIT WITH Commons-Clause",
			classifiers: []string{"License :: OSI Approved :: BSD License"},
			wantNames:   []string{"MIT WITH Commons-Clause"}, wantTypes: []string{"MIT", "Unknown"},
		},
		{
			name: "unknown-exception-or-later", expression: "(GPL-2.0+ with Foo) AND Custom",
			classifiers: []string{"License :: OSI Approved :: MIT License"},
			wantNames:   []string{"(GPL-2.0+ with Foo) AND Custom"}, wantTypes: []string{"GPL-2.0-or-later", "Unknown"},
		},
		{
			name: "license-as-exception", expression: "MIT WITH GPL-3.0-only",
			classifiers: []string{"License :: OSI Approved :: MIT License"},
			wantNames:   []string{"MIT WITH GPL-3.0-only"}, wantTypes: []string{"MIT", "GPL-3.0-only", "Unknown"},
		},
		{
			name: "unknown-exception-missing", expression: "GPL-3.0-only WITH",
			wantNames: []string{"GPL-3.0-only WITH"}, wantTypes: []string{"GPL-3.0-only", "Unknown"},
		},
		{
			name: "invalid-keeps-known-exception", expression: "Apache-2.0 WITH LLVM-exception AND Custom",
			wantNames: []string{"Apache-2.0 WITH LLVM-exception AND Custom"},
			wantTypes: []string{"Apache-2.0 WITH LLVM-exception", "Unknown"},
		},
		{
			// The unknown half of an AND is not dropped silently.
			name: "invalid-and-proprietary", expression: "MIT AND Commercial",
			classifiers: []string{"License :: Other/Proprietary License"},
			wantNames:   []string{"MIT AND Commercial"}, wantTypes: []string{"MIT", "Unknown"},
		},
		{
			name: "unknown-id-expression-falls-through", expression: "Totally-Bogus-1.0",
			license:   "MIT",
			wantNames: []string{"Totally-Bogus-1.0"}, wantTypes: []string{"MIT"},
		},
		{
			name: "dangling-operator", expression: "MIT AND",
			wantNames: []string{"MIT AND"}, wantTypes: []string{"MIT"},
		},
		{
			name: "invalid-or-custom", expression: " GPL-3.0-only OR Commercial ",
			wantNames: []string{"GPL-3.0-only OR Commercial"}, wantTypes: []string{"GPL-3.0-only", "Unknown"},
		},
		{
			name: "invalid-or-custom-lowercase", expression: "gpl-3.0-only OR Commercial",
			wantNames: []string{"gpl-3.0-only OR Commercial"}, wantTypes: []string{"GPL-3.0-only", "Unknown"},
		},
		{
			name: "invalid-with-or-later", expression: "(GPL-2.0+ with Foo) AND Custom AND gpl-2.0+",
			wantNames: []string{"(GPL-2.0+ with Foo) AND Custom AND gpl-2.0+"}, wantTypes: []string{"GPL-2.0-or-later", "Unknown"},
		},
		{
			name: "invalid-prose-falls-through-for-types", expression: "see LICENSE file",
			classifiers: []string{"License :: OSI Approved :: MIT License"},
			wantNames:   []string{"see LICENSE file"}, wantTypes: []string{"MIT"},
		},
		{
			name: "blank-expression-falls-through", expression: "  \t ",
			classifiers: []string{"License :: OSI Approved :: MIT License"},
			wantNames:   []string{"MIT License"}, wantTypes: []string{"MIT"},
		},
		{
			name: "over-long-expression-falls-through", expression: "MIT OR " + strings.Repeat("x", MaxExpressionLen),
			classifiers: []string{"License :: OSI Approved :: BSD License"},
			wantNames:   []string{"BSD License"}, wantTypes: []string{"BSD-3-Clause"},
		},
		{
			// A WITH term is never reported as the bare license.
			name: "exception-stays-in-the-term", expression: "gpl-2.0-only with classpath-exception-2.0 OR mit",
			wantNames: []string{"GPL-2.0-only WITH Classpath-exception-2.0", "MIT"},
			wantTypes: []string{"GPL-2.0-only WITH Classpath-exception-2.0", "MIT"},
		},
		{
			name:      "none-declared",
			wantNames: []string{"UNKNOWN"}, wantTypes: []string{"Unknown"},
		},
		{
			name: "long-dump-freeform", license: "Copyright (c) 2020 ... 400 chars of license text ... permission is hereby granted",
			wantNames: []string{"Copyright (c) 2020 ... 400 chars of license text ... permission is hereby granted"},
			wantTypes: []string{"Unknown"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.wantNames, Names(tc.expression, tc.classifiers, tc.license))
			assert.Equal(t, tc.wantTypes, Types(tc.expression, tc.classifiers, tc.license))
		})
	}
}
