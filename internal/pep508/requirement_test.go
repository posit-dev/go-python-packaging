// SPDX-License-Identifier: Apache-2.0 OR MIT

package pep508

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/posit-dev/go-python-packaging/internal/allocbudget"
	"github.com/posit-dev/go-python-packaging/version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parseRequirementString is a small test helper mirroring parseFullMarkerString
// in marker_test.go: parse s as a complete requirement and fail the test
// immediately on error.
func parseRequirementString(t *testing.T, s string) RawRequirement {
	t.Helper()
	tok := NewTokenizer(s)
	req, err := ParseRequirement(tok)
	require.NoError(t, err, "source %q", s)
	return req
}

// --- plain name ---

func TestParseRequirement_PlainName(t *testing.T) {
	req := parseRequirementString(t, "foo")
	assert.Equal(t, "foo", req.Name)
	assert.Empty(t, req.Extras)
	assert.Empty(t, req.Specifier)
	assert.Empty(t, req.URL)
	assert.Nil(t, req.Marker)
}

func TestParseRequirement_NameWithDigitsDotsHyphensUnderscores(t *testing.T) {
	req := parseRequirementString(t, "foo_bar-2.0")
	assert.Equal(t, "foo_bar-2.0", req.Name)
}

func TestParseRequirement_LeadingTrailingWhitespace(t *testing.T) {
	req := parseRequirementString(t, "  foo  ")
	assert.Equal(t, "foo", req.Name)
}

// --- extras ---

func TestParseRequirement_SingleExtra(t *testing.T) {
	req := parseRequirementString(t, "foo[bar]")
	assert.Equal(t, []string{"bar"}, req.Extras)
}

func TestParseRequirement_MultipleExtras(t *testing.T) {
	req := parseRequirementString(t, "foo[bar,baz]")
	assert.Equal(t, []string{"bar", "baz"}, req.Extras)
}

func TestParseRequirement_ExtrasWithWhitespace(t *testing.T) {
	req := parseRequirementString(t, "foo[ bar , baz ]")
	assert.Equal(t, []string{"bar", "baz"}, req.Extras)
}

func TestParseRequirement_EmptyExtras(t *testing.T) {
	req := parseRequirementString(t, "foo[]")
	assert.Empty(t, req.Extras)
}

func TestParseRequirement_ExtrasTrailingCommaIsSyntaxError(t *testing.T) {
	tok := NewTokenizer("foo[bar,]")
	_, err := ParseRequirement(tok)
	require.Error(t, err)
	var synErr *SyntaxError
	require.ErrorAs(t, err, &synErr)
}

func TestParseRequirement_UnclosedExtrasIsSyntaxError(t *testing.T) {
	tok := NewTokenizer("foo[bar")
	_, err := ParseRequirement(tok)
	require.Error(t, err)
	var synErr *SyntaxError
	require.ErrorAs(t, err, &synErr)
}

// --- versionspec ---

func TestParseRequirement_BareVersionSpec(t *testing.T) {
	req := parseRequirementString(t, "foo>=1.0")
	assert.Equal(t, ">=1.0", req.Specifier)
}

func TestParseRequirement_ParenthesizedVersionSpec(t *testing.T) {
	req := parseRequirementString(t, "foo(>=1.0)")
	assert.Equal(t, ">=1.0", req.Specifier)
}

func TestParseRequirement_MultipleVersionSpecClauses(t *testing.T) {
	req := parseRequirementString(t, "foo>=1.0,<2.0")
	assert.Equal(t, ">=1.0,<2.0", req.Specifier)
}

func TestParseRequirement_ParenthesizedMultipleVersionSpecClauses(t *testing.T) {
	req := parseRequirementString(t, "foo(>=1.0,<2.0)")
	assert.Equal(t, ">=1.0,<2.0", req.Specifier)
}

func TestParseRequirement_VersionSpecWithWhitespace(t *testing.T) {
	req := parseRequirementString(t, "foo >= 1.0")
	assert.Equal(t, ">=1.0", req.Specifier)
}

// --- grammar asymmetry: name form allows no wsp before ";" ---

func TestParseRequirement_NoSpaceBeforeMarker_NameForm(t *testing.T) {
	req := parseRequirementString(t, `foo>=1.0;python_version>="3.8"`)
	assert.Equal(t, ">=1.0", req.Specifier)
	require.NotNil(t, req.Marker)
	cmp, ok := req.Marker.(*CompareExpr)
	require.True(t, ok)
	assert.Equal(t, EnvVar{Name: "python_version"}, cmp.Lhs)
}

