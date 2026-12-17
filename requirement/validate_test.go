// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement_test

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/extras"
	"github.com/posit-dev/go-python-packaging/internal/pep508"
	"github.com/posit-dev/go-python-packaging/marker"
	"github.com/posit-dev/go-python-packaging/requirement"
	"github.com/posit-dev/go-python-packaging/version"
)

func mustSpecifiers(t *testing.T, s string, opts ...version.SpecifierOption) version.Specifiers {
	t.Helper()
	ss, err := version.NewSpecifiers(s, opts...)
	require.NoError(t, err)
	return ss
}

// Values from Parse pass Validate, when their names and extras are valid PEP
// 508 names, net/url can parse their URL, and their marker is printable.
func TestValidate_ParsedRequirements(t *testing.T) {
	inputs := []string{
		"requests",
		"requests>=2.0",
		`requests [security,tests] >= 2.8.1, == 2.8.* ; python_version < "2.7"`,
		"name@ http://foo.com",
		`name @ https://example.com/pkg.whl ; os_name == "posix"`,
		"name @ git+https://example.com/repo.git@v1.0#egg=name;foo",
		"Foo_Bar.baz[Extra_One]~=1.4.2",
		"pip (>=20.0)",
		"name===arbitrary-string",
		"name>=1.0.dev0,!=1.1.*,<2",
		"torch==2.4.0+cu121",
		"name[]",
		"name; extra == 'test'",
		"name>=1.0a1",
		"name===a||b",
		"name @ #frag",
		"name @ -dash",
	}
	for _, in := range inputs {
		r, err := requirement.Parse(in)
		require.NoError(t, err, "%q", in)
		assert.NoError(t, r.Validate(), "%q", in)
	}
}

// A Requirement built by hand passes Validate when String writes it so that
// Parse reads back the same value.
func TestValidate_Valid(t *testing.T) {
	m, err := marker.Parse(`os_name == "nt"`)
	require.NoError(t, err)

	tests := []struct {
		name string
		req  requirement.Requirement
		want string
	}{
		{"name", requirement.Requirement{Name: "Foo_Bar"}, "Foo_Bar"},
		{"extras not normalized", requirement.Requirement{Name: "foo", Extras: []string{"Bar_Baz"}}, "foo[Bar_Baz]"},
		{"specifiers", requirement.Requirement{Name: "foo", Specifiers: mustSpecifiers(t, ">=1,<2")}, "foo>=1,<2"},
		{"URL and marker", requirement.Requirement{Name: "foo", URL: "https://x/a.whl", Marker: m}, `foo @ https://x/a.whl ; os_name == "nt"`},
		{"pre-release policy that the string gives", requirement.Requirement{
			Name: "foo", Specifiers: mustSpecifiers(t, ">=1.0a1", version.WithPreReleases(version.PreReleasesInclude)),
		}, "foo>=1.0a1"},
		{"universal set", requirement.Requirement{Name: "foo", Specifiers: mustSpecifiers(t, "")}, "foo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.req.Validate())
			assert.Equal(t, tt.want, tt.req.String())
		})
	}
}

// Fields that String cannot write safely make Validate return an error.
// The error for a URL that net/url cannot parse has a limited length. The
// message of a *url.Error has the whole URL, and the cause of an "invalid
// port" error has the text after the ":", so neither is written whole.
// errors.As still finds the *url.Error.
func TestValidate_URLParseError(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	tests := []struct {
		name    string
		url     string
		wantErr string
	}{
		{"short escape", "http://x/%zz", `does not parse: invalid URL escape "%zz"`},
		{"long path, bad escape", "https://x/" + long + "%zz", `does not parse: invalid URL escape "%zz"`},
		{"long port", "http://x:" + long + "/", `does not parse: invalid port ":aaaa`},
		{"long host, no ]", "http://[" + long + "/", "does not parse: missing ']' in host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := requirement.Requirement{Name: "foo", URL: tt.url}
			err := r.Validate()
			require.Error(t, err)
			assert.ErrorIs(t, err, requirement.ErrInvalidRequirement)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Less(t, len(err.Error()), 1000)

			var ue *url.Error
			require.ErrorAs(t, err, &ue)
			assert.Equal(t, tt.url, ue.URL)
		})
	}
}

