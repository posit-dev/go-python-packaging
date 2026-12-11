// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
)

// sharesMemory reports whether s is a substring of data in memory, not a
// copy. An empty s shares nothing.
func sharesMemory(s, data string) bool {
	if s == "" || data == "" {
		return false
	}
	start := uintptr(unsafe.Pointer(unsafe.StringData(data)))
	p := uintptr(unsafe.Pointer(unsafe.StringData(s)))
	return p >= start && p+uintptr(len(s)) <= start+uintptr(len(data))
}

// headerBlock gives net/mail the header lines that Python's email parser
// reads, each with a line break, and an empty line at the end when it builds
// the block. For ordinary files, block and body are substrings of data.
func TestHeaderBlock(t *testing.T) {
	tests := []struct {
		name        string
		data        string
		block       string
		body        string
		blockShared bool // block is a substring of data
		bodyShared  bool // body is a substring of data
	}{
		// Ordinary files: no copy.
		{
			name:        "headers and a body",
			data:        "Name: foo\nVersion: 1\n\nbody\n",
			block:       "Name: foo\nVersion: 1\n",
			body:        "body\n",
			blockShared: true,
			bodyShared:  true,
		},
		{
			name:        "CRLF",
			data:        "Name: foo\r\nVersion: 1\r\n\r\nbody\r\n",
			block:       "Name: foo\r\nVersion: 1\r\n",
			body:        "body\r\n",
			blockShared: true,
			bodyShared:  true,
		},
		{
			name:        "folded value",
			data:        "Name: foo\n bar\n\tbaz\n\nb",
			block:       "Name: foo\n bar\n\tbaz\n",
			body:        "b",
			blockShared: true,
			bodyShared:  true,
		},
		{
			name:        "no body",
			data:        "Name: foo\n",
			block:       "Name: foo\n",
			body:        "",
			blockShared: true,
		},
		{
			name:        "empty lines after the first are the body",
			data:        "Name: foo\n\n\n\nbody",
			block:       "Name: foo\n",
			body:        "\n\nbody",
			blockShared: true,
			bodyShared:  true,
		},
		{
			name:        "a line that is not a header starts the body",
			data:        "Name: foo\nX : y\nRequires-Dist: evil\n",
			block:       "Name: foo\n",
			body:        "X : y\nRequires-Dist: evil\n",
			blockShared: true,
			bodyShared:  true,
		},
		{
			name:        "a name that is not ASCII starts the body",
			data:        "Name: foo\nNäme: x\n",
			block:       "Name: foo\n",
			body:        "Näme: x\n",
			blockShared: true,
			bodyShared:  true,
		},

		// No headers: net/mail gets an empty line, which it reads as no
		// headers. It returns an error for no text at all.
		{
			name:  "empty",
			data:  "",
			block: "\n",
			body:  "",
		},
		{
			name:       "only a body",
			data:       "\nbody",
			block:      "\n",
			body:       "body",
			bodyShared: true,
		},
		{
			name:       "a first line that is not a header",
			data:       "garbage\nName: foo\n",
			block:      "\n",
			body:       "garbage\nName: foo\n",
			bodyShared: true,
		},

		// The block is built: each line gets "\n", and an empty line ends it.
		{
			name:       "lone CR line breaks",
			data:       "Name: foo\rVersion: 1\r\rbody",
			block:      "Name: foo\nVersion: 1\n\n",
			body:       "body",
			bodyShared: true,
		},
		{
			name:  "no line break at the end",
			data:  "Name: foo\nVersion: 1",
			block: "Name: foo\nVersion: 1\n\n",
			body:  "",
		},
		{
			name:  "a whitespace line at the end",
			data:  "Name: foo\n ",
			block: "Name: foo\n \n\n",
			body:  "",
		},
		{
			name:       "a first From line is skipped",
			data:       "From x\nName: foo\n\nb",
			block:      "Name: foo\n\n",
			body:       "b",
			bodyShared: true,
		},
		{
			name:       "a From line between headers is skipped",
			data:       "Name: foo\nFrom x\nVersion: 1\n\nb",
			block:      "Name: foo\nVersion: 1\n\n",
			body:       "b",
			bodyShared: true,
		},
		{
			name:  "a last From line starts the body",
			data:  "Name: foo\nFrom x\n\nb",
			block: "Name: foo\n\n",
			body:  "From x\nb",
		},
		{
			name:       "only a From line",
			data:       "From x\n\nb",
			block:      "\n",
			body:       "b",
			bodyShared: true,
		},
		{
			name:       "a line that starts with a colon is skipped",
			data:       "Name: foo\n:bad\nVersion: 1\n\nb",
			block:      "Name: foo\nVersion: 1\n\n",
			body:       "b",
			bodyShared: true,
		},
		{
			name:       "continuation lines at the start are skipped",
			data:       " a\n b\nName: foo\n\nb",
			block:      "Name: foo\n\n",
			body:       "b",
			bodyShared: true,
		},
		{
			name:       "a continuation after a From line is skipped",
			data:       "Name: foo\nFrom x\n bar\nVersion: 1\n\nb",
			block:      "Name: foo\nVersion: 1\n\n",
			body:       "b",
			bodyShared: true,
		},
		{
			name:       "a continuation after a colon line is skipped",
			data:       "Name: foo\n:bad\n cont\nVersion: 1\n\nb",
			block:      "Name: foo\nVersion: 1\n\n",
			body:       "b",
			bodyShared: true,
		},
		{
			name:       "a continuation of a header is kept",
			data:       "From x\nName: foo\n bar\n\nb",
			block:      "Name: foo\n bar\n\n",
			body:       "b",
			bodyShared: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			block, body, err := headerBlock(tt.data, DefaultLimits())
			require.NoError(t, err)
			assert.Equal(t, tt.block, block)
			assert.Equal(t, tt.body, body)
			assert.Equal(t, tt.blockShared, sharesMemory(block, tt.data), "block shares the memory of data")
			assert.Equal(t, tt.bodyShared, sharesMemory(body, tt.data), "body shares the memory of data")
		})
	}
}

