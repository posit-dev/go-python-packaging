// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pip
// (https://github.com/pypa/pip), specifically pip/_internal/req/req_file.py's
// COMMENT_RE, ENV_VAR_RE, join_lines, and the preprocess line-joining
// pipeline, used under the MIT license; see NOTICE for full license and
// copyright detail.
// Changed: translated from Python to Go; join_lines' backslash-continuation
// guard is expressed with explicit byte-offset scanning instead of Python's
// regex match objects.

package reqtxt

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// isPythonSpace reports whether r is whitespace for Python's str.isspace(),
// str.strip() and the "\s" of package re. These are the characters of
// unicode.IsSpace and also U+001C to U+001F. pip uses this whitespace to find
// comments and to trim a line.
func isPythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= '\x1c' && r <= '\x1f')
}

// commentStartIndex returns the byte index of the '#' that begins a
// comment in s, matching pip's COMMENT_RE (pip/_internal/req/req_file.py):
// "(^|\s+)#.*$". A '#' at the start of s, or immediately preceded by a
// rune for which isPythonSpace reports true, begins a comment that runs
// to the end of s. A '#' that is not whitespace-preceded (e.g. the
// fragment in "git+https://h/p#egg=name") is left alone. It returns -1 if
// s contains no comment-starting '#'.
//
// This is implemented as a manual scan rather than a regexp because
// Python's re module's "\s" (which pip's COMMENT_RE relies on) is
// Unicode-aware, while Go's RE2 "\s" is ASCII-only - a regexp built on Go's
// "\s" would miss a comment introduced after e.g. a non-breaking space,
// form feed, or vertical tab.
func commentStartIndex(s string) int {
	for i, r := range s {
		if r != '#' {
			continue
		}
		if i == 0 {
			return i
		}
		prev, _ := utf8.DecodeLastRuneInString(s[:i])
		if isPythonSpace(prev) {
			return i
		}
	}
	return -1
}

// envVarRE matches pip's ENV_VAR_RE (pip/_internal/req/req_file.py):
// `\$\{([A-Z0-9_]+)\}`. Only the uppercase form is recognized; a
// lowercase or mixed-case name inside ${...} is left as literal text.
var envVarRE = regexp.MustCompile(`\$\{([A-Z0-9_]+)\}`)

// ParseOption configures optional behavior for preprocessing/parsing a
// requirements file, e.g. WithEnv.
type ParseOption func(*parseConfig)

// parseConfig holds the options accumulated from a caller's ParseOption
// values.
type parseConfig struct {
	// env looks up an environment variable by name, returning its value
	// and whether it is set. When nil, ${VAR} references are left
	// literal (no expansion is attempted).
	env func(string) (string, bool)
	// path is recorded on every entry's Source. Empty unless WithPath was
	// given; Flatten supplies it per included file.
	path string
}

// WithPath records path on the Source of every entry Parse produces. Parse takes
// content rather than a filename, so it cannot know where that content came
// from; without this a caller cannot attribute an entry to a file.
//
// Flatten sets this per included file automatically, so provenance survives the
// flattening that consumes each IncludeEntry.
func WithPath(path string) ParseOption {
	return func(cfg *parseConfig) { cfg.path = path }
}

// WithEnv enables "${VAR}" expansion using lookup (e.g. os.LookupEnv).
// Without it, "${VAR}" is left literal. Only the uppercase "${NAME}" form
// (NAME matching [A-Z0-9_]+) is ever expanded; a variable that lookup
// reports as unset, or that resolves to the empty string, is also left
// literal - matching pip's expand_env_variables behavior. Expansion is
// applied to the whole assembled logical line, before tokenization.
func WithEnv(lookup func(string) (string, bool)) ParseOption {
	return func(cfg *parseConfig) {
		cfg.env = lookup
	}
}

// logicalLine is one preprocessed line of a requirements file, ready for
// tokenization: comments and blank lines have already been removed, any
// backslash continuations already joined, and (if configured) any
// "${VAR}" references already expanded.
type logicalLine struct {
	// text is the fully assembled, comment-stripped, trimmed, and
	// (optionally) env-expanded line content.
	text string
	// line is the 1-based physical line number, in the original
	// (post-line-ending-normalization) content, of this logical line's
	// first segment - i.e. the line a continuation join started on.
	line int
}

