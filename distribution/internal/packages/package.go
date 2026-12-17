// SPDX-License-Identifier: Apache-2.0 OR MIT

package packages

import (
	"path/filepath"

	"github.com/posit-dev/go-python-packaging/distribution/internal/distributions"
	"github.com/posit-dev/go-python-packaging/distribution/types"
)

// NewPackageFileWithLimits reads the metadata of the wheel or sdist at
// filename, within limits, and computes the digests of the file. It returns
// them in a PackageFile.
func NewPackageFileWithLimits(filename string, limits distributions.Limits) (*types.PackageFile, error) {
	metadata, pythonVersion, fileType, err := distributions.NewDistributionMetadataWithLimits(filename, limits)
	if err != nil {
		return nil, err
	}

	baseFilename := filepath.Base(filename)
	safeName := distributions.SafeName(metadata.GetName())

	signedFilename := filename + ".asc"
	signedBaseFilename := baseFilename + ".asc"

	hashManager, err := NewHashManager(filename)
	if err != nil {
		return nil, err
	}
	err = hashManager.Hash()
	if err != nil {
		return nil, err
	}
	hexdigest := hashManager.HexDigest()

	return &types.PackageFile{
		Filename:           filename,
		Comment:            "", // Adding a comment isn't currently possible
		BaseFilename:       baseFilename,
		Metadata:           &metadata,
		PythonVersion:      pythonVersion,
		FileType:           fileType,
		SafeName:           safeName,
		SignedFilename:     signedFilename,
		SignedBaseFilename: signedBaseFilename,
		SHA2Digest:         hexdigest.sha2,
		Blake2_256Digest:   hexdigest.blake2,
	}, nil
}
