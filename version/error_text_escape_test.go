// SPDX-License-Identifier: Apache-2.0 OR MIT

package version_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/version"
)

// An error shows control characters in the input escaped, so the input cannot
// write a raw newline or a terminal escape sequence into the error text.
func TestErrorTextEscapesControlCharacters(t *testing.T) {
	_, err := version.Parse("1\n\x1b[31mX")
	require.Error(t, err)
	assert.Equal(t, `malformed version: 1\n\x1b[31mX`, err.Error())

	_, err = version.NewSpecifiers(">=1\r\n\x1b[0m")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "\n")
	assert.NotContains(t, err.Error(), "\r")
	assert.NotContains(t, err.Error(), "\x1b")
}
