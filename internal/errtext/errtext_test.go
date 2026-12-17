// SPDX-License-Identifier: Apache-2.0 OR MIT

package errtext

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCutAndQuote(t *testing.T) {
	atMax := strings.Repeat("a", MaxLen)
	// "€" is 3 bytes. Byte 200 is inside a character, so the cut moves back to 199.
	multiByte := "a" + strings.Repeat("€", 100)
	// "😀" is 4 bytes. Byte 200 is its last byte, so the cut moves back 3 bytes to 197.
	fourByte := strings.Repeat("a", 197) + strings.Repeat("😀", 2)
	// Continuation bytes only: not valid UTF-8, and no byte starts a character.
	// The cut moves back at most 3 bytes, to 197, and not to 0.
	continuation := strings.Repeat("\x80", 300)

	tests := []struct {
		name      string
		input     string
		wantCut   string
		wantQuote string
	}{
		{
			name:      "empty",
			input:     "",
			wantCut:   "",
			wantQuote: `""`,
		},
		{
			name:      "short",
			input:     "abc",
			wantCut:   "abc",
			wantQuote: `"abc"`,
		},
		{
			name:      "escapes",
			input:     "a\"b\n",
			wantCut:   `a"b\n`,
			wantQuote: `"a\"b\n"`,
		},
		{
			name:      "at limit",
			input:     atMax,
			wantCut:   atMax,
			wantQuote: strconv.Quote(atMax),
		},
		{
			name:      "one byte over limit",
			input:     atMax + "b",
			wantCut:   atMax + "... (201 bytes)",
			wantQuote: strconv.Quote(atMax) + "... (201 bytes)",
		},
		{
			name:      "2 MB",
			input:     strings.Repeat("a", 2_000_000),
			wantCut:   atMax + "... (2000000 bytes)",
			wantQuote: strconv.Quote(atMax) + "... (2000000 bytes)",
		},
		{
			name:      "cut inside a multi-byte character",
			input:     multiByte,
			wantCut:   multiByte[:199] + "... (301 bytes)",
			wantQuote: strconv.Quote(multiByte[:199]) + "... (301 bytes)",
		},
		{
			name:      "cut inside a 4-byte character",
			input:     fourByte,
			wantCut:   fourByte[:197] + "... (205 bytes)",
			wantQuote: strconv.Quote(fourByte[:197]) + "... (205 bytes)",
		},
		{
			name:      "control characters",
			input:     "1\n\x1b[31mX\r\t\x7f\u0085\x00",
			wantCut:   `1\n\x1b[31mX\r\t\x7f\u0085\x00`,
			wantQuote: `"1\n\x1b[31mX\r\t\x7f\u0085\x00"`,
		},
		{
			name:      "printable non-ASCII is not changed",
			input:     `héllo "€" \ 😀 \uFFFD ` + "\uFFFD",
			wantCut:   `héllo "€" \ 😀 \uFFFD ` + "\uFFFD",
			wantQuote: strconv.Quote(`héllo "€" \ 😀 \uFFFD ` + "\uFFFD"),
		},
		{
			name:      "invalid UTF-8",
			input:     "a\xffb\xc3",
			wantCut:   `a\xffb\xc3`,
			wantQuote: `"a\xffb\xc3"`,
		},
		{
			name:      "long input with control characters",
			input:     strings.Repeat("\n", 300),
			wantCut:   strings.Repeat(`\n`, MaxLen) + "... (300 bytes)",
			wantQuote: strconv.Quote(strings.Repeat("\n", MaxLen)) + "... (300 bytes)",
		},
		{
			name:      "continuation bytes",
			input:     continuation,
			wantCut:   strings.Repeat(`\x80`, 197) + "... (300 bytes)",
			wantQuote: strconv.Quote(continuation[:197]) + "... (300 bytes)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCut := Cut(tt.input)
			assert.Equal(t, tt.wantCut, gotCut, "Cut")
			assert.True(t, utf8.ValidString(gotCut), "Cut result is valid UTF-8")
			assert.NotContains(t, gotCut, "\n", "Cut result has no raw newline")
			assert.NotContains(t, gotCut, "\x1b", "Cut result has no raw ESC")
			assert.Equal(t, tt.wantQuote, Quote(tt.input), "Quote")
		})
	}
}

