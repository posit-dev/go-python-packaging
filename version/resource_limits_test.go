// SPDX-License-Identifier: Apache-2.0 OR MIT

package version

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/posit-dev/go-python-packaging/internal/pyspace"
	"github.com/posit-dev/go-python-packaging/internal/race"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// notEqualSet returns a set of n "!=k" specifiers, split into groups OR
// groups.
func notEqualSet(n, groups int) string {
	parts := make([]string, groups)
	k := 0
	for g := range parts {
		var members []string
		for i := 0; i < n/groups; i++ {
			members = append(members, "!="+strconv.Itoa(k))
			k++
		}
		parts[g] = strings.Join(members, ",")
	}
	return strings.Join(parts, "||")
}

// A parsed set may have at most MaxSpecifiers specifiers, in all its OR
// groups. Before, the memory of a set grew with its input.
func TestNewSpecifiers_SpecifierLimit(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{name: "at the limit", in: notEqualSet(MaxSpecifiers, 1)},
		{name: "one over the limit", in: notEqualSet(MaxSpecifiers, 1) + ",!=x1", wantErr: true},
		{name: "at the limit in two groups", in: notEqualSet(MaxSpecifiers, 2)},
		{name: "over the limit in two groups", in: notEqualSet(MaxSpecifiers, 2) + ",<1", wantErr: true},
		// Blank items are not specifiers, so they do not count.
		{name: "blank items do not count", in: notEqualSet(MaxSpecifiers, 1) + strings.Repeat(",", 5000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for name, parse := range map[string]func(string) (Specifiers, error){
				"NewSpecifiers":  func(s string) (Specifiers, error) { return NewSpecifiers(s) },
				"NewRSpecifiers": func(s string) (Specifiers, error) { return NewRSpecifiers(s, func(s string) string { return s }) },
			} {
				ss, err := parse(tt.in)
				if tt.wantErr {
					require.Error(t, err, name)
					assert.True(t, errors.Is(err, ErrTooManySpecifiers), "%s: want ErrTooManySpecifiers, got %v", name, err)
					continue
				}
				require.NoError(t, err, name)
				assert.Equal(t, MaxSpecifiers, ss.Len(), name)
			}
		})
	}
}

// NewSpecifiers counts the specifiers before it parses them, so a very long
// input stops at the limit. 3.3 million specifiers in 10 MB allocated 9.9 GB
// at v0.14.0. The input is less than MaxSpecifiersLen, so that the count
// stops it, not the length. It allocates about 19 KB.
func TestNewSpecifiers_LongInputStopsAtLimit(t *testing.T) {
	in := strings.Repeat("<1,", (MaxSpecifiersLen-2)/3) + "<1"
	require.LessOrEqual(t, len(in), MaxSpecifiersLen)
	var err error
	allocbudget.CheckMaxBytes(t, 1<<20, func() { _, err = NewSpecifiers(in) })
	require.ErrorIs(t, err, ErrTooManySpecifiers)
	assert.Equal(t, errTooManySpecifiers().Error(), err.Error())
}

// longSet returns a set of exactly n bytes, n >= 5: specifiers "==1+aaa..." of
// 65,000 bytes, joined with ",", and a shorter specifier at the end.
func longSet(n int) string {
	const clauseLen = 65_000
	full := n / (clauseLen + 1)
	last := n - full*(clauseLen+1)
	if last < 5 {
		full--
		last += clauseLen + 1
	}
	clause := func(size int) string { return "==1+" + strings.Repeat("a", size-len("==1+")) }
	return strings.Repeat(clause(clauseLen)+",", full) + clause(last)
}

