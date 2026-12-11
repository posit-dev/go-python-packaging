// SPDX-License-Identifier: Apache-2.0 OR MIT

package requirement

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// mustNotParse returns the error of url.Parse(u), which must not be nil.
func mustNotParse(t *testing.T, u string) error {
	t.Helper()
	_, err := url.Parse(u)
	require.Error(t, err)
	return err
}

// newURLParseError gives the cause of a *url.Error, cut by errtext.Cut, as
// its message. For an error that is not a *url.Error, it gives the whole
// message, cut. Unwrap always returns the error that it got.
func TestNewURLParseError(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	longCause := errors.New(long)
	tests := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{
			name:    "url.Parse escape error",
			err:     mustNotParse(t, "http://x/%zz"),
			wantMsg: `invalid URL escape "%zz"`,
		},
		{
			name:    "url.Parse error for a long URL",
			err:     mustNotParse(t, "https://x/"+long+"%zz"),
			wantMsg: `invalid URL escape "%zz"`,
		},
		{
			name:    "url.Parse error with a long cause",
			err:     mustNotParse(t, "http://x:"+long+"/"),
			wantMsg: errtext.Cut(`invalid port ":` + long + `" after host`),
		},
		{
			name:    "url.Parse error with a short cause",
			err:     mustNotParse(t, "http://[x/"),
			wantMsg: "missing ']' in host",
		},
		{
			name:    "*url.Error with a long cause",
			err:     &url.Error{Op: "parse", URL: "u", Err: longCause},
			wantMsg: errtext.Cut(long),
		},
		{
			name:    "*url.Error with a control character in the cause",
			err:     &url.Error{Op: "parse", URL: "u", Err: errors.New("bad\x1b[31m")},
			wantMsg: `bad\x1b[31m`,
		},
		{
			// errors.As finds the *url.Error, so the text around it is not
			// in the message.
			name:    "wrapped *url.Error",
			err:     fmt.Errorf("context: %w", &url.Error{Op: "parse", URL: "u", Err: errors.New("cause")}),
			wantMsg: "cause",
		},
		{
			name:    "error that is not a *url.Error",
			err:     errors.New("other error"),
			wantMsg: "other error",
		},
		{
			name:    "long error that is not a *url.Error",
			err:     longCause,
			wantMsg: errtext.Cut(long),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := newURLParseError(tt.err)

			assert.Equal(t, tt.wantMsg, got.Error())
			assert.LessOrEqual(t, len(got.Error()), errtext.MaxLen+50)
			assert.NotContains(t, got.Error(), "\x1b")

			// The error from url.Parse is still in the chain.
			assert.Same(t, tt.err, errors.Unwrap(got))
			assert.ErrorIs(t, got, tt.err)
			var ue *url.Error
			assert.Equal(t, errors.As(tt.err, &ue), errors.As(got, &ue))
		})
	}
}
