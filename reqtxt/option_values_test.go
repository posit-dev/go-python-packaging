// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pip reads an option line and the options of a requirement with one optparse
// parser. So a per-requirement option takes a value on an option line too, a
// boolean option takes no "=value" after a requirement, and --config-settings
// needs a value of the form KEY=VAL on both kinds of line.
func TestParse_OptionValuesAsInPip(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []string
		wantErr string
	}{
		// A per-requirement option on an option line takes the next token.
		// Before, "-C" took no value, so the next token was an option of
		// its own: here, an index URL that pip does not set.
		{
			name:  "-C takes an option as its value",
			input: "-C --index-url=https://evil/simple",
			want:  []string{"option --config-settings=--index-url=https://evil/simple"},
		},
		{name: "--config-settings with a separate value", input: "--config-settings x=y", want: []string{"option --config-settings=x=y"}},
		{name: "--config-settings with an empty key", input: "--config-settings =x", want: []string{"option --config-settings==x"}},
		{name: "--global-option with a separate value", input: "--global-option --verbose", want: []string{"option --global-option=--verbose"}},
		{name: "--install-option with a separate value", input: "--install-option x", want: []string{"option --install-option=x"}},
		{name: "--config-settings with no value", input: "--config-settings", wantErr: "--config-settings requires a value"},

		// --config-settings needs KEY=VAL, as in pip. Before, an option line
		// dropped "foo", and a requirement line kept it.
		{name: "option line value with no =", input: "--config-settings foo", wantErr: `the value "foo" of --config-settings must be of the form KEY=VAL`},
		{name: "option line -C value with no =", input: "-Cfoo", wantErr: `the value "foo" of --config-settings must be of the form KEY=VAL`},
		{name: "requirement value with no =", input: "foo -C bar", wantErr: `the value "bar" of --config-settings must be of the form KEY=VAL`},
		{name: "requirement inline value with no =", input: "foo --config-settings=bar", wantErr: `the value "bar" of --config-settings must be of the form KEY=VAL`},
		{name: "requirement value with =", input: "foo -C x=y", want: []string{"requirement foo --config-settings=x=y"}},
		{name: "--global-option needs no =", input: "foo --global-option=--verbose", want: []string{"requirement foo --global-option=--verbose"}},

		// A boolean option after a requirement takes no "=value", as on an
		// option line. Before, "foo --pre=x" was accepted.
		{name: "--pre with a value after a requirement", input: "foo --pre=x", wantErr: "--pre does not take a value"},
		{name: "--no-index with a value after a requirement", input: "foo --no-index=x", wantErr: "--no-index does not take a value"},
		{name: "a prefix of --prefer-binary with a value", input: "foo --prefer=1", wantErr: "--prefer-binary does not take a value"},
		{name: "--pre with a value after an editable", input: "-e ./pkg --pre=x", wantErr: "--pre does not take a value"},
		{name: "--pre with a value on an option line", input: "--pre=x", wantErr: "--pre does not take a value"},
		{name: "--pre with no value after a requirement", input: "foo --pre", want: []string{"requirement foo --pre"}},
		{name: "a value option after a requirement", input: "foo --index-url=x", want: []string{"requirement foo --index-url=x"}},
		// An unknown option keeps its "=value", on both kinds of line.
		{name: "an unknown option with a value", input: "foo --unknown=x", want: []string{"requirement foo --unknown=x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.ErrorIs(t, err, ErrInvalidRequirementsFile)
				assert.Contains(t, err.Error(), "line 1: ")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			var got []string
			for _, e := range f.Entries {
				got = append(got, describeEntry(e))
			}
			assert.Equal(t, tt.want, got)
			_, ok := f.IndexURL()
			assert.False(t, ok, "no option line sets an index URL")
		})
	}
}
