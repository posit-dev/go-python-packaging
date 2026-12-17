// SPDX-License-Identifier: Apache-2.0 OR MIT
package tags

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ParseTag returns the fields in lower case, as packaging's Tag does. Before,
// "PY3-NONE-ANY" kept its case and matched no generated tag.
func TestParseTag_LowerCase(t *testing.T) {
	got, err := ParseTag("PY3-NONE-ANY")
	require.NoError(t, err)
	assert.Equal(t, []Tag{{"py3", "none", "any"}}, got)

	got, err = ParseTag("CP313.Py3-Abi3.none-ManyLinux_2_17_X86_64")
	require.NoError(t, err)
	assert.Equal(t, []Tag{
		{"cp313", "abi3", "manylinux_2_17_x86_64"},
		{"cp313", "none", "manylinux_2_17_x86_64"},
		{"py3", "abi3", "manylinux_2_17_x86_64"},
		{"py3", "none", "manylinux_2_17_x86_64"},
	}, got)

	// Only ASCII letters fold: the Kelvin sign is not read as "k".
	got, err = ParseTag("py3-none-\u212a")
	require.NoError(t, err)
	assert.Equal(t, []Tag{{"py3", "none", "\u212a"}}, got)

	m := mustCompile(t, linuxTarget(2, 28))
	assert.True(t, m.IsCompatible(mustTags(t, "PY3-NONE-ANY")))
	assert.True(t, m.IsCompatible(mustTags(t, "CP313-CP313-MANYLINUX_2_17_X86_64")))
}

// A version number in a platform tag must be ASCII digits with no sign and no
// leading zero. Before, strconv.Atoi read "+2" and "02" as 2, so these tags
// counted as compatible or newer.
func TestPlatformVersion_Strict(t *testing.T) {
	linux := mustCompile(t, linuxTarget(2, 28))
	mac := mustCompile(t, Target{
		Implementation: "cp", PyMajor: 3, PyMinor: 13,
		OS: "macos", Arch: "arm64", MacMajor: 14,
	})

	for _, tc := range []struct {
		m        *Matcher
		platform string
	}{
		{linux, "manylinux_+2_99_x86_64"},
		{linux, "manylinux_2_+99_x86_64"},
		{linux, "manylinux_02_099_x86_64"},
		{linux, "manylinux_2_099_x86_64"},
		{linux, "manylinux__99_x86_64"},
		{linux, "manylinux_2_99999999999999999999_x86_64"},
		{mac, "macosx_+99_0_arm64"},
		{mac, "macosx_015_0_arm64"},
		{mac, "macosx_15_00_arm64"},
		{mac, "macosx_15_+1_arm64"},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			w := mustTags(t, "cp313-cp313-"+tc.platform)
			assert.False(t, tc.m.IsCompatible(w))
			assert.False(t, tc.m.IsCompatibleOrNewer(w))
		})
	}

	// The same spellings without the sign or leading zero are newer.
	assert.True(t, linux.IsCompatibleOrNewer(mustTags(t, "cp313-cp313-manylinux_2_99_x86_64")))
	assert.True(t, mac.IsCompatibleOrNewer(mustTags(t, "cp313-cp313-macosx_15_0_arm64")))
	assert.True(t, mac.IsCompatibleOrNewer(mustTags(t, "cp313-cp313-macosx_99_10_arm64")))

	for _, platform := range []string{"manylinux_+2_17_x86_64", "manylinux_02_17_x86_64", "musllinux_1_02_x86_64", "manylinux_-2_17_x86_64"} {
		_, err := BaselinesFor(platform)
		assert.ErrorIs(t, err, ErrInvalidTag, platform)
	}
	_, err := BaselinesFor("manylinux_2_0_x86_64")
	assert.NoError(t, err, "a 0 with no leading zero is valid")
}

// Target errors quote their fields with errtext.Quote, which escapes control
// characters and cuts a long value.
func TestTarget_ErrorTextIsQuotedAndCut(t *testing.T) {
	long := strings.Repeat("x", 10_000)
	for _, tg := range []Target{
		{Implementation: long, PyMajor: 3, PyMinor: 13, OS: "linux"},
		{Implementation: "cp", PyMajor: 3, PyMinor: 13, OS: long},
		{Implementation: "cp", PyMajor: 3, PyMinor: 13, OS: "linux", Arch: long},
		{Implementation: "cp", PyMajor: 3, PyMinor: 13, OS: "linux", Arch: "x86_64", Libc: long},
		{Implementation: "cp", PyMajor: 3, PyMinor: 13, OS: "macos", Arch: long, MacMajor: 14},
		{Implementation: "cp", PyMajor: 3, PyMinor: 13, OS: "windows", Arch: long},
		{Implementation: "py", PyMajor: 3, PyMinor: 13, FreeThreaded: true, OS: "linux"},
	} {
		_, err := tg.Compile()
		require.ErrorIs(t, err, ErrUnsupportedTarget)
		assert.Less(t, len(err.Error()), 500)
	}

	_, err := Target{Implementation: "cp\x1b[31m", PyMajor: 3, PyMinor: 13}.Compile()
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "\x1b")

	_, err = Target{OS: strings.Repeat("y", 10_000)}.CompileAnyLibc()
	require.ErrorIs(t, err, ErrUnsupportedTarget)
	assert.Less(t, len(err.Error()), 500)
}
