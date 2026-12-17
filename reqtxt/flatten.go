// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pip
// (https://github.com/pypa/pip), specifically the include-following of
// pip/_internal/req/req_file.py's RequirementsFileParser._parse_and_recurse,
// used under the MIT license; see NOTICE for full license and copyright
// detail.
// Changed: translated from Python's recursive parser-instance walk into an
// explicit Go recursion building a single flattened File value; the
// nested_constraint propagation rule is reproduced as a plain bool parameter.

package reqtxt

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// utf8BOM is the UTF-8 encoding of U+FEFF (byte order mark), which some
// requirements files (and pip itself, via its charset-detection fallback)
// tolerate as a leading marker. Flatten contracts UTF-8 input and strips a
// leading BOM before handing content to Parse, since Parse has no charset
// awareness of its own.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// schemeRE matches a URL scheme prefix (RFC 3986 ALPHA *( ALPHA / DIGIT /
// "+" / "-" / "." ) "://"), e.g. "https://", "file://", "git+https://".
// Flatten uses this (alongside a leading "/") to decide whether an include
// target is passed to open verbatim rather than resolved against the
// referencing file's directory.
var schemeRE = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)

// Limits on the includes that one Flatten call follows. Without them, a chain
// of includes, or a few includes in each file, can open millions of files.
//
// The file limit alone does not limit the result, because each include of a
// file adds its entries again. A 22 KB root file that includes one 10 KB file
// 2,000 times gives 10 million entries. So Flatten also limits the bytes of
// the included files and the entries it returns. Flatten parses each file
// only once, but every limit counts each include, as if it parsed the file
// again.
const (
	// maxIncludeDepth is the maximum number of nested includes.
	maxIncludeDepth = 100
	// maxIncludedFiles is the maximum number of includes, the root included.
	maxIncludedFiles = 10_000
	// maxIncludedBytes is the maximum total size of the included files,
	// counted again for each include of a file.
	maxIncludedBytes = 64 << 20
	// maxFlattenedEntries is the maximum number of entries in the File that
	// Flatten returns.
	maxFlattenedEntries = 100_000
	// maxFlattenedOptions is the maximum number of per-requirement options
	// and hashes in all the entries of the File that Flatten returns. See
	// maxParseOptions.
	maxFlattenedOptions = maxParseOptions
)

// flattenState is the state that one Flatten call shares across its walk.
type flattenState struct {
	// visited is the set of paths on the current include stack.
	visited map[string]bool
	// parsed holds each file that has been parsed, by path, so that a file
	// included more than once is opened and parsed only once.
	parsed map[string]parsedFile
	// opened counts the includes so far, as if each one opened its file.
	opened int
	// bytes counts the bytes of all the included files so far, again for
	// each include of a file.
	bytes int
	// entries counts the entries of the result so far.
	entries int
	// options counts the per-requirement options and hashes of the result so
	// far.
	options int
	// cfg is the parseConfig of the caller's options. flattenWalk sets the
	// path and the limits in a copy for each file.
	cfg parseConfig
}

// parsedFile is one parsed file of a Flatten call.
type parsedFile struct {
	entries []Entry
	// size is the length of the file after ${NAME} expansion, for the byte
	// limit.
	size int
}