// A parsed set may be at most MaxSpecifiersLen bytes. MaxSpecifiers does not
// limit the length: before, 1,000 specifiers of 65 KB (61 MiB) parsed with no
// error, took 15 s and allocated 315 MiB. The parsed set kept all 61 MiB.
func TestNewSpecifiers_LengthLimit(t *testing.T) {
	atLimit := longSet(MaxSpecifiersLen)
	require.Len(t, atLimit, MaxSpecifiersLen)
	overLimit := longSet(MaxSpecifiersLen + 1)
	huge := longSet(1000 * 65_001)

	parsers := map[string]func(string) (Specifiers, error){
		"NewSpecifiers":  func(s string) (Specifiers, error) { return NewSpecifiers(s) },
		"NewRSpecifiers": func(s string) (Specifiers, error) { return NewRSpecifiers(s, nil) },
		"NewSpecifiersWithSanitizer": func(s string) (Specifiers, error) {
			return NewSpecifiersWithSanitizer(s, func(s string) string { return s })
		},
	}
	for name, parse := range parsers {
		t.Run(name, func(t *testing.T) {
			// The whitespace around the set does not count.
			ss, err := parse(" \t" + atLimit + "\n ")
			require.NoError(t, err)
			assert.Equal(t, 17, ss.Len())

			// The limit is the same in "||" groups.
			_, err = parse(atLimit[:MaxSpecifiersLen-len("||==1")] + "||==1")
			require.NoError(t, err)

			_, err = parse(overLimit)
			require.ErrorIs(t, err, ErrTooManySpecifiers)
			assert.Contains(t, err.Error(), "longer than 1048576 bytes")

			// The parsers check the length before they read the set.
			allocbudget.CheckMaxBytes(t, 64<<10, func() { _, err = parse(huge) })
			require.ErrorIs(t, err, ErrTooManySpecifiers)
			assert.Less(t, len(err.Error()), 1000, "error text is short")
		})
	}
}

// checkSpecifiersLen limits the length of a set without the whitespace around
// it. It checks only the length, so the inputs do not have to parse.
func TestCheckSpecifiersLen(t *testing.T) {
	text := func(n int) string { return strings.Repeat("a", n) }
	// Python whitespace that Go's strings.TrimSpace also removes, and two
	// characters that only Python removes.
	const ws = " \t\n\r\v\f"
	const pyWS = "\x1c　"

	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{
			name: "empty",
			in:   "",
		},
		{
			name: "short set",
			in:   ">=1.0,<2.0",
		},
		{
			name: "at the limit",
			in:   text(MaxSpecifiersLen),
		},
		{
			name:    "one over the limit",
			in:      text(MaxSpecifiersLen + 1),
			wantErr: true,
		},
		{
			name:    "far over the limit",
			in:      text(10 * MaxSpecifiersLen),
			wantErr: true,
		},
		{
			name: "at the limit with whitespace around it",
			in:   ws + text(MaxSpecifiersLen) + ws,
		},
		{
			name: "at the limit with Python whitespace around it",
			in:   pyWS + text(MaxSpecifiersLen) + pyWS,
		},
		{
			name:    "over the limit with whitespace around it",
			in:      ws + text(MaxSpecifiersLen+1) + ws,
			wantErr: true,
		},
		// Only the whitespace around the set is removed.
		{
			name:    "whitespace inside counts",
			in:      text(MaxSpecifiersLen/2) + " " + text(MaxSpecifiersLen/2),
			wantErr: true,
		},
		// Only whitespace is the universal set, so it is not too long.
		{
			name: "only whitespace over the limit",
			in:   strings.Repeat(" ", MaxSpecifiersLen+1),
		},
		// The limit is on bytes, not characters: "€" is 3 bytes.
		{
			name:    "multi-byte characters over the limit",
			in:      strings.Repeat("€", MaxSpecifiersLen/3+1),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			if !tt.wantErr {
				// An input in the limit costs nothing.
				allocbudget.Check(t, 0, func() { err = checkSpecifiersLen(tt.in) })
				require.NoError(t, err)
				return
			}
			err = checkSpecifiersLen(tt.in)
			require.ErrorIs(t, err, ErrTooManySpecifiers)
			errText := err.Error()
			assert.True(t, strings.HasPrefix(errText, "improper constraint: "), "error text: %s", errText)
			assert.Contains(t, errText, "("+strconv.Itoa(len(tt.in))+" bytes)", "the error gives the input length")
			assert.True(t, strings.HasSuffix(errText, ": longer than 1048576 bytes"), "error text: %s", errText)
			assert.Less(t, len(errText), 1000, "error text is short")
		})
	}
}

