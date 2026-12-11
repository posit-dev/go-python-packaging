// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"io"
	"net/mail"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parse takes the body as a substring of the data, after the header block
// that headerBlock finds. Before, it read the body from net/mail. For a file
// whose header lines are all headers, with "\n" or "\r\n" line breaks, the
// two give the same headers and the same body.
func TestParse_BodyIsSameAsNetMail(t *testing.T) {
	inputs := []string{
		"Name: foo\nVersion: 1.0\n\nbody\n",
		"Name: foo\r\nVersion: 1.0\r\n\r\nbody\r\nmore\r\n",
		"Name: foo\nVersion: 1.0\n",           // no empty line, no body
		"Name: foo\nVersion: 1.0",             // no line break at the end
		"Name: foo\nVersion: 1.0\n\n",         // an empty body
		"Name: foo\nVersion: 1.0\n\n\n\nbody", // empty lines start the body
		"Name: foo\nDescription: one\n  two\n\tthree\n\nbody\n\nName: bar\n",
		"Name: foo\n\r\nbody after a CR line\n",
	}
	for _, in := range inputs {
		t.Run(in, func(t *testing.T) {
			want, err := mail.ReadMessage(strings.NewReader(in))
			require.NoError(t, err)
			wantBody, err := io.ReadAll(want.Body)
			require.NoError(t, err)

			got, gotBody, err := parse(in, DefaultLimits())
			require.NoError(t, err)
			assert.Equal(t, want.Header, got.Header)
			assert.Equal(t, string(wantBody), gotBody)
		})
	}
}

