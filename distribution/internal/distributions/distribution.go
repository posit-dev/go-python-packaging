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
	"fmt"
	"net/mail"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/posit-dev/go-python-packaging/distribution/internal/archiver"
	"github.com/posit-dev/go-python-packaging/internal/errtext"
	"golang.org/x/text/encoding/charmap"
)

// parse reads the headers of a METADATA or PKG-INFO file, and returns them
// with the body: the text after the empty line that ends the headers. The
// errors of net/mail and net/textproto show the bad line in full, so parse
// cuts their text (see cutError).
//
// The body is a substring of data, not a copy. net/mail gets only the header
// block. Before, the body went through net/mail, io.ReadAll and a conversion
// to string, so 60 MiB of description used about 250 MB of heap at its peak.
func parse(data string, limits Limits) (msg *mail.Message, body string, err error) {
	headerEnd, err := checkHeaderLimits(data, limits)
	if err != nil {
		return nil, "", err
	}
	msg, err = mail.ReadMessage(strings.NewReader(data[:headerEnd]))
	if err != nil {
		return nil, "", cutError{err}
	}
	return msg, data[headerEnd:], nil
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
	// MaxDecompressedSize is the most data that one pass over a tar archive
	// decompresses. See archiver.DefaultMaxDecompressedSize.
	MaxDecompressedSize uint64
	// MaxEntries is the most entries in an archive. See
	// archiver.DefaultMaxEntries.
	MaxEntries uint64
	// MaxHeaders is the maximum number of headers. See DefaultMaxHeaders.
	MaxHeaders uint64
	// MaxHeaderLen is the maximum length of a header other than
	// Description. See DefaultMaxHeaderLen.
	MaxHeaderLen uint64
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

// checkHeaderLimits returns an error that wraps archiver.ErrTooLarge when the
// header block of data has more than limits.MaxHeaders headers, or a header
// other than Description that is longer than limits.MaxHeaderLen. The block
// ends at the first empty line, and a line that starts with a space or a tab
// continues the header before it. It reads data once and allocates nothing,
// so it stops before net/mail builds the headers.
//
// headerEnd is the index in data where the body starts: after the empty line
// that ends the header block, or len(data) when there is no such line. This
// is where net/textproto stops.
func checkHeaderLimits(data string, limits Limits) (headerEnd int, err error) {
	var headers, size uint64
	var name string
	for rest := data; rest != ""; {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		if line == "" || line == "\r" {
			return len(data) - len(rest), nil // the end of the header block
		}
		if line[0] == ' ' || line[0] == '\t' {
			size += uint64(len(line))
		} else {
			headers++
			if headers > limits.MaxHeaders {
				return 0, fmt.Errorf("%w: metadata has more than %d headers", archiver.ErrTooLarge, limits.MaxHeaders)
			}
			name, _, _ = strings.Cut(line, ":")
			size = uint64(len(line))
		}
		if size > limits.MaxHeaderLen && !strings.EqualFold(strings.TrimSpace(name), "Description") {
			return 0, fmt.Errorf("%w: metadata header %s is over %d bytes", archiver.ErrTooLarge, errtext.Quote(name), limits.MaxHeaderLen)
		}
	}
	return len(data), nil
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

func mustDecode(value any) (string, error) {
	switch v := value.(type) {
	case []byte:
		// First try to decode as utf-8
		utfStr := string(v)
		for _, runeValue := range utfStr {
			if runeValue == 0xfffd { // unicode replacement character
				// if utf-8 fails, try decoding as latin1
				latin1Decoder := charmap.ISO8859_1.NewDecoder()
				decoded, err := latin1Decoder.String(utfStr)
				if err != nil {
					return "", err
				}
				return decoded, nil
			}
		}
		return utfStr, nil
	case string:
		return v, nil
	default:
		return "", fmt.Errorf("unsupported type: %T", v)
	}
}

// collapseLeadingWS normalizes the whitespace of a header value. For Description
// and License, it keeps the lines and removes an indent of 8 spaces from each
// one. For other headers, it replaces each run of whitespace other than "\n"
// with one space, and removes it at the start and the end.
//
// It builds the result in one pass, with one allocation. Before, it made a
// slice element for each word or line, and then joined them: a value of 30
// million words used 1.63 GB.
func collapseLeadingWS(header, txt string) string {
	var b strings.Builder
	if strings.EqualFold(header, "description") || strings.EqualFold(header, "license") { // preserve newlines
		txt = strings.TrimSpace(txt)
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

	headerAttrs, err := bd.GetHeaderAttrs()
	if err != nil {
		return err
	}

	for _, headerAttr := range headerAttrs {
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

	// io.ReadAll of the body always returned a slice that was not nil, so
	// the description was always set, also to "".
	return bd.setJSONValue("description", body)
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

// Convert an arbitrary string to a standard distribution name.
// Any runs of non-alphanumeric/. characters are replaced with a single '-'.
// Copied from pkg_resources.safe_name for compatibility with warehouse.
// See https://github.com/pypa/twine/issues/743.
func SafeName(name string) string {
	reg := regexp.MustCompile("[^A-Za-z0-9.]+")
	return reg.ReplaceAllString(name, "-")
}