// Without Validate, each of these values writes a string that parses to a
// different requirement, or does not parse.
func TestValidate_Invalid(t *testing.T) {
	tests := []struct {
		name    string
		req     requirement.Requirement
		wantErr string
	}{
		{"name injects a marker", requirement.Requirement{Name: "foo; os_name=='nt'"}, "invalid project name"},
		{"name injects a newline", requirement.Requirement{Name: "foo\nbar==1"}, "invalid project name"},
		{"empty name", requirement.Requirement{}, "invalid project name"},
		{"name ends with _", requirement.Requirement{Name: "foo_"}, "invalid project name"},
		{"non-ASCII name", requirement.Requirement{Name: "fK"}, "invalid project name"},
		{"extra injects a URL", requirement.Requirement{Name: "foo", Extras: []string{"a] @ http://evil/"}}, "invalid extra name"},
		{"empty extra", requirement.Requirement{Name: "foo", Extras: []string{""}}, "invalid extra name"},
		{"URL injects a marker", requirement.Requirement{Name: "foo", URL: "x ; extra=='y'"}, "whitespace or a character that is not printable"},
		{"URL with a newline", requirement.Requirement{Name: "foo", URL: "http://x/\n"}, "whitespace or a character that is not printable"},
		{"URL with ESC", requirement.Requirement{Name: "foo", URL: "http://x/\x1b[31m"}, "whitespace or a character that is not printable"},
		{"URL with a tab", requirement.Requirement{Name: "foo", URL: "http://x/\ta"}, "whitespace or a character that is not printable"},
		{"URL with NBSP", requirement.Requirement{Name: "foo", URL: "http://x/ a"}, "whitespace or a character that is not printable"},
		{"URL with U+202E", requirement.Requirement{Name: "foo", URL: "http://x/\u202eb"}, "whitespace or a character that is not printable"},
		{"URL with U+0085", requirement.Requirement{Name: "foo", URL: "http://x/a\u0085b"}, "whitespace or a character that is not printable"},
		{"URL not valid UTF-8", requirement.Requirement{Name: "foo", URL: "http://x/\xff"}, "not valid UTF-8"},
		{"URL does not parse", requirement.Requirement{Name: "foo", URL: "http://x/%zz"}, "does not parse"},
		{"URL and specifiers", requirement.Requirement{Name: "foo", URL: "http://x/", Specifiers: mustSpecifiers(t, ">=1")}, "both a URL and version specifiers"},
		{"OR groups", requirement.Requirement{Name: "foo", Specifiers: mustSpecifiers(t, ">=1 || <0.5")}, "2 OR-groups"},
		{"R OR groups", requirement.Requirement{Name: "foo", Specifiers: func() version.Specifiers {
			ss, err := version.NewRSpecifiers(">= 1.0 || < 0.5", nil)
			require.NoError(t, err)
			return ss
		}()}, "2 OR-groups"},
		{"set pre-release policy", requirement.Requirement{
			Name: "foo", Specifiers: mustSpecifiers(t, ">=1.0", version.WithPreReleases(version.PreReleasesInclude)),
		}, "pre-release policy true"},
		{"set pre-release policy exclude", requirement.Requirement{
			Name: "foo", Specifiers: mustSpecifiers(t, ">=1.0a1", version.WithPreReleases(version.PreReleasesExclude)),
		}, "pre-release policy false"},
		{"member pre-release policy", requirement.Requirement{
			Name: "foo", Specifiers: func() version.Specifiers {
				s, err := version.NewSpecifier(">=1.0a1", version.WithPreReleases(version.PreReleasesExclude))
				require.NoError(t, err)
				return version.NewSpecifiersFrom([]version.Specifier{s})
			}(),
		}, "pre-release policy false"},
		// A set with no policy of its own is Include when a member is Include.
		// In the row above, no member is, but the string "foo>=1.0a1" gives a
		// set that is. So the check of the set also rejects that row. Here,
		// the second member is Include, so the two sets agree, and only the
		// check of each member rejects the row.
		{"member pre-release policy, two members", requirement.Requirement{
			Name: "foo", Specifiers: func() version.Specifiers {
				excl, err := version.NewSpecifier(">=1.0a1", version.WithPreReleases(version.PreReleasesExclude))
				require.NoError(t, err)
				plain, err := version.NewSpecifier(">=2.0b1")
				require.NoError(t, err)
				return version.NewSpecifiersFrom([]version.Specifier{excl, plain})
			}(),
		}, `version specifier ">=1.0a1" has the pre-release policy false`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.req.Validate()
			require.Error(t, err)
			assert.ErrorIs(t, err, requirement.ErrInvalidRequirement)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.NotContains(t, err.Error(), "\n")
			assert.NotContains(t, err.Error(), "\x1b")
		})
	}
}

