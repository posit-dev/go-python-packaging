// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"testing"

	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Parse decides whether a package line is a target (an archive, a local path,
// a URL or a VCS reference) or a PEP 508 requirement, as pip does (pip 21.2.4):
//   - An archive-like line with "@" after a name that is not a path is a
//     "name @ url" requirement (_get_url_from_path).
//   - pip removes the marker at the first ";" before it reads a line that is
//     not a URL as a path (parse_req_from_line), also when no whitespace comes
//     before the ";". So an "@", a "/" or an archive extension in the marker
//     does not count. A URL keeps its ";", because pip removes the marker of a
//     URL only at "; ".
//   - A target cannot have a marker or other text after it here, so that is an
//     error.
func TestParse_TargetOrRequirement(t *testing.T) {
	const errTrailing = "does not support markers or trailing content"

	tests := []struct {
		name  string
		input string
		// want is the entryValues of the parsed file, before and after the
		// round trip through String().
		want []string
		// wantErr is a part of the error text. A row with wantErr expects an
		// error, which must always wrap ErrInvalidRequirementsFile.
		wantErr string
		// wantErrIs is a second error that the error must wrap, if any.
		wantErrIs error
	}{
		// "name @ url" requirements.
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
			// The marker is removed only to decide the line type. The "@" in
			// the marker stays in the requirement.
			name:  "wheel name with an https URL and an @ in the marker",
			input: `foo.whl@https://example.com/x ; os_name == "a@b"`,
			want:  []string{`requirement foo.whl @ https://example.com/x ; os_name == "a@b" hashes `},
		},
		{
			name:  "archive-like name with a URL and a marker after a semicolon",
			input: `foo.whl@https://example.com/x ;os_name=="a@b"`,
			want:  []string{`requirement foo.whl @ https://example.com/x ; os_name == "a@b" hashes `},
		},
		{
			name:  "archive-like name with a URL that starts with a hash",
			input: "foo.tar@#frag",
			want:  []string{"requirement foo.tar @#frag hashes "},
		},

		// Requirements with a "/" or an archive extension only in the marker.
		{
			// Before, this was a local path with the Raw text
			// `foo;os_name=="a/b"`.
			name:  "slash in the marker",
			input: `foo;os_name=="a/b"`,
			want:  []string{`requirement foo; os_name == "a/b" hashes `},
		},
		{
			name:  "archive extension in the marker",
			input: `foo;platform_release=="a.whl"`,
			want:  []string{`requirement foo; platform_release == "a.whl" hashes `},
		},

		// Targets.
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
			name:  "archive with no marker",
			input: "foo.tar.gz",
			want:  []string{"unnamed foo.tar.gz"},
		},
		{
			name:  "URL with @ stays a URL",
			input: "https://user@example.com/foo.zip",
			want:  []string{"unnamed https://user@example.com/foo.zip"},
		},
		{
			name:  "URL with a semicolon",
			input: `https://example.com/a.whl;os_name=="x"`,
			want:  []string{`unnamed https://example.com/a.whl;os_name=="x"`},
		},

		// A path or archive with "@" and other text, when the text before "@"
		// looks like a path.
		{
			name:    "path with a slash before @",
			input:   "a/b.whl @ x",
			wantErr: errTrailing,
		},
		{
			name:    "name that starts with a dot before @",
			input:   ".foo.tar.gz @ x",
			wantErr: errTrailing,
		},

		// An archive with an "@" only in its marker. Before, the "@" made the
		// line a requirement named "foo.tar.gz".
		{
			name:    "tar.gz archive with @ in the marker",
			input:   `foo.tar.gz ; platform_release == "a@b"`,
			wantErr: errTrailing,
		},
		{
			name:    "wheel with @ in the marker",
			input:   `foo-1.0-py3-none-any.whl ; os_name == "x@y"`,
			wantErr: errTrailing,
		},
		{
			name:    "zip archive with @ in the second marker clause",
			input:   `foo.zip ; os_name == "x" and platform_release == "@"`,
			wantErr: errTrailing,
		},

		// A target with a marker after a ";" that has no whitespace before it.
		// Before, an archive was a requirement named "foo.tar.gz", and a path
		// kept the marker in its Raw text.
		{
			name:    "archive with a semicolon before a marker with spaces",
			input:   `foo.tar.gz;os_name == "x"`,
			wantErr: errTrailing,
		},
		{
			name:    "archive with a semicolon before a marker with no spaces",
			input:   `foo.tar.gz;os_name=="x"`,
			wantErr: errTrailing,
		},
		{
			name:    "wheel with a semicolon before a marker",
			input:   `foo-1.0-py3-none-any.whl;os_name=="x"`,
			wantErr: errTrailing,
		},
		{
			name:    "archive with a semicolon and no marker",
			input:   `foo.tar.gz;`,
			wantErr: errTrailing,
		},
		{
			name:    "relative path with a semicolon before a marker",
			input:   `./pkg;os_name=="x"`,
			wantErr: errTrailing,
		},
		{
			name:    "path with a slash and a semicolon before a marker",
			input:   `sub/dir;os_name=="x"`,
			wantErr: errTrailing,
		},
		{
			name:    "relative path with a space before the semicolon",
			input:   `./pkg ;os_name=="x"`,
			wantErr: errTrailing,
		},

		// A "name @ url" line with no URL, or with text after the URL.
		{
			name:      "no URL after @",
			input:     "0.tar@",
			wantErr:   "Expected URL after '@'",
			wantErrIs: requirement.ErrInvalidRequirement,
		},
		{
			name:      "no URL after @ with a space",
			input:     "0.tar @",
			wantErr:   "Expected URL after '@'",
			wantErrIs: requirement.ErrInvalidRequirement,
		},
		{
			name:      "text after the URL",
			input:     "0.tar @ https://example.com/x extra",
			wantErr:   "Expected end of requirement string",
			wantErrIs: requirement.ErrInvalidRequirement,
		},
		{
			name:      "bad marker after the URL",
			input:     "0.tar@https://example.com/x ; bad marker",
			wantErr:   "invalid marker expression",
			wantErrIs: requirement.ErrInvalidRequirement,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				if tt.wantErrIs != nil {
					assert.True(t, errors.Is(err, tt.wantErrIs), "want %v", tt.wantErrIs)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, entryValues(f))

			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, tt.want, entryValues(again), "same entries after a round trip")
		})
	}
}

