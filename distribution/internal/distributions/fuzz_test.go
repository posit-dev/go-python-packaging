// SPDX-License-Identifier: Apache-2.0 OR MIT

package distributions

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
)

// metadataSeeds are METADATA documents for the fuzz seed corpus.
var metadataSeeds = []string{
	"Metadata-Version: 2.4\nName: gppfixture-alpha\nVersion: 1.0.0\n" +
		"Classifier: Programming Language :: Python :: 3\n" +
		"Requires-Dist: gppfixture-shared>=1.0; python_version >= \"3.8\"\n" +
		"Provides-Extra: extra-one\nProject-URL: Homepage, https://example.invalid/a\n" +
		"License-Expression: MIT\nLicense-File: LICENSE.txt\nDynamic: requires-dist\n" +
		"\nFixture alpha description line one.\nLine two.\n",
	"Metadata-Version: 2.1\nName: pkg\nVersion: 0.1\nSummary: one\n" +
		"Description: first line\n        |second line\n        |third line\nKeywords: a,b,c\n",
	"Metadata-Version: 1.0\nName: old\nVersion: 1\nLicense: UNKNOWN\nPlatform: any\n",
	"Metadata-Version: 1.2\r\nName: crlf\r\nVersion: 2.0\r\nRequires-Python: >=3.6\r\n\r\nbody\r\n",
	"Metadata-Version: 2.5\nName: n\nVersion: 1\nImport-Name: n\nImport-Namespace: ns\n\n",
	"Metadata-Version: 2.2\nName: latin\nVersion: 1\nAuthor: J\xf6rg\n\n",
	"Metadata-Version: 9.9\nName: future\nVersion: 1\n\n",
	"Name: no-version-header\nVersion: 1\n\n",
	"Metadata-Version: 2.1\nName: no-colon-line\nnot a header\n\n",
	"\ufeffMetadata-Version: 2.1\nName: bom\nVersion: 1\n\n",
}

func FuzzParseMetadata(f *testing.F) {
	fuzzseed.AddBytes(f, metadataSeeds...)
	f.Add([]byte("Metadata-Version: 2.1\nName: big\n" + strings.Repeat("Requires-Dist: a\n", 5000) + "\n"))
	f.Add([]byte("Metadata-Version: 2.1\nSummary: " + strings.Repeat("x", 1<<16) + "\n\n"))
	f.Add([]byte("Metadata-Version: 2.1\nSummary: x\n" + strings.Repeat(" folded\n", 5000) + "\n"))

	f.Fuzz(func(t *testing.T, in []byte) {
		var bd BaseDistribution
		start := time.Now()
		err := bd.Parse(in)
		fuzzseed.Within(t, start, string(in))
		if err != nil {
			return
		}
		if _, ok := HeaderAttrs[bd.MetadataVersion]; !ok {
			t.Fatalf("Parse(%q) returned no error with unknown Metadata-Version %q", in, bd.MetadataVersion)
		}
		for k, vs := range StructToMap(bd) {
			for _, v := range vs {
				if !utf8.ValidString(v) {
					t.Fatalf("Parse(%q) gave field %s an invalid UTF-8 value %q", in, k, v)
				}
			}
		}
	})
}
