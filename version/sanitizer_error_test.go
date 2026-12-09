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