// Validate returns an error when Parse cannot read the string that String
// writes. The checks before the round trip do not catch these values, so the
// "does not parse" check is the one that rejects them.
func TestValidate_DoesNotParse(t *testing.T) {
	gt := func(i int) version.Specifier {
		t.Helper()
		s, err := version.NewSpecifier(">" + strconv.Itoa(i))
		require.NoError(t, err)
		return s
	}
	specsFrom := func(n int) version.Specifiers {
		list := make([]version.Specifier, n)
		for i := range list {
			list[i] = gt(i)
		}
		return version.NewSpecifiersFrom(list)
	}
	// Parse reads at most version.MaxSpecifiers specifiers.
	require.NoError(t, requirement.Requirement{Name: "foo", Specifiers: specsFrom(version.MaxSpecifiers)}.Validate())

	// The specifiers of two sets that Parse can read, joined with And, can be
	// more than Parse reads.
	var lo, hi []string
	for i := range 600 {
		lo = append(lo, ">"+strconv.Itoa(i))
		hi = append(hi, "<"+strconv.Itoa(i+1000))
	}
	joined, err := mustSpecifiers(t, strings.Join(lo, ",")).And(mustSpecifiers(t, strings.Join(hi, ",")))
	require.NoError(t, err)
	require.Equal(t, 1200, joined.Len())

	// A marker that FromExpr builds can nest deeper than Parse reads.
	// nestedMarker(n) writes n pairs of parentheses: each "and" whose operand
	// is an "or" writes one pair, and an "or" over an "and" writes none.
	cmp := func() pep508.Expr {
		return &pep508.CompareExpr{Lhs: pep508.EnvVar{Name: "os_name"}, Op: "==", Rhs: pep508.Literal{Value: "nt"}}
	}
	nestedMarker := func(n int) marker.Marker {
		e := cmp()
		for i := range 2*n + 1 {
			op := pep508.And
			if i%2 == 1 {
				op = pep508.Or
			}
			e = &pep508.BoolExpr{Op: op, Operands: []pep508.Expr{e, cmp()}}
		}
		m := marker.FromExpr(e)
		require.Equal(t, n, strings.Count(m.String(), "("))
		return m
	}
	require.NoError(t, requirement.Requirement{Name: "foo", Marker: nestedMarker(pep508.MaxMarkerDepth)}.Validate())
	deep := nestedMarker(pep508.MaxMarkerDepth + 1)

	tests := []struct {
		name    string
		req     requirement.Requirement
		wantErr string
		wantIs  error
	}{
		{"NewSpecifiersFrom over MaxSpecifiers", requirement.Requirement{Name: "foo", Specifiers: specsFrom(version.MaxSpecifiers + 1)},
			"more than 1000", version.ErrTooManySpecifiers},
		{"And over MaxSpecifiers", requirement.Requirement{Name: "foo", Specifiers: joined},
			"more than 1000", version.ErrTooManySpecifiers},
		{"marker nested too deep", requirement.Requirement{Name: "foo", Marker: deep},
			"more than 100 nested parentheses", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.req.Validate()
			require.Error(t, err)
			assert.ErrorIs(t, err, requirement.ErrInvalidRequirement)
			if tt.wantIs != nil {
				assert.ErrorIs(t, err, tt.wantIs)
			}
			assert.Contains(t, err.Error(), "does not parse: ")
			assert.Contains(t, err.Error(), tt.wantErr)
			// The requirement string in the error is cut.
			assert.Less(t, len(err.Error()), 1000)
		})
	}
}

// String writes the operators "" and "=", which version.NewSpecifiers accepts,
// as "==". Before, NewSpecifiers("1.0") wrote "foo1.0", which parses as the
// name "foo1.0", and "=1.0" wrote "foo=1.0", which does not parse.
func TestString_BareAndSingleEqualsOperators(t *testing.T) {
	tests := []struct {
		spec, want string
	}{
		{"1.0", "foo==1.0"},
		{"=1.0", "foo==1.0"},
		{"1.0.*", "foo==1.0.*"},
		{"=1.0,!=1.0.1", "foo==1.0,!=1.0.1"},
		{">=1,1.5", "foo>=1,==1.5"},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			r := requirement.Requirement{Name: "foo", Specifiers: mustSpecifiers(t, tt.spec)}
			assert.Equal(t, tt.want, r.String())
			require.NoError(t, r.Validate())

			back, err := requirement.Parse(r.String())
			require.NoError(t, err)
			assert.Equal(t, "foo", back.Name)
			assert.Equal(t, r.Specifiers.Len(), back.Specifiers.Len())
		})
	}
	rs, err := version.NewRSpecifiers("1.2-3", nil)
	require.NoError(t, err)
	r := requirement.Requirement{Name: "foo", Specifiers: rs}
	assert.Equal(t, "foo==1.2.3", r.String())
	assert.NoError(t, r.Validate())
}