// TestEscapeMatchesStrconvQuote checks that Escape escapes each character as
// strconv.Quote does, without the quotes, for every character except '"' and
// '\\', which Escape does not change.
func TestEscapeMatchesStrconvQuote(t *testing.T) {
	check := func(s string) {
		t.Helper()
		q := strconv.Quote(s)
		assert.Equal(t, q[1:len(q)-1], Escape(s), "Escape(%q)", s)
	}
	for r := rune(0); r < 0x3000; r++ {
		if r == '"' || r == '\\' {
			continue
		}
		check(string(r))
	}
	for b := 0x80; b <= 0xff; b++ {
		check(string([]byte{byte(b)}))
	}
	check("\u2028\u2029\ufeff\U0001F600\U000E0001")
}

func TestEscapeNoAllocWhenClean(t *testing.T) {
	for _, s := range []string{"", "abc", "héllo €", "a\"b\\c"} {
		s := s
		allocs := testing.AllocsPerRun(10, func() { _ = Escape(s) })
		assert.Zero(t, allocs, "Escape(%q)", s)
		assert.Equal(t, s, Escape(s))
	}
}

// EscapeError escapes the text of an error, and errors.Is and errors.As still
// see the error that it wraps.
func TestEscapeError(t *testing.T) {
	assert.NoError(t, EscapeError(nil))

	// An error with nothing to escape is returned as it is.
	plain := errors.New("plain text")
	assert.Same(t, plain, EscapeError(plain))

	_, statErr := os.Stat(filepath.Join(t.TempDir(), "a\x1b[31m\nb\xff"))
	require.Error(t, statErr)
	err := EscapeError(statErr)
	assert.NotContains(t, err.Error(), "\x1b")
	assert.NotContains(t, err.Error(), "\n")
	assert.Contains(t, err.Error(), `a\x1b[31m\nb\xff: no such file or directory`)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	// os.IsNotExist looks inside an *fs.PathError only, not through Unwrap,
	// so EscapeError returns an *fs.PathError. Before, it returned a wrapper,
	// and os.IsNotExist was false.
	assert.True(t, os.IsNotExist(err))
	var pathErr *fs.PathError
	require.ErrorAs(t, err, &pathErr)
	assert.Equal(t, statErr.(*fs.PathError).Err, pathErr.Err)
	assert.NotContains(t, pathErr.Path, "\x1b")

	// The same for *os.LinkError and *os.SyscallError.
	linkErr := EscapeError(&os.LinkError{Op: "link", Old: "a\x1b", New: "b\n", Err: fs.ErrExist})
	assert.True(t, os.IsExist(linkErr))
	assert.NotContains(t, linkErr.Error(), "\x1b")
	assert.NotContains(t, linkErr.Error(), "\n")
	sysErr := EscapeError(&os.SyscallError{Syscall: "open\x1b", Err: fs.ErrPermission})
	assert.True(t, os.IsPermission(sysErr))
	assert.NotContains(t, sysErr.Error(), "\x1b")

	// A *fs.PathError whose inner error has a control character is wrapped,
	// so its text is escaped.
	inner := EscapeError(&fs.PathError{Op: "open", Path: "p", Err: errors.New("bad\x1b")})
	assert.NotContains(t, inner.Error(), "\x1b")
	assert.Contains(t, inner.Error(), `bad\x1b`)

	// It also works under another wrap.
	wrapped := fmt.Errorf("context: %w", err)
	assert.ErrorIs(t, wrapped, fs.ErrNotExist)
}

// QuotePath quotes like Quote, but does not cut a long path, so the file name
// at its end is kept.
func TestQuotePath(t *testing.T) {
	assert.Equal(t, Quote("/a/b\x1b.whl"), QuotePath("/a/b\x1b.whl"))
	long := "/" + strings.Repeat("d/", MaxLen) + "foo-1.0-py3-none-any.whl"
	assert.Equal(t, strconv.Quote(long), QuotePath(long))
	assert.NotContains(t, Quote(long), "foo-1.0-py3-none-any.whl", "Quote cuts the path")
}
