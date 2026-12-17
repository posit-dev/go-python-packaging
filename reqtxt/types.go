// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pip
// (https://github.com/pypa/pip), specifically the include-following
// bookkeeping (nested_constraint, source file tracking) of
// pip/_internal/req/req_file.py's RequirementsFileParser._parse_and_recurse,
// used under the MIT license; see NOTICE for full license and copyright
// detail.
// Changed: translated from Python's parser-instance state into explicit Go
// struct fields (UnnamedEntry, OptionEntry) carried on each entry value.

package reqtxt

import (
	"errors"

	"github.com/posit-dev/go-python-packaging/requirement"
)

// ErrInvalidRequirementsFile is the sentinel wrapped by errors returned
// while parsing a malformed requirements.txt file.
var ErrInvalidRequirementsFile = errors.New("invalid requirements file")

// File is a parsed requirements.txt (or constraints) file: an ordered list
// of the entries it contains, in file order.
//
// ⚠️ Values are returned as the file writes them (after "${VAR}" expansion,
// if WithEnv is set). This includes the values of OptionEntry and of the
// per-requirement Options, and the results of IndexURL, ExtraIndexURLs,
// FindLinks, TrustedHosts, NoBinary, and OnlyBinary. Parse does not check
// that an index URL or a --find-links value is a safe or allowed location,
// that a --trusted-host value is a host you trust, or that --config-settings,
// --global-option, and --install-option values are safe to pass to a build.
// A URL can also hold credentials, such as "https://user:token@host/simple".
// A caller that uses these values must validate them, and must redact
// credentials before it logs or shows them.
type File struct {
	Entries []Entry
}

// Source records where an entry came from. After Flatten, Path is the include
// target as opened, so an entry's origin survives the flattening that consumes
// and discards the IncludeEntry that pulled it in.
//
// Without this, a caller cannot report which file supplied a given entry or
// option, and after Flatten there is nothing left to deduce it from. That
// matters most for whole-file options: "--pre" is any-wins across the flattened
// result, so a single "--pre" nested three includes deep silently changes what a
// caller collects, and "changed by line 4 of shared-constraints.txt" is a
// materially different diagnostic from "changed".
//
// Path is empty after a bare Parse unless WithPath was given; Line is 1-based
// and is 0 only where no line applies.
type Source struct {
	Path string
	Line int
}

// SourceOf returns the Source of any Entry. It exists so a caller iterating
// File.Entries for diagnostics does not need a type switch purely to read
// provenance.
func SourceOf(e Entry) Source {
	switch n := e.(type) {
	case *RequirementEntry:
		return n.Source
	case *IncludeEntry:
		return n.Source
	case *UnnamedEntry:
		return n.Source
	case *OptionEntry:
		return n.Source
	default:
		// Unreachable: Entry's entry() method is unexported, so the set of
		// implementations is closed to this package.
		return Source{}
	}
}

// Entry is one line's worth of parsed requirements.txt content. It is
// implemented by *RequirementEntry, *IncludeEntry, *UnnamedEntry, and
// *OptionEntry.
type Entry interface {
	entry()
}

// RequirementEntry is a PEP 508 requirement line (e.g. "flask==2.0 ;
// python_version >= '3.8'"), optionally followed by "--hash" and other
// per-requirement options on continuation lines.
type RequirementEntry struct {
	Requirement requirement.Requirement
	Hashes      []Hash
	Options     []OptionEntry
	// Constraint is true when the file this entry appears in was included
	// via "-c"/"--constraint". Constraint-ness is set by the immediate
	// include directive (per pip's req_file._parse_and_recurse); it is NOT
	// inherited through nested includes, so a "-r" nested inside a "-c" file
	// yields non-constraint entries. Set by Flatten; false after Parse alone.
	Constraint bool
	// Source records the file and line this entry came from.
	Source Source
}

func (*RequirementEntry) entry() {}