func TestParseRequirement_NoSpaceBeforeMarker_BareNameForm(t *testing.T) {
	// No extras, no versionspec at all - still legal with zero whitespace
	// before ";" per name_req's "wsp*".
	req := parseRequirementString(t, `foo;python_version>="3.8"`)
	assert.Empty(t, req.Specifier)
	require.NotNil(t, req.Marker)
}

// --- @ url form ---

func TestParseRequirement_URL(t *testing.T) {
	req := parseRequirementString(t, "foo @ https://example.com/foo-1.0.whl")
	assert.Equal(t, "https://example.com/foo-1.0.whl", req.URL)
	assert.Empty(t, req.Specifier)
	assert.Nil(t, req.Marker)
}

func TestParseRequirement_URLNoSpaceAroundAt(t *testing.T) {
	req := parseRequirementString(t, "foo@https://example.com/foo-1.0.whl")
	assert.Equal(t, "https://example.com/foo-1.0.whl", req.URL)
}

func TestParseRequirement_URLWithMarker(t *testing.T) {
	req := parseRequirementString(t, `foo @ https://example.com/foo-1.0.whl ; python_version > "3"`)
	assert.Equal(t, "https://example.com/foo-1.0.whl", req.URL)
	require.NotNil(t, req.Marker)
	cmp, ok := req.Marker.(*CompareExpr)
	require.True(t, ok)
	assert.Equal(t, EnvVar{Name: "python_version"}, cmp.Lhs)
	assert.Equal(t, Literal{Value: "3"}, cmp.Rhs)
}

// --- URL containing ";" (the key robustness case) ---

func TestParseRequirement_URLContainingSemicolon_WithMarker(t *testing.T) {
	// The URL itself contains a literal ";" (e.g. a query string). Because
	// the URL token is greedy non-whitespace, the whole "https://x/y;z.whl"
	// is consumed as ONE token - naive splitting on the first ";" in the
	// source would wrongly cut the URL in half.
	req := parseRequirementString(t, `foo @ https://x/y;z.whl ; python_version > "3"`)
	assert.Equal(t, "https://x/y;z.whl", req.URL)
	require.NotNil(t, req.Marker)
	cmp, ok := req.Marker.(*CompareExpr)
	require.True(t, ok)
	assert.Equal(t, EnvVar{Name: "python_version"}, cmp.Lhs)
	assert.Equal(t, Literal{Value: "3"}, cmp.Rhs)
}

func TestParseRequirement_URLContainingSemicolon_NoMarker(t *testing.T) {
	req := parseRequirementString(t, `foo @ https://x/y;z.whl`)
	assert.Equal(t, "https://x/y;z.whl", req.URL)
	assert.Nil(t, req.Marker)
}

// --- URL terminates at horizontal whitespace (space/tab) only, matching
// upstream's own URL rule ([^ \t]+) - NOT at a line break. This was checked
// against a real packaging 4eb0753dba8fcaaac8eb75463374e448f0931558 install:
// Requirement("name @ https://example.com\n").url == "https://example.com\n"
// (the line break is embedded in the url, not rejected). An older version of
// this test asserted the opposite (line break treated as a terminator, so
// a following "; marker" clause still parsed) - that pinned a divergence
// from upstream, introduced when WS was narrowed to horizontal-only ([ \t]+)
// without updating the URL rule to match; it is corrected below.

func TestParseRequirement_URLForm_BareLineBreak_EmbeddedInURL(t *testing.T) {
	// With nothing following the line break, the whole thing (URL bytes
	// plus break) has no space/tab in it, so it is ONE greedy URL token and
	// the requirement parses successfully - matching upstream exactly.
	for _, lb := range []string{"\n", "\r", "\r\n"} {
		t.Run(escapeForName(lb), func(t *testing.T) {
			req := parseRequirementString(t, "foo @ https://x/y"+lb)
			assert.Equal(t, "https://x/y"+lb, req.URL)
			assert.Nil(t, req.Marker)
		})
	}
}

func TestParseRequirement_URLForm_LineBreakBeforeMarker_SwallowsSemicolonIntoURL(t *testing.T) {
	// The line break is not a delimiter, so it - and the following ";" -
	// are absorbed into the URL token, right up to the next space. That
	// consumes the marker clause's required ";", leaving the marker's own
	// text (which contains spaces) as unparsable trailing garbage.
	for _, lb := range []string{"\n", "\r", "\r\n"} {
		t.Run(escapeForName(lb), func(t *testing.T) {
			tok := NewTokenizer("foo @ https://x/y" + lb + `; python_version > "3"`)
			_, err := ParseRequirement(tok)
			require.Error(t, err, "line break then marker should not parse (semicolon is swallowed into the URL)")
		})
	}
}

