// SPDX-License-Identifier: Apache-2.0 OR MIT

package version_test

import (
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A sanitizer can change a valid operand into one that is not a version. The
// error then shows the version text once, not empty parentheses.
func TestNewSpecifiersWithSanitizer_BadVersionErrorText(t *testing.T) {
	big := strings.Repeat("a", 2_000_000)

	tests := []struct {
		name      string
		input     string
		sanitized string
		wantErr   string
	}{
		{
			name:      "bad version",
			input:     "==1.0",
			sanitized: "not a version",
			wantErr:   "version parse error: malformed version: not a version",
		},
		{
			// The ".*" is removed before the version is parsed.
			name:      "bad version with a wildcard",
			input:     "==1.0.*",
			sanitized: "bad.*",
			wantErr:   "version parse error: malformed version: bad",
		},
		{
			name:      "long bad version",
			input:     ">=1.0",
			sanitized: big,
			// Parse rejects it for its length, before the regexp reads it.
			wantErr: "version parse error: malformed version: " + big[:200] + "... (2000000 bytes): longer than 65536 bytes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sanitizer := func(string) string { return tt.sanitized }
			_, err := version.NewSpecifiersWithSanitizer(tt.input, sanitizer)
			require.Error(t, err)
			require.Less(t, len(err.Error()), 1000, "error text is short")
			assert.Equal(t, tt.wantErr, err.Error())
		})
	}
}

// A nil sanitizer changes nothing, and does not panic.
func TestNilSanitizer(t *testing.T) {
	for _, input := range []string{">=1.0", "==1.0.*,!=1.0.1 || ===foo", "*"} {
		want, err := version.NewSpecifiers(input)
		require.NoError(t, err)

		got, err := version.NewSpecifiersWithSanitizer(input, nil)
		require.NoError(t, err, "NewSpecifiersWithSanitizer(%q, nil)", input)
		assert.Equal(t, want.String(), got.String())

		_, err = version.NewRSpecifiers(input, nil)
		require.NoError(t, err, "NewRSpecifiers(%q, nil)", input)
	}
	rs, err := version.NewRSpecifiers(">= 1.2-3", nil)
	require.NoError(t, err)
	assert.Equal(t, ">=1.2.3", rs.String())
}

// The sanitizer's result is trimmed of Python whitespace, so String does not
// write whitespace around the operand.
func TestSanitizerResultIsTrimmed(t *testing.T) {
	for _, out := range []string{"\t1.0\r\n", " 1.0", "1.0 ", " 1.0\x1c"} {
		sanitizer := func(string) string { return out }
		for name, parse := range map[string]func(string, func(string) string, ...version.SpecifierOption) (version.Specifiers, error){
			"NewSpecifiersWithSanitizer": version.NewSpecifiersWithSanitizer,
			"NewRSpecifiers":             version.NewRSpecifiers,
		} {
			ss, err := parse(">=0", sanitizer)
			require.NoError(t, err, "%s with sanitizer result %q", name, out)
			assert.Equal(t, ">=1.0", ss.String(), "%s with sanitizer result %q", name, out)
			list := ss.List()
			require.Len(t, list, 1)
			assert.Equal(t, "1.0", list[0].Version())
		}
	}
}
