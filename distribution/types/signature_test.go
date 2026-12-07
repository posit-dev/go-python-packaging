// SPDX-License-Identifier: Apache-2.0 OR MIT

package types

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAddGPGSignature_SizeLimit(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{name: "small signature", size: 1024},
		{name: "signature at the limit", size: maxSignatureSize},
		{name: "signature one byte over the limit", size: maxSignatureSize + 1, wantErr: true},
		{name: "very large signature", size: 16 * maxSignatureSize, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "foo.whl.asc")
			require.NoError(t, os.WriteFile(path, make([]byte, tt.size), 0o600))

			var pf PackageFile
			err := pf.AddGPGSignature(path, "foo.whl.asc")
			if tt.wantErr {
				require.Error(t, err)
				// distribution.ErrTooLarge is archiver.ErrTooLarge.
				assert.ErrorIs(t, err, archiver.ErrTooLarge)
				assert.Contains(t, err.Error(), `GPG signature "foo.whl.asc" is over 1048576 bytes`)
				assert.Nil(t, pf.GPGSignature)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, pf.GPGSignature)
			assert.Len(t, pf.GPGSignature.Bytes, tt.size)
		})
	}
}

func TestAddGPGSignature_ReadErrors(t *testing.T) {
	tests := []struct {
		name string
		path func(t *testing.T) string
	}{
		{
			name: "missing file",
			path: func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing.asc") },
		},
		{
			// A directory opens without an error, but reading it fails.
			name: "directory",
			path: func(t *testing.T) string { return t.TempDir() },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var pf PackageFile
			err := pf.AddGPGSignature(tt.path(t), "foo.whl.asc")
			require.Error(t, err)
			assert.Nil(t, pf.GPGSignature)
		})
	}
}

// A signature can be added only once.
func TestAddGPGSignature_OnlyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foo.whl.asc")
	require.NoError(t, os.WriteFile(path, []byte("sig"), 0o600))

	var pf PackageFile
	require.NoError(t, pf.AddGPGSignature(path, "foo.whl.asc"))
	err := pf.AddGPGSignature(path, "foo.whl.asc")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can only be added once")
}
