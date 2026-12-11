// SPDX-License-Identifier: Apache-2.0 OR MIT

package extras

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidate(t *testing.T) {
	validNames := []string{
		"a", "Z", "0", "ab", "a1", "Foo_Bar", "foo.bar", "foo-bar", "a-_.b",
		"Django", "zope.interface", "ruamel.yaml.clib", "A---B", "9.9",
	}
	for _, name := range validNames {
		assert.NoError(t, Validate(name), "%q", name)
	}

	invalidNames := []string{
		"", "-", "_", ".", "-a", "a-", "_a", "a_", ".a", "a.",
		"a b", "a\\nb", "a\n", "\na", "a\x00", "a\x1b[31m", "a/b", "a@b",
		"a[b]", "a;b", "a,b", "a'b", "é", "aé", "a\xff",
		// Python's re.IGNORECASE matches these with [A-Z]; PEP 508 does not.
		"İ", "ı", "ſ", "K", "aKb",
	}
	for _, name := range invalidNames {
		err := Validate(name)
		assert.ErrorIs(t, err, ErrInvalidName, "%q", name)
	}
}

func TestValidate_ErrorText(t *testing.T) {
	err := Validate("a\n\x1b" + strings.Repeat("b", 10_000) + "-")
	assert.ErrorIs(t, err, ErrInvalidName)
	assert.Less(t, len(err.Error()), 600)
	assert.NotContains(t, err.Error(), "\n")
	assert.NotContains(t, err.Error(), "\x1b")
}

func TestValidate_NoAllocForValidName(t *testing.T) {
	allocs := testing.AllocsPerRun(10, func() { _ = Validate("Foo_Bar.baz") })
	assert.Zero(t, allocs)
}
