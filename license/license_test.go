// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import (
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
			// An expression that is not valid is treated as missing, so the
			// classifier tier answers.
			name: "invalid-expression-falls-through", expression: "MIT WITH Commons-Clause",
			classifiers: []string{"License :: OSI Approved :: BSD License"},
			wantNames:   []string{"BSD License"}, wantTypes: []string{"BSD-3-Clause"},
		},
		{
			name: "unknown-id-expression-falls-through", expression: "Totally-Bogus-1.0",
			license:   "MIT",
			wantNames: []string{"MIT"}, wantTypes: []string{"MIT"},
		},
		{
			name: "dangling-operator-falls-through", expression: "MIT AND",
			wantNames: []string{"UNKNOWN"}, wantTypes: []string{"Unknown"},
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
