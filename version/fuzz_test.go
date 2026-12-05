// SPDX-License-Identifier: Apache-2.0 OR MIT

package version_test

import (
	"strings"
	"testing"
	"time"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
	"github.com/posit-dev/go-python-packaging/version"
)

var versionSeeds = []string{
	"1.0", "1.0.0", "v1.2.3", "1!2.0", "1.0a1", "1.0b2", "1.0rc3", "1.0c1",
	"1.0.post1", "1.0-1", "1.0.dev0", "1.0a1.post2.dev3", "1.0+local.7",
	"1.0+ubuntu-1", "  1.0  ", "1.0-alpha_1", "1.0.POST", "0", "2024.10.1",
	"1.0+abc.5.xyz", "2.4.0+cu121",
}

var specifierSeeds = []string{
	">=1.0", "==1.0.*", "!=1.1.*", "~=1.4.2", "===lolwat", "<2", ">1.0.post1",
	"== 1.0", ">= v1.0 ", "1.0", "<=1!2.0", "==1.0+local", "~=1", ">1.0a1",
}

var specifiersSeeds = []string{
	"", ">=1.0,<2", "~=1.4.2, !=1.4.5", ">=1.0, ==1.*, !=1.5", "==1.0 || ==2.0",
	"<2, >=1.0a1", " >= 1.0 , < 2.0 ", ",", ">=1,", "===foo, >1",
}

// addLarge adds large version-shaped seeds.
func addLarge(f *testing.F, prefix string) {
	f.Add(prefix + strings.Repeat("9", 5000))
	f.Add(prefix + "1." + strings.Repeat("0.", 5000) + "1")
	f.Add(prefix + "1" + strings.Repeat(".post1", 2000))
	f.Add(prefix + "1+" + strings.Repeat("a.", 5000) + "a")
	f.Add(prefix + "18446744073709551616!1.0")
	f.Add(prefix + "1.0.post18446744073709551616")
}

func FuzzParse(f *testing.F) {
	fuzzseed.Add(f, versionSeeds...)
	addLarge(f, "")

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		v, err := version.Parse(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			return
		}
		rendered := v.String()
		if rendered == "" {
			t.Fatalf("Parse(%q) returned no error and an empty version", in)
		}
		again, err := version.Parse(rendered)
		if err != nil {
			t.Fatalf("Parse(%q).String() = %q, which does not parse: %v", in, rendered, err)
		}
		if got := again.String(); got != rendered {
			t.Fatalf("round trip of %q: %q, then %q", in, rendered, got)
		}
		if c := v.Compare(again); c != 0 || !v.Equal(again) {
			t.Fatalf("Parse(%q) and its round trip %q compare as %d", in, rendered, c)
		}
		_ = v.ReleaseKey()
		_ = v.BaseVersion()
		_ = v.Public()
	})
}

// FuzzCompare checks that Compare is a consistent total order.
func FuzzCompare(f *testing.F) {
	for i, a := range versionSeeds {
		f.Add(a, versionSeeds[(i+1)%len(versionSeeds)], versionSeeds[(i+5)%len(versionSeeds)])
	}
	f.Add("1.0", "1.0.0", "1.0.0.0")
	f.Add("1.0a1", "1.0", "1.0.post1")
	f.Add("1.0.dev0", "1.0a1.dev0", "1.0+local")
	f.Add("18446744073709551616", "18446744073709551615", "9223372036854775808")

	f.Fuzz(func(t *testing.T, a, b, c string) {
		va, errA := version.Parse(a)
		vb, errB := version.Parse(b)
		vc, errC := version.Parse(c)
		if errA != nil || errB != nil || errC != nil {
			return
		}
		if va.Compare(va) != 0 {
			t.Fatalf("Compare(%q, %q) != 0", a, a)
		}
		ab, ba := va.Compare(vb), vb.Compare(va)
		if ab != -ba {
			t.Fatalf("Compare(%q, %q) = %d but Compare(%q, %q) = %d", a, b, ab, b, a, ba)
		}
		if ab <= 0 && vb.Compare(vc) <= 0 && va.Compare(vc) > 0 {
			t.Fatalf("not transitive: %q <= %q <= %q but %q > %q", a, b, c, a, c)
		}
		if va.Equal(vb) != (ab == 0) {
			t.Fatalf("Equal(%q, %q) = %v but Compare = %d", a, b, va.Equal(vb), ab)
		}
	})
}

