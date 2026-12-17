// SPDX-License-Identifier: Apache-2.0 OR MIT

package packagename

import (
	"errors"
	"fmt"

	"github.com/posit-dev/go-python-packaging/internal/errtext"
)

// ErrInvalidName is wrapped by the error that Validate returns.
var ErrInvalidName = errors.New("invalid project name")

// Validate returns an error that wraps ErrInvalidName when name is not a
// valid project name. It is the check that pypa/packaging's
// canonicalize_name(name, validate=True) does, and Normalize does not do.
//
// A valid name matches the PEP 508 rule, without regard to letter case:
//
//	^([A-Z0-9]|[A-Z0-9][A-Z0-9._-]*[A-Z0-9])$
//
// So a name has only ASCII letters, digits, ".", "_", and "-", and starts and
// ends with a letter or a digit. Python's re.IGNORECASE also lets [A-Z] match
// four non-ASCII letters (U+0130, U+0131, U+017F, and U+212A), so pypa accepts
// names with them. Python's "$" also matches before a final "\n", so pypa
// accepts "foo\n". Validate rejects both, as the PEP 508 grammar does.
//
// Validate does not normalize: "Foo_Bar" is valid.
func Validate(name string) error {
	if valid(name) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidName, errtext.Quote(name))
}

// valid reports whether name matches the PEP 508 name rule. extras has the
// same function; TestValidateMatchesExtras checks that they agree.
func valid(name string) bool {
	if name == "" || !alnum(name[0]) || !alnum(name[len(name)-1]) {
		return false
	}
	for i := 1; i < len(name)-1; i++ {
		if c := name[i]; !alnum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func alnum(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
