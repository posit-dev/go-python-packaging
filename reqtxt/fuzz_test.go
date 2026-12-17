// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/reqtxt"
)

var reqtxtSeeds = []string{
	"requests==2.31.0\nflask>=2.0 ; python_version >= \"3.8\"\n",
	"# comment\n\n-i https://pypi.org/simple\n--extra-index-url https://example.com/simple\nnumpy\n",
	"-r other.txt\n-c constraints.txt\n--requirement=more.txt\n",
	"-rother.txt\n-cconstraints.txt\n-e.\n-ihttps://pypi.org/simple\n-fwheels\n",
	"--ind https://pypi.org/simple\n--requirem other.txt\n--no-r\nfoo --ha=sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca\n",
	"foo -C x=y -Cb=2\n-e ./pkg -C x=y\n",
	"-e git+https://github.com/pypa/pip.git#egg=pip\n",
	"./local/pkg ; python_version >= \"3.8\"\n",
	"https://example.com/pkg-1.0.tar.gz#sha256=abc\n",
	"foo==1.0 \\\n    --hash=sha256:" + strings.Repeat("a", 64) + " \\\n    --hash=sha256:" + strings.Repeat("b", 64) + "\n",
	"--only-binary :all:\n--no-binary numpy\n--pre\n--prefer-binary\n--require-hashes\n--no-index\n--find-links ./wheels\n--trusted-host example.com\n",
	"foo ; extra == \"-bar\"\n",
	"pkg @ https://example.com/a.whl\n",
	"${HOME}/pkg\n",
	"foo==1.0 # trailing comment\r\nbar\r\n",
	"'quoted arg' \"double\"\n",
}

func FuzzParse(f *testing.F) {
	fuzzseed.Add(f, reqtxtSeeds...)
	f.Add(strings.Repeat("foo\\\n", 5000))
	f.Add(strings.Repeat("-r a.txt\n", 5000))
	f.Add(strings.Repeat("'", 5001))

	// Inputs the fuzzer found that failed before they were fixed.
	f.Add("--requirement=")
	f.Add("-\v 0")
	f.Add("-e\v .")
	f.Add("0@# #0000000000000000000")
	f.Add("-\\ 0")
	f.Add("-' '''''")
	f.Add("00000@\\ ")
	f.Add("- 0' '/")
	f.Add("0.tAr@0")
	f.Add("-\u00a0=")
	f.Add("0 ===/")
	f.Add("0 -=")
	f.Add("0>1.0||*")
	f.Add("-=")
	f.Add("-0\xc2\"\"\x85")
	// Bytes that a backslash continuation joins into a line break.
	f.Add("-0\xc2\\\n\x85x")

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		file, err := reqtxt.Parse(in)
		fuzzseed.Within(t, start, in)
		checkParseResult(t, in, file, err, true)
	})
}

// checkParseResult checks the result of Parse for the input in: an error
// must wrap ErrInvalidRequirementsFile. If roundTrip is true, a File must
// also read back to the same entries after File.String().
func checkParseResult(t *testing.T, in string, file *reqtxt.File, err error, roundTrip bool) {
	t.Helper()
	if err != nil {
		if !errors.Is(err, reqtxt.ErrInvalidRequirementsFile) {
			t.Fatalf("Parse(%q) error does not wrap ErrInvalidRequirementsFile: %v", in, err)
		}
		return
	}
	if file == nil {
		t.Fatalf("Parse(%q) returned a nil File and no error", in)
	}
	_ = file.Requirements()
	_, _ = file.IndexURL()
	if !roundTrip {
		return
	}
	rendered := file.String()
	again, err := reqtxt.Parse(rendered)
	if err != nil {
		t.Fatalf("Parse(%q).String() = %q, which does not parse: %v", in, rendered, err)
	}
	if got := again.String(); got != rendered {
		t.Fatalf("round trip of %q: %q, then %q", in, rendered, got)
	}
	if len(again.Entries) != len(file.Entries) {
		t.Fatalf("round trip of %q: %d entries, then %d", in, len(file.Entries), len(again.Entries))
	}
	// An entry must not change its type. For example, a requirement must
	// not read back as a local path.
	for i := range file.Entries {
		if a, b := fmt.Sprintf("%T", file.Entries[i]), fmt.Sprintf("%T", again.Entries[i]); a != b {
			t.Fatalf("round trip of %q: entry %d is %s, then %s: %q", in, i, a, b, rendered)
		}
	}
}