// IncludeEntry is a "-r"/"--requirement" or "-c"/"--constraint" directive
// referencing another requirements/constraints file.
type IncludeEntry struct {
	Path string
	// Constraint is true if this include used "-c"/"--constraint" rather
	// than "-r"/"--requirement".
	Constraint bool
	// Source records the file and line this entry came from.
	Source Source
}

func (*IncludeEntry) entry() {}

// UnnamedEntry is a requirement line that isn't a plain PEP 508
// requirement: a VCS reference, a direct URL, a local path, or an editable
// install ("-e") of any of those. Its Raw field preserves the original
// requirement specifier text for later classification/parsing.
type UnnamedEntry struct {
	Raw      string
	Kind     Kind
	Editable bool
	// EggName is the "#egg=name" fragment, if present. Parse returns an
	// error, as pip does, when the value is not a valid PEP 508 project name,
	// so EggName is "" or a valid name. It is not normalized. A local path
	// that is not a "file:" URL always gives "" and no error, because pip
	// does not read "egg=" from a local path.
	EggName string
	Hashes  []Hash
	Options []OptionEntry
	// Constraint is true when the file this entry appears in was included
	// via "-c"/"--constraint". Constraint-ness is set by the immediate
	// include directive (per pip's req_file._parse_and_recurse); it is NOT
	// inherited through nested includes, so a "-r" nested inside a "-c" file
	// yields non-constraint entries. Set by Flatten; false after Parse alone.
	Constraint bool
	// Source records the file and line this entry came from.
	Source Source
}

func (*UnnamedEntry) entry() {}

// OptionEntry is a global pip option line (e.g. "--index-url
// https://example.com/simple"), as opposed to a per-requirement option
// attached to a RequirementEntry or UnnamedEntry.
//
// Name is the long name of a known option, also when the file uses a short
// name, an alias or a prefix: "-i", "--pypi-url" and "--ind" all give
// "--index-url". This is the same for an option line and for the options
// of a requirement. An unknown option keeps its name as written.
//
// Value is returned as written and is not validated. It can be a URL with
// credentials. See File.
type OptionEntry struct {
	Name  string
	Value string
	// Source records the file and line this entry came from.
	Source Source
}

func (*OptionEntry) entry() {}

// Kind identifies the flavor of requirement specifier an UnnamedEntry
// represents.
type Kind int

const (
	// KindVCS is a VCS reference (e.g. "git+https://...").
	KindVCS Kind = iota
	// KindURL is a direct URL to a source archive or wheel.
	KindURL
	// KindLocalPath is a path to a local directory or archive.
	KindLocalPath
)

// String renders k as a readable name, primarily so test failures are
// legible.
func (k Kind) String() string {
	switch k {
	case KindVCS:
		return "vcs"
	case KindURL:
		return "url"
	case KindLocalPath:
		return "local-path"
	default:
		return "unknown"
	}
}

// Hash is a "--hash" value attached to a requirement, used for
// hash-checking mode.
type Hash struct {
	// Algorithm is "sha256", "sha384" or "sha512".
	Algorithm string
	// Digest is the hexadecimal digest as written, so it can have upper-case
	// letters. Compare it without case, as pip 24.2 and later does: pip
	// changes each digest to lower case before it compares it with the
	// digest of a file. For example, use strings.EqualFold.
	Digest string
}

// Canonical long option names, as used by OptionEntry.Name.
const (
	optIndexURL      = "--index-url"
	optExtraIndexURL = "--extra-index-url"
	optNoIndex       = "--no-index"
	optFindLinks     = "--find-links"
	optRequireHashes = "--require-hashes"
	// optNoRequireHashes turns off --require-hashes in pip.
	optNoRequireHashes = "--no-require-hashes"
	optPre             = "--pre"
	optTrustedHost     = "--trusted-host"
	optNoBinary        = "--no-binary"
	optOnlyBinary      = "--only-binary"
	optPreferBinary    = "--prefer-binary"
	// optAllReleases and optOnlyFinal are pip's per-package replacements for
	// --pre, which pip rejects in combination with it. Both take a value:
	// ":all:", ":none:", or a comma-separated package list.
	optAllReleases = "--all-releases"
	optOnlyFinal   = "--only-final"
	// optUseFeature is pip's --use-feature <feature>.
	optUseFeature = "--use-feature"
)

