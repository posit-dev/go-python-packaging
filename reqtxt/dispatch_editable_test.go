// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dispatchEditable reads the target of a "-e" option, from "=value" or from
// the next token, and the per-requirement options after it.
func TestDispatchEditable(t *testing.T) {
	hex1 := strings.Repeat("a", 64)
	hex2 := strings.Repeat("b", 64)

	tests := []struct {
		name    string
		hasEq   bool
		eqValue string
		rest    []string
		// want is the entry, without Editable, which is always true. It is
		// nil when wantErr is set.
		want    *UnnamedEntry
		wantErr string
	}{
		// Where the target comes from.
		{
			name: "target is the next token",
			rest: []string{"./pkg"},
			want: &UnnamedEntry{Raw: "./pkg", Kind: KindLocalPath},
		},
		{
			name:  "target after =",
			hasEq: true, eqValue: "./pkg",
			want: &UnnamedEntry{Raw: "./pkg", Kind: KindLocalPath},
		},
		{
			name:  "target after =, then an option",
			hasEq: true, eqValue: "./pkg",
			rest: []string{"--hash=sha256:" + hex1},
			want: &UnnamedEntry{Raw: "./pkg", Kind: KindLocalPath, Hashes: []Hash{{"sha256", hex1}}},
		},

		// The kind of target.
		{
			name: "VCS URL with an egg",
			rest: []string{"git+https://h/r#egg=name"},
			want: &UnnamedEntry{Raw: "git+https://h/r#egg=name", Kind: KindVCS, EggName: "name"},
		},
		{
			name: "URL",
			rest: []string{"https://h/pkg-1.0.tar.gz"},
			want: &UnnamedEntry{Raw: "https://h/pkg-1.0.tar.gz", Kind: KindURL},
		},
		{
			name: "archive without a slash",
			rest: []string{"pkg-1.0.tar.gz"},
			want: &UnnamedEntry{Raw: "pkg-1.0.tar.gz", Kind: KindLocalPath},
		},
		{
			name: "current directory",
			rest: []string{"."},
			want: &UnnamedEntry{Raw: ".", Kind: KindLocalPath},
		},

		// A "file:" URL: the extras are removed before the egg check, and
		// Raw keeps them.
		{
			name: "file:/// URL with extras after the egg",
			rest: []string{"file:///abs/pkg#egg=pkg[extra]"},
			want: &UnnamedEntry{Raw: "file:///abs/pkg#egg=pkg[extra]", Kind: KindURL, EggName: "pkg"},
		},
		{
			name: "upper-case FILE: with extras after the egg",
			rest: []string{"FILE:./pkg#egg=pkg[dev,test]"},
			want: &UnnamedEntry{Raw: "FILE:./pkg#egg=pkg[dev,test]", Kind: KindLocalPath, EggName: "pkg"},
		},
		{
			name: "file: URL with extras and no egg",
			rest: []string{"file:./pkg[dev]"},
			want: &UnnamedEntry{Raw: "file:./pkg[dev]", Kind: KindLocalPath},
		},

		// Options after the target.
		{
			name: "two hashes, with = and as the next token",
			rest: []string{"./pkg", "--hash=sha256:" + hex1, "--hash", "sha256:" + hex2},
			want: &UnnamedEntry{Raw: "./pkg", Kind: KindLocalPath, Hashes: []Hash{{"sha256", hex1}, {"sha256", hex2}}},
		},
		{
			// A short option name is kept as written. On an option line,
			// "-e" is changed to "--editable".
			name: "a second -e is an option of the first",
			rest: []string{"./a", "-e", "./b"},
			want: &UnnamedEntry{Raw: "./a", Kind: KindLocalPath, Options: []OptionEntry{{Name: "-e", Value: "./b"}}},
		},
		{
			name: "a second --editable is an option of the first",
			rest: []string{"./a", "--editable", "./b"},
			want: &UnnamedEntry{Raw: "./a", Kind: KindLocalPath, Options: []OptionEntry{{Name: "--editable", Value: "./b"}}},
		},
		{
			name: "-- ends the options",
			rest: []string{"./pkg", "--", "not-an-option"},
			want: &UnnamedEntry{Raw: "./pkg", Kind: KindLocalPath},
		},

		// Errors.
		{
			name:    "no target",
			wantErr: "-e/--editable requires a value",
		},
		{
			name:  "empty target after =",
			hasEq: true, eqValue: "",
			wantErr: `editable requirement "" is not a recognized VCS/URL/local-path target`,
		},
		{
			name:    "a project name is not a target",
			rest:    []string{"pkg"},
			wantErr: `editable requirement "pkg" is not a recognized VCS/URL/local-path target`,
		},
		{
			name:    "extras after the egg of a VCS URL",
			rest:    []string{"git+https://h/r#egg=pkg[extra]"},
			wantErr: `the egg fragment "pkg[extra]" is not a valid project name`,
		},
		{
			name:    "only the last extras are removed from a file: URL",
			rest:    []string{"file:./pkg#egg=pkg[a][b]"},
			wantErr: `the egg fragment "pkg[a]" is not a valid project name`,
		},
		{
			name:    "a path as the egg",
			rest:    []string{"git+https://h/r#egg=../../x"},
			wantErr: `the egg fragment "../../x" is not a valid project name`,
		},
		{
			name:    "a token that is not an option",
			rest:    []string{"./pkg", "extra"},
			wantErr: `unexpected token "extra" (expected a per-requirement option)`,
		},
		{
			name:    "--hash with no value",
			rest:    []string{"./pkg", "--hash"},
			wantErr: "--hash requires a value",
		},
		{
			name:    "--hash with a weak algorithm",
			rest:    []string{"./pkg", "--hash=md5:" + strings.Repeat("a", 32)},
			wantErr: "allowed hash algorithms for --hash are sha256, sha384, sha512",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, remaining, err := dispatchEditable(tt.hasEq, tt.eqValue, tt.rest, 7)
			if tt.wantErr != "" {
				require.ErrorIs(t, err, ErrInvalidRequirementsFile)
				assert.Contains(t, err.Error(), "line 7: ")
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.Nil(t, entry)
				return
			}
			require.NoError(t, err)
			assert.Nil(t, remaining, "dispatchEditable reads every token")

			want := *tt.want
			want.Editable = true
			require.IsType(t, &UnnamedEntry{}, entry)
			assert.Equal(t, &want, entry)
		})
	}
}