// The parsers read the "||" groups one at a time, so a long input of many
// groups stops at the limit. Before, they split the whole input first, and
// 57 MB allocated 307 MB. The input is less than MaxSpecifiersLen, so that
// the count stops it, not the length. It allocates about 2.6 MB. A split of
// the whole input adds about 5.6 MB.
func TestNewSpecifiers_ManyOrGroupsStopsAtLimit(t *testing.T) {
	in := strings.Repeat("1||", (MaxSpecifiersLen-1)/3) + "1"
	require.LessOrEqual(t, len(in), MaxSpecifiersLen)
	for name, parse := range map[string]func(string) (Specifiers, error){
		"NewSpecifiers":  func(s string) (Specifiers, error) { return NewSpecifiers(s) },
		"NewRSpecifiers": func(s string) (Specifiers, error) { return NewRSpecifiers(s, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			allocbudget.CheckMaxBytes(t, 4<<20, func() { _, err = parse(in) })
			require.ErrorIs(t, err, ErrTooManySpecifiers)
			assert.Equal(t, errTooManySpecifiers().Error(), err.Error())
		})
	}
}

// With many "||" groups, the error is the same as before the parsers read
// the groups one at a time: an empty group anywhere is reported first, and a
// group that is not valid is reported when it comes before the limit.
func TestNewSpecifiers_ManyOrGroupsErrorOrder(t *testing.T) {
	many := strings.Repeat("1||", MaxSpecifiers+10)

	_, err := NewSpecifiers(many)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrTooManySpecifiers), "%v", err)
	assert.Contains(t, err.Error(), "empty || segment")

	_, err = NewSpecifiers(">=bad||" + many + "1")
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrTooManySpecifiers), "%v", err)

	_, err = NewSpecifiers(many + "1")
	require.ErrorIs(t, err, ErrTooManySpecifiers)

	ss, err := NewSpecifiers(strings.Repeat("1||", MaxSpecifiers-1) + "1")
	require.NoError(t, err)
	assert.Equal(t, MaxSpecifiers, ss.NumGroups())
}

// A Specifier keeps a packed key and a canonical string, not a whole
// Version. A Version holds the release twice and the comparison key, so with
// it, each Specifier used 7 to 9 times more memory than at cefb20f.
func TestSpecifier_Size(t *testing.T) {
	assert.LessOrEqual(t, unsafe.Sizeof(Specifier{}), uintptr(128), "the Specifier struct grew")

	// The canonical operand of "!=k" is the operand text itself, so it shares
	// the memory of the input. So a set keeps only its slices.
	in := notEqualSet(MaxSpecifiers, 1)
	ss, err := NewSpecifiers(in)
	require.NoError(t, err)
	for _, s := range ss.List() {
		require.Equal(t, unsafe.StringData(s.operand), unsafe.StringData(s.norm), "%s: norm must share the operand", s)
	}
	retained := liveHeapOf(t, func() any { ss, _ := NewSpecifiers(in); return ss })
	t.Logf("a set of %d specifiers keeps %d bytes", MaxSpecifiers, retained)
	// At v0.14.0 each specifier kept about 600 bytes.
	assert.Less(t, retained, int64(MaxSpecifiers*200))
}

// liveHeapOf returns the bytes of heap that the result of f keeps alive.
//
// It runs two GCs before each measure, not one. A sync.Pool keeps its
// objects through one GC, in its victim cache, and the second GC frees them.
// The regexp package keeps its machines in pools. With one GC, the pools of
// earlier tests and of f were in the measures, and a run of all the tests in
// the package measured from -146,920 to 231,800 bytes for the 139,320 bytes
// that TestSpecifier_Size keeps.
func liveHeapOf(t *testing.T, f func() any) int64 {
	t.Helper()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&before)
	v := f()
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(v)
	return int64(after.HeapAlloc) - int64(before.HeapAlloc)
}

