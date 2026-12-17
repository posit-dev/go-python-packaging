// SPDX-License-Identifier: Apache-2.0 OR MIT

package version_test

import (
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An error for a long input quotes only the start of the input.
func TestLongInputErrorText(t *testing.T) {
	// Less than version.MaxSpecifiersLen, so that the set parsers get to the
	// error of each test, not to the length error.
	const hugeLen = 500_000
	big := strings.Repeat("a", hugeLen)
	commas := strings.Repeat(",", hugeLen)

	tests := []struct {
		name  string
		parse func() error
		// wantText is a substring of the error text.
		wantText string
	}{
		{
			name: "Parse with a bad version",
			parse: func() error {
				_, err := version.Parse(big)
				return err
			},
			wantText: "malformed version: " + big[:200] + "... (500000 bytes)",
		},
		{
			name: "NewSpecifier with a bad specifier",
			parse: func() error {
				_, err := version.NewSpecifier("==" + big)
				return err
			},
			wantText: "improper specifier: ==" + big[:198] + "... (500002 bytes)",
		},
		{
			name: "NewSpecifiers with a bad constraint",
			parse: func() error {
				_, err := version.NewSpecifiers("==" + big)
				return err
			},
			wantText: "improper constraint: ==" + big[:198] + "... (500002 bytes)",
		},
		{
			name: "NewSpecifiers with an empty || segment",
			parse: func() error {
				_, err := version.NewSpecifiers("==1.0 || || ==" + big)
				return err
			},
			wantText: `improper constraint: empty || segment in "==1.0 || || ==` + big[:186] + `"... (500014 bytes)`,
		},
		{
			name: "NewSpecifiers with a segment of only commas",
			parse: func() error {
				_, err := version.NewSpecifiers("==1.0 || " + commas)
				return err
			},
			// The segment keeps the space after "||".
			wantText: `improper constraint: " ` + commas[:199] + `"... (500001 bytes) has no constraints in it`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.parse()
			require.Error(t, err)
			text := err.Error()
			require.Less(t, len(text), 1000, "error text is short")
			assert.Contains(t, text, tt.wantText)
		})
	}
}