// parse finds the headers and the body as Python's email parser (policy
// compat32) does, which pip, importlib.metadata and packaging use. The want
// values are the output of Python 3.9's email.parser.Parser for each input.
// net/mail unfolds a folded value, as it did before.
func TestParse_SameAsPythonEmailParser(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		headers map[string]string
		body    string
	}{
		{
			name:    "a lone CR ends a line",
			in:      "Name: foo\nSummary: x\rRequires-Dist: evil\n\nbody",
			headers: map[string]string{"Name": "foo", "Summary": "x", "Requires-Dist": "evil"},
			body:    "body",
		},
		{
			name:    "a lone CR line ends the headers",
			in:      "Name: foo\r\rbody",
			headers: map[string]string{"Name": "foo"},
			body:    "body",
		},
		{
			name:    "a lone CR ends a continuation line",
			in:      "Name: foo\n\tcont\rmore\n\nb",
			headers: map[string]string{"Name": "foo cont"},
			body:    "more\n\nb",
		},
		{
			name:    "a space before the colon starts the body",
			in:      "Name: foo\nX : y\nRequires-Dist: evil\n",
			headers: map[string]string{"Name": "foo"},
			body:    "X : y\nRequires-Dist: evil\n",
		},
		{
			name:    "Description with a space before the colon starts the body",
			in:      "Name: foo\nDescription : long\nRequires-Dist: evil\n",
			headers: map[string]string{"Name": "foo"},
			body:    "Description : long\nRequires-Dist: evil\n",
		},
		{
			name:    "a line with no colon starts the body",
			in:      "Name: foo\ngarbage\nVersion: 1\n",
			headers: map[string]string{"Name": "foo"},
			body:    "garbage\nVersion: 1\n",
		},
		{
			name:    "a name that is not ASCII starts the body",
			in:      "Name: foo\nNäme: x\n\nbody",
			headers: map[string]string{"Name": "foo"},
			body:    "Näme: x\n\nbody",
		},
		{
			name:    "a first line that is a continuation is skipped",
			in:      " cont\nName: foo\n\nbody",
			headers: map[string]string{"Name": "foo"},
			body:    "body",
		},
		{
			name:    "a first From line is skipped",
			in:      "From x\nName: foo\n\nb",
			headers: map[string]string{"Name": "foo"},
			body:    "b",
		},
		{
			name:    "a From line between headers is skipped",
			in:      "Name: foo\nFrom x\nVersion: 1\n\nb",
			headers: map[string]string{"Name": "foo", "Version": "1"},
			body:    "b",
		},
		{
			name:    "a last From line starts the body",
			in:      "Name: foo\nFrom x\n\nb",
			headers: map[string]string{"Name": "foo"},
			body:    "From x\nb",
		},
		{
			name:    "a last From line with no line break",
			in:      "Name: foo\nFrom x",
			headers: map[string]string{"Name": "foo"},
			body:    "From x",
		},
		{
			name:    "only a From line",
			in:      "From x\n\nb",
			headers: map[string]string{},
			body:    "b",
		},
		{
			name:    "a line that starts with a colon is skipped",
			in:      "Name: foo\n:bad\nVersion: 1\n\nb",
			headers: map[string]string{"Name": "foo", "Version": "1"},
			body:    "b",
		},
		{
			name:    "CRLF",
			in:      "Name: foo\r\nVersion: 1\r\n\r\nbody\r\n",
			headers: map[string]string{"Name": "foo", "Version": "1"},
			body:    "body\r\n",
		},
		{
			name:    "folded value",
			in:      "Name: foo\n Folded\n\tmore\n\nb",
			headers: map[string]string{"Name": "foo Folded more"},
			body:    "b",
		},
		{
			name:    "no line break at the end",
			in:      "Name: foo\nVersion: 1",
			headers: map[string]string{"Name": "foo", "Version": "1"},
			body:    "",
		},
		{
			name:    "empty lines after the first start the body",
			in:      "Name: foo\n\n\n\nbody",
			headers: map[string]string{"Name": "foo"},
			body:    "\n\nbody",
		},
		{
			name:    "no headers",
			in:      "\nbody",
			headers: map[string]string{},
			body:    "body",
		},
		{
			name:    "a first line that is not a header",
			in:      "garbage\nName: foo\n",
			headers: map[string]string{},
			body:    "garbage\nName: foo\n",
		},
		{
			name:    "empty",
			in:      "",
			headers: map[string]string{},
			body:    "",
		},
		// Python skips a continuation line when no header is open.
		{
			name:    "a continuation after a From line between headers",
			in:      "Name: foo\nFrom x\n bar\nVersion: 1\n\nb",
			headers: map[string]string{"Name": "foo", "Version": "1"},
			body:    "b",
		},
		{
			name:    "a continuation after a From line that is not last",
			in:      "Name: foo\nFrom x\n bar\n\nb",
			headers: map[string]string{"Name": "foo"},
			body:    "b",
		},
		{
			name:    "a continuation after a first From line",
			in:      "From x\n cont\nName: foo\n\nb",
			headers: map[string]string{"Name": "foo"},
			body:    "b",
		},
		{
			name:    "two continuation lines at the start",
			in:      " a\n b\nName: foo\n\nb",
			headers: map[string]string{"Name": "foo"},
			body:    "b",
		},
		{
			name:    "a continuation after a line that starts with a colon",
			in:      "Name: foo\n:bad\n cont\nVersion: 1\n\nb",
			headers: map[string]string{"Name": "foo", "Version": "1"},
			body:    "b",
		},
		// A line that starts with ":" is skipped, also when it is the only
		// header line.
		{
			name:    "only a colon",
			in:      ":",
			headers: map[string]string{},
			body:    "",
		},
		{
			name:    "only a line with no name",
			in:      ": x\n\nbody",
			headers: map[string]string{},
			body:    "body",
		},
		// A last line of only whitespace, with no line break, continues the
		// header. net/mail unfolds it to one space, and
		// parseWithLimits trims it (see TestParse_DependenciesSameAsPip).
		{
			name:    "a whitespace continuation at the end",
			in:      "Name: foo\nRequires-Dist: evil\n ",
			headers: map[string]string{"Name": "foo", "Requires-Dist": "evil "},
			body:    "",
		},
		{
			name:    "a tab continuation at the end",
			in:      "Name: foo\nRequires-Dist: evil\n\t",
			headers: map[string]string{"Name": "foo", "Requires-Dist": "evil "},
			body:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, body, err := parse(tt.in, DefaultLimits())
			require.NoError(t, err)
			got := map[string]string{}
			for k, v := range msg.Header {
				require.Len(t, v, 1, "header %q", k)
				got[k] = v[0]
			}
			assert.Equal(t, tt.headers, got)
			assert.Equal(t, tt.body, body)
		})
	}
}

