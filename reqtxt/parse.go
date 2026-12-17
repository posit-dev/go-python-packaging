// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pip
// (https://github.com/pypa/pip), specifically pip/_internal/req/req_file.py's
// SUPPORTED_OPTIONS, SUPPORTED_OPTIONS_REQ, break_args_options, and
// process_line, used under the MIT license; see NOTICE for full license and
// copyright detail.
// Changed: translated from Python's optparse-based option handling into
// explicit Go dispatch functions; pip's non-fatal warnings (e.g. --hash with
// no value) are represented as returned errors or dropped values instead.

package reqtxt

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/requirement"
)

// knownOption describes one of pip's recognized global requirements-file
// options (pip's SUPPORTED_OPTIONS in pip/_internal/req/req_file.py): its
// canonical long name (OptionEntry.Name always uses this, even when a
// short form was used on the line) and how many values it takes.
type knownOption struct {
	long  string
	arity int
}

// knownOptions maps every short and long spelling of a recognized
// file-level option to its canonical long name and arity. A flag not in
// this table is still accepted (see dispatchFileOption) but captured
// generically, without normalization.
var knownOptions = map[string]knownOption{
	"-i":          {optIndexURL, 1},
	"--index-url": {optIndexURL, 1},
	// pip has "--pypi-url" as a second long name of --index-url.
	"--pypi-url":          {optIndexURL, 1},
	"--no-require-hashes": {optNoRequireHashes, 0},
	"--extra-index-url":   {optExtraIndexURL, 1},
	"--no-index":          {optNoIndex, 0},
	"-f":                  {optFindLinks, 1},
	"--find-links":        {optFindLinks, 1},
	"--require-hashes":    {optRequireHashes, 0},
	"--pre":               {optPre, 0},
	"--trusted-host":      {optTrustedHost, 1},
	"--no-binary":         {optNoBinary, 1},
	"--only-binary":       {optOnlyBinary, 1},
	"--prefer-binary":     {optPreferBinary, 0},
	// These three are in pip's SUPPORTED_OPTIONS and were missing here, which
	// mattered more than "not normalized": an unknown bare option is assumed
	// boolean, so its argument was dispatched as a separate line and became a
	// FABRICATED requirement. "--use-feature 2020-resolver" yielded a package
	// named "2020-resolver" from a perfectly valid pip file. All three take a
	// value (pip: type="str").
	"--all-releases": {optAllReleases, 1},
	"--only-final":   {optOnlyFinal, 1},
	"--use-feature":  {optUseFeature, 1},
}

// perLineValueOptions are the per-requirement options (other than
// "--hash") that pip's SUPPORTED_OPTIONS_REQ recognizes and that this
// package captures onto RequirementEntry.Options / UnnamedEntry.Options.
// Each takes a value, also on an option line, as in pip.
// --global-option and --install-option are from older pip, such as 21.2.4;
// current pip has only --config-settings (see longOptionNames).
var perLineValueOptions = map[string]bool{
	"--config-settings": true,
	"--global-option":   true,
	"--install-option":  true,
}

// maxParseEntries is the maximum number of entries in the File that Parse
// returns. Real requirements files have a few hundred entries at most.
const maxParseEntries = 100_000

// maxLineOptions is the maximum number of options on one line: the options of
// an option line, or the per-requirement options of a requirement. Parse
// checks maxParseEntries after each line, so without this limit one long line
// could make millions of entries or options first.
const maxLineOptions = 100_000

// maxParseOptions is the maximum number of per-requirement options and hashes
// in all the entries of the File that Parse returns. maxLineOptions limits one
// line and maxParseEntries does not count these options, so without this
// limit a file of many long lines could have millions of options: 63 MiB gave
// 13.3 million options and kept 0.9 GiB. The limit is 10 for each entry at
// maxParseEntries, because a lock file can have many hashes for each
// requirement.
const maxParseOptions = 1_000_000

// entryOptions returns the number of per-requirement options and hashes of e.
func entryOptions(e Entry) int {
	switch v := e.(type) {
	case *RequirementEntry:
		return len(v.Hashes) + len(v.Options)
	case *UnnamedEntry:
		return len(v.Hashes) + len(v.Options)
	}
	return 0
}

// Parse parses content as a requirements.txt (or constraints) file. It
// follows pip's req_file preprocessing pipeline (see preprocess) to
// produce logical lines, then dispatches each one by its leading token
// (see pip's req_file.break_args_options / process_line) into the
// Entry it represents.
//
// Parse does not follow "-r"/"-c" includes; that is Flatten's job.
//
// Parse returns an error if the file has more than 100,000 entries, if a line
// has more than 100,000 options, or if the requirements of the file have more
// than 1,000,000 per-requirement options and hashes. It stops at the line
// that goes over a limit, so a very large file does not use memory for all of
// its entries first. With
// WithEnv, it also returns an error if ${NAME} expansion adds more than 16 MiB
// to the file.
func Parse(content string, opts ...ParseOption) (*File, error) {
	var cfg parseConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	file, _, err := parseWithConfig(content, cfg)
	return file, err
}

