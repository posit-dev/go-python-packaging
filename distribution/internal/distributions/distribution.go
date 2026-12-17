// SPDX-License-Identifier: Apache-2.0 OR MIT
//
// Portions of this file are ported from the Python `pkginfo` package
// (Copyright (c) 2009 Agendaless Consulting, Inc. and Contributors; see
// NOTICE), specifically pkginfo/distribution.py's per-metadata-version
// header attribute tables (headerAttrs1_0 through headerAttrs2_4) and its
// header-parsing and leading-whitespace-collapsing logic, used under the MIT
// license.
//
// The SafeName function is ported from pypa/twine
// (https://github.com/pypa/twine), Copyright (c) 2013 Donald Stufft and
// individual contributors and Copyright (c) 2015 Ian Cordasco, specifically
// its port of pkg_resources.safe_name (see
// https://github.com/pypa/twine/issues/743), used under the Apache License,
// Version 2.0. See NOTICE for full license and copyright detail for both.
//
// Changed: translated from Python to Go. Parse returns a Go error instead
// of raising; collapseLeadingWS operates on Go strings rather than Python's
// email.message header folding.

package distributions

import (
	"errors"
	"fmt"
	"net/mail"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"github.com/posit-dev/go-python-packaging/packagename"
	"github.com/posit-dev/go-python-packaging/version"
	"golang.org/x/text/encoding/charmap"
)

// ErrInvalidMetadata is the error for metadata that fails the checks of a
// parse: a Name that is not a valid project name, a Version that is not a
// valid PEP 440 version, more than one Metadata-Version, Name or Version
// header, a control character in Name or Version, Name or Version in
// Dynamic, a Name and Version that do not match
// the file name, a .dist-info directory that does not match the file name,
// or more than one metadata candidate. Limits.SkipMetadataChecks turns these
// checks off, except the check of the number of .dist-info/METADATA files in
// a wheel.
var ErrInvalidMetadata = errors.New("invalid metadata")

// parse reads the headers of a METADATA or PKG-INFO file, and returns them
// with the body. headerBlock finds the two as Python's email parser does. The
// errors of net/mail and net/textproto show the bad line in full, so parse
// cuts their text (see cutError).
//
// For ordinary files, the body is a substring of data, not a copy. net/mail
// gets only the header block. Before, the body went through net/mail,
// io.ReadAll and a conversion to string, so 60 MiB of description used about
// 250 MB of heap at its peak.
func parse(data string, limits Limits) (*mail.Message, string, error) {
	block, body, err := headerBlock(data, limits)
	if err != nil {
		return nil, "", err
	}
	msg, err := mail.ReadMessage(strings.NewReader(block))
	if err != nil {
		return nil, "", cutError{err}
	}
	return msg, body, nil
}

// DefaultMaxHeaders is the default maximum number of headers in a METADATA or
// PKG-INFO file. Real files have tens to a few hundred. net/textproto has no
// limit, and 3.9 million headers used 608 MB.
const DefaultMaxHeaders = 10_000

// DefaultMaxHeaderLen is the default maximum length, in bytes, of one header
// with its continuation lines. A Description header has no limit of its own,
// because metadata before version 2.1 puts the whole description there.
const DefaultMaxHeaderLen = 1 << 20 // 1 MiB

// Limits are the limits of one parse that a caller of package distribution
// can change. Each must be positive.
type Limits struct {
	// MaxDecompressedSize is the most data that all the passes over a tar
	// archive decompress together. See archiver.DefaultMaxDecompressedSize.
	MaxDecompressedSize uint64
	// MaxEntries is the most entries in an archive. See
	// archiver.DefaultMaxEntries.
	MaxEntries uint64
	// MaxHeaders is the maximum number of headers. See DefaultMaxHeaders.
	MaxHeaders uint64
	// MaxHeaderLen is the maximum length of a header other than
	// Description. See DefaultMaxHeaderLen.
	MaxHeaderLen uint64
	// SkipMetadataChecks turns off the checks that return
	// ErrInvalidMetadata. The zero value keeps them on. It does not change
	// which entries can be the PKG-INFO of an sdist (see isSDistMetadata).
	SkipMetadataChecks bool
}

