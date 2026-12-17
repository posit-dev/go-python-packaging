// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mapOpener returns an opener (Flatten's "open" parameter) backed by m: a
// lookup for path returns m[path], or an error if path isn't a key.
func mapOpener(m map[string][]byte) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		content, ok := m[path]
		if !ok {
			return nil, fmt.Errorf("mapOpener: no such file %q", path)
		}
		return content, nil
	}
}

func TestFlatten_NestedRequirement(t *testing.T) {
	f, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt": []byte("-r a.txt\n"),
		"a.txt":    []byte("foo\n"),
	}))
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "foo", re.Requirement.Name)
	assert.False(t, re.Constraint)

	assert.Empty(t, f.Includes(), "IncludeEntry should be dropped, not spliced in")
}

// Flatten opens only the include that pip uses on each line. mapOpener fails
// for b.txt and c.txt, so the test fails if Flatten opens them.
func TestFlatten_OnlyTheIncludeThatPipUses(t *testing.T) {
	f, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt": []byte("-r a.txt -r b.txt\n-c c.txt -r d.txt\n"),
		"a.txt":    []byte("foo\n"),
		"d.txt":    []byte("bar\n"),
	}))
	require.NoError(t, err)
	require.Len(t, f.Entries, 2)

	for i, want := range []string{"foo", "bar"} {
		re, ok := f.Entries[i].(*RequirementEntry)
		require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[i])
		assert.Equal(t, want, re.Requirement.Name)
		assert.False(t, re.Constraint, "-r wins over -c, so %s is not a constraint", want)
	}
}

func TestFlatten_RelativeSubdir(t *testing.T) {
	var openedPaths []string
	base := mapOpener(map[string][]byte{
		"root.txt":  []byte("-r sub/a.txt\n"),
		"sub/a.txt": []byte("-r b.txt\n"),
		"sub/b.txt": []byte("bar\n"),
	})
	open := func(path string) ([]byte, error) {
		openedPaths = append(openedPaths, path)
		return base(path)
	}

	f, err := Flatten("root.txt", open)
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "bar", re.Requirement.Name)

	// b.txt is referenced bare from sub/a.txt; it must resolve against
	// sub/a.txt's directory ("sub"), not root.txt's directory (".").
	assert.Contains(t, openedPaths, "sub/b.txt")
}

func TestFlatten_AbsoluteIncludeVerbatim(t *testing.T) {
	var openedPaths []string
	base := mapOpener(map[string][]byte{
		"root.txt":   []byte("-r /abs/x.txt\n"),
		"/abs/x.txt": []byte("foo\n"),
	})
	open := func(path string) ([]byte, error) {
		openedPaths = append(openedPaths, path)
		return base(path)
	}

	f, err := Flatten("root.txt", open)
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)
	assert.Contains(t, openedPaths, "/abs/x.txt")
}

func TestFlatten_URLIncludeVerbatim(t *testing.T) {
	var openedPaths []string
	base := mapOpener(map[string][]byte{
		"root.txt":        []byte("-r https://h/x.txt\n"),
		"https://h/x.txt": []byte("foo\n"),
	})
	open := func(path string) ([]byte, error) {
		openedPaths = append(openedPaths, path)
		return base(path)
	}

	f, err := Flatten("root.txt", open)
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)
	assert.Contains(t, openedPaths, "https://h/x.txt")
}

func TestFlatten_URLRelativeInclude(t *testing.T) {
	// A relative include target nested inside a URL-hosted file must be
	// resolved against that URL (net/url reference resolution), not with
	// slash-based path.Dir/path.Join - which would collapse "https://" to
	// "https:/", producing a broken path.
	var openedPaths []string
	base := mapOpener(map[string][]byte{
		"https://h/reqs/root.txt": []byte("-r more.txt\n"),
		"https://h/reqs/more.txt": []byte("foo\n"),
	})
	open := func(path string) ([]byte, error) {
		openedPaths = append(openedPaths, path)
		return base(path)
	}

	f, err := Flatten("https://h/reqs/root.txt", open)
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "foo", re.Requirement.Name)

	assert.Contains(t, openedPaths, "https://h/reqs/more.txt")
	assert.NotContains(t, openedPaths, "https:/h/reqs/more.txt", "relative target must not be resolved with slash-based path semantics against a URL parent")
}

