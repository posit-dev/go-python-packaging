// SPDX-License-Identifier: Apache-2.0 OR MIT

// Package race reports whether the race detector is on. Tests use it to skip
// wall-clock limits: the race detector makes some code, such as package
// regexp, 10 to 30 times slower. CI also runs the same tests without the race
// detector, so the limits are still checked.
package race