// DefaultLimits returns the limits that a parse uses when the caller does not
// change them.
func DefaultLimits() Limits {
	return Limits{
		MaxDecompressedSize: archiver.DefaultMaxDecompressedSize,
		MaxEntries:          archiver.DefaultMaxEntries,
		MaxHeaders:          DefaultMaxHeaders,
		MaxHeaderLen:        DefaultMaxHeaderLen,
	}
}

// headerBlock splits data into the header block for net/mail and the body,
// as Python's email parser (policy compat32) does, so that this module reads
// the same headers as pip and packaging:
//
//   - A line ends at "\r\n", "\n" or a lone "\r".
//   - The headers end at the first line that isHeaderLine rejects. An empty
//     line is dropped. Any other such line, such as "X : y", starts the body.
//   - A "From " line and a line that starts with ":" are skipped, and so is
//     a continuation line when no header is open. A last "From " line, if
//     it is not the first, starts the body.
//
// It returns the header block and the body, which for ordinary files are
// substrings of data. It returns an error that wraps archiver.ErrTooLarge
// when a limit in limits is exceeded, before net/mail reads the headers.
func headerBlock(data string, limits Limits) (string, string, error) {
	var headers, size uint64
	var name string
	lines := 0       // the number of header lines
	rewrite := false // the block must be built: data[:end] is not the same
	end := len(data) // where the header lines end
	bodyStart := end // where the body starts
	for pos := 0; pos < len(data); {
		line, next := nextLine(data, pos)
		if !isHeaderLine(line) {
			end = pos
			bodyStart = pos
			if line == "" {
				bodyStart = next // drop the empty line
			}
			break
		}
		lineEnd := pos + len(line)
		if lineEnd < len(data) && data[lineEnd] == '\r' && next == lineEnd+1 {
			rewrite = true // a lone "\r"
		}
		continuation := line[0] == ' ' || line[0] == '\t'
		if (lines == 0 && continuation) || line[0] == ':' || strings.HasPrefix(line, "From ") {
			rewrite = true // Python skips this line, or the lines after it
		}
		if next == len(data) && next == lineEnd {
			rewrite = true // the last line has no line break
		}
		lines++

		if continuation {
			size += uint64(len(line))
		} else {
			headers++
			if headers > limits.MaxHeaders {
				return "", "", fmt.Errorf("%w: metadata has more than %d headers", archiver.ErrTooLarge, limits.MaxHeaders)
			}
			name, _, _ = strings.Cut(line, ":")
			size = uint64(len(line))
		}
		// Compare the name as it is. Before, it was trimmed, so a header
		// named "Description " (with a space before the ":") had no limit.
		if size > limits.MaxHeaderLen && !strings.EqualFold(name, "Description") {
			return "", "", fmt.Errorf("%w: metadata header %s is over %d bytes", archiver.ErrTooLarge, errtext.Quote(name), limits.MaxHeaderLen)
		}
		pos = next
	}
	body := data[bodyStart:]
	if !rewrite {
		if end == 0 {
			// net/mail returns an error for no text, but not for an
			// empty line: a file with no headers.
			return "\n", body, nil
		}
		return data[:end], body, nil
	}

	// The cases are in the order of Python's _parse_headers.
	var b strings.Builder
	b.Grow(end + 2)
	open := false // a header is open, so a continuation line belongs to it
	for pos, i := 0, 0; pos < end; i++ {
		line, next := nextLine(data, pos)
		switch {
		case line[0] == ' ' || line[0] == '\t':
			// Python skips a continuation line when no header is open.
			if open {
				b.WriteString(line)
				b.WriteByte('\n')
			}
		case strings.HasPrefix(line, "From "):
			// Python skips the line: it is an envelope line, not a header.
			// The last header line, if it is not the first, goes back,
			// with its line break, before the body.
			open = false
			if i > 0 && i == lines-1 {
				body = data[pos:next] + body
			}
		case line[0] == ':':
			// Python skips a line with no header name.
			open = false
		default:
			open = true
			b.WriteString(line)
			b.WriteByte('\n')
		}
		pos = next
	}
	b.WriteByte('\n') // the empty line that ends the headers
	return b.String(), body, nil
}

