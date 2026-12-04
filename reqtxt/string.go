// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strings"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/marker"
	"github.com/posit-dev/go-python-packaging/requirement"
)

// String renders f as a canonical requirements.txt document: one line per
// entry, in file order, joined with "\n". The rendering is not
// byte-identical to whatever produced f (comments and blank lines, which
// Parse drops, are never reconstructed), but Parse(f.String()) yields a
// File equivalent to f: every entry's semantic fields (name, extras,
// specifiers, marker, hashes, options, paths, ...) survive the round trip.
//
// There are two exceptions. Parse gives either one only with WithEnv, when an
// environment variable's value adds the text, as in pip:
//   - A value that holds a line break, such as "\n" or U+2028 (see
//     normalizeLineEndings). A requirements file has no escape for a line
//     break, because pip splits the lines before it reads quotes or escapes.
//     A marker literal is not affected, because marker.String() writes a
//     line break as an escape.
//   - A target that is not editable (an UnnamedEntry with Editable false)
//     and that starts with "-", or has a "#" at its start or after
//     whitespace. pip reads such a target with no quotes or escapes, so
//     nothing can stop "-" from starting the options or "#" from starting a
//     comment.
//
// String writes these values unchanged, so the output does not read back as
// f. It may not parse, or it may read back as other entries or as none: the
// target "#/" reads back as a comment.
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

// requirementText returns r.String() with these changes for a requirements
// file, so that Parse and pip read it back as the same requirement. For pip,
// this is true only from pip 24.1, the first release that bundles packaging
// 22.0 or later. Older packaging does not decode the escapes in a marker
// literal (see escapeMarkerLiterals and marker.String), so older pip reads a
// different value for a literal that has an escape:
//   - Each "#" or "-" after whitespace in a marker literal is escaped (see
//     escapeMarkerLiterals).
//   - When the text would read as a local path (see readAsTarget), it is
//     written in a form that does not. The text before the marker is the
//     name, the extras and the version, and it reads as a path when its first
//     token contains "/" or when it ends with an archive extension, after
//     non-empty extras are removed:
//   - With no version, a name such as "foo.whl" gets empty extras,
//     "foo.whl[]", and "foo.whl[x]" gets a space, "foo.whl [x]".
//   - A version with an archive extension, such as "===x.whl" or
//     "==1.0+a.zip", goes in parentheses with a space before ")":
//     "foo (===x.whl )". pip 21.2.4 reads ")" as part of a "===" version
//     that comes just before it.
//   - Any other version that reads as a path contains "/", such as "===a/b".
//     It gets a space before it, "0 ===a/b", so that the first token is only
//     the name and the extras.
func requirementText(r requirement.Requirement) string {
	// Render the marker only once: r.String() would render it, and the
	// escape below needs it again. markerSeparator copies the separator that
	// r.String() writes, which TestRequirementText_MatchesString checks.
	noMarker := r
	noMarker.Marker = marker.Marker{}
	s := noMarker.String()
	if !r.Marker.IsEmpty() {
		s += markerSeparator(r) + escapeMarkerLiterals(r.Marker.String())
	}
	// A "name @ url" requirement never reads as a path (see
	// isNamedURLRequirement), so check only a version requirement.
	if r.URL != "" {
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
	return "-" + quoteIfNeeded(strings.TrimPrefix(name, "-"))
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
