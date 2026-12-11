// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// markerDepthLimit is pep508.MaxMarkerDepth, which this package cannot import.
	markerDepthLimit = 100
	deepItem         = `python_version >= "3.8"`
	// maxErrorLen is the most bytes an error for a long input may have.
	maxErrorLen = 1000
	hugeLen     = 2_000_000
)

// deepMarker returns deepItem inside depth pairs of parentheses.
func deepMarker(depth int) string {
	return strings.Repeat("(", depth) + deepItem + strings.Repeat(")", depth)
}

func TestParse_DeepMarker(t *testing.T) {
	tests := []struct {
		name string
		// input builds the input when its case runs.
		input func() string
		// wantEntries is the number of entries on success.
		wantEntries int
		// wantLine is the line of the error. Zero means no error.
		wantLine int
	}{
		{
			name:        "marker at limit",
			input:       func() string { return "foo; " + deepMarker(markerDepthLimit) },
			wantEntries: 1,
		},
		{
			name:        "marker at limit on line 3",
			input:       func() string { return "bar\nbaz\nfoo; " + deepMarker(markerDepthLimit) + "\n" },
			wantEntries: 3,
		},
		{
			name:     "marker over limit",
			input:    func() string { return "foo; " + deepMarker(markerDepthLimit+1) },
			wantLine: 1,
		},
		{
			name:     "marker over limit on line 3",
			input:    func() string { return "bar\nbaz\nfoo>=1.0; " + deepMarker(markerDepthLimit+1) + "\nqux\n" },
			wantLine: 3,
		},
		{
			name: "marker over limit with a per-requirement option",
			input: func() string {
				return "foo; " + deepMarker(markerDepthLimit+1) + " --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca"
			},
			wantLine: 1,
		},
		{
			// Before the limit, about 1.3M "(" overflowed the Go stack.
			name:     "2M open parentheses",
			input:    func() string { return "foo; " + strings.Repeat("(", hugeLen) },
			wantLine: 1,
		},
		{
			name:     "2M closed parentheses on line 2",
			input:    func() string { return "bar\nfoo; " + deepMarker(hugeLen) },
			wantLine: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse(tt.input())
			if tt.wantLine == 0 {
				require.NoError(t, err)
				require.Len(t, f.Entries, tt.wantEntries)
				last, ok := f.Entries[len(f.Entries)-1].(*RequirementEntry)
				require.True(t, ok, "last entry is a *RequirementEntry")
				assert.Equal(t, deepItem, last.Requirement.Marker.String())
				return
			}

			require.Error(t, err)
			text := err.Error()
			require.Less(t, len(text), maxErrorLen, "error text is short")
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.True(t, errors.Is(err, requirement.ErrInvalidRequirement), "want requirement.ErrInvalidRequirement")
			assert.Contains(t, text, "line "+strconv.Itoa(tt.wantLine)+": ")
			assert.Contains(t, text, "Marker has more than 100 nested parentheses")
		})
	}
}

// The errors that reqtxt makes itself quote only the start of a long value.
func TestParse_LongValueInErrorText(t *testing.T) {
	big := strings.Repeat("a", hugeLen)

	tests := []struct {
		name  string
		input string
		// wantText is a substring of the error text.
		wantText string
	}{
		{
			name:     "long editable target",
			input:    "-e " + big,
			wantText: `editable requirement "` + big[:errtext.MaxLen] + `"... (2000000 bytes) is not a recognized`,
		},
		{
			name:     "long direct reference with a marker",
			input:    "./" + big + " ; extra",
			wantText: `direct-reference requirement "./` + big[:errtext.MaxLen-2] + `"... (2000010 bytes) does not support markers`,
		},
		{
			name:     "long unexpected token",
			input:    "foo --hash=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca " + big,
			wantText: `unexpected token "` + big[:errtext.MaxLen] + `"... (2000000 bytes) (expected a per-requirement option)`,
		},
		{
			name:     "long malformed hash",
			input:    "foo --hash=" + big,
			wantText: `malformed --hash value "` + big[:errtext.MaxLen] + `"... (2000000 bytes): expected`,
		},
		{
			// Not a reqtxt error: the requirement parser's syntax error is short too.
			name:     "long bad escape in a marker",
			input:    `foo; python_version == "` + big + `\q"`,
			wantText: "invalid marker expression",
		},
		{
			// Not a reqtxt error: the version specifier error is short too.
			// The specifier is less than version.MaxSpecifiersLen, so that
			// the specifier parser gets to it.
			name:     "long bad version specifier",
			input:    "foo==1." + big[:500_000] + "!",
			wantText: `invalid version specifier "==1.` + big[:errtext.MaxLen-4] + `"... (500005 bytes): improper constraint`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input + "\n")
			require.Error(t, err)
			text := err.Error()
			require.Less(t, len(text), maxErrorLen, "error text is short")
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.Contains(t, text, "line 1: ")
			assert.Contains(t, text, tt.wantText)
		})
	}
}

