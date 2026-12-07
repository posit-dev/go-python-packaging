// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
)

// envVarRE is pip's ENV_VAR_RE (pip/_internal/req/req_file.py). The tests
// use it as the reference for nextEnvRef.
var envVarRE = regexp.MustCompile(`\$\{([A-Z0-9_]+)\}`)

// FuzzNextEnvRef checks that nextEnvRef finds the same references as pip's
// ENV_VAR_RE.
func FuzzNextEnvRef(f *testing.F) {
	for _, s := range []string{
		"", "${A}", "${}", "${a}", "${A", "$A}", "$${A}", "${${A}}", "${A${B}}",
		"${AB_9}x${Z}", "${A}}", "${ A}", "x${A-B}${C}", "${A}${A}${A}",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var got [][]int
		for r, ok := nextEnvRef(s, 0); ok; r, ok = nextEnvRef(s, r.end) {
			if s[r.start+2:r.end-1] != r.name {
				t.Fatalf("nextEnvRef(%q): name %q is not the text of the reference %q", s, r.name, s[r.start:r.end])
			}
			got = append(got, []int{r.start, r.end})
		}
		want := envVarRE.FindAllStringIndex(s, -1)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("nextEnvRef(%q) finds %v, but ENV_VAR_RE finds %v", s, got, want)
		}
	})
}

// pipExpandEnv is pip's expand_env_variables for one line, line by line:
// find each reference in the line, then for each one in turn, replace all of
// its copies with the value, unless the value is unset or empty. pip has no
// limit, so a value that holds its own reference can grow the line without
// end. So pipExpandEnv returns false when the line would grow past limit,
// and a broken expandEnv makes the test fail, not run forever.
func pipExpandEnv(line string, lookup func(string) (string, bool), limit int) (string, bool) {
	for _, m := range envVarRE.FindAllStringSubmatch(line, -1) {
		envVar, varName := m[0], m[1]
		value, _ := lookup(varName)
		if value == "" {
			continue
		}
		if n := strings.Count(line, envVar); len(line)+n*(len(value)-len(envVar)) > limit {
			return "", false
		}
		line = strings.ReplaceAll(line, envVar, value)
	}
	return line, true
}

// FuzzExpandEnv compares expandEnv with pip's algorithm. The fuzzer sets the
// values of the variables A, B and AB. expandEnv uses one pass when pip's
// order gives the same result, so this checks that it never takes the fast
// path when the results differ. When expandEnv returns an error, the error
// must be one of its limits, or errEnvLineBreak. A value joins bytes into a
// line break only when some input is not valid UTF-8 and pip's result has a
// multi-byte line break.
func FuzzExpandEnv(f *testing.F) {
	type seed struct{ text, a, b, ab string }
	seeds := []seed{
		{"--index-url https://${A}:${B}@h/s", "u", "t", ""},
		{"${A} ${B}", "${B}", "t", ""},
		{"${B} ${A}", "${B}", "t", ""},
		{"${B} ${A} ${B}", "${B}", "t", ""},
		{"${A}", "${A}x", "", ""},
		{"${A} ${A}", "${A}x", "", ""},
		{"${B} ${A}{B} ${B}", "$", "t", ""},
		{"${A${B}} ${AB}", "", "B", "t"},
		{"${MISSING} ${A} ${MISSING}", "${B}", "t", ""},
		{"${A} ${B}", "", "t", ""},
		{"$${A} ${${B}} $A ${A", "x", "y", ""},
		{strings.Repeat("${A}", 30), "${A}${A}", "", ""},
		{"${B}" + strings.Repeat(" ${A}", 100), "${A}", "t", ""},
		{strings.Repeat("${A}${B}", 1000), "x", "y", ""},
		// Values that join bytes into a line break, in one pass and in pip's
		// order.
		{"${A}\x85", "\xc2", "", ""},
		{"\xe2${A}${B}", "\x80", "\xa8", ""},
		{"\xc2${A}${B}x", "${B}", "\x85", ""},
	}
	for _, s := range seeds {
		f.Add(s.text, s.a, s.b, s.ab)
	}
	for _, s := range fuzzseed.Strings("${A} ${B}", "${B}${A}${AB}", "x${A}y") {
		f.Add(s, "${B}", "t", "$")
	}

	f.Fuzz(func(t *testing.T, text, a, b, ab string) {
		lookup := func(name string) (string, bool) {
			switch name {
			case "A":
				return a, true
			case "B":
				return b, true
			case "AB":
				return ab, true
			}
			return "", false
		}

		start := time.Now()
		got, err := expandEnv(text, lookup, maxEnvExpansion)
		fuzzseed.Within(t, start, text)
		if errors.Is(err, errEnvLineBreak) {
			// pip's result can grow past the limit after the join. Then only
			// the inputs are checked.
			want, ok := pipExpandEnv(text, lookup, len(text)+maxEnvExpansion)
			valid := utf8.ValidString(text) && utf8.ValidString(a) && utf8.ValidString(b) && utf8.ValidString(ab)
			if valid || (ok && countMultiByteLineBreaks(want) == 0) {
				t.Fatalf("expandEnv(%q) with A=%q B=%q AB=%q: no bytes can join into a line break, but: %v",
					text, a, b, ab, err)
			}
			return
		}
		if err != nil {
			msg := err.Error()
			if !strings.Contains(msg, "more than 100 references") && !strings.Contains(msg, "makes the line longer than") &&
				!strings.Contains(msg, "pip's order reads more than") {
				t.Fatalf("expandEnv(%q) with A=%q B=%q AB=%q: unexpected error: %v", text, a, b, ab, err)
			}
			return
		}
		// When expandEnv succeeds, each step of pip's algorithm is at most the
		// one-pass length plus maxEnvGrowth, and the one-pass length is at
		// most this bound.
		onePassBound := len(text) + strings.Count(text, "${")*(len(a)+len(b)+len(ab))
		want, ok := pipExpandEnv(text, lookup, onePassBound+maxEnvGrowth)
		if !ok {
			t.Fatalf("expandEnv(%q) with A=%q B=%q AB=%q gave no error, but pip's algorithm grows past the limit",
				text, a, b, ab)
		}
		if got != want {
			t.Fatalf("expandEnv(%q) with A=%q B=%q AB=%q = %q, but pip gives %q", text, a, b, ab, got, want)
		}
	})
}
