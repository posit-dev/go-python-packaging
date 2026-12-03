// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestReadEntry_HeaderUndercountsSize checks the LimitReader path: a reader
// that gives more bytes than its header says is still stopped at the limit.
func TestReadEntry_HeaderUndercountsSize(t *testing.T) {
	tests := []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{name: "at limit", size: MaxReadSize},
		{name: "one over limit", size: MaxReadSize + 1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readEntry(bytes.NewReader(make([]byte, tt.size)), "PKG-INFO", 0)
			if tt.wantErr {
				require.ErrorIs(t, err, ErrTooLarge)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Len(t, got, int(tt.size))
		})
	}
}