// Version.String writes with strconv into a buffer. It must give the same
// text as before for numbers of every size.
func TestVersionString_LargeNumbers(t *testing.T) {
	big := strings.Repeat("9", 40) // more than a uint64
	for _, in := range []string{
		"1", "1.0", "1!2.3a4.post5.dev6+abc.7", big + "!" + big + "." + big + "rc" + big,
		"1.0" + strings.Repeat(".0", 30) + "+local", "0.0.0", "18446744073709551615.18446744073709551616",
	} {
		v := MustParse(in)
		want := normalizedString(v)
		assert.Equal(t, want, v.String(), in)
	}
}

// normalizedString is Version.String as it was written before appendString:
// with each number's String method.
func normalizedString(v Version) string {
	var b strings.Builder
	if v.epoch.String() != "0" {
		b.WriteString(v.epoch.String() + "!")
	}
	for i, r := range v.release {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(r.String())
	}
	if !v.pre.isNull() {
		b.WriteString(string(v.pre.letter) + v.pre.number.String())
	}
	if !v.post.isNull() {
		b.WriteString(".post" + v.post.number.String())
	}
	if !v.dev.isNull() {
		b.WriteString(".dev" + v.dev.number.String())
	}
	if v.local != "" {
		b.WriteString("+" + v.local)
	}
	return b.String()
}

// A version may have at most maxSegments release segments and maxSegments
// local segments. Before, a 1 MB version of "1.1.1..." used 231 MB.
func TestParse_SegmentLimit(t *testing.T) {
	release := func(n int) string { return strings.TrimSuffix(strings.Repeat("1.", n), ".") }
	local := func(n int) string { return "1.0+" + strings.TrimSuffix(strings.Repeat("a.", n), ".") }
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{name: "release at the limit", in: release(maxSegments)},
		{name: "release over the limit", in: release(maxSegments + 1), wantErr: true},
		{name: "release at the limit with every suffix", in: release(maxSegments) + ".a.1.post.1.dev.1"},
		{name: "local at the limit", in: local(maxSegments)},
		{name: "local over the limit", in: local(maxSegments + 1), wantErr: true},
		{name: "local over the limit with dashes", in: "1.0+" + strings.TrimSuffix(strings.Repeat("a-", maxSegments+1), "-"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.in)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "more than 1024 segments")
				return
			}
			require.NoError(t, err)
		})
	}
}

// A version may have at most MaxVersionLen bytes. The digit and segment
// limits do not limit the length: the text of a local segment that has
// letters has no limit of its own, and 1,024 segments of 4,300 digits are
// 4.4 MB.
func TestParse_LengthLimit(t *testing.T) {
	local := func(n int) string { return "1.0+" + strings.Repeat("a", n-len("1.0+")) }
	_, err := Parse(local(MaxVersionLen))
	require.NoError(t, err, "a version of MaxVersionLen bytes")

	for _, in := range []string{
		local(MaxVersionLen + 1),
		strings.TrimSuffix(strings.Repeat(strings.Repeat("9", maxNumberDigits)+".", 16), "."),
	} {
		_, err = Parse(in)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "longer than 65536 bytes")
		assert.Less(t, len(err.Error()), 1000, "error text is short")
	}

	// A version with a more specific problem gets the error that names it.
	_, err = Parse(strings.Repeat("1", MaxVersionLen+1))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a number has more than 4300 digits")
	_, err = Parse(strings.TrimSuffix(strings.Repeat("1.", MaxVersionLen), "."))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "more than 1024 segments")
}

