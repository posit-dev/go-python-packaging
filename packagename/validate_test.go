// SPDX-License-Identifier: Apache-2.0 OR MIT

package packagename

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/posit-dev/go-python-packaging/extras"
)

func TestValidate(t *testing.T) {
	for _, name := range []string{"a", "0", "Foo_Bar", "zope.interface", "A---B", "requests"} {
		assert.NoError(t, Validate(name), "%q", name)
	}
	for _, name := range []string{"", "-a", "a_", "a b", "a\n", "a\x1b", "é", "K", "foo; os_name=='nt'"} {
		assert.ErrorIs(t, Validate(name), ErrInvalidName, "%q", name)
	}
	err := Validate(strings.Repeat("a\n", 10_000))
	assert.Less(t, len(err.Error()), 600)
	assert.NotContains(t, err.Error(), "\n")
}

// TestValidateMatchesExtras checks that the project-name and extra-name rules
// agree. The two packages each have a copy of the check.
func TestValidateMatchesExtras(t *testing.T) {
	inputs := []string{
		"", "x", "Django", "zope.interface", "Flask_SQLAlchemy",
		"ruamel.yaml.clib", "A---B", "__foo", "foo__", "..foo..", "___",
		"foo_.-bar", "ÄBC_def", "hi\n", "a b", "1", "1-", "K",
	}
	for b := 0; b < 256; b++ {
		inputs = append(inputs, string([]byte{byte(b)}), "a"+string([]byte{byte(b)})+"b")
	}
	for _, in := range inputs {
		got := Validate(in) == nil
		want := extras.Validate(in) == nil
		assert.Equal(t, want, got, "%q", in)
		if !got {
			assert.True(t, errors.Is(Validate(in), ErrInvalidName))
		}
	}
}
