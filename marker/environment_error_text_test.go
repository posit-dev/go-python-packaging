// SPDX-License-Identifier: Apache-2.0 OR MIT

package marker

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/tags"
)

// The errors from Lookup, With, and EnvironmentFromTarget show the input
// cut to a short length, with control characters escaped.
func TestEnvironmentErrors_CutAndEscapeInput(t *testing.T) {
	long := "x\n\x1b[31m" + strings.Repeat("a", 100_000)
	// A valid version with no minor number, so majorMinor fails after
	// version.Parse succeeds.
	longVersion := "3+" + strings.Repeat("a", 60_000)

	id := testIdentity()
	badFull := testIdentity()
	badFull.PythonFullVersion = long
	noMinor := testIdentity()
	noMinor.PythonFullVersion = longVersion

	tests := []struct {
		name string
		call func() error
	}{
		{"Lookup", func() error { _, err := Environment{}.Lookup(long); return err }},
		{"With", func() error { _, err := Environment{}.With(map[string]string{long: "v"}); return err }},
		{"unsupported OS", func() error {
			_, err := EnvironmentFromTarget(tags.Target{OS: long, Arch: "x86_64"}, id)
			return err
		}},
		{"malformed python_full_version", func() error {
			_, err := EnvironmentFromTarget(tags.Target{OS: "linux", Arch: "x86_64"}, badFull)
			return err
		}},
		{"python_full_version with no minor", func() error {
			_, err := EnvironmentFromTarget(tags.Target{OS: "linux", Arch: "x86_64"}, noMinor)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			require.Error(t, err)
			text := err.Error()
			assert.Less(t, len(text), 1000)
			assert.NotContains(t, text, "\n")
			assert.NotContains(t, text, "\x1b")
		})
	}
}