// A specifier longer than maxSpecifierLen is an error before the specifier
// regexps read it. They take about 0.2 s for each MB, so a long operand cost
// that time before Parse checked its length.
func TestSpecifier_LengthLimit(t *testing.T) {
	operand := func(n int) string { return "1.0+" + strings.Repeat("a", n-len("1.0+")) }

	// An operand of MaxVersionLen bytes, with whitespace, parses. Only "=="
	// and "!=" accept a local label.
	atLimit := "  ==  " + operand(MaxVersionLen) + "  "
	_, err := NewSpecifier(atLimit)
	require.NoError(t, err)
	_, err = NewSpecifiers(atLimit + ", <2")
	require.NoError(t, err)

	// Less than MaxSpecifiersLen, so that the set parsers get to the length
	// check of the specifier.
	long := "==" + operand(MaxSpecifiersLen/2)
	parsers := map[string]func(string) error{
		"NewSpecifier":   func(s string) error { _, err := NewSpecifier(s); return err },
		"NewSpecifiers":  func(s string) error { _, err := NewSpecifiers(s); return err },
		"NewRSpecifiers": func(s string) error { _, err := NewRSpecifiers(s, nil); return err },
	}
	for name, parse := range parsers {
		// The limit of the specifier (66,560 bytes), not the limit of Parse
		// (65,536 bytes), shows that the check came before the regexps: the
		// text matches them, so Parse would see it next.
		err := parse(long)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "longer than 66560 bytes", name)
		assert.NotContains(t, err.Error(), "65536", name)
		assert.Less(t, len(err.Error()), 1000, "%s: error text is short", name)
	}
}

// The whitespace around a specifier does not count for maxSpecifierLen, so
// the regexps must not read it. Before, the parsers checked the length
// without the whitespace, then gave the regexps the text with it: "<1" with
// 50 MB of spaces parsed with no error in 9 s to 17 s.
//
// A set is limited to MaxSpecifiersLen without the whitespace around it. So
// for a set, the whitespace can only be at the start or the end.
func TestSpecifier_WhitespaceAroundIsNotRead(t *testing.T) {
	if race.Enabled {
		t.Skip("the race detector makes the scans too slow to compare times")
	}

	pad := strings.Repeat(" ", 10<<20)
	parsers := map[string]func(string) (string, error){
		"NewSpecifier": func(s string) (string, error) {
			spec, err := NewSpecifier(s)
			return spec.Original(), err
		},
		"NewSpecifiers": func(s string) (string, error) {
			set, err := NewSpecifiers(s)
			return set.String(), err
		},
		"NewRSpecifiers": func(s string) (string, error) {
			set, err := NewRSpecifiers(s, nil)
			return set.String(), err
		},
	}
	for name, parse := range parsers {
		for _, in := range []string{"<1" + pad, pad + "<1", pad + "<1" + pad} {
			start := time.Now()
			_ = pyspace.Trim(in)
			trim := time.Since(start)

			start = time.Now()
			got, err := parse(in)
			elapsed := time.Since(start)
			require.NoError(t, err, name)
			assert.Equal(t, "<1", got, name)

			// The time is compared with one Trim of the same text, so
			// that it does not depend on the machine. The parsers trim
			// the text about four times. The regexps read it about 40
			// times slower than Trim, so one regexp pass is over the
			// limit.
			assert.Less(t, elapsed, 20*trim, "%s: the regexps read the whitespace", name)
		}
	}
}

// Original does not have the whitespace around the specifier. Before, a bare
// version kept the whitespace before it, because the regexps read it as the
// whitespace after an empty operator: NewSpecifier(" 2.0").Original() was
// " 2.0", but NewSpecifier(" >=2.0").Original() was ">=2.0".
func TestSpecifier_OriginalWithoutWhitespaceAround(t *testing.T) {
	for _, in := range []string{" 2.0", "2.0 ", "\u00a02.0\t", " >= 2.0 "} {
		spec, err := NewSpecifier(in)
		require.NoError(t, err, in)
		assert.Equal(t, pyspace.Trim(in), spec.Original(), in)
	}

	set, err := NewSpecifiers(">=1, 2.0 ||  3.0")
	require.NoError(t, err)
	var originals []string
	for _, group := range set.specifiers {
		for _, spec := range group {
			originals = append(originals, spec.Original())
		}
	}
	assert.Equal(t, []string{">=1", "2.0", "3.0"}, originals)
}