// A Requirement that passes Validate writes a string with no control
// characters, that parses back to the same string.
func FuzzValidate(f *testing.F) {
	f.Add("foo", "bar", "", ">=1.0")
	f.Add("foo", "", "https://x/a.whl", "")
	f.Add("foo; os_name=='nt'", "", "", "")
	f.Add("foo", "a] @ http://evil/", "", "")
	f.Add("foo", "", "x ; extra=='y'", "")
	f.Add("foo", "", "", "1.0")
	f.Add("foo", "", "", "=1.0||2.0")
	f.Add("foo", "", "#frag", "")
	f.Fuzz(func(t *testing.T, name, extra, url, spec string) {
		ss, err := version.NewSpecifiers(spec)
		if err != nil {
			return
		}
		r := requirement.Requirement{Name: name, URL: url, Specifiers: ss}
		if extra != "" {
			r.Extras = []string{extra}
		}
		if r.Validate() != nil {
			return
		}
		s := r.String()
		if strings.ContainsFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
			t.Fatalf("valid %#v writes %q, with a control character", r, s)
		}
		back, err := requirement.Parse(s)
		if err != nil {
			t.Fatalf("valid %#v writes %q, which does not parse: %v", r, s, err)
		}
		// Parse normalizes the extras, and changes nothing else that String
		// writes.
		if len(r.Extras) > 0 {
			r.Extras = []string{extras.Normalize(extra)}
		}
		if want, got := r.String(), back.String(); got != want {
			t.Fatalf("valid %#v writes %q, which parses and writes %q", r, s, got)
		}
		if err := back.Validate(); err != nil {
			t.Fatalf("valid %#v writes %q, which parses to a value that is not valid: %v", r, s, err)
		}
	})
}

// A marker literal can hold a control character or a format character, and
// String writes the marker as it is. So Validate rejects such a marker, as it
// rejects such a URL. (marker String escapes the line breaks "\n", "\r",
// U+0085 and U+2028 itself, so they are not in this list.)
func TestValidate_MarkerNotPrintable(t *testing.T) {
	lit := func(s string) string { return `os_name == "` + s + `"` }
	for name, s := range map[string]string{
		"ESC":              lit("a\x1b[31mb"),
		"right-to-left":    lit("a\u202eb"),
		"zero width space": lit("a\u200bb"),
		"tab":              lit("a\tb"),
		"DEL":              lit("a\x7fb"),
		"no-break space":   lit("a\u00a0b"),
		"byte order mark":  lit("\ufeffa"),
		"not valid UTF-8":  lit("a\xffb"),
		"ESC in a later part": `os_name == "posix" and (sys_platform == "linux" or ` +
			"platform_release == \"5\x1b]0;x\x07\")",
	} {
		t.Run(name, func(t *testing.T) {
			m, err := marker.Parse(s)
			require.NoError(t, err)
			for _, req := range []requirement.Requirement{
				{Name: "foo", Marker: m},
				{Name: "foo", Specifiers: mustSpecifiers(t, ">=1"), Marker: m},
				{Name: "foo", URL: "https://x/a.whl", Marker: m},
			} {
				err := req.Validate()
				require.Error(t, err)
				assert.ErrorIs(t, err, requirement.ErrInvalidRequirement)
				assert.Contains(t, err.Error(), "marker")
				if utf8.ValidString(s) {
					assert.Contains(t, err.Error(), "has a character that is not printable")
				}
				for _, c := range err.Error() {
					assert.True(t, c == ' ' || strconv.IsPrint(c), "error has %U: %q", c, err.Error())
				}
				assert.True(t, utf8.ValidString(err.Error()), "error is not valid UTF-8: %q", err.Error())
			}
		})
	}
}

// A marker with ASCII spaces and printable non-ASCII letters is valid.
func TestValidate_MarkerPrintable(t *testing.T) {
	for _, s := range []string{
		`os_name == "posix"`,
		`python_version >= "3.8" and (os_name == "posix" or sys_platform == "win32")`,
		`platform_release == "café"`,
		`platform_version == "中文 版"`,
		`platform_version == "a  b"`,
		`extra == "test"`,
	} {
		t.Run(s, func(t *testing.T) {
			m, err := marker.Parse(s)
			require.NoError(t, err)
			req := requirement.Requirement{Name: "foo", Marker: m}
			require.NoError(t, req.Validate())
		})
	}
}