// parseWithConfig is Parse with its options applied to cfg. It also returns the
// number of bytes that ${NAME} expansion added to content, which Flatten counts
// in maxIncludedBytes. Flatten calls it directly, so that it does not build
// option functions for each file.
func parseWithConfig(content string, cfg parseConfig) (*File, int, error) {
	file := &File{}
	var others, includes, options int
	envGrowth, err := eachLogicalLine(content, cfg, func(ll logicalLine) error {
		entries, err := dispatchLogicalLine(ll.text, ll.line)
		if err != nil {
			return err
		}
		// Stamped here rather than at each construction site: every entry from a
		// logical line shares that line, including the per-requirement options
		// gathered from its continuations, and one pass cannot miss a site.
		src := Source{Path: cfg.path, Line: ll.line}
		for _, e := range entries {
			stampSource(e, src)
			if _, isInclude := e.(*IncludeEntry); isInclude {
				includes++
			} else {
				others++
			}
			options += entryOptions(e)
		}
		switch {
		case !cfg.hasFlattenLimits:
			if others+includes > maxParseEntries {
				return lineError(ll.line, "the file has more than %d entries", maxParseEntries)
			}
			if options > maxParseOptions {
				return lineError(ll.line, "the file has more than %d per-requirement options and hashes", maxParseOptions)
			}
		case others > cfg.flatten.entries:
			return errTooManyEntries
		case includes > cfg.flatten.includes:
			return errTooManyIncludes
		case options > cfg.flatten.options:
			return errTooManyOptions
		}
		file.Entries = append(file.Entries, entries...)
		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	return file, envGrowth, nil
}

// stampSource records src on e and on any per-requirement options attached to
// it. A continuation line's options report the line the logical line STARTED on,
// which is the same anchor reqtxt already uses for errors raised on a joined
// line.
func stampSource(e Entry, src Source) {
	switch n := e.(type) {
	case *RequirementEntry:
		n.Source = src
		for i := range n.Options {
			n.Options[i].Source = src
		}
	case *IncludeEntry:
		n.Source = src
	case *UnnamedEntry:
		n.Source = src
		for i := range n.Options {
			n.Options[i].Source = src
		}
	case *OptionEntry:
		n.Source = src
	}
}

// dispatchLogicalLine routes one preprocessed logical line to the flag
// path or the package path, deciding from the line's first
// whitespace-delimited raw token - before any shlex tokenization happens.
// This mirrors pip's req_file.process_line: pip never shlexes a
// package/requirement line's args, only its trailing per-line options
// (see break_args_options and dispatchPackageLine), because shlex would
// strip quotes that are semantically significant in a "; marker" clause
// and would choke on unquoted whitespace inside a version specifier.
func dispatchLogicalLine(text string, lineNum int) ([]Entry, error) {
	first := firstField(text)
	if first == "" {
		// preprocess already drops blank/all-whitespace logical lines;
		// guard defensively in case that invariant ever changes.
		return nil, nil
	}

	if strings.HasPrefix(first, "-") {
		tokens, err := shlexSplit(text)
		if err != nil {
			return nil, wrapLineErr(lineNum, err)
		}
		entries, err := dispatchLine(tokens, lineNum)
		if err != nil {
			return nil, err
		}
		return selectLineEntries(entries, lineNum)
	}

	return dispatchPackageLine(text, lineNum)
}

// selectLineEntries returns only the entry of an option line that pip uses:
// the "-e" editable requirement, else the first "-r" include, else the first
// "-c" include. pip ignores the other options of such a line (see
// _parse_and_recurse in pip._internal.req.req_file). A line with none of these
// keeps all of its entries. Only an empty path in the selected include is an
// error, because pip opens only that file.
func selectLineEntries(entries []Entry, lineNum int) ([]Entry, error) {
	var firstRequirement, firstConstraint *IncludeEntry
	for _, e := range entries {
		switch v := e.(type) {
		case *UnnamedEntry:
			// Only dispatchEditable makes an UnnamedEntry on an option line.
			if v.Editable {
				return []Entry{v}, nil
			}
		case *IncludeEntry:
			if v.Constraint {
				if firstConstraint == nil {
					firstConstraint = v
				}
			} else if firstRequirement == nil {
				firstRequirement = v
			}
		}
	}

	include := firstRequirement
	label := "-r/--requirement"
	if include == nil {
		include = firstConstraint
		label = "-c/--constraint"
	}
	if include == nil {
		return entries, nil
	}
	if include.Path == "" {
		return nil, lineError(lineNum, "%s requires a value", label)
	}
	return []Entry{include}, nil
}

// dispatchLine turns the tokens of an option line (one whose first token
// starts with "-") into one Entry for each option, in order. As in pip, a
// token that is not an option (see isOptionToken) is ignored, and "--" ends
// the options. "-e" takes the rest of the line as its per-requirement
// options.
//
// It loops instead of recursing, so a line with many options takes linear
// time and a fixed amount of stack.
func dispatchLine(tokens []string, lineNum int) ([]Entry, error) {
	var entries []Entry
	for {
		for len(tokens) > 0 && !isOptionToken(tokens[0]) {
			tokens = tokens[1:]
		}
		// optparse reads "--" as the end of the options, so pip ignores the
		// rest of the line.
		if len(tokens) == 0 || tokens[0] == "--" {
			return entries, nil
		}

		if len(entries) == maxLineOptions {
			return nil, lineOptionsOverLimit(lineNum)
		}
		entry, remaining, err := dispatchOption(tokens, lineNum)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
		tokens = remaining
	}
}

// isOptionToken reports whether pip's optparse reads tok as an option: tok
// starts with "-" and is not only "-". optparse reads a lone "-" as an
// argument, not an option.
func isOptionToken(tok string) bool {
	return len(tok) > 1 && tok[0] == '-'
}

// dispatchOption dispatches the option that starts tokens, which must be an
// option (see isOptionToken). It returns the option's entry and the tokens
// after the option and its value.
func dispatchOption(tokens []string, lineNum int) (Entry, []string, error) {
	name, eqValue, hasEq := splitOptionToken(tokens[0])
	name, err := resolveLongOption(name, lineNum)
	if err != nil {
		return nil, nil, err
	}
	rest := tokens[1:]

	switch name {
	case "-r", "--requirement":
		return dispatchInclude(false, hasEq, eqValue, rest, lineNum)
	case "-c", "--constraint":
		return dispatchInclude(true, hasEq, eqValue, rest, lineNum)
	case "-e", "--editable":
		return dispatchEditable(hasEq, eqValue, rest, lineNum)
	}

	return dispatchFileOption(name, hasEq, eqValue, rest, lineNum)
}

// dispatchInclude handles a "-r"/"--requirement" or "-c"/"--constraint"
// directive, producing an *IncludeEntry. It returns the tokens after the
// path.
func dispatchInclude(constraint, hasEq bool, eqValue string, rest []string, lineNum int) (Entry, []string, error) {
	label := "-r/--requirement"
	if constraint {
		label = "-c/--constraint"
	}

	path, remaining, err := takeValue(label, hasEq, eqValue, rest, lineNum)
	if err != nil {
		return nil, nil, err
	}
	// An empty path is an error only in the include that pip uses, because
	// pip fails only when it opens that file. selectLineEntries checks it.

	return &IncludeEntry{Path: path, Constraint: constraint}, remaining, nil
}

// dispatchEditable handles a "-e"/"--editable" directive: the next token is
// the install target, classified the same way a package line's target would
// be, plus any trailing per-line options. It consumes every token after the
// target, so it returns no remaining tokens.
func dispatchEditable(hasEq bool, eqValue string, rest []string, lineNum int) (Entry, []string, error) {
	target, remaining, err := takeValue("-e/--editable", hasEq, eqValue, rest, lineNum)
	if err != nil {
		return nil, nil, err
	}

	kind, ok := classifyTarget(target)
	if !ok {
		return nil, nil, lineError(lineNum, "editable requirement %s is not a recognized VCS/URL/local-path target", errtext.Quote(target))
	}

	// pip's parse_editable removes a trailing "[extras]", and the whitespace
	// before it, before it reads the egg of a "file:" URL. So
	// "file:./pkg#egg=pkg [dev]" has the egg "pkg". For other targets, the
	// extras stay part of the egg value.
	eggTarget := target
	if hasFileScheme(target) {
		eggTarget = stripEditableExtras(target)
	}
	egg, err := parseEggName(eggTarget, kind, lineNum)
	if err != nil {
		return nil, nil, err
	}
	entry := &UnnamedEntry{
		Raw:      target,
		Kind:     kind,
		Editable: true,
		EggName:  egg,
	}
	if err := attachReqOptions(&entry.Hashes, &entry.Options, remaining, lineNum); err != nil {
		return nil, nil, err
	}

	return entry, nil, nil
}

// dispatchFileOption handles a "-"/"--" token that isn't -r/-c/-e: a
// file-level pip option, matched against knownOptions when recognized, a
// per-requirement option from perLineValueOptions, which takes a value, or
// captured generically otherwise. A standalone "--hash" (with no requirement
// to attach to) with a valid value is kept as an OptionEntry (see below). It
// returns the tokens after the option and its value.
func dispatchFileOption(name string, hasEq bool, eqValue string, rest []string, lineNum int) (Entry, []string, error) {
	if name == "--hash" {
		// pip does NOT reject a valid one. req_file.py logs "line %s has
		// --hash but no requirement, and will be ignored" and carries on, so
		// a file containing one installs fine and rejecting it made this
		// package stricter than the thing it models.
		//
		// Emitted as a file-level OptionEntry rather than dropped, so the
		// information survives for a caller that wants to reproduce pip's warning.
		// There is nothing to attach it to -- "--hash" is only ever a
		// per-requirement option (see attachReqOptions) -- and File's accessors
		// ignore names they do not know, so this cannot be mistaken for a
		// requirement's hash.
		//
		// pip checks the value of --hash on every line, also on a line with
		// no requirement: its optparse callback rejects a value with no ":"
		// or an algorithm that is not allowed, and optparse rejects a
		// "--hash" with no value. This package checks the same things here
		// (see splitHash). It does not check the digest, as pip does not:
		// pip never uses this value, so "--hash=sha256:abc" on its own line
		// installs fine.
		value, remaining, err := takeValue(name, hasEq, eqValue, rest, lineNum)
		if err != nil {
			return nil, nil, err
		}
		if _, _, err := splitHash(value, lineNum); err != nil {
			return nil, nil, err
		}
		return &OptionEntry{Name: name, Value: value}, remaining, nil
	}

	var (
		value     string
		remaining []string
	)

	if spec, known := knownOptions[name]; known {
		name = spec.long
		switch {
		case spec.arity == 1:
			var err error
			value, remaining, err = takeValue(name, hasEq, eqValue, rest, lineNum)
			if err != nil {
				return nil, nil, err
			}
		case hasEq:
			// A known boolean (arity-0) option given an "=value" is
			// invalid, matching pip optparse's rejection of a value for
			// an option that doesn't take one (e.g. "--no-index=x").
			return nil, nil, lineError(lineNum, "%s does not take a value", name)
		default:
			// A boolean known option never consumes a following token.
			value, remaining = eqValue, rest
		}
	} else if perLineValueOptions[name] {
		// pip reads an option line and the options of a requirement with
		// one parser, so a per-requirement option takes its value here too.
		// Before, it took none, so "-C --index-url=https://evil/simple" set
		// an index URL, which pip reads as the value of -C.
		var err error
		value, remaining, err = takeValue(name, hasEq, eqValue, rest, lineNum)
		if err != nil {
			return nil, nil, err
		}
		if err := checkConfigSettings(name, value, lineNum); err != nil {
			return nil, nil, err
		}
	} else {
		// Unknown option: pip rejects it, but this package keeps it. We
		// cannot know whether it takes a value, so "--opt=value" takes the
		// value, and a bare "--opt" takes none. A following token that does
		// not start with "-" is then ignored, as pip ignores it (see
		// dispatchLine): "--timeout 60" gives "--timeout" with no value and
		// drops "60". That loses the value of an unknown option that takes
		// one, so the fix is to leave fewer options unknown: see knownOptions,
		// which follows pip's SUPPORTED_OPTIONS.
		value, remaining = eqValue, rest
	}

	return &OptionEntry{Name: name, Value: value}, remaining, nil
}

// dispatchPackageLine handles a package/requirement logical line - one
// whose first raw token does not start with "-" (see
// dispatchLogicalLine). It mirrors pip's break_args_options
// (pip/_internal/req/req_file.py): pip does NOT shlex-tokenize a
// package line's requirement text, only its trailing per-line options,
// because shlex would strip the quotes that are semantically
// significant in a "; marker" clause (e.g. `python_version >= "3.8"`)
// and would choke on the unquoted whitespace that's perfectly legal
// inside a version specifier (e.g. "Django >= 3.2, < 4.0"). The
// requirement/target text is passed to classifyTarget/requirement.Parse
// verbatim; only the options tail is shlex-tokenized and attached via
// attachReqOptions.
func dispatchPackageLine(line string, lineNum int) ([]Entry, error) {
	argsText, optionsText := breakArgsOptions(line)
	// pip strips the requirement text (name.strip() in parse_req_from_line).
	// The line is trimmed already, but an environment variable value can add
	// whitespace at its start or end, as in "${A}" with A=" ./pkg".
	argsText = strings.TrimFunc(argsText, isPythonSpace)

	var (
		entry   Entry
		hashes  *[]Hash
		options *[]OptionEntry
	)

	kind, ok := readAsTarget(argsText)
	if ok {
		// A bare target (VCS/URL/archive/path) must be the line's only
		// argument token. UnnamedEntry has no Marker field, so any
		// trailing content here - almost always a "; marker" clause, e.g.
		// "./local/pkg ; python_version >= \"3.8\"" - can't be represented
		// and would otherwise get silently glued onto Raw/EggName,
		// corrupting the target. PEP 508 markers are only supported on
		// named requirements, which route through requirement.Parse
		// below. Reject instead of silently truncating/corrupting.
		//
		// A local path ends at the first ";", as in pip (see readAsTarget),
		// so a ";" with no whitespace before it, as in "./pkg;os_name=='x'",
		// also starts a marker.
		// argsText is trimmed and not empty (readAsTarget found a field), so
		// it is one field unless it has whitespace inside.
		manyFields := strings.IndexFunc(argsText, unicode.IsSpace) >= 0
		if manyFields || (kind == KindLocalPath && strings.Contains(argsText, ";")) {
			return nil, lineError(
				lineNum,
				"direct-reference requirement %s does not support markers or trailing content",
				errtext.Quote(argsText),
			)
		}
		egg, err := parseEggName(argsText, kind, lineNum)
		if err != nil {
			return nil, err
		}
		e := &UnnamedEntry{Raw: argsText, Kind: kind, EggName: egg}
		entry, hashes, options = e, &e.Hashes, &e.Options
	} else {
		req, err := requirement.Parse(argsText)
		if err != nil {
			return nil, wrapLineErr(lineNum, err)
		}
		e := &RequirementEntry{Requirement: req}
		entry, hashes, options = e, &e.Hashes, &e.Options
	}

	optTokens, err := shlexSplit(optionsText)
	if err != nil {
		return nil, wrapLineErr(lineNum, err)
	}
	if err := attachReqOptions(hashes, options, optTokens, lineNum); err != nil {
		return nil, err
	}

	return []Entry{entry}, nil
}

// readAsTarget reports whether dispatchPackageLine reads args, the requirement
// text of a package line, as a bare target (VCS, URL, archive or local path),
// and which Kind it is. If not, args is a PEP 508 requirement.
//
// The first token decides whether args is a VCS reference or a URL. Otherwise
// only the text before the first ";" counts, because pip's
// parse_req_from_line removes the marker there first. So
// `foo.tar.gz;os_name=="x"` is an archive, and `foo;os_name=="a/b"` is not a
// path. A URL keeps its ";", because pip removes the marker of a URL only at
// "; ".
//
// The text is a local path when:
//   - its first token contains "/" or is ".", or
//   - the whole text, without non-empty extras at its end, has an archive
//     extension, as in pip's _get_url_from_path. So "foo.whl" and
//     "foo.whl[x]" are archives, but "foo.whl[]", "foo.whl [x]" and
//     "foo.whl >=1" are names.
//
// Either way, a "name @ url" requirement is not a path (see
// isNamedURLRequirement).
func readAsTarget(args string) (Kind, bool) {
	first := firstField(args)
	if first == "" {
		return 0, false
	}
	if kind, ok := classifyURL(first); ok {
		return kind, true
	}
	firstWithoutMarker, _, _ := strings.Cut(first, ";")
	if firstWithoutMarker == "" {
		return 0, false
	}
	withoutMarker, _, _ := strings.Cut(args, ";")
	withoutMarker = strings.TrimFunc(withoutMarker, isPythonSpace)
	isPath := looksLikePath(firstWithoutMarker) || hasArchiveExtension(stripExtras(withoutMarker))
	if !isPath || isNamedURLRequirement(args) {
		return 0, false
	}
	return KindLocalPath, true
}

// firstField returns the first field of s, as strings.Fields(s)[0] does, or ""
// if s has no field. Unlike strings.Fields, it does not split the rest of s.
func firstField(s string) string {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
		return s[:i]
	}
	return s
}

// isNamedURLRequirement reports whether args, which looks like a local path or
// archive, is a "name @ url" requirement instead. It follows pip's
// _get_url_from_path: the text before "@" must not look like a path.
//
// pip's parse_req_from_line removes the marker at the first ";" before it
// calls _get_url_from_path, so an "@" in the marker does not count. For
// example, `foo.tar.gz ; os_name == "a@b"` is an archive with a marker.
func isNamedURLRequirement(args string) bool {
	withoutMarker, _, _ := strings.Cut(args, ";")
	before, _, found := strings.Cut(withoutMarker, "@")
	if !found {
		return false
	}
	before = strings.TrimSpace(before)
	return !strings.Contains(before, "/") && !strings.HasPrefix(before, ".")
}

// breakArgsOptions splits a package/requirement logical line into its
// requirement text ("args") and its per-line options tail ("options"),
// per pip's break_args_options (pip/_internal/req/req_file.py): every
// leading token that doesn't start with "-" is part of the requirement,
// and everything from the first token that does is the options tail.
//
// Each half keeps its original text, as pip's split(" ") and " ".join()
// do, so whitespace inside a quoted marker literal is not changed. Unlike
// pip, any whitespace (not only a space) separates the tokens.
func breakArgsOptions(line string) (args string, options string) {
	inToken := false
	for i, r := range line {
		switch {
		case unicode.IsSpace(r):
			inToken = false
		case !inToken && r == '-':
			return strings.TrimRightFunc(line[:i], unicode.IsSpace), line[i:]
		default:
			inToken = true
		}
	}
	return line, ""
}

// attachReqOptions consumes every token in tokens as a per-requirement
// option (pip's SUPPORTED_OPTIONS_REQ), appending to *hashes or *options
// as appropriate. Unlike dispatchFileOption, this never leaves tokens for
// a separate entry: every token on a requirement/editable line's tail
// belongs to that one requirement. A token that is only "--" ends the
// options, and the tokens after it are ignored, as in pip.
func attachReqOptions(hashes *[]Hash, options *[]OptionEntry, tokens []string, lineNum int) error {
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		if tok == "--" {
			// optparse reads "--" as the end of the options, so pip ignores
			// the rest of the line.
			return nil
		}
		if len(*hashes)+len(*options) == maxLineOptions {
			return lineOptionsOverLimit(lineNum)
		}
		// pip ignores a token that is not an option, such as a lone "-".
		// This package rejects it, because it is often a mistake, such as a
		// marker written after the options.
		if !isOptionToken(tok) {
			return lineError(lineNum, "unexpected token %s (expected a per-requirement option)", errtext.Quote(tok))
		}

		// pip reads the options of a requirement line with the same parser
		// as an option line, so "-rfile.txt" is "-r" with a value here too.
		name, eqValue, hasEq := splitOptionToken(tok)
		name, err := resolveLongOption(name, lineNum)
		if err != nil {
			return err
		}
		name = canonicalOptionName(name)
		i++

		var value string
		switch {
		case hasEq && isBoolOption(name):
			// pip reads these options with the parser of an option line,
			// which rejects a value for a boolean option, as in "--pre=x".
			return lineError(lineNum, "%s does not take a value", name)
		case hasEq:
			value = eqValue
		case name == "--hash" || optionTakesValue(name):
			// A file-level option, such as "--index-url", takes the next
			// token as its value, as in pip. pip then ignores the option,
			// because the line is a requirement, but this package keeps it,
			// the same as "--index-url=x". So "-e ./a -e ./b" keeps the
			// second "-e" as a "--editable" option of the first editable
			// requirement.
			if i >= len(tokens) {
				return lineError(lineNum, "%s requires a value", name)
			}
			value = tokens[i]
			i++
		}
		// An unknown bare "--flag" (no "=", not --hash/perLineValueOptions)
		// falls through with value == "", matching the generic
		// unknown-flag boolean rule.

		if name == "--hash" {
			h, err := parseHash(value, lineNum)
			if err != nil {
				return err
			}
			*hashes = append(*hashes, h)
			continue
		}
		if err := checkConfigSettings(name, value, lineNum); err != nil {
			return err
		}

		*options = append(*options, OptionEntry{Name: name, Value: value})
	}

	return nil
}