// FuzzParseWithEnv is FuzzParse with WithEnv. The fuzzer sets the values of
// the variables A and B. String() writes the expanded text, so the round trip
// parses it with no environment.
func FuzzParseWithEnv(f *testing.F) {
	values := [][2]string{
		{"https://example.com/simple", "t"},
		{"${B}", "t"},
		{"$", "{B}"},
		{"a #b", "-c"},
		{"a\nb", "x y"},
		{"${A}${A}", ""},
	}
	envSeeds := slices.Concat(reqtxtSeeds, []string{
		"--index-url ${A}\n${B}==1.0\n",
		"--index-url=\"${A}\" --pre\n",
		"foo ; os_name == \"${A}\"\n",
		"${A} ${B} ${A}\n",
		"-r ${A}/${B}.txt\n",
	})
	for i, s := range fuzzseed.Strings(envSeeds...) {
		v := values[i%len(values)]
		f.Add(s, v[0], v[1])
	}

	// Inputs the fuzzer found that failed before they were fixed.
	f.Add("${A}", ". ", "0")
	f.Add("-=", "", "")
	f.Add("-0\xc2\"\"\x85", "", "")
	// Bytes that a value or a backslash continuation joins into a line break.
	f.Add("-0${A}\x85x", "\xc2", "")
	f.Add("-r a\xc2${A}${B}.txt", "${B}", "\x85")
	f.Add("-0\xc2\\\n\x85x", "", "")
	// Targets that String() cannot write.
	f.Add("${A}/", "#", "0")
	f.Add("${A}-/", "\x1f", "0")

	f.Fuzz(func(t *testing.T, in, a, b string) {
		lookup := func(name string) (string, bool) {
			switch name {
			case "A":
				return a, true
			case "B":
				return b, true
			}
			return "", false
		}
		start := time.Now()
		file, err := reqtxt.Parse(in, reqtxt.WithEnv(lookup))
		fuzzseed.Within(t, start, in)
		// Some values cannot be written in a requirements file, so String()
		// cannot write them so that they read back, and the round trip is not
		// checked:
		//   - A value with a line break: a line break ends the line before
		//     shlex reads the quotes.
		//   - A target (not editable) that starts with "-", or that has a
		//     comment start. pip reads a target with no shlex, so nothing can
		//     escape it. "${A}/" with A="#" gives "#/", which reads back as a
		//     comment, and "${A}-/" with A="\x1f" gives "-/", which reads back
		//     as an option.
		roundTrip := !hasLineBreak(a) && !hasLineBreak(b) && (err != nil || !hasUnwritableTarget(file))
		checkParseResult(t, in, file, err, roundTrip)
	})
}

// hasUnwritableTarget reports whether file has a target, other than an
// editable one, whose text starts with "-" or has a comment start: a "#" at
// its start, or after whitespace. As in pip, this whitespace includes U+001C
// to U+001F.
func hasUnwritableTarget(file *reqtxt.File) bool {
	for _, e := range file.Entries {
		u, ok := e.(*reqtxt.UnnamedEntry)
		if !ok || u.Editable {
			continue
		}
		if strings.HasPrefix(u.Raw, "-") {
			return true
		}
		prev := ' ' // the start of the text counts as whitespace
		for _, r := range u.Raw {
			if r == '#' && (unicode.IsSpace(prev) || (prev >= '\x1c' && prev <= '\x1f')) {
				return true
			}
			prev = r
		}
	}
	return false
}

// hasLineBreak reports whether s has a character that Python's
// str.splitlines() reads as a line break.
func hasLineBreak(s string) bool {
	return strings.ContainsAny(s, "\n\r\v\f\x1c\x1d\x1e\u0085\u2028\u2029")
}

