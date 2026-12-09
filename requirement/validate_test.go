// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/extras"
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
// 508 names.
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
		{"URL injects a marker", requirement.Requirement{Name: "foo", URL: "x ; extra=='y'"}, "whitespace or a control character"},
		{"URL with a newline", requirement.Requirement{Name: "foo", URL: "http://x/\n"}, "whitespace or a control character"},
		{"URL with ESC", requirement.Requirement{Name: "foo", URL: "http://x/\x1b[31m"}, "whitespace or a control character"},
		{"URL with a tab", requirement.Requirement{Name: "foo", URL: "http://x/\ta"}, "whitespace or a control character"},
		{"URL with NBSP", requirement.Requirement{Name: "foo", URL: "http://x/ a"}, "whitespace or a control character"},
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