// preprocess turns raw requirements-file content into an ordered slice of
// logicalLine values, following pip's req_file.preprocess pipeline:
//
//  1. Normalize line endings: every line break that Python's
//     str.splitlines() knows becomes "\n" (see normalizeLineEndings),
//     before anything else, so continuation joining and physical-line
//     counting match pip.
//  2. Join backslash continuations: a physical line ending in "\"
//     concatenates directly to the next physical line, with NO separator
//     inserted (the trailing "\" is simply removed). The joined logical
//     line's line number is that of its first physical segment. A
//     WHOLE-LINE comment (one whose first non-whitespace character is "#")
//     is never treated as a continuation, even if it ends in "\": pip's
//     join_lines guards on COMMENT_RE.match(line) (req_file.py:501) before
//     honoring a trailing backslash, so a line like "# note \" ends its own
//     logical line (and, being a comment, is then dropped by step 3/4)
//     rather than swallowing the next physical line into the comment. An
//     INLINE comment ending in "\" (e.g. "django # c \") is unaffected and
//     still joins, matching pip: the guard only fires for a line that is a
//     comment in its entirety.
//  3. Strip comments per commentStartIndex.
//  4. Drop logical lines that are empty or all-whitespace once comments
//     are stripped.
//  5. Trim remaining surrounding whitespace.
//  6. If cfg.env is set, expand "${NAME}" references (see WithEnv).
//
// The returned error exists for signature stability with future callers;
// preprocess itself has no failure mode today.
func preprocess(content string, cfg parseConfig) ([]logicalLine, error) {
	normalized := normalizeLineEndings(content)
	physicalLines := strings.Split(normalized, "\n")

	var lines []logicalLine
	var (
		joined     strings.Builder
		joinedLine int
		joining    bool
	)

	flush := func() {
		if !joining {
			return
		}
		joining = false

		text := joined.String()
		if i := commentStartIndex(text); i >= 0 {
			text = text[:i]
		}
		// pip trims the line with Python's str.strip().
		text = strings.TrimFunc(text, isPythonSpace)
		if text == "" {
			return
		}
		if cfg.env != nil {
			text = expandEnv(text, cfg.env)
		}
		lines = append(lines, logicalLine{text: text, line: joinedLine})
	}

	for i, physical := range physicalLines {
		physicalLineNum := i + 1

		if !joining {
			joining = true
			joinedLine = physicalLineNum
			joined.Reset()
		}

		if rest, ok := strings.CutSuffix(physical, `\`); ok && !isWholeLineComment(physical) {
			joined.WriteString(rest)
			continue
		}

		joined.WriteString(physical)
		flush()
	}
	// A trailing continuation with no following physical line still
	// needs to be flushed (there's no next segment to join to).
	flush()

	return lines, nil
}

// isWholeLineComment reports whether physical is a whole-line comment: its
// first non-whitespace (per isPythonSpace) character is "#". This is
// pip's join_lines guard (COMMENT_RE.match(line), req_file.py:501)
// restated for our purposes: an INLINE comment (preceded by non-whitespace
// content, e.g. "django # c") does not match here and is not a whole-line
// comment, even though commentStartIndex would still strip it later.
func isWholeLineComment(physical string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(physical, isPythonSpace), "#")
}

// lineBreaks converts every line break that Python's str.splitlines() knows
// to "\n". pip splits a requirements file with splitlines(), so "\v", "\f",
// U+0085, U+2028 and the others end a line there too. "\r\n" is listed first
// so that it becomes one line break, not two.
var lineBreaks = strings.NewReplacer(
	"\r\n", "\n",
	"\r", "\n",
	"\v", "\n",
	"\f", "\n",
	"\x1c", "\n",
	"\x1d", "\n",
	"\x1e", "\n",
	"\u0085", "\n",
	"\u2028", "\n",
	"\u2029", "\n",
)

// normalizeLineEndings converts each line break in content to "\n" (see
// lineBreaks).
func normalizeLineEndings(content string) string {
	return lineBreaks.Replace(content)
}

// expandEnv replaces every "${NAME}" reference in text (NAME matching
// [A-Z0-9_]+) with the value lookup(NAME) returns, unless lookup reports
// the variable as unset or reports an empty value - in either case the
// literal "${NAME}" is left in place, matching pip's
// expand_env_variables.
func expandEnv(text string, lookup func(string) (string, bool)) string {
	return envVarRE.ReplaceAllStringFunc(text, func(match string) string {
		name := envVarRE.FindStringSubmatch(match)[1]
		value, ok := lookup(name)
		if !ok || value == "" {
			return match
		}
		return value
	})
}