// nextLine returns the line of data that starts at pos, without its line
// break, and the index after the line break. A line ends at "\r\n", "\n", a
// lone "\r", or the end of data, as Python's email parser splits lines.
func nextLine(data string, pos int) (string, int) {
	i := strings.IndexAny(data[pos:], "\r\n")
	if i < 0 {
		return data[pos:], len(data)
	}
	end := pos + i
	if data[end] == '\r' && end+1 < len(data) && data[end+1] == '\n' {
		return data[pos:end], end + 2
	}
	return data[pos:end], end + 1
}

// isHeaderLine reports whether Python's email parser reads line, without its
// line break, as a line of the headers. That is its regular expression
// `^(From |[\041-\071\073-\176]*:|[\t ])`: a continuation line, an envelope
// line, or a name of printable ASCII other than ":" and space, then a ":".
func isHeaderLine(line string) bool {
	if line == "" {
		return false
	}
	if line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(line, "From ") {
		return true
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == ':' {
			return true
		}
		if c < '!' || c > '~' {
			return false
		}
	}
	return false
}

// cutError is err with its text cut to errtext.MaxLen bytes, as errtext.Cut
// does. errors.Is and errors.As still find err. A header parser error quotes
// the whole bad line, so a 500 KB line gave an error of 500 KB.
type cutError struct{ err error }

func (e cutError) Error() string {
	return errtext.Cut(e.err.Error())
}

func (e cutError) Unwrap() error {
	return e.err
}

func getHeaderValue(data *mail.Message, header string) string {
	return collapseLeadingWS(header, data.Header.Get(header))
}
func getAllHeaderValues(data *mail.Message, header string) []string {
	values := data.Header[header]
	headers := make([]string, 0)
	for _, value := range values {
		headers = append(headers, collapseLeadingWS(header, value))
	}
	return headers
}

// mustDecode returns value as a string. Valid UTF-8 is kept as it is. Other
// bytes are decoded as latin1, as pkginfo does when the UTF-8 decode fails.
//
// ⚠️ Check the bytes with utf8.Valid. Before, mustDecode looked for the rune
// U+FFFD in the string. That rune is also a valid character, so a file with
// a real U+FFFD in valid UTF-8 was decoded again as latin1, and every field
// came back as mojibake: "café" became "cafÃ©".
func mustDecode(value any) (string, error) {
	switch v := value.(type) {
	case []byte:
		if utf8.Valid(v) {
			return string(v), nil
		}
		latin1Decoder := charmap.ISO8859_1.NewDecoder()
		decoded, err := latin1Decoder.Bytes(v)
		if err != nil {
			return "", err
		}
		return string(decoded), nil
	case string:
		return v, nil
	default:
		return "", fmt.Errorf("unsupported type: %T", v)
	}
}

// stripControl returns s without the runes for which strip is true. It
// returns s itself, with no allocation, when s has no such rune. An invalid
// byte is kept as it is.
func stripControl(s string, strip func(rune) bool) string {
	i := strings.IndexFunc(s, strip)
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:i])
	// Copy the bytes of each rune that is kept, so that an invalid byte stays
	// as it is.
	for rest := s[i:]; rest != ""; {
		r, size := utf8.DecodeRuneInString(rest)
		if !strip(r) {
			b.WriteString(rest[:size])
		}
		rest = rest[size:]
	}
	return b.String()
}

// isStrippedFromHeader reports whether r is removed from a header value: a
// control character that is not whitespace, such as NUL, ESC or DEL. The
// whitespace collapse of collapseLeadingWS handles the others.
func isStrippedFromHeader(r rune) bool {
	return unicode.IsControl(r) && !unicode.IsSpace(r)
}