// lineOptionsOverLimit returns the error for a line with more than
// maxLineOptions options.
func lineOptionsOverLimit(lineNum int) error {
	return lineError(lineNum, "the line has more than %d options", maxLineOptions)
}

// parseHash parses the "--hash" value of a requirement ("algorithm:digest")
// into a Hash. splitHash checks the ":" and the algorithm.
//
// The digest must also be hexadecimal, of the length for the algorithm (64,
// 96, or 128 characters). Upper-case hex digits are accepted and kept,
// because pip 24.2 and later compares digests without case. pip does not
// check the digest: it installs a file when any of the digests matches the
// file. So this check is stricter than pip. pip fails "foo --hash=sha256:abc"
// later, when no digest matches, but it installs
// "foo --hash=sha256:<good digest> --hash=sha256:abc", which Parse rejects.
func parseHash(raw string, lineNum int) (Hash, error) {
	algo, digest, err := splitHash(raw, lineNum)
	if err != nil {
		return Hash{}, err
	}
	hexLen := hashHexLen[algo]
	if len(digest) != hexLen || !isHex(digest) {
		return Hash{}, lineError(lineNum,
			"--hash value %s: a %s digest must be %d hexadecimal characters", errtext.Quote(raw), algo, hexLen)
	}
	return Hash{Algorithm: algo, Digest: digest}, nil
}