// Requirements returns the RequirementEntry values in f.Entries, in file
// order.
func (f *File) Requirements() []RequirementEntry {
	var out []RequirementEntry
	for _, e := range f.Entries {
		if r, ok := e.(*RequirementEntry); ok {
			out = append(out, *r)
		}
	}
	return out
}

// Includes returns the IncludeEntry values in f.Entries, in file order.
func (f *File) Includes() []IncludeEntry {
	var out []IncludeEntry
	for _, e := range f.Entries {
		if i, ok := e.(*IncludeEntry); ok {
			out = append(out, *i)
		}
	}
	return out
}

// Options returns the OptionEntry values in f.Entries, in file order.
func (f *File) Options() []OptionEntry {
	var out []OptionEntry
	for _, e := range f.Entries {
		if o, ok := e.(*OptionEntry); ok {
			out = append(out, *o)
		}
	}
	return out
}

// IndexURL returns the value of the last "--index-url" option in f, and
// whether one was present at all.
//
// This accessor and the accessors below return values as written: they are
// not validated, and a URL can hold credentials. Validate them, and redact
// credentials before you log or show them. See File.
func (f *File) IndexURL() (string, bool) {
	var (
		value string
		found bool
	)
	for _, o := range f.Options() {
		if o.Name == optIndexURL {
			value = o.Value
			found = true
		}
	}
	return value, found
}

// ExtraIndexURLs returns the values of all "--extra-index-url" options in
// f, in file order.
func (f *File) ExtraIndexURLs() []string {
	return optionValues(f.Options(), optExtraIndexURL)
}

// FindLinks returns the values of all "--find-links" options in f, in file
// order.
func (f *File) FindLinks() []string {
	return optionValues(f.Options(), optFindLinks)
}

// TrustedHosts returns the values of all "--trusted-host" options in f, in
// file order.
func (f *File) TrustedHosts() []string {
	return optionValues(f.Options(), optTrustedHost)
}

// NoBinary returns the values of all "--no-binary" options in f, in file
// order.
func (f *File) NoBinary() []string {
	return optionValues(f.Options(), optNoBinary)
}

// OnlyBinary returns the values of all "--only-binary" options in f, in
// file order.
func (f *File) OnlyBinary() []string {
	return optionValues(f.Options(), optOnlyBinary)
}

// NoIndex reports whether f has a "--no-index" option.
func (f *File) NoIndex() bool {
	return hasOption(f.Options(), optNoIndex)
}

// RequireHashes reports whether f has a "--require-hashes" option.
func (f *File) RequireHashes() bool {
	return hasOption(f.Options(), optRequireHashes)
}

// Pre reports whether f has a "--pre" option.
func (f *File) Pre() bool {
	return hasOption(f.Options(), optPre)
}

// PreferBinary reports whether f has a "--prefer-binary" option.
func (f *File) PreferBinary() bool {
	return hasOption(f.Options(), optPreferBinary)
}

// optionValues returns the Value of every OptionEntry in opts whose Name
// matches name, in order.
func optionValues(opts []OptionEntry, name string) []string {
	var out []string
	for _, o := range opts {
		if o.Name == name {
			out = append(out, o.Value)
		}
	}
	return out
}

// hasOption reports whether any OptionEntry in opts has the given Name.
func hasOption(opts []OptionEntry, name string) bool {
	for _, o := range opts {
		if o.Name == name {
			return true
		}
	}
	return false
}
