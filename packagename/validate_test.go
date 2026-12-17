// SPDX-License-Identifier: Apache-2.0 OR MIT

package packagename

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