// tooLong rejects only versions that Parse rejects anyway, before the regexp
// reads them. A digit run in a local segment with letters is text, so it has
// no limit.
func TestParse_DigitRunBeforeRegexp(t *testing.T) {
	long := strings.Repeat("1", maxNumberDigits+1)

	for _, in := range []string{"1.0+abc" + long, "1.0+" + long + "abc", "1.0+a." + long + "x"} {
		_, err := Parse(in)
		assert.NoError(t, err, "a digit run in an alphanumeric local segment is text")
	}
	for _, in := range []string{long, "1." + long, "1.0a" + long, "1.0+" + long, "1.0+a." + long, "1.0+a." + long + ".b", long + "!1"} {
		_, err := Parse(in)
		require.Error(t, err, in[:min(len(in), 20)])
		assert.Contains(t, err.Error(), "a number has more than 4300 digits")
	}

	// A 1 MB number stops in the scan, before the regexp reads it. The
	// regexp allocates little on such input but took about 1 s, so this
	// checks that the scan rejects it, not the bytes.
	huge := "1" + strings.Repeat("0", 1_000_000)
	require.Error(t, tooLong(huge))
}

// And counts the operand bytes of its result, as well as the specifiers. A
// set with a few long operands stays under the specifier limits, but each
// copy of a long operand is read again to remove duplicates.
func TestSpecifiersAnd_OperandByteLimit(t *testing.T) {
	// 4 KB, and 401 release segments.
	long, err := NewSpecifier("==1." + strings.TrimSuffix(strings.Repeat("123456789.", 400), "."))
	require.NoError(t, err)
	short, err := NewSpecifier("==1.0")
	require.NoError(t, err)

	groups := make([][]Specifier, 0, 9_000)
	for i := range 9_000 {
		s, err := NewSpecifier("!=" + strconv.Itoa(i))
		require.NoError(t, err)
		groups = append(groups, []Specifier{s})
	}
	right := setFromGroups(groups)

	// A side with one group has no OR group limit, and 27,000 specifiers is
	// under the specifier limit, but 18,000 copies of a 4 KB operand is over
	// maxAndOperandBytes.
	_, err = setFromGroups([][]Specifier{{long, long}}).And(right)
	require.ErrorIs(t, err, ErrTooManySpecifiers)
	assert.Contains(t, err.Error(), "bytes of operands")

	// Short operands pass.
	got, err := setFromGroups([][]Specifier{{short, short}}).And(right)
	require.NoError(t, err)
	assert.Len(t, got.orGroups(), 9_000)
}

// Contains and Filter read the pre-release policy of each member from the
// key that newSpecifier computed. Before, they parsed each operand on each
// call: a 20 KB Requires-Dist checked against 1,000 versions took 5.7 s and
// 4.3 GB.
func TestSpecifiersContains_DoesNotParseOperands(t *testing.T) {
	ss, err := NewSpecifiers(notEqualSet(MaxSpecifiers, 1))
	require.NoError(t, err)
	v := MustParse("100000.0")
	// Each call allocates about 2 KB for the filter itself, whatever the
	// size of the set. A parse of each member is more than 1 KB each, so
	// more than 100 MB for 100 calls.
	allocbudget.CheckMaxBytes(t, 1<<20, func() {
		for range 100 {
			assert.True(t, ss.ContainsVersion(v))
		}
	})
}

// Folding constraints one And at a time reads the canonical key that
// newSpecifier computed, and does not parse each member again.
func TestSpecifiersAnd_FoldDoesNotParse(t *testing.T) {
	acc, err := NewSpecifiers(">=0")
	require.NoError(t, err)
	next := make([]Specifiers, 500)
	for i := range next {
		next[i], err = NewSpecifiers("!=" + strconv.Itoa(i) + ".0.0")
		require.NoError(t, err)
	}
	// Each And copies the group and builds a map of its keys. 500 folds is
	// 125,000 members in all: about 30 MB with no parse. Each parse
	// allocates more than 1 KB, so a parse of each member is 150 MB more.
	allocbudget.CheckMaxBytes(t, 80<<20, func() {
		for _, s := range next {
			acc, err = acc.And(s)
			require.NoError(t, err)
		}
	})
	assert.Equal(t, 501, acc.Len())
}