func TestFlatten_ConstraintPropagation(t *testing.T) {
	f, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt":        []byte("-c constraints.txt\n-r r.txt\n"),
		"constraints.txt": []byte("bar==1\n"),
		"r.txt":           []byte("baz\n"),
	}))
	require.NoError(t, err)
	require.Len(t, f.Entries, 2)

	byName := map[string]*RequirementEntry{}
	for _, e := range f.Entries {
		re, ok := e.(*RequirementEntry)
		require.True(t, ok, "want *RequirementEntry, got %T", e)
		byName[re.Requirement.Name] = re
	}

	require.Contains(t, byName, "bar")
	assert.True(t, byName["bar"].Constraint, "bar came in via -c, should be a constraint")

	require.Contains(t, byName, "baz")
	assert.False(t, byName["baz"].Constraint, "baz came in via -r, should not be a constraint")
}

func TestFlatten_NestedRequirementUnderConstraintResets(t *testing.T) {
	// Matches pip: constraint-ness is set solely by the immediate include
	// directive that pulled a file in, not inherited from an ancestor. A
	// -r nested inside a -c-included file RESETS constraint-ness to
	// false. See pip._internal.req.req_file.RequirementsFileParser
	// ._parse_and_recurse and the code comment on flattenWalk's
	// childConstraint computation in flatten.go.
	f, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt": []byte("-c c.txt\n"),
		"c.txt":    []byte("-r more.txt\n"),
		"more.txt": []byte("qux\n"),
	}))
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "qux", re.Requirement.Name)
	assert.False(t, re.Constraint, "qux is nested under -c via a -r directive, which resets Constraint to false")
}

func TestFlatten_NestedConstraintUnderRequirementSets(t *testing.T) {
	// Symmetric case: a -c nested inside a -r-included file sets
	// constraint-ness to true, regardless of the outer (non-constraint)
	// context.
	f, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt":  []byte("-r r.txt\n"),
		"r.txt":     []byte("-c inner.txt\n"),
		"inner.txt": []byte("zap\n"),
	}))
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "zap", re.Requirement.Name)
	assert.True(t, re.Constraint, "zap is nested under -r via a -c directive, which sets Constraint to true")
}

func TestFlatten_DoubleInclusionNoDedup(t *testing.T) {
	f, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt": []byte("-r a.txt\n-c a.txt\n"),
		"a.txt":    []byte("foo\n"),
	}))
	require.NoError(t, err)
	require.Len(t, f.Entries, 2, "no dedup: the same file included twice yields two entries")

	var sawFalse, sawTrue bool
	for _, e := range f.Entries {
		re, ok := e.(*RequirementEntry)
		require.True(t, ok, "want *RequirementEntry, got %T", e)
		assert.Equal(t, "foo", re.Requirement.Name)
		if re.Constraint {
			sawTrue = true
		} else {
			sawFalse = true
		}
	}
	assert.True(t, sawFalse, "expected one non-constraint foo (via -r)")
	assert.True(t, sawTrue, "expected one constraint foo (via -c)")
}

func TestFlatten_Cycle(t *testing.T) {
	_, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt": []byte("-r a.txt\n"),
		"a.txt":    []byte("-r b.txt\n"),
		"b.txt":    []byte("-r a.txt\n"),
	}))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile))
}

func TestFlatten_OpenerErrorWrapped(t *testing.T) {
	_, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt": []byte("-r missing.txt\n"),
	}))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile))
}

func TestFlatten_BOMStripped(t *testing.T) {
	content := append([]byte{0xEF, 0xBB, 0xBF}, []byte("flask\n")...)
	f, err := Flatten("root.txt", mapOpener(map[string][]byte{
		"root.txt": content,
	}))
	require.NoError(t, err)
	require.Len(t, f.Entries, 1)

	re, ok := f.Entries[0].(*RequirementEntry)
	require.True(t, ok, "want *RequirementEntry, got %T", f.Entries[0])
	assert.Equal(t, "flask", re.Requirement.Name)
}

func TestFlatten_RootLevelOpenerError(t *testing.T) {
	_, err := Flatten("nonexistent.txt", mapOpener(map[string][]byte{}))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidRequirementsFile))
}

// The error of os.ReadFile, an *fs.PathError, holds the path as it is. An
// include path with a control character, such as ESC, must not put that
// character in the error of Flatten. errors.Is must still find the cause.
func TestFlatten_OpenErrorEscapesThePath(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "root.txt"), []byte("-r \x1b[31mevil.txt\n"), 0o600))
	open := func(p string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, p)) }

	_, err := Flatten("root.txt", open)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidRequirementsFile)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	var pathErr *fs.PathError
	assert.ErrorAs(t, err, &pathErr)
	for _, r := range err.Error() {
		if unicode.IsControl(r) && r != '\n' {
			t.Fatalf("the error has the control character %q: %q", r, err.Error())
		}
	}
}
