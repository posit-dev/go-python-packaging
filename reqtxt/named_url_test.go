// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"testing"

	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An archive-like line with "@" after a name that is not a path is a
// "name @ url" requirement, as in pip's _get_url_from_path (pip 21.2.4).
func TestParse_ArchiveLikeNameWithURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			// Found by fuzzing. String() wrote "0.tAr @ 0", which did not
			// parse back.
			name:  "archive-like name, no spaces",
			input: "0.tAr@0",
			want:  []string{"requirement 0.tAr @ 0 hashes "},
		},
		{
			name:  "archive-like name with spaces",
			input: "0.tAr @ 0",
			want:  []string{"requirement 0.tAr @ 0 hashes "},
		},
		{
			name:  "zip name with an https URL",
			input: "foo.zip @ https://example.com/foo.zip",
			want:  []string{"requirement foo.zip @ https://example.com/foo.zip hashes "},
		},
		{
			name:  "wheel name with an https URL and a marker",
			input: `foo.whl@https://example.com/x ; os_name == "posix"`,
			want:  []string{`requirement foo.whl @ https://example.com/x ; os_name == "posix" hashes `},
		},
		{
			name:  "archive-like name with a URL that starts with a hash",
			input: "foo.tar@#frag",
			want:  []string{"requirement foo.tar @#frag hashes "},
		},
		{
			name:  "relative path with @ stays a path",
			input: "./foo.zip@x",
			want:  []string{"unnamed ./foo.zip@x"},
		},
		{
			name:  "archive with no @ stays a path",
			input: "foo-1.0-py3-none-any.whl",
			want:  []string{"unnamed foo-1.0-py3-none-any.whl"},
		},
		{
			name:  "URL with @ stays a URL",
			input: "https://user@example.com/foo.zip",
			want:  []string{"unnamed https://user@example.com/foo.zip"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, entryValues(f))

			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, tt.want, entryValues(again), "same entries after a round trip")
		})
	}
}

// A path or archive followed by "@" and other text is still an error when the
// text before "@" looks like a path, as in pip.
func TestParse_PathWithAtAndTrailingText(t *testing.T) {
	for _, input := range []string{"a/b.whl @ x", ".foo.tar.gz @ x"} {
		t.Run(input, func(t *testing.T) {
			_, err := Parse(input)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "does not support markers or trailing content")
		})
	}
}

// A "name @ url" line with no URL, or with text after the URL, is an error.
func TestParse_ArchiveLikeNameWithBadURL(t *testing.T) {
	for _, input := range []string{
		"0.tar@",
		"0.tar @",
		"0.tar @ https://example.com/x extra",
		"0.tar@https://example.com/x ; bad marker",
	} {
		t.Run(input, func(t *testing.T) {
			_, err := Parse(input)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.True(t, errors.Is(err, requirement.ErrInvalidRequirement), "want requirement.ErrInvalidRequirement")
		})
	}
}
