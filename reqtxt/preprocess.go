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
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/internal/pyspace"
)

// isPythonSpace reports whether r is whitespace for Python's str.isspace(),
// str.strip() and the "\s" of package re (see package pyspace). pip uses this
// whitespace to find comments and to trim a line.
func isPythonSpace(r rune) bool {
	return pyspace.IsSpace(r)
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

// envRef is one "${NAME}" reference: s[start:end] is the reference, and name
// is NAME.
type envRef struct {
	start, end int
	name       string
}

// nextEnvRef returns the first "${NAME}" reference in s that starts at from or
// later. It finds the same references as pip's ENV_VAR_RE
// (pip/_internal/req/req_file.py), `\$\{([A-Z0-9_]+)\}`, without a regexp, so
// that a line of many references does not allocate. Only uppercase names
// match, so "${name}" stays as literal text.
func nextEnvRef(s string, from int) (envRef, bool) {
	for {
		i := strings.Index(s[from:], "${")
		if i < 0 {
			return envRef{}, false
		}
		start := from + i
		end := start + 2
		for end < len(s) && isEnvNameByte(s[end]) {
			end++
		}
		if end > start+2 && end < len(s) && s[end] == '}' {
			return envRef{start: start, end: end + 1, name: s[start+2 : end]}, true
		}
		// No reference starts inside the name, which holds no "$".
		from = end
	}
}

// isEnvNameByte reports whether c can be part of NAME in "${NAME}".
func isEnvNameByte(c byte) bool {
	return 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}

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
	// flatten, when hasFlattenLimits is set, replaces the entry and option
	// limits of Parse (maxParseEntries, maxParseOptions) with the limits of a
	// Flatten call. Only Flatten sets
	// it (see withFlattenLimits).
	flatten          flattenLimits
	hasFlattenLimits bool
}

// flattenLimits are the limits that Flatten gives Parse for one file. Over a
// limit, Parse stops and returns errTooManyEntries, errTooManyIncludes or
// errTooManyOptions, and Flatten replaces that with its own error. So a large file stops at the limit
// before Parse reads all of it.
type flattenLimits struct {
	// entries is the most entries other than IncludeEntry.
	entries int
	// includes is the most IncludeEntry values. Flatten follows each one, so
	// a file with more is over the file limit of Flatten.
	includes int
	// options is the most per-requirement options and hashes, in place of
	// maxParseOptions.
	options int
	// envBudget is the most bytes that ${NAME} expansion may add to the file,
	// in place of maxEnvExpansion. It counts the bytes that lines grow by: a
	// line that gets shorter does not give bytes back.
	envBudget int
	// bytesLeft is the bytes that are left under the byte limit of Flatten
	// for this file after expansion. It counts the net change, because the
	// byte limit counts the expanded size of the files: a line that gets
	// shorter gives bytes back. Over it, Parse returns errIncludedBytes.
	bytesLeft int
}

// errTooManyEntries, errTooManyIncludes and errTooManyOptions are returned by
// Parse when a file goes over its flattenLimits.
var (
	errTooManyEntries  = errors.New("too many entries")
	errTooManyIncludes = errors.New("too many includes")
	errTooManyOptions  = errors.New("too many per-requirement options")
)

// errIncludedBytes is returned by Parse when ${NAME} expansion makes the file
// larger than the bytesLeft of its flattenLimits. Flatten replaces it with its
// own error.
var errIncludedBytes = errors.New("expanding environment variables makes the included files too large")

// errEnvExpansion is returned by expandEnv when the expansion adds more bytes
// than its maxGrowth. Parse wraps it in an error that gives the limit.
var errEnvExpansion = errors.New("expanding environment variables adds too many bytes")

