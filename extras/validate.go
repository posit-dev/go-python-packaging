// SPDX-License-Identifier: Apache-2.0 OR MIT

package extras

import (
	"errors"
	"fmt"

	"github.com/posit-dev/go-python-packaging/internal/canonname"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// ErrInvalidName is wrapped by the error that Validate returns.
var ErrInvalidName = errors.New("invalid extra name")

// Validate returns an error that wraps ErrInvalidName when name is not a
// valid extra name. It is the check that pypa/packaging's
// canonicalize_name(name, validate=True) does, and Normalize does not do.
//
// PEP 685 uses the PEP 508 name rule for extras, so Validate gives the same
// result as packagename.Validate; see its doc for the rule. Validate does not
// normalize: "Foo_Bar" is valid.
func Validate(name string) error {
	if canonname.Valid(name) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidName, errtext.Quote(name))
}
