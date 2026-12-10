// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A per-requirement option gets the same OptionEntry.Name as on an option
// line: the long name of a known option, for a short name, an alias or a
// prefix. Before, a short name such as "-i" and the alias "--pypi-url" were
// kept as written after a requirement, but an option line gave
// "--index-url".
func TestParse_PerLineOptionNames(t *testing.T) {
	tests := []struct {
		option string // the option and its value
		want   string
		// optionLine is true when an option line gives an OptionEntry for
		// the option. "-r", "-c" and "-e" give other entries there.
		optionLine bool
	}{
		{"-i https://x", "--index-url", true},
		{"-ihttps://x", "--index-url", true},
		{"--pypi-url https://x", "--index-url", true},
		{"--pypi https://x", "--index-url", true},
		{"--index-url https://x", "--index-url", true},
		{"-f ./wheels", "--find-links", true},
		{"--extra-index-url https://x", "--extra-index-url", true},
		{"--pre", "--pre", true},
		{"-r other.txt", "--requirement", false},
		{"-rother.txt", "--requirement", false},
		{"-c constraints.txt", "--constraint", false},
		{"-e ./b", "--editable", false},
		{"-C x=y", "--config-settings", false},
		// Unknown options are kept as written.
		{"-b", "-b", true},
		{"--unknown-flag", "--unknown-flag", true},
	}
	for _, tt := range tests {
		t.Run(tt.option, func(t *testing.T) {
			for _, line := range []string{"foo " + tt.option, "-e ./a " + tt.option} {
				f, err := Parse(line)
				require.NoError(t, err, line)
				require.Len(t, f.Entries, 1, line)
				var options []OptionEntry
				switch e := f.Entries[0].(type) {
				case *RequirementEntry:
					options = e.Options
				case *UnnamedEntry:
					options = e.Options
				default:
					t.Fatalf("%s: got %T", line, e)
				}
				require.Len(t, options, 1, line)
				assert.Equal(t, tt.want, options[0].Name, line)
			}

			if !tt.optionLine {
				return
			}
			f, err := Parse(tt.option)
			require.NoError(t, err)
			require.NotEmpty(t, f.Entries)
			o, ok := f.Entries[0].(*OptionEntry)
			require.True(t, ok, "got %T", f.Entries[0])
			assert.Equal(t, tt.want, o.Name, "the option line gives the same name")
		})
	}
}
