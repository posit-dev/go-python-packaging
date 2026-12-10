// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/marker"
	"github.com/posit-dev/go-python-packaging/version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Validate checks that Parse(r.String()) gives back r. When the string does
// not parse at all, the error comes before sameAs; TestValidate_DoesNotParse
// tests that. When the string parses, the checks before the round trip
// reject every Requirement that this test could find to fail it, so sameAs is
// a safety net. These tests call sameAs and sameSpecifiers directly, so that
// each of their checks is tested.
func TestSameAs(t *testing.T) {
	specs := func(s string) version.Specifiers {
		t.Helper()
		ss, err := version.NewSpecifiers(s)
		require.NoError(t, err)
		return ss
	}
	mark := func(s string) marker.Marker {
		t.Helper()
		m, err := marker.Parse(s)
		require.NoError(t, err)
		return m
	}
	base := Requirement{
		Name:       "foo",
		Extras:     []string{"Extra_One", "b"},
		Specifiers: specs(">=1.0,<2"),
		Marker:     mark(`os_name == "nt"`),
	}
	// Extras are compared after normalization.
	same := base
	same.Extras = []string{"extra-one", "b"}
	require.NoError(t, sameAs(base, same))

	urlReq := Requirement{Name: "foo", URL: "https://example.com/a.whl"}
	require.NoError(t, sameAs(urlReq, urlReq))

	tests := []struct {
		name    string
		r, back Requirement
		wantErr string
	}{
		{"name", base, Requirement{Name: "bar", Extras: base.Extras, Specifiers: base.Specifiers, Marker: base.Marker},
			`name "foo" is read as "bar"`},
		{"number of extras", base, Requirement{Name: "foo", Extras: []string{"extra-one"}, Specifiers: base.Specifiers, Marker: base.Marker},
			"2 extras are read as 1"},
		{"extra", base, Requirement{Name: "foo", Extras: []string{"extra-one", "c"}, Specifiers: base.Specifiers, Marker: base.Marker},
			`extra "b" is read as "c"`},
		{"URL", urlReq, Requirement{Name: "foo", URL: "https://example.com/b.whl"},
			`URL "https://example.com/a.whl" is read as "https://example.com/b.whl"`},
		{"number of specifiers", base, Requirement{Name: "foo", Extras: same.Extras, Specifiers: specs(">=1.0"), Marker: base.Marker},
			"2 version specifiers are read as 1"},
		{"more specifiers", Requirement{Name: "foo", Specifiers: specs(">=1.0")}, Requirement{Name: "foo", Specifiers: specs(">=1.0,<2")},
			"1 version specifiers are read as 2"},
		{"specifier", base, Requirement{Name: "foo", Extras: same.Extras, Specifiers: specs(">=1.0,<3"), Marker: base.Marker},
			`version specifier "<2" is read as "<3"`},
		{"marker", base, Requirement{Name: "foo", Extras: same.Extras, Specifiers: base.Specifiers, Marker: mark(`os_name == "posix"`)},
			`marker "os_name == \"nt\"" is read as "os_name == \"posix\""`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := sameAs(tt.r, tt.back)
			require.Error(t, err)
			assert.Equal(t, tt.wantErr, err.Error())
		})
	}
}

// sameSpecifiers compares each specifier as String writes it, so an operator
// "" or "=" matches "==".
func TestSameSpecifiers_Operators(t *testing.T) {
	back, err := version.NewSpecifiers("==1.0")
	require.NoError(t, err)
	for _, op := range []string{"", "=", "=="} {
		s, err := version.NewSpecifier(op + "1.0")
		require.NoError(t, err, "%q", op)
		assert.NoError(t, sameSpecifiers(version.NewSpecifiersFrom([]version.Specifier{s}), back), "%q", op)
	}
}

// String writes a set with more than one OR-group with "||", as
// Specifiers.String does, and Validate rejects it.
func TestString_MoreThanOneORGroup(t *testing.T) {
	ss, err := version.NewSpecifiers(">1 || <0.5")
	require.NoError(t, err)
	r := Requirement{Name: "foo", Specifiers: ss}
	assert.Equal(t, "foo>1||<0.5", r.String())
	err = r.Validate()
	require.ErrorIs(t, err, ErrInvalidRequirement)
	assert.Contains(t, err.Error(), "2 OR-groups")
}

// parseSpecifiers stops at version.MaxSpecifiers specifiers also when the
// text has "||". Parse does not reach this check: the PEP 508 parser counts
// the specifiers first, and returns its own error that wraps
// version.ErrTooManySpecifiers. So the check is tested here.
func TestParseSpecifiers_TooManyWithOR(t *testing.T) {
	atLimit := "===a||b" + strings.Repeat(",>1", version.MaxSpecifiers-1)
	ss, err := parseSpecifiers(atLimit)
	require.NoError(t, err)
	assert.Equal(t, version.MaxSpecifiers, ss.Len())

	_, err = parseSpecifiers(atLimit + ",>1")
	require.ErrorIs(t, err, version.ErrTooManySpecifiers)
}