// isStrippedFromText reports whether r is removed from a text that keeps its
// lines (Description, License and the body): a control character other than
// "\n", "\r" and "\t".
func isStrippedFromText(r rune) bool {
	return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
}

// collapseLeadingWS normalizes the whitespace of a header value. For Description
// and License, it keeps the lines and removes an indent of 8 spaces from each
// one. For other headers, it replaces each run of whitespace other than "\n"
// with one space, and removes it at the start and the end.
//
// It also removes control characters that are not whitespace, such as NUL,
// ESC and DEL (see isStrippedFromHeader and isStrippedFromText). Other values
// are kept as they are, so a caller must still escape a value before it shows
// it, and validate a URL before it uses it.
//
// It builds the result in one pass, with one allocation. Before, it made a
// slice element for each word or line, and then joined them: a value of 30
// million words used 1.63 GB.
func collapseLeadingWS(header, txt string) string {
	var b strings.Builder
	if strings.EqualFold(header, "description") || strings.EqualFold(header, "license") { // preserve newlines
		txt = strings.TrimSpace(stripControl(txt, isStrippedFromText))
		b.Grow(len(txt))
		first := true
		for line := range strings.SplitSeq(txt, "\n") {
			if !first {
				b.WriteByte('\n')
			}
			first = false
			b.WriteString(strings.TrimPrefix(line, "        ")) // 8 spaces
		}
		return b.String()
	}

	// The words are the runs between separators, as strings.FieldsFunc finds
	// them. Each word is copied as bytes, so invalid UTF-8 stays as it is.
	txt = stripControl(txt, isStrippedFromHeader)
	b.Grow(len(txt))
	start := -1
	for i, r := range txt {
		if unicode.IsSpace(r) && r != '\n' {
			if start >= 0 {
				if b.Len() > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(txt[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(txt[start:])
	}
	return b.String()
}

type HeaderAttr struct {
	HeaderName string
	AttrName   string
	Multiple   bool
}

// The header attributes of each metadata version. Each version lists the
// headers of the version that it extends, then the headers that it adds. The
// lists are not exported: HeaderAttrs is the only way to read them.
var (
	headerAttrs1_0 = []HeaderAttr{ // PEP 241
		{"Metadata-Version", "metadata_version", false},
		{"Name", "name", false},
		{"Version", "version", false},
		{"Platform", "platform", true},
		{"Supported-Platform", "supported_platform", true},
		{"Summary", "summary", false},
		{"Description", "description", false},
		{"Keywords", "keywords", false},
		{"Home-Page", "home_page", false},
		{"Author", "author", false},
		{"Author-Email", "author_email", false},
		{"License", "license", false},
	}

	headerAttrs1_1 = slices.Concat(headerAttrs1_0, []HeaderAttr{ // PEP 314
		{"Classifier", "classifiers", true},
		{"Download-Url", "download_url", false},
		{"Requires", "requires", true},
		{"Provides", "provides", true},
		{"Obsoletes", "obsoletes", true},
	})

	headerAttrs1_2 = slices.Concat(headerAttrs1_1, []HeaderAttr{ // PEP 345
		{"Maintainer", "maintainer", false},
		{"Maintainer-Email", "maintainer_email", false},
		{"Requires-Python", "requires_python", false},
		{"Requires-External", "requires_external", true},
		{"Requires-Dist", "requires_dist", true},
		{"Provides-Dist", "provides_dist", true},
		{"Obsoletes-Dist", "obsoletes_dist", true},
		{"Project-Url", "project_urls", true},
	})

	headerAttrs2_0 = headerAttrs1_2 //XXX PEP 426?

	headerAttrs2_1 = slices.Concat(headerAttrs1_2, []HeaderAttr{ // PEP 566
		{"Provides-Extra", "provides_extra", true},
		{"Description-Content-Type", "description_content_type", false},
	})

	headerAttrs2_2 = slices.Concat(headerAttrs2_1, []HeaderAttr{{"Dynamic", "dynamic", true}}) // PEP 643

	headerAttrs2_3 = headerAttrs2_2 // PEP 685

	headerAttrs2_4 = slices.Concat(headerAttrs2_3, []HeaderAttr{ // PEP 639
		{"License-Expression", "license_expression", false},
		{"License-File", "license_files", true},
	})

	headerAttrs2_5 = slices.Concat(headerAttrs2_4, []HeaderAttr{ // PEP 794
		{"Import-Name", "import_names", true},
		{"Import-Namespace", "import_namespaces", true},
	})

	headerAttrs2_6 = headerAttrs2_5 // PEP 808 (no new fields, behavior change for Dynamic)
)

// allHeaderAttrs is every header that a parse reads. Each version's list
// extends the list of the version before it, so the newest list holds them
// all. TestAllHeaderAttrsHoldsEveryVersion checks this.
var allHeaderAttrs = headerAttrs2_6

var HeaderAttrs = map[string][]HeaderAttr{
	"1.0": headerAttrs1_0,
	"1.1": headerAttrs1_1,
	"1.2": headerAttrs1_2,
	"2.0": headerAttrs2_0,
	"2.1": headerAttrs2_1,
	"2.2": headerAttrs2_2,
	"2.3": headerAttrs2_3,
	"2.4": headerAttrs2_4,
	"2.5": headerAttrs2_5,
	"2.6": headerAttrs2_6,
}

type Distribution interface {
	ExtractMetadata() error
	Parse(data []byte) error

	// GetName is a helper method to get values
	GetName() string
	GetVersion() string
	GetPythonVersion() string

	// MetadataMap is used to return a map of all the metadata,
	// similar to how twine passes the metadata in a multipart
	// form request.
	MetadataMap() map[string][]string
}

type BaseDistribution struct {
	MetadataVersion string `json:"metadata_version"`
	// version 1.0
	Name               string   `json:"name"`
	Version            string   `json:"version"`
	Platforms          []string `json:"platform"`
	SupportedPlatforms []string `json:"supported_platform"`
	Summary            string   `json:"summary"`
	Description        string   `json:"description"`
	Keywords           string   `json:"keywords"`
	HomePage           string   `json:"home_page"`
	DownloadURL        string   `json:"download_url"`
	Author             string   `json:"author"`
	AuthorEmail        string   `json:"author_email"`
	License            string   `json:"license"`
	// version 1.1
	Classifiers []string `json:"classifiers"`
	Requires    []string `json:"requires"`
	Provides    []string `json:"provides"`
	Obsoletes   []string `json:"obsoletes"`
	// version 1.2
	Maintainer       string   `json:"maintainer"`
	MaintainerEmail  string   `json:"maintainer_email"`
	RequiresPython   string   `json:"requires_python"`
	RequiresExternal []string `json:"requires_external"`
	RequiresDist     []string `json:"requires_dist"`
	ProvidesDist     []string `json:"provides_dist"`
	ObsoletesDist    []string `json:"obsoletes_dist"`
	ProjectURLs      []string `json:"project_urls"`
	// version 2.1
	ProvidesExtras         []string `json:"provides_extra"`
	DescriptionContentType string   `json:"description_content_type"`
	// version 2.2
	Dynamic []string `json:"dynamic"`
	// version 2.4
	LicenseExpression string   `json:"license_expression"`
	LicenseFiles      []string `json:"license_files"`
	// version 2.5
	ImportNames      []string `json:"import_names"`
	ImportNamespaces []string `json:"import_namespaces"`
}

// GetHeaderAttrs returns the header attributes of the metadata version of bd.
// The list is shared by every parse, so the caller must not change its
// entries. The list is clipped to its length, so an append to it copies the
// list and does not write into the shared array.
func (bd *BaseDistribution) GetHeaderAttrs() ([]HeaderAttr, error) {
	ha, exists := HeaderAttrs[bd.MetadataVersion]
	if !exists {
		return []HeaderAttr{}, fmt.Errorf("header attributes for metadata version %s not found", errtext.Quote(bd.MetadataVersion))
	}

	return slices.Clip(ha), nil
}

func (bd *BaseDistribution) Parse(data []byte) error {
	return bd.parseWithLimits(data, DefaultLimits())
}

// parseWithLimits is Parse with limits in place of DefaultLimits.
func (bd *BaseDistribution) parseWithLimits(data []byte, limits Limits) error {
	decodedData, err := mustDecode(data)
	if err != nil {
		return err
	}
	msg, body, err := parse(decodedData, limits)
	if err != nil {
		return err
	}

	headerValue := getHeaderValue(msg, "Metadata-Version")
	if bd.MetadataVersion == "" && headerValue != "" {
		bd.MetadataVersion = headerValue
	}

	// An unknown Metadata-Version is an error.
	if _, err := bd.GetHeaderAttrs(); err != nil {
		return err
	}
	if !limits.SkipMetadataChecks {
		if err := checkHeaders(msg); err != nil {
			return err
		}
	}

	// Read every known header, whatever Metadata-Version says. pip and
	// importlib.metadata read a header that is there, such as Requires-Dist
	// with Metadata-Version 1.0. Before, a file could hide its dependencies
	// from a reader of this module with an old Metadata-Version.
	for _, headerAttr := range allHeaderAttrs {
		if headerAttr.AttrName == "metadata_version" {
			continue
		}

		headerValues := getAllHeaderValues(msg, headerAttr.HeaderName)
		if len(headerValues) != 0 {
			if headerAttr.Multiple {
				err := bd.setJSONValue(headerAttr.AttrName, headerValues)
				if err != nil {
					return err
				}
			} else if headerValues[0] != "UNKNOWN" {
				// Manipulate the keywords so there are spaces in between to match Twine output
				if headerAttr.AttrName == "keywords" {
					headerValues[0] = strings.Join(strings.Split(headerValues[0], ","), ", ")
				}

				err := bd.setJSONValue(headerAttr.AttrName, headerValues[0])
				if err != nil {
					return err
				}
			}
		}

	}

	// The body is the description, as in pkginfo, which sets it only when
	// the body is not empty. Before, an empty body replaced the value of a
	// Description header with "", so an old PKG-INFO with the description in
	// a header lost it. With no body and no header, the description is still
	// set to "".
	if body != "" || bd.Description == "" {
		if err := bd.setJSONValue("description", stripControl(descriptionText(body, decodedData), isStrippedFromText)); err != nil {
			return err
		}
	}
	if limits.SkipMetadataChecks {
		return nil
	}
	return checkNameVersion(bd.Name, bd.Version)
}

// maxUnusedKept is the most bytes of the file, other than the body, that a
// description can keep in memory without a copy. See descriptionText.
const maxUnusedKept = 65_536 // 64 KiB

// descriptionText returns body, a substring of data, for the description. It
// copies body when the rest of data is more than body and more than
// maxUnusedKept bytes. Without the copy, a short description keeps the whole
// file in memory: a 1-byte description after 60 MiB of headers kept 61 MiB.
// A larger body is not copied, so that Parse does not use twice its memory.
func descriptionText(body, data string) string {
	if rest := len(data) - len(body); rest > len(body) && rest > maxUnusedKept {
		return strings.Clone(body)
	}
	return body
}

// checkHeaders returns an error that wraps ErrInvalidMetadata when msg has
// more than one Metadata-Version, Name or Version header, when Name or Version
// has a control character that Parse removes, or when Dynamic names one of
// these headers. pypa/packaging rejects all three. Before, the first of two
// Name headers was used, and the second was dropped with no error.
//
// Parse removes a control character such as NUL, ESC or DEL from a header
// value (see isStrippedFromHeader). So without this check, "fo\x00o" was
// read as the Name "foo", but pip and importlib.metadata read "fo\x00o".
//
// It checks the Dynamic values that Parse stores, after getAllHeaderValues
// removes the control characters. So "Na\x00me" is "Name" for the check too.
func checkHeaders(msg *mail.Message) error {
	for _, h := range []string{"Metadata-Version", "Name", "Version"} {
		if n := len(msg.Header[h]); n > 1 {
			return fmt.Errorf("%w: %d %s headers", ErrInvalidMetadata, n, h)
		}
	}
	for _, h := range []string{"Name", "Version"} {
		for _, v := range msg.Header[h] {
			if strings.IndexFunc(v, isStrippedFromHeader) >= 0 {
				return fmt.Errorf("%w: %s %s has a control character", ErrInvalidMetadata, h, errtext.Quote(v))
			}
		}
	}
	for _, d := range getAllHeaderValues(msg, "Dynamic") {
		switch strings.ToLower(d) {
		case "metadata-version", "name", "version":
			return fmt.Errorf("%w: Dynamic must not name %s", ErrInvalidMetadata, errtext.Quote(d))
		}
	}
	return nil
}

// checkNameVersion returns an error that wraps ErrInvalidMetadata when name
// is not a valid project name (PEP 508), or version is not a valid PEP 440
// version. An empty value is an error too.
func checkNameVersion(name, ver string) error {
	if packagename.Validate(name) != nil {
		return fmt.Errorf("%w: Name %s is not a valid project name", ErrInvalidMetadata, errtext.Quote(name))
	}
	if _, err := version.Parse(ver); err != nil {
		return fmt.Errorf("%w: Version %s is not a valid version: %w", ErrInvalidMetadata, errtext.Quote(ver), err)
	}
	return nil
}

func (bd *BaseDistribution) GetName() string {
	return bd.Name
}

func (bd *BaseDistribution) GetVersion() string {
	return bd.Version
}

// TODO: remember to implement this for other distributions if they need something more specific (e.g. Wheels)
func (bd *BaseDistribution) GetPythonVersion() string {
	return ""
}

func (bd *BaseDistribution) setJSONValue(fieldName string, value interface{}) error {
	v := reflect.ValueOf(bd).Elem()
	for i := 0; i < v.NumField(); i++ {
		fieldInfo := v.Type().Field(i)
		jsonTag := fieldInfo.Tag.Get("json")
		if jsonTag == fieldName {
			fieldVal := v.Field(i)
			if !fieldVal.CanSet() {
				return fmt.Errorf("cannot set field %s", fieldName)
			}

			fieldType := fieldVal.Type()
			val := reflect.ValueOf(value)
			if val.Type().ConvertibleTo(fieldType) {
				fieldVal.Set(val.Convert(fieldType))
			} else {
				return fmt.Errorf("provided value type didn't match object field type")
			}
			return nil
		}
	}
	return fmt.Errorf("no such json field: %s in object", fieldName)
}

func StructToMap(input interface{}) map[string][]string {
	result := make(map[string][]string)

	v := reflect.ValueOf(input)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	t := reflect.TypeOf(input)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		fieldName := v.Type().Field(i).Name
		fieldValue := v.Field(i)

		jsonTag := field.Tag.Get("json")
		if jsonTag != "" {
			fieldName = jsonTag
		}

		if fieldValue.Kind() == reflect.Struct {
			subMap := StructToMap(fieldValue.Interface())
			for subKey, subValue := range subMap {
				result[subKey] = subValue
			}
		} else {
			switch val := fieldValue.Interface().(type) {
			case string:
				result[fieldName] = []string{val}
			case []string:
				result[fieldName] = val
			default:
				result[fieldName] = []string{fmt.Sprintf("%v", val)}
			}
		}
	}

	return result
}

// SafeName converts an arbitrary string to a standard distribution name.
// Any runs of non-alphanumeric/. characters are replaced with a single '-'.
// Copied from pkg_resources.safe_name for compatibility with warehouse.
// See https://github.com/pypa/twine/issues/743.
func SafeName(name string) string {
	reg := regexp.MustCompile("[^A-Za-z0-9.]+")
	return reg.ReplaceAllString(name, "-")
}
