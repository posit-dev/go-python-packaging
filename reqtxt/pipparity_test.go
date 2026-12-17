// SPDX-License-Identifier: Apache-2.0 OR MIT
package reqtxt

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestKnownOptions_NoFabricatedRequirements is the bug these table entries fix.
// An option missing from knownOptions is assumed boolean, so its argument is
// dispatched as its own line and becomes a requirement. Every one of these is a
// real pip SUPPORTED_OPTIONS entry, so this fired on valid files -- and a
// consumer that resolves the closure of every requirement then hunts for a
// package that does not exist.
func TestKnownOptions_NoFabricatedRequirements(t *testing.T) {
	for _, tc := range []struct {
		content   string
		wantName  string
		wantValue string
	}{
		{"--use-feature 2020-resolver", optUseFeature, "2020-resolver"},
		{"--use-feature=2020-resolver", optUseFeature, "2020-resolver"},
		{"--all-releases :all:", optAllReleases, ":all:"},
		{"--all-releases mypkg,other", optAllReleases, "mypkg,other"},
		{"--only-final :all:", optOnlyFinal, ":all:"},
		{"--only-final=mypkg", optOnlyFinal, "mypkg"},
	} {
		t.Run(tc.content, func(t *testing.T) {
			f, err := Parse(tc.content)
			require.NoError(t, err)

			require.Len(t, f.Entries, 1, "must not also produce a requirement")
			oe, ok := f.Entries[0].(*OptionEntry)
			require.True(t, ok, "want *OptionEntry, got %T", f.Entries[0])
			assert.Equal(t, tc.wantName, oe.Name)
			assert.Equal(t, tc.wantValue, oe.Value)

			assert.Empty(t, f.Requirements(), "no requirement may be fabricated")
		})
	}
}

// TestKnownOptions_CoversPipSupportedOptions guards against the same class of gap
// reappearing. Every long option in pip's SUPPORTED_OPTIONS must be handled
// here, either in knownOptions or by a dedicated dispatch path.
func TestKnownOptions_CoversPipSupportedOptions(t *testing.T) {
	// pip's SUPPORTED_OPTIONS, by long spelling (pip 26.1, req_file.py).
	pipSupported := []string{
		"--index-url", "--extra-index-url", "--no-index",
		"--constraint", "--requirement", "--editable",
		"--find-links", "--no-binary", "--only-binary", "--prefer-binary",
		"--require-hashes", "--pre", "--all-releases", "--only-final",
		"--trusted-host", "--use-feature",
	}
	// These have their own dispatch and never reach knownOptions.
	dispatchedElsewhere := map[string]bool{
		"--constraint": true, "--requirement": true, "--editable": true,
	}

	for _, opt := range pipSupported {
		if dispatchedElsewhere[opt] {
			continue
		}
		_, known := knownOptions[opt]
		assert.True(t, known, "%s is in pip's SUPPORTED_OPTIONS but not knownOptions", opt)
	}
}

// TestStandaloneHash_IsNotAnError pins parity with pip, which logs "line %s has
// --hash but no requirement, and will be ignored" (req_file.py) and carries on.
// Rejecting the file made this package stricter than the thing it models.
//
// pip checks only the ":" and the algorithm of such a --hash. It never uses
// the digest, so a short, empty or non-hex digest is not an error either.
func TestStandaloneHash_IsNotAnError(t *testing.T) {
	for _, content := range []string{
		"--hash=sha256:abc",
		"--hash sha256:abc",
		"requests==2.0\n--hash=sha256:abc",
		"--hash=sha256:",
		"--hash=sha512:not-hex",
		"--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca",
	} {
		t.Run(content, func(t *testing.T) {
			f, err := Parse(content)
			require.NoError(t, err, "pip accepts this file")

			var found bool
			for _, o := range f.Options() {
				if o.Name == "--hash" {
					found = true
				}
			}
			assert.True(t, found,
				"the line is surfaced rather than dropped, so a caller can warn as pip does")
		})
	}
}