// headerBlock returns an error that wraps archiver.ErrTooLarge when the
// headers have more than MaxHeaders headers, or a header other than
// Description is longer than MaxHeaderLen. A skipped line counts too.
func TestHeaderBlock_Limits(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxHeaders = 2
	limits.MaxHeaderLen = 20
	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{
			name: "headers at the limit",
			data: "A: 1\nB: 2\n\nC: 3\n",
		},
		{
			name:    "headers over the limit",
			data:    "A: 1\nB: 2\nC: 3\n",
			wantErr: "more than 2 headers",
		},
		{
			name:    "lone CR lines over the limit",
			data:    "A: 1\rB: 2\rC: 3\r",
			wantErr: "more than 2 headers",
		},
		{
			name:    "From lines count",
			data:    "A: 1\nFrom x\nFrom y\n",
			wantErr: "more than 2 headers",
		},
		{
			name:    "colon lines count",
			data:    "A: 1\n:x\n:y\n",
			wantErr: "more than 2 headers",
		},
		{
			name: "header at the limit",
			data: "Summary: " + strings.Repeat("s", 11) + "\n",
		},
		{
			name:    "header over the limit",
			data:    "Summary: " + strings.Repeat("s", 12) + "\n",
			wantErr: `header "Summary" is over 20 bytes`,
		},
		{
			name:    "continuation lines count",
			data:    "Summary: a\n " + strings.Repeat("s", 10) + "\n",
			wantErr: `header "Summary" is over 20 bytes`,
		},
		{
			name: "Description has no limit",
			data: "Description: " + strings.Repeat("d", 100) + "\n",
		},
		{
			name: "description in any case",
			data: "DESCRIPTION: " + strings.Repeat("d", 100) + "\n",
		},
		{
			name: "the body has no limit",
			data: "A: 1\n\n" + strings.Repeat("B: 2\n", 10),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := headerBlock(tt.data, limits)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, archiver.ErrTooLarge)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
