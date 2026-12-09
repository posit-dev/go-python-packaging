// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"io"
	"net/mail"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parse takes the body as a substring of the data, after the header block
// that checkHeaderLimits finds. Before, it read the body from net/mail. The
// two give the same headers and the same body.
func TestParse_BodyIsSameAsNetMail(t *testing.T) {
	inputs := []string{
		"Name: foo\nVersion: 1.0\n\nbody\n",
		"Name: foo\r\nVersion: 1.0\r\n\r\nbody\r\nmore\r\n",
		"Name: foo\nVersion: 1.0\n",           // no empty line, no body
		"Name: foo\nVersion: 1.0",             // no line break at the end
		"Name: foo\nVersion: 1.0\n\n",         // an empty body
		"Name: foo\nVersion: 1.0\n\n\n\nbody", // empty lines start the body
		"Name: foo\nDescription: one\n  two\n\tthree\n\nbody\n\nName: bar\n",
		"Name: foo\n\r\nbody after a CR line\n",
	}
	for _, in := range inputs {
		t.Run(in, func(t *testing.T) {
			want, err := mail.ReadMessage(strings.NewReader(in))
			require.NoError(t, err)
			wantBody, err := io.ReadAll(want.Body)
			require.NoError(t, err)

			got, gotBody, err := parse(in, DefaultLimits())
			require.NoError(t, err)
			assert.Equal(t, want.Header, got.Header)
			assert.Equal(t, string(wantBody), gotBody)
		})
	}
}

// The body is a substring of the data, so parse does not copy it.
func TestParse_BodyIsNotCopied(t *testing.T) {
	in := "Name: foo\nVersion: 1.0\n\n" + strings.Repeat("word ", 1<<20)
	_, body, err := parse(in, DefaultLimits())
	require.NoError(t, err)
	require.NotEmpty(t, body)
	assert.Equal(t, in[len(in)-len(body):], body)
	assert.Same(t, unsafe.StringData(in[len(in)-len(body):]), unsafe.StringData(body),
		"the body shares the memory of the data")
}