// splitHash makes the checks of pip's optparse callback for --hash: the value
// has a ":", and the algorithm before the first ":" is sha256, sha384 or
// sha512, in lower case. It does not check the digest, which is the text after
// the first ":", as it is.
func TestSplitHash(t *testing.T) {
	const (
		malformed  = `expected "algorithm:digest"`
		notAllowed = "allowed hash algorithms for --hash are sha256, sha384, sha512"
	)
	tests := []struct {
		name, raw            string
		wantAlgo, wantDigest string
		wantErr              string // "" when splitHash returns no error
	}{
		// Each allowed algorithm.
		{name: "sha256", raw: "sha256:abc", wantAlgo: "sha256", wantDigest: "abc"},
		{name: "sha384", raw: "sha384:abc", wantAlgo: "sha384", wantDigest: "abc"},
		{name: "sha512", raw: "sha512:abc", wantAlgo: "sha512", wantDigest: "abc"},

		// The digest is not checked.
		{name: "full-length digest", raw: "sha256:" + strings.Repeat("e", 64), wantAlgo: "sha256", wantDigest: strings.Repeat("e", 64)},
		{name: "empty digest", raw: "sha256:", wantAlgo: "sha256", wantDigest: ""},
		{name: "digest that is not hex", raw: "sha512:not-hex", wantAlgo: "sha512", wantDigest: "not-hex"},
		{name: "split at the first colon", raw: "sha256:a:b", wantAlgo: "sha256", wantDigest: "a:b"},
		{name: "digest with white space", raw: "sha256:a b", wantAlgo: "sha256", wantDigest: "a b"},

		// No ":".
		{name: "empty value", raw: "", wantErr: malformed},
		{name: "no colon", raw: "sha256", wantErr: malformed},
		{name: "equals sign in place of colon", raw: "sha256=abc", wantErr: malformed},

		// An algorithm that pip does not allow.
		{name: "empty algorithm", raw: ":abc", wantErr: notAllowed},
		{name: "md5", raw: "md5:abc", wantErr: notAllowed},
		{name: "sha1", raw: "sha1:abc", wantErr: notAllowed},
		{name: "sha224", raw: "sha224:abc", wantErr: notAllowed},
		{name: "sha3_256", raw: "sha3_256:abc", wantErr: notAllowed},
		{name: "upper case", raw: "SHA256:abc", wantErr: notAllowed},
		{name: "mixed case", raw: "Sha256:abc", wantErr: notAllowed},
		{name: "space before the algorithm", raw: " sha256:abc", wantErr: notAllowed},
		{name: "space after the algorithm", raw: "sha256 :abc", wantErr: notAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			algo, digest, err := splitHash(tt.raw, 7)
			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.Equal(t, tt.wantAlgo, algo, "algorithm")
				assert.Equal(t, tt.wantDigest, digest, "digest")
				return
			}
			require.ErrorIs(t, err, ErrInvalidRequirementsFile)
			assert.Contains(t, err.Error(), "line 7: ")
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Empty(t, algo, "algorithm")
			assert.Empty(t, digest, "digest")
		})
	}
}

// The digest of a requirement's --hash is checked, which is stricter than pip.
// pip does not check a digest: it installs a file when any digest matches it.
// So pip installs the requirement with one good and one short digest, but
// Parse rejects it. The changelog says so.
func TestRequirementHash_DigestIsChecked(t *testing.T) {
	good := "sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	for _, tt := range []struct {
		content string
		wantErr string
	}{
		{"foo --hash=sha256:abc", "a sha256 digest must be 64 hexadecimal characters"},
		{"foo --hash=" + good + " --hash=sha256:abc", "a sha256 digest must be 64 hexadecimal characters"},
		{"foo --hash=sha512:" + strings.Repeat("g", 128), "a sha512 digest must be 128 hexadecimal characters"},
	} {
		t.Run(tt.content, func(t *testing.T) {
			_, err := Parse(tt.content)
			require.ErrorIs(t, err, ErrInvalidRequirementsFile)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}

	f, err := Parse("foo --hash=" + good)
	require.NoError(t, err)
	require.Len(t, f.Requirements(), 1)
}

// TestStandaloneHash_InvalidValueIsAnError: pip checks the value of --hash on
// every line, also on a line with no requirement, so a bad value is an error
// there too. pip's optparse callback rejects a value with no ":" and an
// algorithm that is not sha256, sha384 or sha512, and optparse rejects a
// "--hash" with no value. The digest is not checked here, as in pip (see
// TestStandaloneHash_IsNotAnError).
func TestStandaloneHash_InvalidValueIsAnError(t *testing.T) {
	for _, tt := range []struct {
		content string
		wantErr string
	}{
		{"--hash=md5:abc", "allowed hash algorithms for --hash are sha256, sha384, sha512"},
		{"--hash md5:abc", "allowed hash algorithms for --hash are sha256, sha384, sha512"},
		{"--hash=nocolon", "expected \"algorithm:digest\""},
		{"--hash=", "expected \"algorithm:digest\""},
		{"--hash", "--hash requires a value"},
		{"requests==2.0\n--hash=md5:abc", "allowed hash algorithms"},
	} {
		t.Run(tt.content, func(t *testing.T) {
			_, err := Parse(tt.content)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// TestStandaloneHash_DoesNotAttachToAPrecedingRequirement guards the thing that
// made this an error in the first place: a file-level --hash must not be mistaken
// for a hash belonging to an earlier requirement.
func TestStandaloneHash_DoesNotAttachToAPrecedingRequirement(t *testing.T) {
	f, err := Parse("requests==2.0\n--hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca")
	require.NoError(t, err)

	reqs := f.Requirements()
	require.Len(t, reqs, 1)
	assert.Empty(t, reqs[0].Hashes, "the standalone --hash belongs to no requirement")
}

// TestFlatten_NilOpenIsAnErrorNotAPanic covers the guard: open is called for the
// root before anything else, so a nil callback used to panic on first deref. In a
// CLI a stack trace is a materially worse failure than an error string.
func TestFlatten_NilOpenIsAnErrorNotAPanic(t *testing.T) {
	require.NotPanics(t, func() {
		_, err := Flatten("root.txt", nil)
		assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
	})
}

// TestTrailingSemicolonStillRejected records a NON-change. A review claimed pip
// accepts "requests;" where this package rejects it. Checked against packaging
// 26.3: Requirement("requests;") raises InvalidRequirement ("Expected a marker
// variable or quoted string"), so the rejection is faithful and stays.
func TestTrailingSemicolonStillRejected(t *testing.T) {
	for _, content := range []string{"requests;", "requests ;"} {
		t.Run(content, func(t *testing.T) {
			_, err := Parse(content)
			assert.ErrorIs(t, err, ErrInvalidRequirementsFile,
				"packaging raises InvalidRequirement here too")
		})
	}
}