// --- grammar asymmetry: url form requires wsp+ before ";" marker ---

func TestParseRequirement_URLForm_NoSpaceBeforeMarker_SwallowsIntoURL(t *testing.T) {
	// Without the mandatory whitespace, url_req has no way to tell "URL
	// ends here, marker begins" - so the whole remainder, semicolon
	// included, is just part of the (greedy, non-whitespace) URL token.
	// This is not an error: it is PEP 508's documented behavior.
	req := parseRequirementString(t, `foo@https://x/y;python_version>"3"`)
	assert.Equal(t, `https://x/y;python_version>"3"`, req.URL)
	assert.Nil(t, req.Marker)
}

func TestParseRequirement_URLForm_SpaceBeforeMarker_Splits(t *testing.T) {
	req := parseRequirementString(t, `foo@https://x/y ;python_version>"3"`)
	assert.Equal(t, "https://x/y", req.URL)
	require.NotNil(t, req.Marker)
}

// A trailing horizontal space or tab after the URL (nothing else follows)
// still terminates the URL correctly and parses, mirroring upstream's
// test_trailing_horizontal_whitespace (which only covers the name form).
func TestParseRequirement_URLForm_AllowsTrailingHorizontalWhitespace(t *testing.T) {
	for _, ws := range []string{" ", "\t", " \t"} {
		t.Run(escapeForName(ws), func(t *testing.T) {
			req := parseRequirementString(t, "foo @ https://x/y"+ws)
			assert.Equal(t, "https://x/y", req.URL)
			assert.Nil(t, req.Marker)
		})
	}
}

// --- combinations ---

func TestParseRequirement_ExtrasAndVersionSpecAndMarker(t *testing.T) {
	req := parseRequirementString(t, `foo[bar,baz]>=1.0,<2.0; python_version >= "3.8"`)
	assert.Equal(t, "foo", req.Name)
	assert.Equal(t, []string{"bar", "baz"}, req.Extras)
	assert.Equal(t, ">=1.0,<2.0", req.Specifier)
	require.NotNil(t, req.Marker)
}

// --- malformed inputs are syntax errors ---

func TestParseRequirement_Empty_IsSyntaxError(t *testing.T) {
	tok := NewTokenizer("")
	_, err := ParseRequirement(tok)
	require.Error(t, err)
}

func TestParseRequirement_MissingURLAfterAt_IsSyntaxError(t *testing.T) {
	tok := NewTokenizer("foo @ ")
	_, err := ParseRequirement(tok)
	require.Error(t, err)
	var synErr *SyntaxError
	require.ErrorAs(t, err, &synErr)
}

func TestParseRequirement_TrailingGarbage_IsSyntaxError(t *testing.T) {
	tok := NewTokenizer("foo bar")
	_, err := ParseRequirement(tok)
	require.Error(t, err)
}

func TestParseRequirement_MarkerSyntaxError_Propagates(t *testing.T) {
	tok := NewTokenizer(`foo; and`)
	_, err := ParseRequirement(tok)
	require.Error(t, err)
	var synErr *SyntaxError
	require.ErrorAs(t, err, &synErr)
}

func TestParseRequirement_UnknownMarkerVariable_IsSyntaxError(t *testing.T) {
	tok := NewTokenizer(`foo; not_a_real_variable == "1"`)
	_, err := ParseRequirement(tok)
	require.Error(t, err)
}

// --- ParseRequirement does not leave a dangling token cached on success ---

func TestParseRequirement_ConsumesEnd(t *testing.T) {
	tok := NewTokenizer("foo")
	_, err := ParseRequirement(tok)
	require.NoError(t, err)
	// A subsequent check must not panic on "already have pending token" -
	// proving ParseRequirement itself consumed (not merely peeked) END.
	assert.NotPanics(t, func() { tok.check(End) })
}

