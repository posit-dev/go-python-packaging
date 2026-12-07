// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strings"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/marker"
	"github.com/posit-dev/go-python-packaging/requirement"
)

// String renders f as a requirements.txt document, with one line per entry in
// file order. Comments and blank lines are not kept, but Parse(f.String())
// gives a File with the same entries as f.
//
// This is not true for three kinds of value. Parse gives them only with
// WithEnv, when an environment variable adds the text:
//   - A value with a line break, such as "\n" or U+2028. A requirements file
//     has no escape for a line break. A marker literal is not affected.
//   - A target that is not editable and that starts with "-", or has "#" at
//     its start or after whitespace. pip reads such a target with no quotes.
//   - The URL of a requirement, when it has "#" after whitespace other than a
//     space or a tab, such as U+00A0. pip reads a URL with no quotes or
//     escapes. Parse never gives a URL with "-" after such whitespace, but
//     requirement.Parse can, and that URL also does not read back.
//
// String writes these values unchanged. The output can fail to parse, or read
// back as different entries. For example, the target "#/" reads back as a
// comment, and the URL "https://h/a #b" reads back as "https://h/a".
func (f *File) String() string {
	lines := make([]string, len(f.Entries))
	for i, e := range f.Entries {
		lines[i] = renderEntry(e)
		// A line that ends with "\" continues on the next line. pip removes
		// the space only after it joins lines, so the space stops that.
		if strings.HasSuffix(lines[i], `\`) {
			lines[i] += " "
		}
	}
	return strings.Join(lines, "\n")
}

// renderEntry renders a single Entry to its canonical line, per the
// per-type rules documented on File.String.
func renderEntry(e Entry) string {
	switch v := e.(type) {
	case *RequirementEntry:
		var b strings.Builder
		b.WriteString(requirementText(v.Requirement))
		writeReqOptions(&b, v.Hashes, v.Options)
		return b.String()
	case *UnnamedEntry:
		var b strings.Builder
		// An editable target was read through shlex, so it is quoted the same
		// way. Any other target is written as it was read, as pip reads it.
		if v.Editable {
			b.WriteString("-e ")
			b.WriteString(quoteIfNeeded(v.Raw))
		} else {
			b.WriteString(v.Raw)
		}
		writeReqOptions(&b, v.Hashes, v.Options)
		return b.String()
	case *IncludeEntry:
		if v.Constraint {
			return "-c " + quoteIfNeeded(v.Path)
		}
		return "-r " + quoteIfNeeded(v.Path)
	case *OptionEntry:
		// A file-level option renders as "<name>=<value>" (see renderOption):
		// a bare "<name> <value>" would not round-trip for an option that
		// isn't in knownOptions, since dispatchFileOption only recovers a
		// value for an unrecognized flag from the inline "=value" form — a
		// bare "--unknown" is treated as a boolean and the following token
		// is dispatched as a separate entry. Known arity-1 options (e.g.
		// --index-url) also accept the "=" form on reparse, so using it
		// uniformly doesn't regress them.
		return renderOption(*v)
	default:
		// Entry is a closed interface (only the four types above
		// implement entry()), so this is unreachable barring a new
		// implementation added without updating this switch.
		return ""
	}
}

// requirementText returns r.String(), changed so that Parse and pip read it
// back from a requirements file as the same requirement:
//   - A "#" or "-" after whitespace in a marker literal is escaped (see
//     escapeMarkerLiterals). Only pip 24.1 and later decode these escapes.
//   - Text that would read as a local path (see readAsTarget) changes form:
//     "foo.whl" becomes "foo.whl[]", "foo.whl[x]" becomes "foo.whl [x]",
//     "foo===x.whl" becomes "foo (===x.whl )", and "foo===a/b" becomes
//     "foo ===a/b".
//
// The space before ")" is necessary, because pip 21.2.4 reads ")" as part of
// a "===" version.
func requirementText(r requirement.Requirement) string {
	// Render the marker only once: r.String() would render it, and the
	// escape below needs it again. markerSeparator copies the separator that
	// r.String() writes, which TestRequirementText_MatchesString checks.
	noMarker := r
	noMarker.Marker = marker.Marker{}
	head := noMarker.String()
	s := head
	if !r.Marker.IsEmpty() {
		s += markerSeparator(r) + escapeMarkerLiterals(r.Marker.String())
	}
	// A "name @ url" requirement never reads as a path (see
	// isNamedURLRequirement), so check only a version requirement. Most
	// requirements cannot read as a path, and mayReadAsTarget finds them
	// for less cost than readAsTarget.
	if r.URL != "" || !mayReadAsTarget(head) {
		return s
	}
	if _, isTarget := readAsTarget(s); !isTarget {
		return s
	}

	// r.String() starts with the name, then the extras in brackets, then the
	// version. A name and an extra cannot contain "]".
	nameEnd := len(r.Name)
	end := nameEnd
	if len(r.Extras) > 0 {
		end += strings.IndexByte(s[end:], ']') + 1
	}
	version := r.Specifiers.String()
	if !strings.HasPrefix(s[end:], version) {
		return s
	}
	nameAndExtras, rest := s[:end], s[end+len(version):]

	switch {
	case version == "" && len(r.Extras) == 0:
		nameAndExtras += "[]"
	case version == "":
		nameAndExtras = r.Name + " " + nameAndExtras[nameEnd:]
	case hasArchiveExtension(version):
		version = " (" + version + " )"
	default:
		version = " " + version
	}
	return nameAndExtras + version + rest
}

// mayReadAsTarget is a cheap check before readAsTarget, for a requirement with
// no URL. head is the text before the marker. If mayReadAsTarget is false,
// readAsTarget is also false, also for a name that is not valid. It is true
// when head has one of these:
//   - "/", for a URL or a path.
//   - "+", for a VCS prefix such as "git+". A local version also has one.
//   - ";", because readAsTarget cuts the text at the first ";".
//   - A first byte that is not an ASCII letter or digit, such as "." or a space.
//   - An archive extension, after non-empty extras are removed.
func mayReadAsTarget(head string) bool {
	if head == "" || !isASCIIAlnum(head[0]) || strings.ContainsAny(head, "/;+") {
		return true
	}
	return hasArchiveExtension(stripExtras(strings.TrimFunc(head, isPythonSpace)))
}

// isASCIIAlnum reports whether c is an ASCII letter or digit.
func isASCIIAlnum(c byte) bool {
	return 'a' <= c|0x20 && c|0x20 <= 'z' || '0' <= c && c <= '9'
}

// markerSeparator returns the text that requirement.String() writes between
// the rest of r and its marker: " ; " after a URL, because a URL may hold ";",
// and "; " otherwise.
func markerSeparator(r requirement.Requirement) string {
	if r.URL != "" {
		return " ; "
	}
	return "; "
}

// escapeMarkerLiterals writes each "#" or "-" after whitespace (see
// isPythonSpace) in a quoted literal of the marker text m as `\x23` or
// `\x2d`. pip finds a comment at " #" and the options at " -" before it parses
// the requirement, also inside quotes. The marker parser decodes the escapes,
// so each value stays the same. packaging decodes them only from 22.0 (pip
// 24.1). Older pip reads `\x23` as four characters, but it cannot read such a
// value without the escape either, because it cuts the line there.
// A literal ends at the next quote of the same kind, because marker.String()
// writes no quote of that kind inside it.
func escapeMarkerLiterals(m string) string {
	if !strings.ContainsAny(m, "#-") {
		return m
	}
	var b strings.Builder
	var quote rune // the quote of the open literal, or 0 outside a literal
	prev := rune(0)
	for i := 0; i < len(m); {
		r, size := utf8.DecodeRuneInString(m[i:])
		// Copy the bytes, so that a byte that is not valid UTF-8 stays the same.
		out := m[i : i+size]
		switch {
		case quote == 0:
			if r == '"' || r == '\'' {
				quote = r
			}
		case r == quote:
			quote = 0
		case r == '#' && isPythonSpace(prev):
			out = `\x23`
		case r == '-' && isPythonSpace(prev):
			out = `\x2d`
		}
		b.WriteString(out)
		prev = r
		i += size
	}
	return b.String()
}

// writeReqOptions appends the canonical rendering of a RequirementEntry's
// or UnnamedEntry's per-line "--hash" values and other options to b: each
// as " --hash=<algorithm>:<digest>" or " <name>=<value>" (bare " <name>"
// when Value is empty), in that order, matching the fields' declaration
// order on the struct. The "=" form (rather than a separate token) is used
// for per-line options so a value containing spaces still round-trips as
// a single shlex token; the value (or hash algorithm:digest pair) is
// quoted via quoteIfNeeded so embedded whitespace survives shlex
// re-tokenization on reparse.
func writeReqOptions(b *strings.Builder, hashes []Hash, options []OptionEntry) {
	for _, h := range hashes {
		b.WriteString(" --hash=")
		// Most hashes need no quotes, so write them without building the
		// joined string first.
		if plainASCII(h.Algorithm) && plainASCII(h.Digest) {
			b.WriteString(h.Algorithm)
			b.WriteByte(':')
			b.WriteString(h.Digest)
			continue
		}
		b.WriteString(quoteIfNeeded(h.Algorithm + ":" + h.Digest))
	}
	for _, o := range options {
		b.WriteString(" ")
		b.WriteString(renderOption(o))
	}
}

// renderOption renders an OptionEntry (file-level or per-line) as
// "<name>=<value>" (quoting value via quoteIfNeeded so it survives shlex
// re-tokenization), or bare "<name>" when Value is empty - unless name
// identifies a value-taking option (isValueTakingOption), in which case an
// empty Value is rendered as the explicit "<name>=\"\"" form instead of a
// bare flag. Without this, an empty value on a value-taking option (e.g.
// Parse("--index-url=") or a per-line "--global-option=") would render
// indistinguishably from a boolean flag, and reparsing the bare form would
// hit that option's "requires a value" arity check - breaking the
// Parse(f.String()) round trip. A genuinely boolean/arity-0 option (or an
// unrecognized bare flag) with Value == "" is unaffected and still renders
// bare, matching its actual on-the-wire form.
//
// An option named "-", which Parse gives for the token "-=", is also written
// as "-=\"\"". A bare "-" is not an option (see isOptionToken), so it would
// read back as no entry, or as an unexpected token after a requirement.
func renderOption(o OptionEntry) string {
	name := escapeOptionName(o.Name)
	if o.Value == "" {
		if isValueTakingOption(o.Name) || !isOptionToken(name) {
			return name + `=""`
		}
		return name
	}
	return name + "=" + quoteIfNeeded(o.Value)
}

// escapeOptionName quotes the part of name after its leading "-" when needed,
// as in -" 0". The "-" stays first: only a line that starts with "-" is an
// option line, and an option name always starts with "-".
func escapeOptionName(name string) string {
	rest, hasDash := strings.CutPrefix(name, "-")
	quoted := quoteIfNeeded(rest)
	// Most names need no quotes. Return such a name, so that no new string
	// is made.
	if hasDash && quoted == rest {
		return name
	}
	return "-" + quoted
}

// isValueTakingOption reports whether name (an OptionEntry.Name) identifies
// an option that takes a value (see optionTakesValue in parse.go). String()
// writes an empty value of such an option as "", because a bare name would
// take the next token as its value.
func isValueTakingOption(name string) bool {
	return optionTakesValue(name)
}

// plainASCII reports whether quoteIfNeeded returns s unchanged for a reason it
// can see in one pass over the bytes: s is not empty, does not start with
// "#", and is printable ASCII with no space, quote or backslash. It is false
// for some strings that need no quotes, such as one with "é", which
// quoteIfNeeded then checks in full.
func plainASCII(s string) bool {
	if s == "" || s[0] == '#' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c > '~' || c == '"' || c == '\'' || c == '\\' {
			return false
		}
	}
	return true
}

// quoteIfNeeded returns s unchanged if it contains no whitespace, no quote or
// backslash, and no comment start; otherwise it wraps s in double quotes,
// backslash-escaping any '"' or '\\' so the result re-tokenizes (via
// shlexSplit's double-quote handling) back to the original value. Any
// whitespace of isPythonSpace counts, because pip trims it from the end of a
// line.
//
// pip removes comments before shlex sees the line, so a "#" after whitespace
// starts a comment even inside quotes. Such a "#" is written as `"\#"`: the
// quotes close, an escaped "#" follows, and the quotes open again.
func quoteIfNeeded(s string) string {
	if plainASCII(s) {
		return s
	}
	if !strings.ContainsAny(s, `"'\`) && strings.IndexFunc(s, isPythonSpace) < 0 && commentStartIndex(s) < 0 {
		return s
	}

	var b strings.Builder
	b.WriteByte('"')
	prev := rune(0)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '#' && isPythonSpace(prev):
			b.WriteString(`"\#"`)
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteByte(s[i])
		default:
			// Copy the bytes, so that a byte that is not valid UTF-8 stays
			// the same. WriteRune would write U+FFFD in its place.
			b.WriteString(s[i : i+size])
		}
		prev = r
		i += size
	}
	b.WriteByte('"')
	return b.String()
}
