// SPDX-License-Identifier: Apache-2.0 OR MIT

//go:build !race

package race

// Enabled is true when the binary was built with -race.
const Enabled = false