// Flatten parses the file at root and follows its "-r"/"-c" includes, as pip
// does. It replaces each include with the entries of the file that it specifies,
// depth first. Flatten resolves a relative include against the directory of
// the file that includes it, with package path, so the result does not depend
// on the OS. opts applies to every file. Flatten opens and parses each file
// once, also when it is included more than once.
//
// Flatten returns an error for includes nested more than 100 deep, more than
// 10,000 includes, more than 64 MiB of included files after ${NAME} expansion,
// more than 100,000 entries, or more than 1,000,000 per-requirement options
// and hashes. Each include of a file counts again.
//
// # The open function
//
// Flatten gives each include path to open with no checks of its own:
//
//   - A path that starts with "/" goes to open as written. This includes
//     "//host/file", which a URL parser reads as a host and a path.
//   - A path that starts with a scheme and "://", such as "https://", goes to
//     open as written. This includes the attached form "-rhttps://host/file".
//   - When the including file is a URL, Flatten resolves a relative path
//     against that URL, as in RFC 3986. A path with a scheme keeps its
//     scheme, so "file:/etc/passwd" goes to open as written.
//   - Otherwise, Flatten joins a relative path with the directory of the file
//     that includes it, and cleans the result. So "../../../etc/passwd" in
//     "a/b/requirements.txt" goes to open as "/etc/passwd" when the root is
//     "/a/b/requirements.txt".
//
// Flatten joins and cleans paths with package path, which uses only "/" as a
// separator. So the line "-r '..\..\secret'" in "a/b/requirements.txt" gives
// open the path "a/b/..\..\secret". This path starts with "a/b/", but on
// Windows it is outside "a/b".
//
// Flatten checks the 64 MiB limit only after open returns the whole file. So
// when the files are not trusted, open must do these steps:
//
//  1. Parse the path with [url.Parse]. If url.Parse returns an error, reject
//     the path. A check for "://" is not sufficient: it does not find
//     "file:/etc/passwd" or "//host/file".
//  2. If the path has a scheme or a host, it is a URL. If its scheme is not
//     on the list of schemes that open supports, reject it. An empty scheme
//     is not on this list, so open rejects "//host/file".
//  3. If the path has no scheme and no host, it is a local path. Open it
//     through an [os.Root] for the directory that open can read. An os.Root
//     rejects an absolute path, and a ".." or a symbolic link that goes
//     outside the directory. On Windows, it also reads "\" as a separator. A
//     check of the path prefix does not do these checks. Give Flatten a root
//     path that is relative to the directory of the os.Root, for example
//     "requirements.txt".
//  4. Read at most the bytes that it can keep in memory, and return an error
//     for a larger file.
//
// With WithEnv, a ${NAME} reference in an include line is expanded before
// open gets the path. So an untrusted file can put the value of an
// environment variable into a path that open gets, and open can send it to
// a host. Do not use WithEnv with untrusted files unless open rejects such
// paths.
func Flatten(root string, open func(path string) ([]byte, error), opts ...ParseOption) (*File, error) {
	// open is mandatory and is called for the root before anything else, so a nil
	// callback would panic on the first dereference. In a CLI a stack trace is a
	// materially worse failure than an error string, and the caller cannot tell
	// them apart from the outside.
	if open == nil {
		return nil, errors.Join(ErrInvalidRequirementsFile, errors.New("Flatten requires a non-nil open callback"))
	}
	st := &flattenState{visited: map[string]bool{}, parsed: map[string]parsedFile{}}
	for _, opt := range opts {
		opt(&st.cfg)
	}
	entries, err := flattenWalk(root, false, st, open, nil)
	if err != nil {
		return nil, err
	}
	return &File{Entries: entries}, nil
}