// splitHash splits a "--hash" value at its first ":". It returns the
// algorithm and then the digest. It returns an error when the value has no
// ":" or when its algorithm is not sha256, sha384, or sha512, in lower case.
// These are the checks of pip's optparse callback for --hash, which says
// "Allowed hash algorithms for --hash are sha256, sha384, sha512." It does not
// check the digest.
func splitHash(raw string, lineNum int) (string, string, error) {
	algo, digest, ok := strings.Cut(raw, ":")
	if !ok {
		return "", "", lineError(lineNum, "malformed --hash value %s: expected \"algorithm:digest\"", errtext.Quote(raw))
	}
	if _, ok := hashHexLen[algo]; !ok {
		return "", "", lineError(lineNum,
			"--hash value %s: allowed hash algorithms for --hash are sha256, sha384, sha512", errtext.Quote(raw))
	}
	return algo, digest, nil
}

// hashHexLen maps each hash algorithm that pip allows for --hash (pip's
// STRONG_HASHES) to the length of its digest in hexadecimal.
var hashHexLen = map[string]int{"sha256": 64, "sha384": 96, "sha512": 128}

// isHex reports whether s has only ASCII hexadecimal digits.
func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		digit := '0' <= c && c <= '9'
		hexLetter := 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
		if !digit && !hexLetter {
			return false
		}
	}
	return true
}

