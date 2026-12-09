// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pip
// (https://github.com/pypa/pip), specifically the POSIX-mode
// shlex.split(line, comments=False, posix=True) behavior pip's
// pip/_internal/req/req_file.py relies on for a requirements-file line,
// used under the MIT license; see NOTICE for full license and copyright
// detail.
// Changed: reimplemented Python's shlex POSIX-mode splitting rules directly
// in Go, since Go has no shlex equivalent in its standard library.

package reqtxt

import (
	"fmt"
)

// shlexSplit splits line into words the way Python's shlex.split(line,
// comments=False, posix=True) would. pip's requirements-file reader
// (pip/_internal/req/req_file.py, via pip's COMMENT_RE stripping followed
// by shlex.split of the remaining line) uses exactly this POSIX-mode shlex
// behavior to split each requirements-file line into option/value tokens,
// which is why requirements files support quoting values that contain
// spaces (e.g. --find-links "/opt/my links"). Comment handling is not
// performed here: callers are expected to strip comments before calling
// shlexSplit.
//
// Rules (POSIX shlex, whitespace-split mode):
//   - Runs of unquoted whitespace separate words; leading, trailing, and
//     repeated whitespace produce no empty words.
//   - Single quotes ('...') preserve every character inside literally,
//     including backslashes: there is no escape syntax inside single
//     quotes.
//   - Double quotes ("...") preserve whitespace, but a backslash escapes
//     only a following '"' or '\\'; a backslash before any other
//     character is kept as a literal backslash (POSIX sh semantics, not
//     C-string escaping).
//   - A backslash outside of any quoting escapes the next character,
//     making it literal (e.g. "\ " is a literal space within a word).
//   - Quoted and unquoted runs immediately adjacent to each other
//     concatenate into a single word (e.g. a"b"c -> abc).
//   - An unterminated single or double quote is an error.
//
// A word only exists once at least one character (quoted or unquoted) has
// been appended to it, so shlexSplit("") and shlexSplit("   ") both
// return an empty, non-nil slice.
//
// A line of more than maxLineWords words is an error. shlexSplit stops at the
// word over the limit, so the words that it allocates are bounded. pip has no
// such limit.
//
// It reads line byte by byte. Each character that it acts on is ASCII, and
// no byte of a multi-byte UTF-8 character is ASCII, so this gives the same
// words as a split by runes. Unlike a split by runes, it keeps each byte that
// is not valid UTF-8, so the words hold the same bytes as line.
//
// Because it keeps these bytes, removing a quote or a backslash can join the
// bytes on each side of it into one character, as "\xc2\"\"\x85" gives U+0085.
// pip decodes the file before it splits it, so its shlex never joins bytes.
// If such a join makes a line break of str.splitlines() (see lineBreaks),
// shlexSplit returns an error: no requirements file can write a word that
// holds a line break, because pip splits the lines before shlex reads quotes
// or escapes. A join that makes another character is kept, because String()
// can write that character and it reads back the same.
func shlexSplit(line string) ([]string, error) {
	return shlexSplitMax(line, maxLineWords)
}

// maxLineWords is the maximum number of words in a line that shlexSplit
// splits. An option takes at most two words: the option and its value. An
// option line may have maxLineOptions options. One of them can be "-e" with
// its target as its value, and the target may have maxLineOptions options of
// its own, which attachReqOptions counts apart. So a line within both option
// limits has at most 4*maxLineOptions words, and it fits.
//
// The limit counts every word, also a word that is not an option, which
// dispatchLine ignores: before, a line of 64 MB of such words used 1.83 GB
// before any limit was checked.
const maxLineWords = 4 * maxLineOptions