// flattenWalk parses the file at p, expands its includes, and appends the
// entries to out. All levels append to the same slice, so no level copies an
// entry again.
//
// constraintCtx is true if the include that reached p is a "-c" include. Only
// that include sets it, not an include above it (see childConstraint).
// st.visited holds the paths on the current include stack, and a path that is
// already on it is a cycle. A file reached through two different branches is
// not a cycle, and it gives its entries two times.
//
// flattenWalk does not open or parse a file again when it is included again.
// It copies the entries from st.parsed with new slices, so no two entries of
// the result share a slice. The limits still count each include.
func flattenWalk(
	p string,
	constraintCtx bool,
	st *flattenState,
	openFn func(string) ([]byte, error),
	out []Entry,
) ([]Entry, error) {
	visited := st.visited
	if visited[p] {
		return nil, errors.Join(ErrInvalidRequirementsFile, fmt.Errorf("%s recursively includes itself", errtext.Quote(p)))
	}
	// visited holds the root and each include above p.
	if len(visited) > maxIncludeDepth {
		return nil, errors.Join(
			ErrInvalidRequirementsFile,
			fmt.Errorf("includes are nested more than %d deep at %s", maxIncludeDepth, errtext.Quote(p)),
		)
	}
	if st.opened >= maxIncludedFiles {
		return nil, filesOverLimit(p)
	}
	st.opened++

	file, reused := st.parsed[p]
	if !reused {
		raw, err := openFn(p)
		if err != nil {
			// The text of an open error, such as an *fs.PathError, can hold
			// the path as it is, with its control characters. EscapeError
			// escapes them and keeps errors.Is and errors.As working.
			return nil, errors.Join(ErrInvalidRequirementsFile,
				fmt.Errorf("opening %s: %w", errtext.Quote(p), errtext.EscapeError(err)))
		}
		file.size = len(raw)
		// Check before Parse, so that an over-limit file is not parsed.
		if st.bytes+file.size > maxIncludedBytes {
			return nil, bytesOverLimit(p)
		}

		// The path is set after the caller's options, so that a caller's own
		// WithPath cannot attribute every included file to one path. Each level
		// records the file actually opened. The limits stop Parse at the limits
		// of this call, so a large file is not parsed to its end first. The
		// includes that p can still have are the files that can still be
		// opened: this walk counts p, and each include opens a file. ${NAME}
		// expansion has its own budget, which counts the bytes that lines
		// grow by. It also may add only the bytes that are left under
		// maxIncludedBytes, as a net change, so the byte limit counts the
		// file as expanded.
		cfg := st.cfg
		cfg.path = p
		cfg.flatten = flattenLimits{
			entries:   maxFlattenedEntries - st.entries,
			includes:  maxIncludedFiles - st.opened,
			options:   maxFlattenedOptions - st.options,
			envBudget: maxEnvExpansion,
			bytesLeft: maxIncludedBytes - st.bytes - file.size,
		}
		cfg.hasFlattenLimits = true
		parsed, envGrowth, err := parseWithConfig(decodeUTF8(raw), cfg)
		switch {
		case errors.Is(err, errTooManyEntries):
			return nil, entriesOverLimit(p)
		case errors.Is(err, errTooManyIncludes):
			return nil, filesOverLimit(p)
		case errors.Is(err, errTooManyOptions):
			return nil, optionsOverLimit(p)
		case errors.Is(err, errIncludedBytes):
			return nil, bytesOverLimit(p)
		case err != nil:
			return nil, err
		}
		// Each later include of p counts its expanded size again.
		file.size += envGrowth
		file.entries = parsed.Entries
		st.parsed[p] = file
	}
	st.bytes += file.size
	if st.bytes > maxIncludedBytes {
		return nil, bytesOverLimit(p)
	}

	// Each entry other than an include goes into the result. An include is
	// replaced by the entries of its file, which that walk counts.
	for _, e := range file.entries {
		if _, isInclude := e.(*IncludeEntry); !isInclude {
			st.entries++
		}
		st.options += entryOptions(e)
	}
	if st.entries > maxFlattenedEntries {
		return nil, entriesOverLimit(p)
	}
	if st.options > maxFlattenedOptions {
		return nil, optionsOverLimit(p)
	}

	visited[p] = true
	defer delete(visited, p)

	// Each entry of the result is a copy, so that Flatten can set Constraint.
	// For a file that is included again, the copy also gets new slices, as a
	// second parse would give. Then a caller that changes one entry of the
	// result does not change another. An IncludeEntry is not copied: Flatten
	// replaces it and never returns it.
	for _, e := range file.entries {
		switch v := e.(type) {
		case *IncludeEntry:
			target := resolveInclude(p, v.Path)

			// childConstraint is set solely by the immediate include
			// directive that reached the nested file, matching pip:
			// pip._internal.req.req_file.RequirementsFileParser
			// ._parse_and_recurse sets nested_constraint = False for a
			// "-r"/"--requirement" directive and nested_constraint = True
			// for a "-c"/"--constraint" directive, then recurses with that
			// value alone - it is never OR'd with the ambient constraint
			// flag of the referencing file. So a "-r" nested inside a
			// "-c"-included file RESETS constraint-ness to false for
			// everything below it, while a "-c" nested inside a
			// "-r"-included file sets it to true regardless of the outer
			// context.
			childConstraint := v.Constraint

			var walkErr error
			out, walkErr = flattenWalk(target, childConstraint, st, openFn, out)
			if walkErr != nil {
				return nil, walkErr
			}

		case *RequirementEntry:
			cp := *v
			if reused {
				cp.Requirement.Extras = slices.Clone(v.Requirement.Extras)
				cp.Hashes = slices.Clone(v.Hashes)
				cp.Options = slices.Clone(v.Options)
			}
			cp.Constraint = constraintCtx || v.Constraint
			out = append(out, &cp)

		case *UnnamedEntry:
			cp := *v
			if reused {
				cp.Hashes = slices.Clone(v.Hashes)
				cp.Options = slices.Clone(v.Options)
			}
			cp.Constraint = constraintCtx || v.Constraint
			out = append(out, &cp)

		case *OptionEntry:
			if reused {
				cp := *v
				e = &cp
			}
			out = append(out, e)

		default:
			out = append(out, e)
		}
	}

	return out, nil
}