func FuzzNewSpecifier(f *testing.F) {
	fuzzseed.Add(f, specifierSeeds...)
	addLarge(f, "==")
	addLarge(f, "~=")

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		s, err := version.NewSpecifier(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			return
		}
		rendered := s.String()
		if rendered == "" {
			t.Fatalf("NewSpecifier(%q) returned no error and an empty specifier", in)
		}
		again, err := version.NewSpecifier(rendered)
		if err != nil {
			t.Fatalf("NewSpecifier(%q).String() = %q, which does not parse: %v", in, rendered, err)
		}
		if got := again.String(); got != rendered {
			t.Fatalf("round trip of %q: %q, then %q", in, rendered, got)
		}
		if !s.Equal(again) {
			t.Fatalf("NewSpecifier(%q) is not Equal to its round trip %q", in, rendered)
		}
		for _, v := range []string{"0", "1.0", "1.0a1", "2.0.post1", "1!1.0+local"} {
			_ = s.Contains(v)
		}
	})
}

func FuzzNewSpecifiers(f *testing.F) {
	fuzzseed.Add(f, specifiersSeeds...)
	f.Add(strings.Repeat(">=1.0,", 5000) + "<2")
	f.Add(strings.Repeat("==1.0 || ", 5000) + "==2")
	f.Add(strings.Repeat(",", 5000))

	f.Fuzz(func(t *testing.T, in string) {
		start := time.Now()
		ss, err := version.NewSpecifiers(in)
		fuzzseed.Within(t, start, in)
		if err != nil {
			return
		}
		rendered := ss.String()
		again, err := version.NewSpecifiers(rendered)
		if err != nil {
			t.Fatalf("NewSpecifiers(%q).String() = %q, which does not parse: %v", in, rendered, err)
		}
		if got := again.String(); got != rendered {
			t.Fatalf("round trip of %q: %q, then %q", in, rendered, got)
		}
		if !ss.Equal(again) || ss.Len() != again.Len() {
			t.Fatalf("NewSpecifiers(%q) is not Equal to its round trip %q", in, rendered)
		}
	})
}

// FuzzSpecifiersContains checks that the string and Version forms of
// Contains agree. "===" is left out: it compares text, as upstream does.
func FuzzSpecifiersContains(f *testing.F) {
	for i, s := range specifiersSeeds {
		f.Add(s, versionSeeds[i%len(versionSeeds)])
	}
	f.Add(">=1.0a1", "1.0a2")
	f.Add("==1.0.*", "1.0.post1")
	f.Add("~=1.4.2", "1.4.99999999999999999999")
	f.Add(">=1.0,!=1.5.*", "1.5.0+local")

	f.Fuzz(func(t *testing.T, spec, ver string) {
		ss, err := version.NewSpecifiers(spec)
		if err != nil || strings.Contains(spec, "===") {
			return
		}
		v, err := version.Parse(ver)
		if err != nil {
			_ = ss.Contains(ver)
			return
		}
		start := time.Now()
		byString := ss.Contains(ver)
		byVersion := ss.ContainsVersion(v)
		_ = ss.Check(v)
		fuzzseed.Within(t, start, spec+ver)
		if byString != byVersion {
			t.Fatalf("NewSpecifiers(%q): Contains(%q) = %v but ContainsVersion = %v", spec, ver, byString, byVersion)
		}
	})
}