// shlexSplitMax is shlexSplit with maxWords in place of maxLineWords, so that
// a test can use a small limit.
func shlexSplitMax(line string, maxWords int) ([]string, error) {
	const (
		stateNormal = iota
		stateSingle
		stateDouble
	)

	words := []string{}
	var word []byte
	inWord := false
	state := stateNormal
	// next is the index in line after the byte that was last appended to
	// word, and joinAt is the index in word of the last byte that was
	// appended after bytes of line were removed (-1 if none). A line break
	// that has a byte at joinAt, but does not start there, was made by a
	// join.
	next, joinAt := 0, -1

	appendByte := func(i int) error {
		if len(word) > 0 && i != next {
			joinAt = len(word)
		}
		word = append(word, line[i])
		inWord = true
		next = i + 1
		if joinAt >= 0 && joinsLineBreak(word, joinAt) {
			return fmt.Errorf("%w: quotes or a backslash join bytes into the line break %q",
				ErrInvalidRequirementsFile, word[len(word)-lineBreakLen(word):])
		}
		return nil
	}
	endWord := func() error {
		if inWord {
			if len(words) == maxWords {
				return fmt.Errorf("%w: the line has more than %d words", ErrInvalidRequirementsFile, maxWords)
			}
			words = append(words, string(word))
			word = word[:0]
			inWord = false
			joinAt = -1
		}
		return nil
	}

	for i := 0; i < len(line); i++ {
		c := line[i]
		var err error

		switch state {
		case stateNormal:
			switch {
			case isShlexSpace(c):
				err = endWord()
			case c == '\'':
				state = stateSingle
				inWord = true
			case c == '"':
				state = stateDouble
				inWord = true
			case c == '\\':
				// The escaped character can be more than one byte. Its other
				// bytes are not ASCII, so the default case appends them.
				i++
				if i >= len(line) {
					return nil, fmt.Errorf("%w: trailing unescaped backslash", ErrInvalidRequirementsFile)
				}
				err = appendByte(i)
			default:
				err = appendByte(i)
			}

		case stateSingle:
			switch c {
			case '\'':
				state = stateNormal
			default:
				err = appendByte(i)
			}

		case stateDouble:
			switch c {
			case '"':
				state = stateNormal
			case '\\':
				if i+1 < len(line) && (line[i+1] == '"' || line[i+1] == '\\') {
					i++
				}
				err = appendByte(i)
			default:
				err = appendByte(i)
			}
		}
		if err != nil {
			return nil, err
		}
	}

	switch state {
	case stateSingle:
		return nil, fmt.Errorf("%w: unterminated single-quoted string", ErrInvalidRequirementsFile)
	case stateDouble:
		return nil, fmt.Errorf("%w: unterminated double-quoted string", ErrInvalidRequirementsFile)
	}

	if err := endWord(); err != nil {
		return nil, err
	}
	return words, nil
}

// isShlexSpace reports whether c is a word separator under Python shlex's
// default whitespace set (shlex.whitespace = " \t\r\n"). This is narrower
// than unicode.IsSpace, which also treats '\v', '\f', NEL, NBSP, and other
// Unicode Zs-category runes as whitespace; those must remain ordinary word
// characters here to match Python's behavior.
func isShlexSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n':
		return true
	default:
		return false
	}
}

// lineBreakLen returns the length of the multi-byte line break of lineBreaks
// (U+0085, U+2028 or U+2029) at the end of word, or 0 if there is none. A
// one-byte line break cannot be made by a join.
func lineBreakLen(word []byte) int {
	n := len(word)
	switch {
	case n >= 2 && word[n-2] == 0xc2 && word[n-1] == 0x85:
		return 2
	case n >= 3 && word[n-3] == 0xe2 && word[n-2] == 0x80 && (word[n-1] == 0xa8 || word[n-1] == 0xa9):
		return 3
	}
	return 0
}

// joinsLineBreak reports whether word ends with a multi-byte line break that
// has the byte at joinAt after its first byte, so that a join made it.
func joinsLineBreak(word []byte, joinAt int) bool {
	n := lineBreakLen(word)
	return n > 0 && joinAt > len(word)-n
}