// withFlattenLimits makes Parse use limits in place of maxParseEntries,
// maxParseOptions and maxEnvExpansion. It is not exported: only Flatten uses these limits, and it
// sets them in a parseConfig itself. Tests use this option.
func withFlattenLimits(limits flattenLimits) ParseOption {
	return func(cfg *parseConfig) {
		cfg.flatten = limits
		cfg.hasFlattenLimits = true
	}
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
// applied to the whole assembled logical line, before tokenization. It may
// add at most 16 MiB to one file (see maxEnvExpansion). A value may hold a
// line break, as in pip, but a value that joins its bytes with the bytes next
// to it into a line break, as "\xc2" before "\x85" does, is an error (see
// countMultiByteLineBreaks).
//
// ⚠️ The file chooses which variables to read. A file can name any variable
// that lookup gives, such as "${AWS_SECRET_ACCESS_KEY}", and its value then
// appears in the returned File: in index URLs, --find-links values, URL
// requirements, and other option values. It can also appear in error text.
// Do not use WithEnv with a file you do not trust unless lookup gives only
// the variables that you allow, for example:
//
//	allowed := map[string]bool{"PIP_INDEX_TOKEN": true}
//	reqtxt.WithEnv(func(name string) (string, bool) {
//		if !allowed[name] {
//			return "", false
//		}
//		return os.LookupEnv(name)
//	})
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
// preprocess returns an error only when the expansion in step 6 goes over a
// limit (see expandEnv).
func preprocess(content string, cfg parseConfig) ([]logicalLine, error) {
	var lines []logicalLine
	_, err := eachLogicalLine(content, cfg, func(ll logicalLine) error {
		lines = append(lines, ll)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lines, nil
}

// eachLogicalLine is preprocess, but it calls yield for each logical line, in
// order, and does not keep the lines. If yield returns an error,
// eachLogicalLine stops and returns that error. So Parse can stop in the
// middle of a large file, before it reads the rest. It also returns the number
// of bytes that ${NAME} expansion added to the file.
func eachLogicalLine(content string, cfg parseConfig, yield func(logicalLine) error) (int, error) {
	normalized := normalizeLineEndings(content)

	var (
		joined     strings.Builder
		joinedLine int
		joining    bool
		// continued is true when the logical line has more than one
		// physical line.
		continued bool
	)

	// envBudget is the number of bytes that ${NAME} expansion may still add to
	// the file, and envGrowth is the number that it added. A line that
	// expansion makes shorter does not give bytes back to envBudget: the
	// budget counts the bytes that lines grow by, not the net change.
	//
	// Under Flatten, bytesLeft is the net number of bytes that expansion may
	// still add under the byte limit of Flatten. A line that gets shorter
	// gives bytes back to it, because that limit counts the expanded size.
	envBudget := maxEnvExpansion
	bytesLeft, hasBytesLeft := 0, false
	if cfg.hasFlattenLimits {
		envBudget = cfg.flatten.envBudget
		bytesLeft, hasBytesLeft = cfg.flatten.bytesLeft, true
	}
	envLimit := envBudget
	envGrowth := 0

	var err error
	flush := func() {
		if !joining || err != nil {
			return
		}
		joining = false

		text := joined.String()
		// normalized has no multi-byte line break, so a line break here was
		// made by joining the bytes at the end of one physical line with
		// the bytes at the start of the next. pip decodes the file before
		// it joins lines, so it never does this (see countMultiByteLineBreaks).
		if continued && countMultiByteLineBreaks(text) > 0 {
			err = lineError(joinedLine, "a backslash continuation joins bytes into a line break")
			return
		}
		if i := commentStartIndex(text); i >= 0 {
			text = text[:i]
		}
		// pip trims the line with Python's str.strip().
		text = strings.TrimFunc(text, isPythonSpace)
		if text == "" {
			return
		}
		if cfg.env != nil {
			// The line can grow by the smaller of the two budgets. When
			// bytesLeft is the smaller one, a line over it is over the byte
			// limit of Flatten, not over the expansion budget.
			maxGrowth := envBudget
			overBytes := hasBytesLeft && bytesLeft < envBudget
			if overBytes {
				maxGrowth = bytesLeft
			}
			expanded, expandErr := expandEnv(text, cfg.env, maxGrowth)
			if errors.Is(expandErr, errEnvExpansion) {
				if overBytes {
					err = lineError(joinedLine, "%w", errIncludedBytes)
					return
				}
				err = lineError(joinedLine, "%w: the file would grow by more than %d bytes", expandErr, envLimit)
				return
			}
			if expandErr != nil {
				err = lineError(joinedLine, "%w", expandErr)
				return
			}
			growth := len(expanded) - len(text)
			envBudget -= max(growth, 0)
			bytesLeft -= growth
			envGrowth += growth
			text = expanded
		}
		err = yield(logicalLine{text: text, line: joinedLine})
	}

	physicalLineNum := 0
	for physical := range strings.SplitSeq(normalized, "\n") {
		physicalLineNum++

		if !joining {
			joining = true
			joinedLine = physicalLineNum
			joined.Reset()
			continued = false
		}

		if rest, ok := strings.CutSuffix(physical, `\`); ok && !isWholeLineComment(physical) {
			joined.WriteString(rest)
			continued = true
			continue
		}

		joined.WriteString(physical)
		flush()
		if err != nil {
			return envGrowth, err
		}
	}
	// A trailing continuation with no following physical line still
	// needs to be flushed (there's no next segment to join to).
	flush()
	return envGrowth, err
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
// lineBreaks). Most files use only "\n", and lineBreaks.Replace copies the
// whole file even when it replaces nothing, so it runs only when needed.
func normalizeLineEndings(content string) string {
	if !hasReplaceableLineBreak(content) {
		return content
	}
	return lineBreaks.Replace(content)
}

// hasReplaceableLineBreak reports whether s holds the bytes of a pattern of
// lineBreaks. It checks bytes, not runes, as lineBreaks does, so the two agree
// also on text that is not valid UTF-8.
func hasReplaceableLineBreak(s string) bool {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\r', c == '\v', c == '\f', c >= 0x1c && c <= 0x1e:
			return true
		case c == 0xc2 && i+1 < len(s) && s[i+1] == 0x85: // U+0085
			return true
		case c == 0xe2 && i+2 < len(s) && s[i+1] == 0x80 && (s[i+2] == 0xa8 || s[i+2] == 0xa9): // U+2028, U+2029
			return true
		}
	}
	return false
}

// countMultiByteLineBreaks returns the number of U+0085, U+2028 and U+2029 in
// s. These are the line breaks of lineBreaks that have more than one byte.
//
// Parse reads the file as bytes, so it can join the bytes at the end of one
// piece of text with the bytes at the start of the next. If the pieces are not
// valid UTF-8, as "\xc2" and "\x85", the join can make one of these line
// breaks. pip decodes the file first, so it never joins bytes, and no file
// gives pip a line break inside a line. Also no file can write one, so a line
// break that a join makes cannot read back from File.String(). So Parse
// returns an error for it, where a backslash continuation (eachLogicalLine),
// a ${NAME} value (expandEnv) or quotes and backslashes (shlexSplit) join
// bytes. A one-byte line break, such as "\n", cannot be made by a join.
func countMultiByteLineBreaks(s string) int {
	return strings.Count(s, "\u0085") + strings.Count(s, "\u2028") + strings.Count(s, "\u2029")
}

// errEnvLineBreak is returned by expandEnv when a value joins bytes with the
// text next to it into a line break (see countMultiByteLineBreaks).
var errEnvLineBreak = errors.New("an environment variable value joins bytes with the text next to it into a line break")

// expandEnv replaces each "${NAME}" reference in text with lookupFn(NAME), as
// pip's expand_env_variables does. A reference to an unset or empty variable
// stays as it is.
//
// pip replaces each reference in turn, so it also replaces references that a
// value adds: with NESTED="${TOKEN}" and TOKEN="t", "${NESTED} ${TOKEN}"
// gives "t t". That order is quadratic, so expandEnv uses one pass, and uses
// pip's order (see expandEnvInOrder) only when a reference in the result
// overlaps a value. It returns errEnvExpansion, before it builds the result,
// if the line would grow by more than maxGrowth bytes.
func expandEnv(text string, lookupFn func(string) (string, bool), maxGrowth int) (string, error) {
	// Most lines have no reference. Return before values and value are made,
	// because they allocate.
	if _, ok := nextEnvRef(text, 0); !ok {
		return text, nil
	}

	// values holds the value of each name that the first pass looked up.
	// Only the first pass calls lookupFn, so every later pass sees the same
	// values. pip leaves the reference to an unset or empty variable
	// unchanged, so values holds "" for such a name, and value returns "" for
	// it and for a name that is not in values. With "" kept for a name, a
	// line of 1M references to one unset name calls lookupFn once, not 1M
	// times, when that name is one of the first maxUnsetEnvNames unset names
	// of the line. values is made at the first lookup.
	//
	// ⚠️ Keep the unset names bounded. Before, values kept one map entry for
	// each distinct name, also when no name was set: 32 MB of distinct unset
	// names used 430 MB before the early return below. So values keeps at
	// most maxUnsetEnvNames unset names. A name that is not kept is looked up
	// again at each reference, which costs time but no memory.
	var values map[string]string
	unsetKept, set := 0, 0

	// The first pass only looks up the names. A lookup can give a different
	// result each time, for example os.LookupEnv while another goroutine
	// calls os.Setenv. So the growth is not counted here: a name that is
	// unset at its first reference and set at a later one is replaced at
	// every reference, and the growth must count all of them.
	refs := 0
	for r, ok := nextEnvRef(text, 0); ok; r, ok = nextEnvRef(text, r.end) {
		refs++
		if _, ok := values[r.name]; ok {
			continue
		}
		v, _ := lookupFn(r.name)
		if v == "" {
			if unsetKept == maxUnsetEnvNames {
				continue
			}
			unsetKept++
		} else {
			set++
		}
		if values == nil {
			values = make(map[string]string)
		}
		values[r.name] = v
	}
	if set == 0 {
		return text, nil
	}
	// value is made only here, because it escapes and so allocates.
	value := func(name string) string { return values[name] }

	// The second pass finds the length of the one-pass result from the final
	// values, so that a line over maxGrowth does not allocate first. It keeps
	// no list of the references: each pass finds them again.
	growth := 0
	for r, ok := nextEnvRef(text, 0); ok; r, ok = nextEnvRef(text, r.end) {
		if v := values[r.name]; v != "" {
			growth += len(v) - (r.end - r.start)
		}
	}
	if growth > maxGrowth {
		return "", errEnvExpansion
	}

	var b strings.Builder
	b.Grow(len(text) + max(growth, 0))
	valueBreaks := 0 // the line breaks inside the values
	last := 0
	for r, ok := nextEnvRef(text, 0); ok; r, ok = nextEnvRef(text, r.end) {
		v := value(r.name)
		if v == "" {
			continue // the reference is copied with the text after it
		}
		b.WriteString(text[last:r.start])
		b.WriteString(v)
		last = r.end
		valueBreaks += countMultiByteLineBreaks(v)
	}
	b.WriteString(text[last:])
	out := b.String()

	if !refOverlapsValue(out, text, value) {
		// The references are ASCII, so replacing them keeps each line break
		// of text. So each line break of out is one of text, or is inside a
		// value, or a join made it.
		if n := countMultiByteLineBreaks(out); n > 0 && n > countMultiByteLineBreaks(text)+valueBreaks {
			return "", errEnvLineBreak
		}
		return out, nil
	}
	return expandEnvInOrder(text, refs, value, len(out), maxGrowth)
}

// maxUnsetEnvNames is the most unset names that expandEnv keeps for one line,
// so that it looks each one up only once. A real line has a few names.
const maxUnsetEnvNames = 1024

// Limits for expandEnvInOrder. A real line has a few references and does not
// need pip's order, so it never reaches them.
const (
	// maxOrderedEnvRefs is the maximum number of references in a line that
	// needs pip's order. Each reference is one pass over the line.
	maxOrderedEnvRefs = 100
	// maxEnvGrowth is the most that pip's order can make the line longer than
	// the one-pass result. A value that holds its own reference, such as
	// D="${D}${D}", makes the line longer at each replace.
	maxEnvGrowth = 1 << 20
	// maxOrderedEnvWork is the most bytes that pip's order reads in all its
	// passes: the length of the line, added for each pass. Each pass reads the
	// line and can copy it, so without this limit 100 references on a 16 MiB
	// line allocated 1.6 GB.
	maxOrderedEnvWork = 16 << 20
)

// maxEnvExpansion is the most bytes that ${NAME} expansion may add to one
// file, in all its lines. Without it, a 256 KB line of "${A}" with a 4 KB
// value made a 256 MB line. Flatten also counts the added bytes in
// maxIncludedBytes.
const maxEnvExpansion = 16 << 20

// valueRanges gives, in order, where each value is in the one-pass result of
// expandEnv. It finds the references of text again, so that expandEnv does
// not keep a list of them.
type valueRanges struct {
	text  string
	value func(string) string
	from  int // where in text the search for the next reference starts
	shift int // the position in the result, less the position in text
}

// next returns the start and end of the next value in the result.
func (vr *valueRanges) next() (start, end int, ok bool) {
	for {
		r, found := nextEnvRef(vr.text, vr.from)
		if !found {
			return 0, 0, false
		}
		vr.from = r.end
		v := vr.value(r.name)
		if v == "" {
			continue
		}
		start = r.start + vr.shift
		vr.shift += len(v) - (r.end - r.start)
		return start, start + len(v), true
	}
}

// refOverlapsValue reports whether a reference in out, the one-pass result of
// expandEnv for text, overlaps one of the values in out.
func refOverlapsValue(out, text string, value func(string) string) bool {
	vr := valueRanges{text: text, value: value}
	vStart, vEnd, ok := vr.next()
	for r, found := nextEnvRef(out, 0); found && ok; r, found = nextEnvRef(out, r.end) {
		for ok && vEnd <= r.start {
			vStart, vEnd, ok = vr.next()
		}
		if ok && vStart < r.end {
			return true
		}
	}
	return false
}

// expandEnvInOrder replaces the references of text in pip's order (see
// expandEnv). refs is the number of references in text, and outLen is the
// length of the one-pass result.
func expandEnvInOrder(text string, refs int, value func(string) string, outLen, maxGrowth int) (string, error) {
	if refs > maxOrderedEnvRefs {
		return "", fmt.Errorf(
			"an environment variable value makes a new ${NAME} reference, and the line has more than %d references",
			maxOrderedEnvRefs)
	}
	original := text
	limit := outLen + maxEnvGrowth
	if len(original)+maxGrowth < limit {
		// The line may grow by at most maxGrowth, also in pip's order.
		limit = len(original) + maxGrowth
	}
	work := 0
	for r, ok := nextEnvRef(original, 0); ok; r, ok = nextEnvRef(original, r.end) {
		ref := original[r.start:r.end]
		v := value(r.name)
		if v == "" {
			continue
		}
		work += len(text)
		if work > maxOrderedEnvWork {
			return "", fmt.Errorf(
				"an environment variable value makes a new ${NAME} reference, and the line is too long: "+
					"pip's order reads more than %d bytes", maxOrderedEnvWork)
		}
		// Check the new length first, so that the line cannot grow past the
		// limit even for one replace.
		n := strings.Count(text, ref)
		if len(text)+n*(len(v)-len(ref)) > limit {
			if limit == len(original)+maxGrowth {
				return "", errEnvExpansion
			}
			return "", fmt.Errorf("expanding environment variables makes the line longer than %d bytes", limit)
		}
		// ref is ASCII, so it is not part of a line break of text, and
		// replacing it keeps each one. So the replace adds the line breaks of
		// each copy of v, and any more were made by a join.
		before := countMultiByteLineBreaks(text)
		text = strings.ReplaceAll(text, ref, v)
		if countMultiByteLineBreaks(text) != before+n*countMultiByteLineBreaks(v) {
			return "", errEnvLineBreak
		}
	}
	return text, nil
}
