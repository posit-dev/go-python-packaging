// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A PKG-INFO is a candidate only at the root of the archive or in a top
// directory, and not in a *.egg-info directory.
func TestIsSDistMetadata(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		// At the root or in a top directory.
		{"PKG-INFO", true},
		{"foo-1.0/PKG-INFO", true},
		{"zzz/PKG-INFO", true},
		{"foo-1.0.dist-info/PKG-INFO", true},

		// A leading "./" does not count, but only one is removed.
		{"./PKG-INFO", true},
		{"./foo-1.0/PKG-INFO", true},
		{"././PKG-INFO", false},
		{"./foo-1.0/vendor/PKG-INFO", false},

		// Deeper than a top directory.
		{"foo-1.0/vendor/PKG-INFO", false},
		{"foo-1.0/foo.egg-info/PKG-INFO", false},
		{"foo-1.0/src/foo.egg-info/PKG-INFO", false},

		// The setuptools copy in a *.egg-info directory.
		{"foo.egg-info/PKG-INFO", false},
		{"./foo.egg-info/PKG-INFO", false},
		{".egg-info/PKG-INFO", false},
		// The suffix must match exactly. Such a directory is still a
		// candidate, so a decoy makes the sdist have two PKG-INFO files.
		{"foo.EGG-INFO/PKG-INFO", true},
		{"foo.egg-info.bak/PKG-INFO", true},

		// The directory is empty, ".", "..", or more than one part.
		{"/PKG-INFO", false},
		{"//PKG-INFO", false},
		{"../PKG-INFO", false},
		{"./../PKG-INFO", false},
		{"foo/../PKG-INFO", false},

		// The file name must be exactly "PKG-INFO".
		{"", false},
		{"PKG-INFO.txt", false},
		{"PKG-INFO/", false},
		{"NOTPKG-INFO", false},
		{"pkg-info", false},
		{"foo-1.0/PKG-INFO.bak", false},
		{"foo-1.0/NOTPKG-INFO", false},
		{"foo-1.0/pkg-info", false},
		{"foo-1.0/", false},

		// "\" is not a path separator in an archive.
		{`foo-1.0\PKG-INFO`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isSDistMetadata(tt.name), "isSDistMetadata(%q)", tt.name)
		})
	}
}