// bytesOverLimit is the error for an include of p that takes the bytes of the
// included files over maxIncludedBytes.
func bytesOverLimit(p string) error {
	return errors.Join(
		ErrInvalidRequirementsFile,
		fmt.Errorf("included files are more than %d bytes in total, at %s", maxIncludedBytes, errtext.Quote(p)),
	)
}

// filesOverLimit returns the error for more than maxIncludedFiles includes,
// found at the file p.
func filesOverLimit(p string) error {
	return errors.Join(
		ErrInvalidRequirementsFile,
		fmt.Errorf("more than %d files are included, at %s", maxIncludedFiles, errtext.Quote(p)),
	)
}

// entriesOverLimit returns the error for a result of more than
// maxFlattenedEntries entries, found at the file p.
func entriesOverLimit(p string) error {
	return errors.Join(
		ErrInvalidRequirementsFile,
		fmt.Errorf("the result has more than %d entries, at %s", maxFlattenedEntries, errtext.Quote(p)),
	)
}

// optionsOverLimit returns the error for a result of more than
// maxFlattenedOptions per-requirement options and hashes, found at the file p.
func optionsOverLimit(p string) error {
	return errors.Join(
		ErrInvalidRequirementsFile,
		fmt.Errorf(
			"the result has more than %d per-requirement options and hashes, at %s",
			maxFlattenedOptions,
			errtext.Quote(p),
		),
	)
}

// decodeUTF8 decodes raw as UTF-8 text, stripping a leading byte-order
// mark if present.
func decodeUTF8(raw []byte) string {
	raw = bytes.TrimPrefix(raw, utf8BOM)
	return string(raw)
}

// resolveInclude resolves an include directive's target path, as found in
// the file at referencedFrom, into the path Flatten will pass to open.
// An absolute path (leading "/") or a scheme-bearing reference (e.g.
// "https://...", "file://...") is passed through verbatim - open decides
// how to fetch it. Otherwise, target is relative. If referencedFrom is
// itself a URL (scheme-bearing), target is resolved against it using
// net/url reference resolution (RFC 3986), since referencedFrom's
// "directory" isn't a filesystem path: slash-based path.Dir/path.Join
// would mangle the scheme (e.g. turning "https://host/reqs/root.txt" into
// "https:/host/reqs", collapsing the double slash). Otherwise target is
// joined to referencedFrom's directory using slash-based (path package)
// semantics and cleaned, mirroring pip's
// os.path.join(os.path.dirname(filename), req_path) but OS-independent.
func resolveInclude(referencedFrom, target string) string {
	if strings.HasPrefix(target, "/") || schemeRE.MatchString(target) {
		return target
	}
	if schemeRE.MatchString(referencedFrom) {
		if base, err := url.Parse(referencedFrom); err == nil {
			if rel, err := url.Parse(target); err == nil {
				return base.ResolveReference(rel).String()
			}
		}
	}
	return path.Clean(path.Join(path.Dir(referencedFrom), target))
}
