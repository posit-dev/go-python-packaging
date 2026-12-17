// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checkFileName compares the file name with the metadata. Parse calls
// checkNameVersion first, which rejects a bad Version, so the version error
// of checkFileName is tested here.
func TestCheckFileName(t *testing.T) {
	tests := []struct {
		base, fileType, name, ver string
		wantErr                   string
	}{
		{"foo-1.0-py3-none-any.whl", "bdist_wheel", "foo", "1.0", ""},
		{"Foo_Bar-1.0.0-py3-none-any.whl", "bdist_wheel", "foo.bar", "1.0", ""},
		{"foo-1.0.tar.gz", "sdist", "foo", "1.0", ""},
		{"foo-bar-1.0-1.zip", "sdist", "foo-bar", "1.0.post1", ""},
		{"foo-1.0-py3-none-any.whl", "bdist_wheel", "foo", "not a version", "is not a valid version"},
		{"foo-1.0.tar.gz", "sdist", "foo", "not a version", "is not a valid version"},
		{"foo.whl", "bdist_wheel", "foo", "1.0", "invalid wheel filename"},
		{"bar-1.0-py3-none-any.whl", "bdist_wheel", "foo", "1.0", "the file name does not match"},
		{"foo-2.0-py3-none-any.whl", "bdist_wheel", "foo", "1.0", "the file name does not match"},
		{"bar-1.0.tar.gz", "sdist", "foo", "1.0", "the file name does not match"},
		{"foo-2.0.tar.gz", "sdist", "foo", "1.0", "the file name does not match"},
		// The part after the "-" must be a valid version, not only text.
		{"foo-x.tar.gz", "sdist", "foo", "1.0", "the file name does not match"},
		{"foo.tar.gz", "sdist", "foo", "1.0", "the file name does not match"},
	}
	for _, tt := range tests {
		t.Run(tt.base+"/"+tt.ver, func(t *testing.T) {
			err := checkFileName(tt.base, tt.fileType, tt.name, tt.ver)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrInvalidMetadata)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// An sdist name with many "-" is checked in linear time, not by normalizing
// the text before each "-".
func TestCheckFileName_ManyDashesLinear(t *testing.T) {
	// Upper case, so that each Normalize of a prefix allocates a copy.
	stem := strings.Repeat("A-", 8<<10)
	for _, name := range []string{"b", strings.TrimSuffix(strings.ToLower(stem), "-")} {
		var err error
		allocbudget.CheckMaxBytes(t, 1<<20, func() {
			err = checkFileName(stem+"1.0.tar.gz", "sdist", name, "1.0")
		})
		if name == "b" {
			assert.ErrorIs(t, err, ErrInvalidMetadata)
		} else {
			assert.NoError(t, err)
		}
	}
}