// checkConfigSettings returns an error when name is "--config-settings" and
// value has no "=". pip requires the form KEY=VAL, and says "Arguments to
// --config-settings must be of the form KEY=VAL".
func checkConfigSettings(name, value string, lineNum int) error {
	if name == "--config-settings" && !strings.Contains(value, "=") {
		return lineError(lineNum, "the value %s of --config-settings must be of the form KEY=VAL", errtext.Quote(value))
	}
	return nil
}

// isBoolOption reports whether name is a known option that takes no value,
// such as "--pre". name is the long name, as canonicalOptionName gives it.
func isBoolOption(name string) bool {
	spec, ok := knownOptions[name]
	return ok && spec.arity == 0
}

// includeAndEditableOptions are the options of pip's SUPPORTED_OPTIONS that
// take a value and that knownOptions does not list, because dispatchOption
// handles them before it looks in knownOptions.
var includeAndEditableOptions = map[string]bool{
	"-r": true, "--requirement": true,
	"-c": true, "--constraint": true,
	"-e": true, "--editable": true,
}

// optionTakesValue reports whether pip's option name takes a value: a known
// file-level option with arity 1, an include or editable option, or a
// per-requirement value option. name is the name as dispatchFileOption and
// attachReqOptions store it in OptionEntry.Name.
func optionTakesValue(name string) bool {
	if spec, ok := knownOptions[name]; ok {
		return spec.arity == 1
	}
	return includeAndEditableOptions[name] || perLineValueOptions[name]
}