// FuzzFlatten serves the fuzzed text root as the root file, and the fuzzed
// text child as every included file. A child with no includes lets each include
// of the root expand. When the root served itself to its includes, every
// include made a cycle or a chain of new paths, so no successful Flatten ever
// expanded one. A budget on opens keeps an include chain from running forever.
func FuzzFlatten(f *testing.F) {
	children := []string{
		"foo==1.0\nbar[x]>=2 ; python_version >= \"3.8\"\n",
		"",
		"--pre\n./pkg\n-e git+https://example.com/repo.git#egg=repo\n",
		"# only a comment\n",
		"-r other.txt\n",
	}
	for i, s := range fuzzseed.Strings(reqtxtSeeds...) {
		f.Add(s, children[i%len(children)])
	}
	f.Add("-r a.txt\n-c b.txt\nfoo\n--requirement=c.txt\n", "bar\n-e ./x\n")
	f.Add("-r a.txt\n-r a.txt\n", "foo\n")

	f.Fuzz(func(t *testing.T, root, child string) {
		const maxOpens = 32
		opens := 0
		errBudget := errors.New("open budget spent")
		open := func(p string) ([]byte, error) {
			opens++
			if opens > maxOpens {
				return nil, errBudget
			}
			if p == "dir/requirements.txt" {
				return []byte(root), nil
			}
			return []byte(child), nil
		}
		start := time.Now()
		file, err := reqtxt.Flatten("dir/requirements.txt", open)
		fuzzseed.Within(t, start, root+child)
		if err != nil {
			if !errors.Is(err, reqtxt.ErrInvalidRequirementsFile) {
				t.Fatalf("Flatten(%q, %q) error does not wrap ErrInvalidRequirementsFile: %v", root, child, err)
			}
			return
		}
		if file == nil {
			t.Fatalf("Flatten(%q, %q) returned a nil File and no error", root, child)
		}
		if n := len(file.Includes()); n != 0 {
			t.Fatalf("Flatten(%q, %q) left %d include entries", root, child, n)
		}
		checkFlattenResult(t, root, child, file)
	})
}

// checkFlattenResult checks a successful Flatten of root, whose includes all
// serve child, against Parse of the two texts. Each include of root gives all
// the entries of child, and a "-c" include makes each of its requirements and
// targets a constraint. Flatten succeeded, so a root with includes has a child
// that parses and has no includes: an include in child would open child
// again, with no end. Flatten removes a byte-order mark at the start of each
// file before it parses the file, so the check does too.
func checkFlattenResult(t *testing.T, root, child string, file *reqtxt.File) {
	t.Helper()
	const bom = "\ufeff"
	rootFile, err := reqtxt.Parse(strings.TrimPrefix(root, bom))
	if err != nil {
		t.Fatalf("Flatten(%q, %q) succeeded, but Parse of the root fails: %v", root, child, err)
	}
	includes := rootFile.Includes()
	others := len(rootFile.Entries) - len(includes)
	if len(includes) == 0 {
		if len(file.Entries) != others {
			t.Fatalf("Flatten(%q, %q) has %d entries, want the %d of the root", root, child, len(file.Entries), others)
		}
		return
	}
	childFile, err := reqtxt.Parse(strings.TrimPrefix(child, bom))
	if err != nil {
		t.Fatalf("Flatten(%q, %q) succeeded, but Parse of the child fails: %v", root, child, err)
	}
	if n := len(childFile.Includes()); n != 0 {
		t.Fatalf("Flatten(%q, %q) succeeded, but the child has %d includes", root, child, n)
	}
	if want := others + len(includes)*len(childFile.Entries); len(file.Entries) != want {
		t.Fatalf("Flatten(%q, %q) has %d entries, want %d", root, child, len(file.Entries), want)
	}

	constraintIncludes := 0
	for _, inc := range includes {
		if inc.Constraint {
			constraintIncludes++
		}
	}
	if want, got := constraintIncludes*countConstraintable(childFile), countConstraints(file); got != want {
		t.Fatalf("Flatten(%q, %q) has %d constraints, want %d", root, child, got, want)
	}
}

// countConstraintable returns the number of entries of file that an include
// with "-c" makes a constraint: the requirements and the targets.
func countConstraintable(file *reqtxt.File) int {
	n := 0
	for _, e := range file.Entries {
		switch e.(type) {
		case *reqtxt.RequirementEntry, *reqtxt.UnnamedEntry:
			n++
		}
	}
	return n
}

// countConstraints returns the number of requirements and targets of file that
// are constraints.
func countConstraints(file *reqtxt.File) int {
	n := 0
	for _, e := range file.Entries {
		switch v := e.(type) {
		case *reqtxt.RequirementEntry:
			if v.Constraint {
				n++
			}
		case *reqtxt.UnnamedEntry:
			if v.Constraint {
				n++
			}
		}
	}
	return n
}
