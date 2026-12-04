// SPDX-License-Identifier: Apache-2.0 OR MIT

package reqtxt

import (
	"strings"
	"unicode"

	"github.com/posit-dev/go-python-packaging/requirement"
)

// String renders f as a canonical requirements.txt document: one line per
// entry, in file order, joined with "\n". The rendering is not
// byte-identical to whatever produced f (comments and blank lines, which
// Parse drops, are never reconstructed), but Parse(f.String()) yields a
// File equivalent to f: every entry's semantic fields (name, extras,
// specifiers, marker, hashes, options, paths, ...) survive the round trip.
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

// requirementText returns r.String(), with a space after the name and the
// extras when Parse would otherwise read the text as a target. Parse reads a
// line as a local path when its first token, up to the first ";", contains
// "/" or ends with an archive extension (see readAsTarget). An
// arbitrary-equality version, such as the "a/b" in "0 ===a/b", can do both,
// so "0===a/b" would read as a path.
func requirementText(r requirement.Requirement) string {
	s := r.String()
	if _, isTarget := readAsTarget(s); !isTarget {
		return s
	}
	// r.String() starts with the name, then the extras in brackets. A name
	// and an extra cannot contain "]".
	end := len(r.Name)
	if len(r.Extras) > 0 {
		end += strings.IndexByte(s[end:], ']') + 1
	}
	return s[:end] + " " + s[end:]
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
func renderOption(o OptionEntry) string {
	name := escapeOptionName(o.Name)
	if o.Value == "" {
		if isValueTakingOption(o.Name) {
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
// an option that takes a value: a known file-level option with arity 1
// (knownOptions, defined in parse.go), or a per-requirement value option
// (perLineValueOptions, also parse.go). Both tables are keyed by an
// option's canonical spelling, which is exactly what dispatchFileOption and
// attachReqOptions ever store into OptionEntry.Name, so a direct lookup by
// name is sufficient here.
func isValueTakingOption(name string) bool {
	if spec, ok := knownOptions[name]; ok {
		return spec.arity == 1
	}
	return perLineValueOptions[name]
}

// quoteIfNeeded returns s unchanged if it contains no whitespace, no quote or
// backslash, and no comment start; otherwise it wraps s in double quotes,
// backslash-escaping any '"' or '\\' so the result re-tokenizes (via
// shlexSplit's double-quote handling) back to the original value. Any Unicode
// whitespace counts, because a line loses Unicode whitespace at its end.
//
// pip removes comments before shlex sees the line, so a "#" after whitespace
// starts a comment even inside quotes. Such a "#" is written as `"\#"`: the
// quotes close, an escaped "#" follows, and the quotes open again.
func quoteIfNeeded(s string) string {
	if !strings.ContainsAny(s, `"'\`) && strings.IndexFunc(s, unicode.IsSpace) < 0 && commentStartIndex(s) < 0 {
		return s
	}

	var b strings.Builder
	b.WriteByte('"')
	prev := rune(0)
	for _, r := range s {
		switch {
		case r == '#' && unicode.IsSpace(prev):
			b.WriteString(`"\#"`)
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
		prev = r
	}
	b.WriteByte('"')
	return b.String()
}
