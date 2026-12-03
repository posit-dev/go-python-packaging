// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/reqtxt"
)

var reqtxtSeeds = []string{
	"requests==2.31.0\nflask>=2.0 ; python_version >= \"3.8\"\n",
	"# comment\n\n-i https://pypi.org/simple\n--extra-index-url https://example.com/simple\nnumpy\n",
	"-r other.txt\n-c constraints.txt\n--requirement=more.txt\n",
	"-rother.txt\n-cconstraints.txt\n-e.\n-ihttps://pypi.org/simple\n-fwheels\n",
	"--ind https://pypi.org/simple\n--requirem other.txt\n--no-r\nfoo --ha=sha256:abc\n",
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

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		file, err := reqtxt.Parse(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			if !errors.Is(err, reqtxt.ErrInvalidRequirementsFile) {
				t.Fatalf("Parse(%q) error does not wrap ErrInvalidRequirementsFile: %v", in, err)
			}
			return
		}
		if file == nil {
			t.Fatalf("Parse(%q) returned a nil File and no error", in)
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
		_ = file.Requirements()
		_, _ = file.IndexURL()
	})
}

// FuzzFlatten serves the fuzzed text as the root file and as every included
// file. A budget on opens keeps an include chain from running forever.
func FuzzFlatten(f *testing.F) {
	fuzzseed.Add(f, reqtxtSeeds...)

	f.Fuzz(func(t *testing.T, in string) {
		const maxOpens = 32
		opens := 0
		errBudget := errors.New("open budget spent")
		open := func(string) ([]byte, error) {
			opens++
			if opens > maxOpens {
				return nil, errBudget
			}
			return []byte(in), nil
		}
		start := time.Now()
		file, err := reqtxt.Flatten("dir/requirements.txt", open)
		fuzzseed.Within(t, start, in)
		if err != nil {
			if !errors.Is(err, reqtxt.ErrInvalidRequirementsFile) {
				t.Fatalf("Flatten(%q) error does not wrap ErrInvalidRequirementsFile: %v", in, err)
			}
			return
		}
		if file == nil {
			t.Fatalf("Flatten(%q) returned a nil File and no error", in)
		}
		if n := len(file.Includes()); n != 0 {
			t.Fatalf("Flatten(%q) left %d include entries", in, n)
		}
	})
}