// --- IDENTIFIER \b boundary caveat (tokenizer.go's tokenRules doc) ---
//
// tokenizer.go documents that a LEADING \b in a rule matched via \A against
// source[pos:] always succeeds at the slice start, regardless of the real
// character preceding pos in the unsliced source - so a rule reached right
// after a word-character token (with no true boundary) could wrongly
// report a match. Identifier has a leading \b, so this must be checked.
//
// In the requirement grammar as implemented here, every position where
// Identifier is checked is reached only after: start-of-input, "[", ",",
// whitespace, or (transitively) another delimiter - never directly after a
// word-character-ending token with nothing between. This directly exercises
// that: a name (word-char-ending) immediately followed, with zero
// separator, by a non-Identifier token (LBracket, OP-shaped Specifier,
// Semicolon, AT) - i.e. exactly "a word-char token immediately followed by
// another token with no separator" - and confirms each parses as the
// grammar intends, never as a spuriously split/merged Identifier.
func TestIdentifier_NeverCheckedAfterWordCharWithNoBoundary(t *testing.T) {
	cases := []struct {
		name   string
		source string
	}{
		{
			name:   "name immediately followed by extras",
			source: "foo[bar]",
		},
		{
			name:   "name immediately followed by versionspec",
			source: "foo>=1.0",
		},
		{
			name:   "name immediately followed by url-spec",
			source: "foo@https://x",
		},
		{
			name:   "name immediately followed by marker",
			source: "foo;python_version>=\"3.8\"",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tok := NewTokenizer(c.source)
			require.True(t, tok.check(Identifier), "source %q", c.source)
			nameTok := tok.read()
			// The Identifier match must stop exactly at "foo" - the first
			// character outside Identifier's char class - and must not
			// spuriously consume (or refuse to consume) based on what
			// immediately follows.
			assert.Equal(t, "foo", nameTok.Text, "source %q", c.source)
		})
	}
}

// A second, lower-level demonstration: Identifier's own greedy char class
// (which includes digits, ".", "_", "-") means two runs of allowed
// characters with nothing but allowed characters between them are simply
// ONE token, by construction - there is no way to "immediately follow" an
// Identifier match with another Identifier check at a false boundary, since
// the first check would have already consumed everything up to the true
// next delimiter.
func TestIdentifier_GreedyMatchConsumesWholeRunNoFalseSplit(t *testing.T) {
	tok := NewTokenizer("foo123_bar-baz.qux")
	require.True(t, tok.check(Identifier))
	got := tok.read()
	assert.Equal(t, "foo123_bar-baz.qux", got.Text)
}

// normalizeSpecifierClause removes all of Python's whitespace from a clause,
// anywhere in it. Python's whitespace (see package pyspace) has U+001C to
// U+001F, which Go's unicode.IsSpace does not have, and it does not have
// U+200B (zero width space). A clause that has no whitespace is returned as
// it is, with no copy.
func TestNormalizeSpecifierClause(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
		// noCopy says that the clause has no whitespace, so the function
		// returns it without an allocation.
		noCopy bool
	}{
		{
			name:   "empty",
			in:     "",
			want:   "",
			noCopy: true,
		},
		{
			name:   "no whitespace",
			in:     ">=1.0",
			want:   ">=1.0",
			noCopy: true,
		},
		{
			name:   "wildcard, no whitespace",
			in:     "==1.0.*",
			want:   "==1.0.*",
			noCopy: true,
		},
		{
			name:   "arbitrary equality, no whitespace",
			in:     "===lolwat",
			want:   "===lolwat",
			noCopy: true,
		},
		{
			name: "space after the operator",
			in:   ">= 1.0",
			want: ">=1.0",
		},
		{
			name: "spaces around the clause",
			in:   "  ~= 2.2  ",
			want: "~=2.2",
		},
		{
			name: "runs of whitespace",
			in:   "!=   1.0.*",
			want: "!=1.0.*",
		},
		{
			name: "space inside the operand",
			in:   "== 1 . 0",
			want: "==1.0",
		},
		{
			name: "only whitespace",
			in:   " \t\n ",
			want: "",
		},
		{
			name: "ASCII control whitespace",
			in:   "<\t\n\v\f\r2",
			want: "<2",
		},
		{
			name: "U+001C to U+001F are Python whitespace",
			in:   ">=\x1c\x1d\x1e\x1f1.0",
			want: ">=1.0",
		},
		{
			name: "U+0085 next line",
			in:   ">=\u00851.0",
			want: ">=1.0",
		},
		{
			name: "U+00A0 no-break space",
			in:   ">=\u00a01.0",
			want: ">=1.0",
		},
		{
			name: "U+2028 line separator",
			in:   ">=\u20281.0",
			want: ">=1.0",
		},
		{
			name: "U+3000 ideographic space",
			in:   ">=\u30001.0",
			want: ">=1.0",
		},
		{
			name:   "U+200B zero width space is not whitespace",
			in:     ">=\u200b1.0",
			want:   ">=\u200b1.0",
			noCopy: true,
		},
		{
			name: "invalid UTF-8 is kept",
			in:   ">= \xff1.0",
			want: ">=\xff1.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, normalizeSpecifierClause(tt.in))
			if tt.noCopy {
				allocbudget.Check(t, 0, func() { _ = normalizeSpecifierClause(tt.in) })
			}
		})
	}
}

