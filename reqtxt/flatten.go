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
// The file limit alone does not limit the work or the result, because each
// include of a file opens and parses it again. A 22 KB root file that
// includes one 10 KB file 2,000 times gives 10 million entries. So Flatten
// also limits the bytes it reads and the entries it returns.
const (
	// maxIncludeDepth is the maximum number of nested includes.
	maxIncludeDepth = 100
	// maxIncludedFiles is the maximum number of files that Flatten opens.
	maxIncludedFiles = 10_000
	// maxIncludedBytes is the maximum total size of the files that Flatten
	// reads, counted again for each time it opens a file.
	maxIncludedBytes = 64 << 20
	// maxFlattenedEntries is the maximum number of entries in the File that
	// Flatten returns.
	maxFlattenedEntries = 100_000
)

// flattenState is the state that one Flatten call shares across its walk.
type flattenState struct {
	// visited is the set of paths on the current include stack.
	visited map[string]bool
	// opened counts the files opened so far.
	opened int
	// bytes counts the bytes of all the files read so far.
	bytes int
	// entries counts the entries of the result so far.
	entries int
}

// Flatten parses the file at root and follows its "-r"/"-c" includes, as pip's
// RequirementsFileParser._parse_and_recurse does. It returns one File in which
// each IncludeEntry is replaced by the entries of the file it names, in
// depth-first order.
//
// A relative include is resolved against the directory of the file that includes
// it, with package path, not filepath, so the result does not depend on the host
// OS. opts applies to every file, so WithEnv expands references at each level.
//
// Flatten returns an error if includes are nested more than 100 deep, or if it
// would open more than 10,000 files, read more than 64 MiB in total, or return
// more than 100,000 entries. A file included more than once counts each time.
func Flatten(root string, open func(path string) ([]byte, error), opts ...ParseOption) (*File, error) {
	// open is mandatory and is called for the root before anything else, so a nil
	// callback would panic on the first dereference. In a CLI a stack trace is a
	// materially worse failure than an error string, and the caller cannot tell
	// them apart from the outside.
	if open == nil {
		return nil, errors.Join(ErrInvalidRequirementsFile, errors.New("Flatten requires a non-nil open callback"))
	}
	entries, err := flattenWalk(root, false, &flattenState{visited: map[string]bool{}}, open, opts)
	if err != nil {
		return nil, err
	}
	return &File{Entries: entries}, nil
}

// flattenWalk parses the file at p and recursively expands its includes,
// returning the flattened entries it (transitively) contributes.
// constraintCtx is true if p was itself reached via a "-c"/"--constraint"
// include - specifically the immediate include directive that pulled p in,
// not any ancestor further up the include chain (see childConstraint below);
// visited is the set of resolved
// paths on the CURRENT recursion stack, used for cycle detection - a
// diamond (the same file reached via two different, non-overlapping
// branches) is fine and yields its entries twice (see the double-inclusion
// case below); a path already on the active stack is a true cycle.
func flattenWalk(p string, constraintCtx bool, st *flattenState, open func(string) ([]byte, error), opts []ParseOption) ([]Entry, error) {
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
		return nil, errors.Join(
			ErrInvalidRequirementsFile,
			fmt.Errorf("more than %d files are included, at %s", maxIncludedFiles, errtext.Quote(p)),
		)
	}
	st.opened++

	raw, err := open(p)
	if err != nil {
		return nil, errors.Join(ErrInvalidRequirementsFile, fmt.Errorf("opening %s: %w", errtext.Quote(p), err))
	}
	st.bytes += len(raw)
	if st.bytes > maxIncludedBytes {
		return nil, errors.Join(
			ErrInvalidRequirementsFile,
			fmt.Errorf("included files are more than %d bytes in total, at %s", maxIncludedBytes, errtext.Quote(p)),
		)
	}

	content := decodeUTF8(raw)

	// WithPath is appended rather than prepended so a caller's own WithPath
	// cannot silently attribute every included file to one path. Each level
	// records the file actually opened.
	file, err := Parse(content, append(append([]ParseOption(nil), opts...), WithPath(p))...)
	if err != nil {
		return nil, err
	}

	// Each entry other than an include goes into the result. An include is
	// replaced by the entries of its file, which that walk counts.
	for _, e := range file.Entries {
		if _, isInclude := e.(*IncludeEntry); !isInclude {
			st.entries++
		}
	}
	if st.entries > maxFlattenedEntries {
		return nil, errors.Join(
			ErrInvalidRequirementsFile,
			fmt.Errorf("the result has more than %d entries, at %s", maxFlattenedEntries, errtext.Quote(p)),
		)
	}

	visited[p] = true
	defer delete(visited, p)

	var out []Entry
	for _, e := range file.Entries {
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

			children, walkErr := flattenWalk(target, childConstraint, st, open, opts)
			if walkErr != nil {
				return nil, walkErr
			}
			out = append(out, children...)

		case *RequirementEntry:
			cp := *v
			cp.Constraint = constraintCtx || v.Constraint
			out = append(out, &cp)

		case *UnnamedEntry:
			cp := *v
			cp.Constraint = constraintCtx || v.Constraint
			out = append(out, &cp)

		default:
			out = append(out, e)
		}
	}

	return out, nil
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