func TestFlatten_LongPathInErrorText(t *testing.T) {
	longPath := "/" + strings.Repeat("a", hugeLen)
	quoted := `"` + longPath[:errtext.MaxLen] + `"... (2000001 bytes)`

	tests := []struct {
		name     string
		open     func(string) ([]byte, error)
		wantText string
	}{
		{
			name:     "file includes itself",
			open:     func(p string) ([]byte, error) { return []byte("-r " + p + "\n"), nil },
			wantText: quoted + " recursively includes itself",
		},
		{
			name:     "file cannot be opened",
			open:     func(string) ([]byte, error) { return nil, errors.New("no such file") },
			wantText: "opening " + quoted + ": no such file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Flatten(longPath, tt.open)
			require.Error(t, err)
			text := err.Error()
			require.Less(t, len(text), maxErrorLen, "error text is short")
			assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
			assert.Contains(t, text, tt.wantText)
		})
	}
}

func TestParse_ManyOptionsOnOneLine(t *testing.T) {
	// manyOptions is the number of options on the line. When dispatchLine
	// recursed once for each option, 40,000 options took 2.5 seconds, and the
	// time grew with the square of the count, so this many took about 15
	// seconds. It is one less than maxLineOptions, so a case can add one more
	// option and stay at the limit.
	const manyOptions = maxLineOptions - 1

	tests := []struct {
		name string
		// input builds the input when its case runs.
		input func() string
		// wantCount is the number of entries on success.
		wantCount int
		// wantName is the name of every entry on success: an OptionEntry
		// name, or "-r" for an IncludeEntry.
		wantName string
		// wantErr is a substring of the error. Empty means no error.
		wantErr string
	}{
		{
			name:      "many flags",
			input:     func() string { return strings.Repeat("--pre ", manyOptions) },
			wantCount: manyOptions,
			wantName:  optPre,
		},
		{
			name:      "many options with values",
			input:     func() string { return strings.Repeat("--extra-index-url https://a ", manyOptions) },
			wantCount: manyOptions,
			wantName:  optExtraIndexURL,
		},
		{
			name:      "many flags, each followed by an ignored token",
			input:     func() string { return strings.Repeat("--pre foo ", manyOptions) },
			wantCount: manyOptions,
			wantName:  optPre,
		},
		{
			// pip uses only the first include of the line.
			name:      "many includes",
			input:     func() string { return strings.Repeat("-r a.txt ", manyOptions) },
			wantCount: 1,
			wantName:  "-r",
		},
		{
			name:      "many flags, then an include",
			input:     func() string { return strings.Repeat("--pre ", manyOptions) + "-r a.txt" },
			wantCount: 1,
			wantName:  "-r",
		},
		{
			name:    "flags one over the line limit",
			input:   func() string { return strings.Repeat("--pre ", maxLineOptions+1) },
			wantErr: "line 1: the line has more than 100000 options",
		},
		{
			name:    "requirement options one over the line limit",
			input:   func() string { return "foo" + strings.Repeat(" --x", maxLineOptions+1) },
			wantErr: "line 1: the line has more than 100000 options",
		},
		{
			name: "editable options one over the line limit",
			input: func() string {
				return "-e ./pkg" + strings.Repeat(" --hash=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1", maxLineOptions+1)
			},
			wantErr: "line 1: the line has more than 100000 options",
		},
		{
			name:    "many flags, then an invalid option",
			input:   func() string { return strings.Repeat("--pre ", manyOptions) + "--no-index=x" },
			wantErr: "line 1: --no-index does not take a value",
		},
		{
			name:    "many includes, then an option with no value",
			input:   func() string { return strings.Repeat("-r a.txt ", manyOptions) + "--index-url" },
			wantErr: "line 1: --index-url requires a value",
		},
	}

	// Parse must take linear time. This checks the bytes that Parse
	// allocates, not the time, because a time limit depends on the speed of
	// the machine. The largest row ("requirement options one over the line
	// limit") allocates about 42 MB. Code that copies the entries again for
	// each option allocates GBs here.
	const maxAlloc = 128 << 20

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.input()
			var f *File
			var err error
			allocbudget.CheckMaxBytes(t, maxAlloc, func() { f, err = Parse(input) })
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRequirementsFile), "want ErrInvalidRequirementsFile")
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, f.Entries, tt.wantCount)
			for i, e := range f.Entries {
				var name string
				switch v := e.(type) {
				case *OptionEntry:
					name = v.Name
				case *IncludeEntry:
					name = "-r"
				}
				if name != tt.wantName {
					t.Fatalf("entry %d is %T %q, want %q", i, e, name, tt.wantName)
				}
			}
		})
	}
}

// TestParse_OptionLineOrder checks that the loop in dispatchLine keeps the
// options of a line in order.
func TestParse_OptionLineOrder(t *testing.T) {
	f, err := Parse("--pre --index-url=https://a foo --no-index --trusted-host h")
	require.NoError(t, err)
	assert.Equal(t, []OptionEntry{
		{Name: optPre, Source: Source{Line: 1}},
		{Name: optIndexURL, Value: "https://a", Source: Source{Line: 1}},
		{Name: optNoIndex, Source: Source{Line: 1}},
		{Name: optTrustedHost, Value: "h", Source: Source{Line: 1}},
	}, f.Options())
}