// isNamedURLRequirement follows pip's _get_url_from_path (pip 21.2.4): a line
// is "name @ url" when it has an "@" before its marker, and the text before
// the "@" does not look like a path. On POSIX, pip's _looks_like_path is true
// for text that contains "/" or starts with ".".
func TestIsNamedURLRequirement(t *testing.T) {
	tests := []struct {
		name string
		args string
		want bool
	}{
		// "name @ url" requirements.
		{name: "archive-like name with spaces around @", args: "foo.zip @ https://example.com/foo.zip", want: true},
		{name: "archive-like name with no spaces", args: "foo.zip@https://example.com/foo.zip", want: true},
		{name: "mixed-case archive extension", args: "0.tAr@0", want: true},
		{name: "URL that starts with a hash", args: "foo.tar@#frag", want: true},
		{name: "whitespace before the name and the @", args: "  foo.zip  @ x", want: true},
		{name: "@ before a marker with a space", args: `foo.whl@https://example.com/x ; os_name == "a@b"`, want: true},
		{name: "@ before a marker with no space", args: `foo.whl@https://example.com/x;os_name=="x"`, want: true},
		{name: "only the first @ counts", args: "foo.zip@user@example.com/x", want: true},
		{
			// pip's _looks_like_path("") is false, so pip also reads this as
			// "name @ url". requirement.Parse then rejects the empty name.
			name: "empty text before @",
			args: "@x",
			want: true,
		},

		// No "@" before the marker.
		{name: "empty args", args: "", want: false},
		{name: "archive with no @", args: "foo-1.0-py3-none-any.whl", want: false},
		{name: "@ only in the marker", args: `foo.tar.gz ; platform_release == "a@b"`, want: false},
		{name: "@ only in the marker with no space", args: `foo.tar.gz;os_name=="a@b"`, want: false},
		{name: "@ right after the semicolon", args: "foo.zip;@x", want: false},

		// The text before "@" looks like a path.
		{name: "relative path", args: "./foo.zip@x", want: false},
		{name: "parent path", args: "../foo.zip@x", want: false},
		{name: "name that starts with a dot", args: ".foo.tar.gz @ x", want: false},
		{name: "path with a slash", args: "a/b.whl @ x", want: false},
		{name: "absolute path", args: "/tmp/foo.zip@x", want: false},
		{name: "slash after whitespace before @", args: "foo /bar.zip @ x", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isNamedURLRequirement(tt.args))
		})
	}
}