// shortIncludeAndEditableOptions maps the short include and editable options
// to their long names.
var shortIncludeAndEditableOptions = map[string]string{
	"-r": "--requirement",
	"-c": "--constraint",
	"-e": "--editable",
}

// canonicalOptionName returns the long name of a known option, as
// OptionEntry.Name gives it on an option line: "-i" and "--pypi-url" give
// "--index-url", and "-e" gives "--editable". Other names are returned
// unchanged.
func canonicalOptionName(name string) string {
	if spec, ok := knownOptions[name]; ok {
		return spec.long
	}
	if long, ok := shortIncludeAndEditableOptions[name]; ok {
		return long
	}
	return name
}

// longOptionNames are the long options of pip's SUPPORTED_OPTIONS and
// SUPPORTED_OPTIONS_REQ, in sorted order. A prefix resolves only to one of
// these names. The list follows current pip (checked against pip's main
// branch, 27.0.dev0, in December 2026), not pip 21.2.4, which other parity
// tests use. The two differ here: current pip added --no-require-hashes,
// --all-releases, --only-final and --config-settings, and removed
// --global-option and --install-option. So "--glob" is an unknown option
// here, but pip 21.2.4 reads it as --global-option. This package still reads
// --global-option and --install-option when they are written in full.
var longOptionNames = func() []string {
	names := []string{"--requirement", "--constraint", "--editable", "--hash", "--config-settings"}
	for name := range knownOptions {
		if strings.HasPrefix(name, "--") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}()

// resolveLongOption returns the full name of the long option name. pip reads
// an option line with Python's optparse, which accepts a unique prefix of a
// long option, so "--ind" is "--index-url". A name that is not a prefix of a
// known option is returned unchanged, as an unknown option. A prefix of two or
// more known options is an error, as in pip. The callers handle a token that
// is only "--", which ends the options. So name is "--" only for a token such
// as "--=x", and it is a prefix of every long option, as in optparse.
func resolveLongOption(name string, lineNum int) (string, error) {
	if !strings.HasPrefix(name, "--") || slices.Contains(longOptionNames, name) {
		return name, nil
	}
	var matches []string
	for _, full := range longOptionNames {
		if strings.HasPrefix(full, name) {
			matches = append(matches, full)
		}
	}
	switch len(matches) {
	case 0:
		return name, nil
	case 1:
		return matches[0], nil
	default:
		return "", lineError(lineNum, "ambiguous option %s: it matches %s", name, strings.Join(matches, ", "))
	}
}

// shortValueOptions are the short options of an option line that take a
// value. These are the short options in pip's SUPPORTED_OPTIONS.
var shortValueOptions = map[string]bool{"-r": true, "-c": true, "-e": true, "-i": true, "-f": true}

// splitOptionToken splits the first token of an option, tok, into the option
// name and its inline value. pip reads an option line with Python's optparse,
// which reads "-rother.txt" as "-r" with the value "other.txt". So a short
// option from shortValueOptions takes the rest of tok as its value, also when
// the rest has a "=", as in "-rfoo=bar.txt".
//
// Other tokens go to splitFlagValue. A short option followed by "=" is
// different from pip: optparse reads "-r=other.txt" as the path
// "=other.txt", but this package reads it as "other.txt", the same as
// "--requirement=other.txt".
func splitOptionToken(tok string) (name, value string, hasValue bool) {
	if len(tok) > 2 && shortValueOptions[tok[:2]] && tok[2] != '=' {
		return tok[:2], tok[2:], true
	}
	return splitReqOptionToken(tok)
}

// shortReqOptions maps each short option in pip's SUPPORTED_OPTIONS_REQ to
// its long name.
var shortReqOptions = map[string]string{"-C": "--config-settings"}

// splitReqOptionToken splits tok, a per-requirement option, into the option
// name and its inline value. A short option from shortReqOptions gives its
// long name, and takes the rest of tok as its value, as in "-Cx=y".
//
// The rest keeps a leading "=", as in optparse: "-C=x" gives the value "=x",
// an empty key and the value "x", which pip accepts. Before, it gave "x",
// which checkConfigSettings rejects, and which String() wrote as
// "--config-settings=x", which does not parse again. The short options of
// splitOptionToken are different, because their value is a path or a URL.
func splitReqOptionToken(tok string) (name, value string, hasValue bool) {
	if len(tok) > 2 {
		if long, ok := shortReqOptions[tok[:2]]; ok {
			return long, tok[2:], true
		}
	}
	name, value, hasValue = splitFlagValue(tok)
	if long, ok := shortReqOptions[name]; ok {
		name = long
	}
	return name, value, hasValue
}

// splitFlagValue splits tok on its first '=', if any, into a flag name
// and inline value (e.g. "--index-url=https://x" -> "--index-url",
// "https://x", true). A token with no '=' returns (tok, "", false).
func splitFlagValue(tok string) (name, value string, hasValue bool) {
	if i := strings.Index(tok, "="); i >= 0 {
		return tok[:i], tok[i+1:], true
	}
	return tok, "", false
}

// takeValue resolves the value for a single-value directive (-r/-c/-e, or
// a known arity-1 file option): the inline "=value" form if present,
// otherwise the next token in rest. label names the directive, for the
// error produced when neither form supplies a value.
func takeValue(label string, hasEq bool, eqValue string, rest []string, lineNum int) (value string, remaining []string, err error) {
	if hasEq {
		return eqValue, rest, nil
	}
	if len(rest) == 0 {
		return "", nil, lineError(lineNum, "%s requires a value", label)
	}
	return rest[0], rest[1:], nil
}

// lineError builds a line-numbered error wrapping ErrInvalidRequirementsFile.
func lineError(lineNum int, format string, args ...any) error {
	msg := fmt.Errorf(format, args...)
	return errors.Join(ErrInvalidRequirementsFile, fmt.Errorf("line %d: %w", lineNum, msg))
}

// wrapLineErr wraps an existing error (e.g. from shlexSplit or
// requirement.Parse) with a line number, ensuring the result still
// satisfies errors.Is against both ErrInvalidRequirementsFile and
// whatever sentinel err itself wraps (e.g. requirement.ErrInvalidRequirement).
//
// err's text can hold input text, for example from requirement.Parse. The
// result escapes the control characters in it with errtext.Escape, so a line
// of the file cannot write a terminal escape sequence into the error. A line
// break in err's text is kept: requirement.Parse puts the input and a "^"
// under it on lines of their own. Without WithEnv, a line of the file holds
// no "\n", so that line break does not come from the file. With WithEnv, a
// variable's value can add one.
func wrapLineErr(lineNum int, err error) error {
	return errors.Join(ErrInvalidRequirementsFile, &lineWrapError{line: lineNum, err: err})
}

// lineWrapError is the error that wrapLineErr makes.
type lineWrapError struct {
	line int
	err  error
}

func (e *lineWrapError) Error() string {
	var b strings.Builder
	b.WriteString("line ")
	b.WriteString(strconv.Itoa(e.line))
	b.WriteString(": ")
	for i, part := range strings.Split(e.err.Error(), "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(errtext.Escape(part))
	}
	return b.String()
}

func (e *lineWrapError) Unwrap() error { return e.err }
