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
var perLineValueOptions = map[string]bool{
	"--config-settings": true,
	"--global-option":   true,
	"--install-option":  true,
}

// Parse parses content as a requirements.txt (or constraints) file. It
// follows pip's req_file preprocessing pipeline (see preprocess) to
// produce logical lines, then dispatches each one by its leading token
// (see pip's req_file.break_args_options / process_line) into the
// Entry it represents.
//
// Parse does not follow "-r"/"-c" includes; that is Flatten's job.
func Parse(content string, opts ...ParseOption) (*File, error) {
	var cfg parseConfig
	for _, opt := range opts {
		opt(&cfg)
	}

	lines, err := preprocess(content, cfg)
	if err != nil {
		return nil, err
	}

	file := &File{}
	for _, ll := range lines {
		entries, err := dispatchLogicalLine(ll.text, ll.line)
		if err != nil {
			return nil, err
		}
		// Stamped here rather than at each construction site: every entry from a
		// logical line shares that line, including the per-requirement options
		// gathered from its continuations, and one pass cannot miss a site.
		src := Source{Path: cfg.path, Line: ll.line}
		for _, e := range entries {
			stampSource(e, src)
		}
		file.Entries = append(file.Entries, entries...)
	}

	return file, nil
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
	fields := strings.Fields(text)
	if len(fields) == 0 {
		// preprocess already drops blank/all-whitespace logical lines;
		// guard defensively in case that invariant ever changes.
		return nil, nil
	}

	if strings.HasPrefix(fields[0], "-") {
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

// dispatchLine dispatches the tokens of one (recursive tail of a) logical
// line into zero or more Entry values: the leading token determines the
// entry kind. It is reached only for lines whose first raw token starts
// with "-" (see dispatchLogicalLine) - -r/-c/-e, a known file option, or
// an unrecognized flag - never for a package/requirement line, which
// dispatchPackageLine handles without shlex-tokenizing the whole line.
// After a file option or include, the tokens left over are dispatched again,
// so a later option on the line is still read and checked. A token that does
// not start with "-" is ignored, as pip ignores it: "--pre foo" gives no entry
// for "foo". A token that is only "--" ends the options, and the rest of the
// line is ignored. The editable branch instead consumes the *entire*
// remaining token stream for its own per-line options (hashes, etc.) and
// never recurses.
// dispatchLogicalLine then keeps only the entries that pip uses (see
// selectLineEntries).
func dispatchLine(tokens []string, lineNum int) ([]Entry, error) {
	for len(tokens) > 0 && !strings.HasPrefix(tokens[0], "-") {
		tokens = tokens[1:]
	}
	// optparse reads "--" as the end of the options, so pip ignores the rest
	// of the line.
	if len(tokens) == 0 || tokens[0] == "--" {
		return nil, nil
	}

	first := tokens[0]
	rest := tokens[1:]
	name, eqValue, hasEq := splitOptionToken(first)
	name, err := resolveLongOption(name, lineNum)
	if err != nil {
		return nil, err
	}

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

// dispatchInclude handles a leading "-r"/"--requirement" or
// "-c"/"--constraint" directive, producing an *IncludeEntry.
func dispatchInclude(constraint, hasEq bool, eqValue string, rest []string, lineNum int) ([]Entry, error) {
	label := "-r/--requirement"
	if constraint {
		label = "-c/--constraint"
	}

	path, remaining, err := takeValue(label, hasEq, eqValue, rest, lineNum)
	if err != nil {
		return nil, err
	}
	// An empty path is an error only in the include that pip uses, because
	// pip fails only when it opens that file. selectLineEntries checks it.

	following, err := dispatchLine(remaining, lineNum)
	if err != nil {
		return nil, err
	}

	entry := &IncludeEntry{Path: path, Constraint: constraint}
	return append([]Entry{entry}, following...), nil
}

// dispatchEditable handles a leading "-e"/"--editable" directive: the
// next token is the install target, classified the same way a package
// line's target would be, plus any trailing per-line options.
func dispatchEditable(hasEq bool, eqValue string, rest []string, lineNum int) ([]Entry, error) {
	target, remaining, err := takeValue("-e/--editable", hasEq, eqValue, rest, lineNum)
	if err != nil {
		return nil, err
	}

	kind, ok := classifyTarget(target)
	if !ok {
		return nil, lineError(lineNum, "editable requirement %s is not a recognized VCS/URL/local-path target", errtext.Quote(target))
	}

	entry := &UnnamedEntry{
		Raw:      target,
		Kind:     kind,
		Editable: true,
		EggName:  eggName(target),
	}
	if err := attachReqOptions(&entry.Hashes, &entry.Options, remaining, lineNum); err != nil {
		return nil, err
	}

	return []Entry{entry}, nil
}

// dispatchFileOption handles a leading "-"/"--" token that isn't
// -r/-c/-e: a file-level pip option, matched against knownOptions when
// recognized, or captured generically otherwise. A standalone "--hash"
// (with no preceding requirement to attach to) is rejected: "--hash" is
// only ever a per-requirement option (see attachReqOptions).
func dispatchFileOption(name string, hasEq bool, eqValue string, rest []string, lineNum int) ([]Entry, error) {
	if name == "--hash" {
		// pip does NOT reject this. req_file.py logs "line %s has --hash but no
		// requirement, and will be ignored" and carries on, so a file containing
		// one installs fine and rejecting it made this package stricter than the
		// thing it models.
		//
		// Emitted as a file-level OptionEntry rather than dropped, so the
		// information survives for a caller that wants to reproduce pip's warning.
		// There is nothing to attach it to -- "--hash" is only ever a
		// per-requirement option (see attachReqOptions) -- and File's accessors
		// ignore names they do not know, so this cannot be mistaken for a
		// requirement's hash.
		value, remaining, err := takeValue(name, hasEq, eqValue, rest, lineNum)
		if err != nil {
			// A bare "--hash" with no value at all: still not fatal for pip, which
			// never sees a value it can use either way.
			value, remaining = eqValue, rest
		}
		following, err := dispatchLine(remaining, lineNum)
		if err != nil {
			return nil, err
		}
		return append([]Entry{&OptionEntry{Name: name, Value: value}}, following...), nil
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
				return nil, err
			}
		case hasEq:
			// A known boolean (arity-0) option given an "=value" is
			// invalid, matching pip optparse's rejection of a value for
			// an option that doesn't take one (e.g. "--no-index=x").
			return nil, lineError(lineNum, "%s does not take a value", name)
		default:
			// A boolean known option never consumes a following token.
			value, remaining = eqValue, rest
		}
	} else {
		// Unknown flag: "--opt=value" takes the value; a bare "--opt" is
		// boolean and never consumes the next token — it is left to be
		// dispatched as its own, separate entry.
		//
		// That assumption is a guess, and it is the RIGHT guess for a boolean
		// followed by a requirement ("--frob foo" yields the option and foo). It is
		// the wrong guess for an unknown arity-1 option, where the argument becomes
		// a fabricated requirement ("--timeout 60" yields a package named "60").
		// Both readings are guesses and neither is safe, so the fix is not to
		// change the guess but to leave fewer options unknown: see knownOptions,
		// which is audited against pip's SUPPORTED_OPTIONS.
		value, remaining = eqValue, rest
	}

	following, err := dispatchLine(remaining, lineNum)
	if err != nil {
		return nil, err
	}

	entry := &OptionEntry{Name: name, Value: value}
	return append([]Entry{entry}, following...), nil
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
		fields := strings.Fields(argsText)
		if len(fields) != 1 || (kind == KindLocalPath && strings.Contains(argsText, ";")) {
			return nil, lineError(
				lineNum,
				"direct-reference requirement %s does not support markers or trailing content",
				errtext.Quote(argsText),
			)
		}
		e := &UnnamedEntry{Raw: argsText, Kind: kind, EggName: eggName(argsText)}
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
// and which Kind it is. If not, args is a PEP 508 requirement. Only the first
// token of args decides, unless args is a "name @ url" requirement.
//
// For a token that is not a VCS reference or a URL, only the text before the
// first ";" decides. pip's parse_req_from_line removes the marker at the first
// ";" before it reads the line as a path. So `foo.tar.gz;os_name=="x"` is an
// archive, and `foo;os_name=="a/b"` is not a path. A URL keeps its ";",
// because pip removes the marker of a URL only at "; ".
func readAsTarget(args string) (Kind, bool) {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return 0, false
	}
	kind, ok := classifyTarget(fields[0])
	if ok && (kind == KindVCS || kind == KindURL) {
		return kind, true
	}
	withoutMarker, _, _ := strings.Cut(fields[0], ";")
	if withoutMarker == "" {
		return 0, false
	}
	kind, ok = classifyTarget(withoutMarker)
	if ok && kind == KindLocalPath && isNamedURLRequirement(args) {
		return 0, false
	}
	return kind, ok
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
		if !strings.HasPrefix(tok, "-") {
			return lineError(lineNum, "unexpected token %s (expected a per-requirement option)", errtext.Quote(tok))
		}

		name, eqValue, hasEq := splitReqOptionToken(tok)
		name, err := resolveLongOption(name, lineNum)
		if err != nil {
			return err
		}
		i++

		var value string
		switch {
		case hasEq:
			value = eqValue
		case name == "--hash" || perLineValueOptions[name]:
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

		*options = append(*options, OptionEntry{Name: name, Value: value})
	}

	return nil
}

// parseHash parses a "--hash" value ("algorithm:digest") into a Hash,
// splitting on the first ':' only (a digest can't itself contain a
// leading algorithm-style prefix, but be conservative and only split
// once regardless).
func parseHash(raw string, lineNum int) (Hash, error) {
	algo, digest, ok := strings.Cut(raw, ":")
	if !ok {
		return Hash{}, lineError(lineNum, "malformed --hash value %s: expected \"algorithm:digest\"", errtext.Quote(raw))
	}
	return Hash{Algorithm: algo, Digest: digest}, nil
}

// longOptionNames are the long options of pip's SUPPORTED_OPTIONS and
// SUPPORTED_OPTIONS_REQ, in sorted order. A prefix resolves only to one of
// these names. --global-option and --install-option are not in the list,
// because pip does not have them now. This package still reads them when
// they are written in full.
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
// long name, and takes the rest of tok as its value, as in "-Cx=y". As with
// splitOptionToken, "-C=x" gives the value "x", but optparse gives "=x".
func splitReqOptionToken(tok string) (name, value string, hasValue bool) {
	if len(tok) > 2 && tok[2] != '=' {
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
func wrapLineErr(lineNum int, err error) error {
	return errors.Join(ErrInvalidRequirementsFile, fmt.Errorf("line %d: %w", lineNum, err))
}
