// SPDX-License-Identifier: Apache-2.0 OR MIT

// Package extras normalizes Python extra names per PEP 685.
//
// Normalize lowercases an extra name as Python's str.lower() does and
// collapses any run of "-", "_", or "." into a single "-", matching the PEP 503 name-canonicalization rule
// that PEP 685 mandates for extras. The result is deterministic and
// idempotent: normalizing an already-normalized name is a no-op.
//
// Normalize does not validate. Validate checks that a name is a valid extra
// name, as pypa/packaging's canonicalize_name(name, validate=True) does.
package extras