// A set that And made has no duplicates, so the next And compares only the
// new members. The result is the same as with the map: the same members, in
// the same order.
//
// The test uses only the exported API. A parsed set can hold duplicates, so
// And with a parsed set on the left uses the map. That And, over all the
// members so far, gives the reference. TestSpecifiersAnd_LongFold fails if
// a fold stops comparing only the new members.
func TestSpecifiersAnd_LinearDedupeMatchesMap(t *testing.T) {
	parse := func(s string) Specifiers {
		ss, err := NewSpecifiers(s)
		require.NoError(t, err)
		return ss
	}
	steps := []string{">=1.0", ">=1.0.0", "!=1.5,>=1", "<2", "<2.0,<2.0", "==1.*", "~=1.4", "~=1.4.0", "===x", "!=1.5.0"}

	const first = ">=0, >=0"
	acc := parse(first)
	var added []Specifier
	for _, step := range steps {
		next := parse(step)
		var err error
		acc, err = acc.And(next)
		require.NoError(t, err)
		added = append(added, next.List()...)

		want, err := parse(first).And(NewSpecifiersFrom(added))
		require.NoError(t, err)
		assert.Equal(t, want.String(), acc.String(), "after %s", step)
	}
	assert.Equal(t, ">=0,>=1.0,!=1.5,<2,==1.*,~=1.4,~=1.4.0,===x", acc.String())
}

// Folding many constraints one And at a time builds no map for each And.
// Each And still copies the set.
func TestSpecifiersAnd_LongFold(t *testing.T) {
	acc, err := NewSpecifiers(">=0")
	require.NoError(t, err)
	next := make([]Specifiers, 3_000)
	for i := range next {
		next[i], err = NewSpecifiers("!=" + strconv.Itoa(i) + ".0.0")
		require.NoError(t, err)
	}
	// The copies are 3,000 * 3,000 / 2 * 128 bytes: about 550 MB. With a map
	// of the set for each And, it was about 910 MB, and the time was twice as
	// long.
	allocbudget.CheckMaxBytes(t, 800<<20, func() {
		for _, s := range next {
			acc, err = acc.And(s)
			require.NoError(t, err)
		}
	})
	assert.Equal(t, 3_001, acc.Len())
}

// A comparison that cannot use the packed key parses the operand once, on
// first use, and keeps it. Before, Check parsed it on each call.
//
// The test uses only the exported API. The allocations of the first Check of
// a new Specifier are those of NewSpecifier and one Check, less those of
// NewSpecifier alone. The comparison itself still allocates on this path, but
// the parse that the first Check does is more than 5 allocations. So a later
// Check must allocate at least 5 times less than the first.
func TestSpecifierCheck_UnpackableParsesOnce(t *testing.T) {
	for _, tt := range []struct{ spec, version string }{
		{spec: ">=1!1.0", version: "1!2.0"},          // the operand has an epoch
		{spec: "<1.0", version: "0.1.2.3.4.5.6.7"},   // the version has 8 segments
		{spec: "==1.0+abc", version: "1.0+abc"},      // the operand has a local label
		{spec: ">4294967296", version: "4294967297"}, // the numbers are too large to pack
	} {
		s, err := NewSpecifier(tt.spec)
		require.NoError(t, err)
		v := MustParse(tt.version)
		require.True(t, s.Check(v), tt.spec)

		build := testing.AllocsPerRun(100, func() { _, _ = NewSpecifier(tt.spec) })
		buildAndCheck := testing.AllocsPerRun(100, func() {
			fresh, _ := NewSpecifier(tt.spec)
			fresh.Check(v)
		})
		later := testing.AllocsPerRun(100, func() { s.Check(v) })
		assert.Less(t, later+5, buildAndCheck-build, "%s: allocations of a later Check and of the first", tt.spec)
	}
}

// Text that is not a version gets the error for a malformed version, not the
// error for too many segments.
func TestParse_ManyDotsIsMalformed(t *testing.T) {
	for _, in := range []string{
		strings.Repeat(".", 2000),
		"1" + strings.Repeat(".", 2000),
		"1.0+" + strings.Repeat(".", 2000),
		"1.0+a" + strings.Repeat("-", 2000) + "b",
	} {
		_, err := Parse(in)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "segments", in[:10])
		assert.Contains(t, err.Error(), "malformed version")
	}
}