// parseVersionSpec reads an optional, optionally parenthesized, comma-separated
// run of specifier clauses. It returns the clauses joined with ",", without
// whitespace, and leaves the tokenizer at the first text that is not part of
// the version spec. It returns "" when there is no version spec.
func TestParseVersionSpec(t *testing.T) {
	// clauses returns n clauses ">=0,>=1,...", joined with ",".
	clauses := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = ">=" + strconv.Itoa(i)
		}
		return strings.Join(parts, ",")
	}
	// longClauses returns clauses "==1+aaa..." of 65,000 bytes, and a shorter
	// clause at the end, joined with ",". The result is exactly n bytes.
	longClauses := func(n int) string {
		const clauseLen = 65_000
		full := n / (clauseLen + 1)
		last := n - full*(clauseLen+1)
		clause := func(size int) string { return "==1+" + strings.Repeat("a", size-len("==1+")) }
		return strings.Repeat(clause(clauseLen)+",", full) + clause(last)
	}

	tests := []struct {
		name string
		in   string
		// want is the specifier text, and wantRest is the source that is
		// left after it. They apply when the call returns no error.
		want     string
		wantRest string
		// wantErrMsg is the Msg of the *SyntaxError, and wantErrPos is its
		// Start. wantErrIs is a sentinel error that the error wraps.
		wantErrMsg string
		wantErrPos int
		wantErrIs  error
	}{
		// No version spec.
		{
			name:     "empty input",
			in:       "",
			want:     "",
			wantRest: "",
		},
		{
			name:     "whitespace only",
			in:       "  ",
			want:     "",
			wantRest: "",
		},
		{
			name:     "marker, no spec",
			in:       "; python_version > '3'",
			want:     "",
			wantRest: "; python_version > '3'",
		},
		{
			name:     "URL, no spec",
			in:       " @ https://example.com/a.whl",
			want:     "",
			wantRest: "@ https://example.com/a.whl",
		},
		{
			name:     "empty parentheses",
			in:       "()",
			want:     "",
			wantRest: "",
		},
		{
			name:     "empty parentheses with whitespace",
			in:       "( )",
			want:     "",
			wantRest: "",
		},

		// One clause.
		{
			name:     "one clause",
			in:       ">=1.0",
			want:     ">=1.0",
			wantRest: "",
		},
		{
			name:     "whitespace before the clause",
			in:       "  ==2.0",
			want:     "==2.0",
			wantRest: "",
		},
		{
			name:     "whitespace after the operator",
			in:       ">= 1.0",
			want:     ">=1.0",
			wantRest: "",
		},
		{
			name:     "Python whitespace after the operator",
			in:       ">=\v1.0",
			want:     ">=1.0",
			wantRest: "",
		},
		{
			name:     "wildcard",
			in:       "==1.0.*",
			want:     "==1.0.*",
			wantRest: "",
		},
		{
			name:     "compatible release",
			in:       "~=2.2",
			want:     "~=2.2",
			wantRest: "",
		},
		{
			name:     "arbitrary equality",
			in:       "===lolwat",
			want:     "===lolwat",
			wantRest: "",
		},

		// More than one clause.
		{
			name:     "two clauses",
			in:       ">=1.0,<2.0",
			want:     ">=1.0,<2.0",
			wantRest: "",
		},
		{
			name:     "whitespace around the comma",
			in:       ">=1.0 , <2.0",
			want:     ">=1.0,<2.0",
			wantRest: "",
		},
		{
			name:     "three clauses",
			in:       ">=1.0,!=1.5.*,<2.0",
			want:     ">=1.0,!=1.5.*,<2.0",
			wantRest: "",
		},
		{
			name:     "parenthesized",
			in:       "(>=1.0,<2.0)",
			want:     ">=1.0,<2.0",
			wantRest: "",
		},
		{
			name:     "parenthesized with whitespace",
			in:       "( >= 1.0 , < 2.0 )",
			want:     ">=1.0,<2.0",
			wantRest: "",
		},

		// The spec stops, and the caller reads the rest.
		{
			name:     "marker after the spec",
			in:       ">=1.0 ; python_version > '3'",
			want:     ">=1.0",
			wantRest: "; python_version > '3'",
		},
		{
			name:     "marker after the parentheses",
			in:       "(>=1.0);python_version > '3'",
			want:     ">=1.0",
			wantRest: ";python_version > '3'",
		},
		{
			// The version of a clause stops at an operator character, so two
			// clauses without a comma do not fuse into one.
			name:     "second clause without a comma",
			in:       "<1.5.0>=1.2.0",
			want:     "<1.5.0",
			wantRest: ">=1.2.0",
		},
		{
			// Only " " and "\t" are whitespace after a version.
			name:     "vertical tab after the version",
			in:       ">=1.0\v",
			want:     ">=1.0",
			wantRest: "\v",
		},

		// Syntax errors.
		{
			name:       "trailing comma",
			in:         ">=1.0,",
			wantErrMsg: "Expected version specifier after ','",
			wantErrPos: 6,
		},
		{
			name:       "trailing comma and whitespace",
			in:         ">=1.0, ;",
			wantErrMsg: "Expected version specifier after ','",
			wantErrPos: 7,
		},
		{
			name:       "two commas",
			in:         ">=1.0,,<2.0",
			wantErrMsg: "Expected version specifier after ','",
			wantErrPos: 6,
		},
		{
			name:       "comma then text",
			in:         ">=1.0,foo",
			wantErrMsg: "Expected version specifier after ','",
			wantErrPos: 6,
		},
		{
			name:       "unclosed parenthesis",
			in:         "(>=1.0",
			wantErrMsg: "Expected ')'",
			wantErrPos: 6,
		},
		{
			name:       "unclosed empty parenthesis",
			in:         "(",
			wantErrMsg: "Expected ')'",
			wantErrPos: 1,
		},
		{
			name:       "marker inside the parentheses",
			in:         "(>=1.0;python_version>'3')",
			wantErrMsg: "Expected ')'",
			wantErrPos: 6,
		},

		// The specifier limit of package version.
		{
			name:     "clauses at the limit",
			in:       clauses(version.MaxSpecifiers),
			want:     clauses(version.MaxSpecifiers),
			wantRest: "",
		},
		{
			name:      "clauses over the limit",
			in:        clauses(version.MaxSpecifiers + 1),
			wantErrIs: version.ErrTooManySpecifiers,
		},
		{
			name:      "clauses over the limit, parenthesized",
			in:        "(" + clauses(version.MaxSpecifiers+1) + ")",
			wantErrIs: version.ErrTooManySpecifiers,
		},

		// The length limit of package version. The count does not limit the
		// length: 1,000 clauses of 65 KB are 65 MB.
		{
			name:     "clauses at the length limit",
			in:       longClauses(version.MaxSpecifiersLen),
			want:     longClauses(version.MaxSpecifiersLen),
			wantRest: "",
		},
		{
			name:      "clauses over the length limit",
			in:        longClauses(version.MaxSpecifiersLen + 1),
			wantErrIs: version.ErrTooManySpecifiers,
		},
		{
			// The whitespace in a clause does not count.
			name:     "clauses at the length limit with whitespace",
			in:       "( " + strings.ReplaceAll(longClauses(version.MaxSpecifiersLen), ",", " , ") + " )",
			want:     longClauses(version.MaxSpecifiersLen),
			wantRest: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tok := NewTokenizer(tt.in)
			got, err := parseVersionSpec(tok)

			switch {
			case tt.wantErrIs != nil:
				require.ErrorIs(t, err, tt.wantErrIs)
				return
			case tt.wantErrMsg != "":
				var syntaxErr *SyntaxError
				require.ErrorAs(t, err, &syntaxErr)
				assert.Equal(t, tt.wantErrMsg, syntaxErr.Msg)
				assert.Equal(t, tt.wantErrPos, syntaxErr.Start, "error position")
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantRest, tok.source[tok.pos:], "source left after the spec")
			// A pending token would make the caller's next check panic.
			assert.Nil(t, tok.next, "no token is pending")
		})
	}
}

