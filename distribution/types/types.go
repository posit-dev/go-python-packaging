// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from pypa/twine
// (https://github.com/pypa/twine), Copyright (c) 2013 Donald Stufft and
// individual contributors and Copyright (c) 2015 Ian Cordasco, specifically
// the package-file metadata dictionary its upload command builds for a
// multipart request (PackageFile and MetadataMap below), used under the
// Apache License, Version 2.0. See NOTICE for full license and copyright
// detail.
// Changed: translated from Python to Go; PackageFile is a typed struct
// rather than a dict, with json tags standing in for twine's dict keys.

package types

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/distribution/internal/distributions"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/samber/lo"
)

type PackageFile struct {
	Filename           string                      `json:"file_name"`
	Comment            string                      `json:"comment"`
	BaseFilename       string                      `json:"base_filename"`
	Metadata           *distributions.Distribution `json:"metadata"`
	PythonVersion      string                      `json:"pyversion"`
	FileType           string                      `json:"filetype"`
	SafeName           string                      `json:"safe_name"`
	SignedFilename     string                      `json:"signed_filename"`
	SignedBaseFilename string                      `json:"signed_base_filename"`
	GPGSignature       *Signature                  `json:"gpg_signature"`
	SHA2Digest         string                      `json:"sha256_digest"`
	Blake2_256Digest   string                      `json:"blake2_256_digest"`
}

type Signature struct {
	Filename string `json:"signed_filename"`
	Bytes    []byte `json:"signed_bytes"`
}

func (pf *PackageFile) MetadataMap() map[string][]string {
	pkgMap := distributions.StructToMap(pf)
	metadata := *pf.Metadata
	metadataMap := metadata.MetadataMap()
	result := make(map[string][]string, len(pkgMap)+len(metadataMap))
	for pk, pv := range pkgMap {
		result[pk] = pv
	}
	for mk, mv := range metadataMap {
		result[mk] = mv
	}

	result["name"] = result["safe_name"]
	// This makes the request look more like Twine
	result["protocol_version"] = []string{"1"}
	result[":action"] = []string{"file_upload"}

	ignoredKeys := []string{
		"base_filename",
		"file_name",
		"safe_name",
		"signed_base_filename",
		"signed_filename",
		"metadata",
		"gpg_signature",
	}

	for _, key := range ignoredKeys {
		delete(result, key)
	}

	// remove any keys that are an empty value, unless twine expects them
	result = lo.OmitBy(result, func(key string, value []string) bool {
		return value == nil || len(value) == 1 && (value[0] == "" || value[0] == "<nil>")
	})

	return result
}

// maxSignatureSize is the maximum size of a GPG signature file. An
// ASCII-armored signature is about 1 KB.
const maxSignatureSize = 1 << 20

// AddGPGSignature reads the GPG signature file at signatureFilepath. It returns
// an error that wraps distribution.ErrTooLarge if the file is larger than
// 1 MiB.
func (pf *PackageFile) AddGPGSignature(signatureFilepath string, signatureFilename string) error {
	if pf.GPGSignature != nil {
		return errors.New("GPG Signature can only be added once")
	}

	gpg, err := os.Open(signatureFilepath)
	if err != nil {
		return errtext.EscapeError(err)
	}
	defer func(gpg *os.File) {
		err := gpg.Close()
		if err != nil {
			log.Printf("error closing file: %v", err)
		}
	}(gpg)

	bytes, err := io.ReadAll(io.LimitReader(gpg, maxSignatureSize+1))
	if err != nil {
		return errtext.EscapeError(err)
	}
	if len(bytes) > maxSignatureSize {
		return fmt.Errorf("%w: GPG signature %s is over %d bytes",
			archiver.ErrTooLarge, errtext.Quote(signatureFilename), maxSignatureSize)
	}

	pf.GPGSignature = &Signature{
		Filename: signatureFilename,
		Bytes:    bytes,
	}
	return nil
}
