// SPDX-License-Identifier: Apache-2.0 OR MIT

package archiver

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewArchiveReader_UnknownFormat(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		contents string
	}{
		{name: "text in a wheel", filename: "foo-1.0-py3-none-any.whl", contents: "not zip data"},
		{name: "empty wheel", filename: "foo-1.0-py3-none-any.whl", contents: ""},
		{name: "text in a zip sdist", filename: "foo-1.0.zip", contents: "not zip data"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.filename)
			require.NoError(t, os.WriteFile(path, []byte(tt.contents), 0o600))

			_, err := NewArchiveReader(path)
			require.ErrorIs(t, err, ErrUnknownFormat)
			assert.Equal(t, "not a known archive format: "+path, err.Error(), "the message does not change")
		})
	}
}