// parseRequirementDetails reads what follows the name and the extras of a
// requirement: an "@ url" clause or a version spec, then an optional
// "; marker" clause. It keeps the Name and Extras that the caller parsed, and
// leaves the tokenizer at the first text that it does not read. The caller,
// ParseRequirement, then expects the end of the input.
func TestParseRequirementDetails(t *testing.T) {
	tests := []struct {
		name string
		in   string
		// wantURL, wantSpec and wantMarker are the URL, Specifier and
		// Marker.String() of the result, and wantRest is the source left
		// after it. wantMarker is "" for no marker. They apply when the call
		// returns no error.
		wantURL    string
		wantSpec   string
		wantMarker string
		wantRest   string
		// wantErrMsg is the Msg of the *SyntaxError. wantErrPos is its Start,
		// for an error outside the marker. wantMarkerErr says that the error
		// is a *MarkerClauseError. wantErrIs is a sentinel error that the
		// error wraps.
		wantErrMsg    string
		wantErrPos    int
		wantMarkerErr bool
		wantErrIs     error
	}{
		// Nothing after the name.
		{
			name: "empty input",
			in:   "",
		},
		{
			name:     "text that is not a clause",
			in:       "extra",
			wantRest: "extra",
		},

		// A version spec.
		{
			name:     "version spec",
			in:       ">=1.0",
			wantSpec: ">=1.0",
		},
		{
			name:     "version spec in parentheses",
			in:       "(>=1.0, <2.0)",
			wantSpec: ">=1.0,<2.0",
		},
		{
			name:     "version spec then text",
			in:       ">=1.0 extra",
			wantSpec: ">=1.0",
			wantRest: "extra",
		},

		// A version spec and a marker.
		{
			name:       "version spec and marker",
			in:         `>=1.0; python_version > "3.8"`,
			wantSpec:   ">=1.0",
			wantMarker: `python_version > "3.8"`,
		},
		{
			name:       "whitespace around the semicolon",
			in:         `>=1.0 ;  os_name == 'nt'`,
			wantSpec:   ">=1.0",
			wantMarker: `os_name == "nt"`,
		},
		{
			name:       "version spec in parentheses and marker",
			in:         `(>=1.0);os_name=='nt'`,
			wantSpec:   ">=1.0",
			wantMarker: `os_name == "nt"`,
		},
		{
			name:       "marker without a version spec",
			in:         `; os_name == "nt"`,
			wantMarker: `os_name == "nt"`,
		},
		{
			name:       "whitespace after the marker is read",
			in:         `; os_name == "nt"  `,
			wantMarker: `os_name == "nt"`,
		},
		{
			name:       "marker then text",
			in:         `; os_name == "nt" extra`,
			wantMarker: `os_name == "nt"`,
			wantRest:   "extra",
		},

		// An "@ url" clause.
		{
			name:    "URL",
			in:      "@ https://example.com/a.whl",
			wantURL: "https://example.com/a.whl",
		},
		{
			name:    "URL without whitespace after @",
			in:      "@https://example.com/a.whl",
			wantURL: "https://example.com/a.whl",
		},
		{
			name:    "whitespace after the URL",
			in:      "@ https://example.com/a.whl \t",
			wantURL: "https://example.com/a.whl",
		},
		{
			name:       "URL and marker",
			in:         `@ https://example.com/a.whl ; os_name == "nt"`,
			wantURL:    "https://example.com/a.whl",
			wantMarker: `os_name == "nt"`,
		},
		{
			name:       "URL, tab and marker",
			in:         "@ https://example.com/a.whl\t;os_name=='nt' ",
			wantURL:    "https://example.com/a.whl",
			wantMarker: `os_name == "nt"`,
		},
		{
			// Only whitespace ends a URL, so a semicolon right after it is
			// part of the URL, and there is no marker.
			name:    "semicolon without whitespace is part of the URL",
			in:      "@ https://example.com/a.whl;os_name=='nt'",
			wantURL: "https://example.com/a.whl;os_name=='nt'",
		},
		{
			name:     "URL then text",
			in:       "@ https://example.com/a.whl extra",
			wantURL:  "https://example.com/a.whl",
			wantRest: "extra",
		},

		// Malformed URLs. The parser does not check a URL: any run of
		// characters other than space and tab is the URL, as in
		// pypa/packaging, and it is kept as written.
		{
			name:    "no scheme",
			in:      "@ example.com/a.whl",
			wantURL: "example.com/a.whl",
		},
		{
			name:    "relative path",
			in:      "@ ../a.whl",
			wantURL: "../a.whl",
		},
		{
			name:    "scheme only",
			in:      "@ https://",
			wantURL: "https://",
		},
		{
			name:    "empty host",
			in:      "@ https:///a.whl",
			wantURL: "https:///a.whl",
		},
		{
			name:    "port that is not a number",
			in:      "@ https://example.com:port/a.whl",
			wantURL: "https://example.com:port/a.whl",
		},
		{
			name:    "unclosed IPv6 bracket",
			in:      "@ http://[::1/a.whl",
			wantURL: "http://[::1/a.whl",
		},
		{
			name:    "bad percent escape",
			in:      "@ https://example.com/%zz",
			wantURL: "https://example.com/%zz",
		},
		{
			name:    "quotes around the URL",
			in:      `@ "https://example.com/a.whl"`,
			wantURL: `"https://example.com/a.whl"`,
		},
		{
			name:    "non-ASCII host",
			in:      "@ https://ex\u00e4mple.com/a.whl",
			wantURL: "https://ex\u00e4mple.com/a.whl",
		},
		{
			name:    "invalid UTF-8",
			in:      "@ https://example.com/\xff.whl",
			wantURL: "https://example.com/\xff.whl",
		},
		{
			name:    "fragment only",
			in:      "@ #egg=foo",
			wantURL: "#egg=foo",
		},
		{
			name:    "starts with a dash",
			in:      "@ -e",
			wantURL: "-e",
		},
		{
			name:    "another @",
			in:      "@ @",
			wantURL: "@",
		},
		{
			// With whitespace after "@", a semicolon is the whole URL, not
			// the start of a marker.
			name:    "semicolon as the URL",
			in:      "@ ;os_name=='nt'",
			wantURL: ";os_name=='nt'",
		},
		{
			// A line break does not end a URL: only space and tab do.
			name:    "line break inside the URL",
			in:      "@ https://example.com/a\nb.whl",
			wantURL: "https://example.com/a\nb.whl",
		},
		{
			name:    "vertical tab after the URL",
			in:      "@ https://example.com/a.whl\v",
			wantURL: "https://example.com/a.whl\v",
		},
		{
			// A space ends the URL, so the rest of the host is left for the
			// caller, which then expects the end of the input.
			name:     "space inside the host",
			in:       "@ https://exa mple.com/a.whl",
			wantURL:  "https://exa",
			wantRest: "mple.com/a.whl",
		},

		// Errors outside the marker.
		{
			name:       "@ at the end",
			in:         "@",
			wantErrMsg: "Expected URL after '@'",
			wantErrPos: 1,
		},
		{
			name:       "@ and whitespace",
			in:         "@ ",
			wantErrMsg: "Expected URL after '@'",
			wantErrPos: 2,
		},
		{
			name:       "bad version spec",
			in:         ">=1.0,",
			wantErrMsg: "Expected version specifier after ','",
			wantErrPos: 6,
		},
		{
			name:       "unclosed version spec",
			in:         "(>=1.0",
			wantErrMsg: "Expected ')'",
			wantErrPos: 6,
		},
		{
			name:      "too many specifiers",
			in:        strings.Repeat(">=1,", version.MaxSpecifiers) + ">=1",
			wantErrIs: version.ErrTooManySpecifiers,
		},

		// Errors in the marker are wrapped in a *MarkerClauseError.
		{
			name:          "semicolon without a marker",
			in:            ";",
			wantErrMsg:    "Expected a marker variable or quoted string",
			wantMarkerErr: true,
		},
		{
			name:          "incomplete marker",
			in:            "; python_version >",
			wantErrMsg:    "Expected a marker variable or quoted string",
			wantMarkerErr: true,
		},
		{
			name:          "unclosed marker group",
			in:            "; (os_name == 'nt'",
			wantErrMsg:    "Expected ')'",
			wantMarkerErr: true,
		},
		{
			name:          "URL and semicolon without a marker",
			in:            "@ https://example.com/a.whl ;",
			wantErrMsg:    "Expected a marker variable or quoted string",
			wantMarkerErr: true,
		},
		{
			name:          "version spec and incomplete marker",
			in:            ">=1.0; os_name ==",
			wantErrMsg:    "Expected a marker variable or quoted string",
			wantMarkerErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tok := NewTokenizer(tt.in)
			req := RawRequirement{Name: "foo", Extras: []string{"bar"}}
			err := parseRequirementDetails(tok, &req)

			if tt.wantErrIs != nil {
				require.ErrorIs(t, err, tt.wantErrIs)
				return
			}
			if tt.wantErrMsg != "" {
				var syntaxErr *SyntaxError
				require.ErrorAs(t, err, &syntaxErr)
				assert.Equal(t, tt.wantErrMsg, syntaxErr.Msg)
				var markerErr *MarkerClauseError
				assert.Equal(t, tt.wantMarkerErr, errors.As(err, &markerErr), "a *MarkerClauseError")
				if !tt.wantMarkerErr {
					assert.Equal(t, tt.wantErrPos, syntaxErr.Start, "error position")
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, "foo", req.Name, "Name is kept")
			assert.Equal(t, []string{"bar"}, req.Extras, "Extras are kept")
			assert.Equal(t, tt.wantURL, req.URL)
			assert.Equal(t, tt.wantSpec, req.Specifier)
			if tt.wantMarker == "" {
				assert.Nil(t, req.Marker)
			} else if assert.NotNil(t, req.Marker) {
				assert.Equal(t, tt.wantMarker, req.Marker.String())
			}
			assert.Equal(t, tt.wantRest, tok.source[tok.pos:], "source left after the details")
			// A pending token would make the caller's next check panic.
			assert.Nil(t, tok.next, "no token is pending")
		})
	}
}
