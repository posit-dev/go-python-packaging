// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pip splits a file with Python's str.splitlines(), so each of these ends a
// line. Checked with pip 21.2.4.
func TestParse_LineBreaks(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "LF", input: "foo\nbar"},
		{name: "CRLF", input: "foo\r\nbar"},
		{name: "CR", input: "foo\rbar"},
		{name: "vertical tab", input: "foo\vbar"},
		{name: "form feed", input: "foo\fbar"},
		{name: "file separator", input: "foo\x1cbar"},
		{name: "group separator", input: "foo\x1dbar"},
		{name: "record separator", input: "foo\x1ebar"},
		{name: "next line U+0085", input: "foo\u0085bar"},
		{name: "line separator U+2028", input: "foo\u2028bar"},
		{name: "paragraph separator U+2029", input: "foo\u2029bar"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			require.NoError(t, err)
			require.Len(t, f.Entries, 2)
			for i, want := range []struct {
				name string
				line int
			}{{"foo", 1}, {"bar", 2}} {
				e, ok := f.Entries[i].(*RequirementEntry)
				require.True(t, ok, "entry %d is a *RequirementEntry", i)
				assert.Equal(t, want.name, e.Requirement.Name)
				assert.Equal(t, want.line, e.Source.Line)
			}
			assert.Equal(t, "foo\nbar", f.String())
		})
	}
}

// A line break inside an option line splits it, as in pip.
func TestParse_LineBreakInOptionLine(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// wantErr is a substring of the error. Empty means no error.
		wantErr string
		// wantString is File.String() on success.
		wantString string
	}{
		{
			// Found by fuzzing. pip reads "-e" with no value.
			name:    "editable then vertical tab",
			input:   "-e\v .",
			wantErr: "line 1: -e/--editable requires a value",
		},
		{
			name:    "requirement option then form feed",
			input:   "-r\fother.txt",
			wantErr: "line 1: -r/--requirement requires a value",
		},
		{
			// Found by fuzzing. pip reads "-" and then the requirement "0".
			name:       "dash then vertical tab",
			input:      "-\v 0",
			wantString: "-\n0",
		},
		{
			name:       "hash option on the next line",
			input:      "foo\v--hash=sha256:abc",
			wantString: "foo\n--hash=sha256:abc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			text := f.String()
			assert.Equal(t, tt.wantString, text)
			again, err := Parse(text)
			require.NoError(t, err, "String() output parses again")
			assert.Equal(t, text, again.String(), "String() is stable")
		})
	}
}

// An include with an empty path is an error. pip fails too, when it tries to
// open the empty path.
func TestParse_EmptyIncludePath(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{
			// Found by fuzzing.
			name:    "long requirement option with equals",
			input:   "--requirement=",
			wantErr: "-r/--requirement requires a value",
		},
		{
			name:    "short requirement option with equals",
			input:   "-r=",
			wantErr: "-r/--requirement requires a value",
		},
		{
			name:    "requirement option with empty quotes",
			input:   "-r ''",
			wantErr: "-r/--requirement requires a value",
		},
		{
			name:    "long constraint option with equals",
			input:   "--constraint=",
			wantErr: "-c/--constraint requires a value",
		},
		{
			name:    "constraint option with empty quotes",
			input:   `-c ""`,
			wantErr: "-c/--constraint requires a value",
		},
		{
			name:    "empty include on line 2",
			input:   "foo\n--requirement=",
			wantErr: "line 2: -r/--requirement requires a value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
