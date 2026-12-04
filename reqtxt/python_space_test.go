// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isPythonSpace must match Python's str.isspace(). The two sets were compared
// for every code point with Python 3.9: they differ from unicode.IsSpace only
// at U+001C to U+001F.
func TestIsPythonSpace(t *testing.T) {
	tests := []struct {
		r    rune
		want bool
	}{
		// unicode.IsSpace and Python agree.
		{r: ' ', want: true},
		{r: '\t', want: true},
		{r: '\n', want: true},
		{r: '\v', want: true},
		{r: '\f', want: true},
		{r: '\r', want: true},
		{r: 0x0085, want: true}, // next line
		{r: 0x00A0, want: true}, // no-break space
		{r: 0x2028, want: true}, // line separator
		{r: 0x3000, want: true}, // ideographic space

		// Python whitespace that unicode.IsSpace does not include.
		{r: 0x001C, want: true}, // file separator
		{r: 0x001D, want: true}, // group separator
		{r: 0x001E, want: true}, // record separator
		{r: 0x001F, want: true}, // unit separator

		// Not whitespace for either.
		{r: 'a', want: false},
		{r: '#', want: false},
		{r: 0x001B, want: false}, // escape, next to U+001C
		{r: 0x007F, want: false}, // delete
		{r: 0x200B, want: false}, // zero width space
		{r: 0xFEFF, want: false}, // byte order mark
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("U+%04X", tt.r), func(t *testing.T) {
			assert.Equal(t, tt.want, isPythonSpace(tt.r))
		})
	}
}

// pip finds comments and trims a line with Python's whitespace, so U+001F
// before "#" starts a comment, and U+001F at the start or end of a line is
// removed. Checked with pip 21.2.4.
func TestParse_PythonWhitespace(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// want is the describeEntry text of each entry, before and after the
		// round trip through String().
		want []string
		// wantErr is a part of the error text. A row with wantErr expects an
		// error.
		wantErr string
	}{
		{
			name:  "comment after U+001F on an option line",
			input: "--index-url=a\x1f#b",
			want:  []string{"option --index-url=a"},
		},
		{
			name:  "comment after U+001F on a requirement line",
			input: "foo\x1f#bar",
			want:  []string{"requirement foo"},
		},
		{
			name:  "U+001F at the start of a line",
			input: "\x1ffoo",
			want:  []string{"requirement foo"},
		},
		{
			name:  "U+001F at the end of a line",
			input: "foo\x1f",
			want:  []string{"requirement foo"},
		},
		{
			// A whole-line comment that ends with a backslash does not join
			// the next line.
			name:  "whole-line comment after U+001F ends with a backslash",
			input: "\x1f# comment \\\nfoo",
			want:  []string{"requirement foo"},
		},
		{
			// pip also stops the marker at the "#", so the marker is invalid.
			name:    "comment after U+001F inside a marker literal",
			input:   `foo; os_name == "a` + "\x1f" + `#b"`,
			wantErr: "invalid PEP 508 requirement",
		},
		{
			// pip starts the options only at " -", so U+001F does not. String()
			// writes the "-" as `\x2d`, as after any whitespace of
			// isPythonSpace. The value is the same.
			name:  "dash after U+001F inside a marker literal",
			input: `foo; os_name == 'a` + "\x1f" + `-b'`,
			want:  []string{"requirement foo; os_name == \"a\x1f\\x2db\""},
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
			got := make([]string, len(f.Entries))
			for i, e := range f.Entries {
				got[i] = describeEntry(e)
			}
			assert.Equal(t, tt.want, got)

			again, err := Parse(f.String())
			require.NoError(t, err, "String() output parses again: %q", f.String())
			gotAgain := make([]string, len(again.Entries))
			for i, e := range again.Entries {
				gotAgain[i] = describeEntry(e)
			}
			assert.Equal(t, tt.want, gotAgain, "same entries after a round trip")
		})
	}
}

// File.String() must write a value with U+001F so that Parse reads it back to
// the same value: Parse now trims U+001F from the end of a line, and finds a
// comment at U+001F then "#".
func TestFileString_PythonWhitespace(t *testing.T) {
	tests := []struct {
		name       string
		entry      Entry
		wantString string
	}{
		{
			name:       "option value with U+001F then a hash",
			entry:      &OptionEntry{Name: "--index-url", Value: "a\x1f#b"},
			wantString: "--index-url=\"a\x1f\"\\#\"b\"",
		},
		{
			name:       "option value that ends with U+001F",
			entry:      &OptionEntry{Name: "--index-url", Value: "a\x1f"},
			wantString: "--index-url=\"a\x1f\"",
		},
		{
			name:       "include path that ends with U+001F",
			entry:      &IncludeEntry{Path: "a.txt\x1f"},
			wantString: "-r \"a.txt\x1f\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &File{Entries: []Entry{tt.entry}}
			got := f.String()
			assert.Equal(t, tt.wantString, got)

			again, err := Parse(got)
			require.NoError(t, err, "String() output parses again: %q", got)
			assert.Equal(t, entryFields(f), entryFields(again), "same entry after a round trip")
		})
	}
}
