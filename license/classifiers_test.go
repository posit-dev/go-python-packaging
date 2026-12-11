// SPDX-License-Identifier: Apache-2.0 OR MIT

package license

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetLicensesFromPyPIClassifiers(t *testing.T) {
	got := GetLicensesFromPyPIClassifiers([]string{
		"License :: OSI Approved :: BSD License",
		"Programming Language :: Python :: 3",
		"License :: OSI Approved",
		"License :: OSI Approved :: BSD License",
	})
	assert.Equal(t, []string{"BSD License", "OSI Approved", "BSD License"}, got)
}

func TestStandardizeLicensePyPIClassifiers(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"bsd", []string{"License :: OSI Approved :: BSD License"}, []string{"BSD-3-Clause"}},
		{"umbrella-skipped", []string{"License :: OSI Approved"}, []string{"Unknown"}},
		{"dedup", []string{"License :: OSI Approved :: BSD License", "License :: OSI Approved :: BSD License"}, []string{"BSD-3-Clause"}},
		{"none", []string{"Programming Language :: Python :: 3"}, []string{"Unknown"}},
		{"not-included", []string{"License :: Public Domain"}, []string{"Unknown"}},
		// LGPLv3 (without "+") denotes exactly v3, so it must map to
		// LGPL-3.0-only, not the more permissive -or-later form.
		{"lgplv3-is-v3-only", []string{"License :: OSI Approved :: GNU Lesser General Public License v3 (LGPLv3)"}, []string{"LGPL-3.0-only"}},
		// Versionless GPL/LGPL classifiers state no version, so we must not
		// fabricate one; they derive to Unknown.
		{"versionless-gpl-is-unknown", []string{"License :: OSI Approved :: GNU General Public License (GPL)"}, []string{"Unknown"}},
		{"versionless-lgpl-is-unknown", []string{"License :: OSI Approved :: GNU Library or Lesser General Public License (LGPL)"}, []string{"Unknown"}},
		// The full classifier must be in the table, not only its last part.
		{"unknown-prefix-is-unknown", []string{"License :: Not Real :: MIT License"}, []string{"Unknown"}},
		{"unknown-umbrella-is-unknown", []string{"License :: Not Real :: OSI Approved"}, []string{"Unknown"}},
		{"bare-name-is-unknown", []string{"License :: MIT License"}, []string{"Unknown"}},
		// The white space around "::" does not matter.
		{"spacing-is-normalized", []string{"License :: OSI Approved::  MIT License "}, []string{"MIT"}},
		// Classifiers that trove-classifiers added after the table was made.
		// Found by review: they gave Unknown.
		{"0bsd", []string{"License :: OSI Approved :: Zero-Clause BSD (0BSD)"}, []string{"0BSD"}},
		{"blueoak", []string{"License :: OSI Approved :: Blue Oak Model License (BlueOak-1.0.0)"}, []string{"BlueOak-1.0.0"}},
		{"mit-cmu", []string{"License :: OSI Approved :: CMU License (MIT-CMU)"}, []string{"MIT-CMU"}},
		{"ecl-2.0", []string{"License :: OSI Approved :: Educational Community License, Version 2.0 (ECL-2.0)"}, []string{"ECL-2.0"}},
		{"nasa-1.3", []string{"License :: OSI Approved :: NASA Open Source Agreement v1.3 (NASA-1.3)"}, []string{"NASA-1.3"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, StandardizeLicensePyPIClassifiers(tc.in))
		})
	}
}

// The table has each "License ::" classifier of trove-classifiers, and no
// other classifier. testdata/trove_license_classifiers.txt is a copy of the
// list from one release. When a classifier is missing from the table,
// StandardizeLicensePyPIClassifiers gives Unknown for it, and Types does not
// read the free-form License field either.
func TestPyPILicenseTableMatchesTroveClassifiers(t *testing.T) {
	f, err := os.Open("testdata/trove_license_classifiers.txt")
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()

	trove := make(map[string]bool)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		trove[line] = true
	}
	require.NoError(t, scanner.Err())
	require.NotEmpty(t, trove)

	for c := range trove {
		assert.Contains(t, pypiLicenseByClassifier, c, "the table has no entry for this trove classifier")
	}
	for _, lic := range pypiLicenseList {
		assert.True(t, trove[lic.Classifier], "%q is in the table but not in trove-classifiers", lic.Classifier)
	}
}