// A file cannot hide a dependency from this module that pip sees, or show
// one that pip does not see.
func TestParse_DependenciesSameAsPip(t *testing.T) {
	const head = "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\n"
	tests := []struct {
		name string
		data string
		want []string
	}{
		{"lone CR before Requires-Dist", head + "Summary: x\rRequires-Dist: evil\n", []string{"evil"}},
		{"space before a colon ends the headers", head + "X : y\nRequires-Dist: evil\n", nil},
		// Python skips the continuation line, because the From line closes
		// the header. Before, the line gave "evil" a marker that is never
		// true.
		{"continuation after a From line", head + "Requires-Dist: evil\nFrom x\n ; python_version < '0'\n\nbody", []string{"evil"}},
		// Before, net/textproto dropped the last header.
		{"whitespace line at the end", head + "Requires-Dist: evil\n ", []string{"evil"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bd BaseDistribution
			require.NoError(t, bd.Parse([]byte(tt.data)))
			assert.Equal(t, tt.want, bd.RequiresDist)
		})
	}
}

// A continuation line after a From line is skipped, so it cannot make the
// header before the From line longer than MaxHeaderLen. Before, the limit
// counted it under "From x", and net/mail joined it to Summary.
func TestParse_ContinuationAfterFromLineHasTheLimit(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxHeaderLen = 40
	summary := strings.Repeat("s", 30)
	in := "Summary: " + summary
	for range 20 {
		in += "\nFrom x\n " + strings.Repeat("y", 30)
	}
	msg, _, err := parse(in+"\n\n", limits)
	require.NoError(t, err)
	assert.Equal(t, summary, msg.Header.Get("Summary"))
}

// The body is a substring of the data, so parse does not copy it.
func TestParse_BodyIsNotCopied(t *testing.T) {
	in := "Name: foo\nVersion: 1.0\n\n" + strings.Repeat("word ", 1<<20)
	_, body, err := parse(in, DefaultLimits())
	require.NoError(t, err)
	require.NotEmpty(t, body)
	assert.Equal(t, in[len(in)-len(body):], body)
	assert.Same(t, unsafe.StringData(in[len(in)-len(body):]), unsafe.StringData(body),
		"the body shares the memory of the data")
}

// descriptionText copies the body only when the rest of the file is more than
// the body and more than maxUnusedKept bytes. Then a short description does
// not keep large headers in memory, and a long one is not copied.
func TestDescriptionText(t *testing.T) {
	tests := []struct {
		name     string
		header   int // bytes of the file before the body
		body     int
		wantCopy bool
	}{
		{name: "a small file", header: 1000, body: 10},
		{name: "rest at maxUnusedKept", header: maxUnusedKept, body: 10},
		{name: "rest one byte over maxUnusedKept", header: maxUnusedKept + 1, body: 10, wantCopy: true},
		{name: "large headers and a 1-byte body", header: 60 << 20, body: 1, wantCopy: true},
		{name: "a body as large as the rest", header: 1 << 20, body: 1 << 20},
		{name: "a body larger than the rest", header: 1 << 20, body: 4 << 20},
		{name: "an empty body", header: 1 << 20, body: 0, wantCopy: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := strings.Repeat("h", tt.header) + strings.Repeat("b", tt.body)
			body := data[tt.header:]

			got := descriptionText(body, data)
			assert.Equal(t, body, got)
			// An empty string has no data to share, so only a body that is
			// not empty shows a copy.
			if tt.body > 0 {
				shared := unsafe.StringData(got) == unsafe.StringData(body)
				assert.Equal(t, !tt.wantCopy, shared, "the result shares the memory of the file")
			}
		})
	}
}
