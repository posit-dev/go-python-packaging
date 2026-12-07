// SPDX-License-Identifier: Apache-2.0 OR MIT

package distribution_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	distribution "github.com/posit-dev/go-python-packaging/distribution"
	"github.com/posit-dev/go-python-packaging/internal/fuzzseed"
)

// FuzzParseWheelMetadata puts the fuzzed bytes in a wheel's METADATA file
// and parses the wheel through the public entry point.
func FuzzParseWheelMetadata(f *testing.F) {
	fuzzseed.Add(f,
		"Metadata-Version: 2.4\nName: fz\nVersion: 1.0\nRequires-Dist: a>=1; python_version >= \"3.8\"\n\nbody\n",
		"Metadata-Version: 2.1\r\nName: fz\r\nVersion: 1.0\r\n\r\n",
		"Metadata-Version: 1.0\nName: fz\nVersion: 1\nAuthor: J\xf6rg\n",
		"Metadata-Version: 9.9\nName: fz\n\n",
	)
	f.Add("Metadata-Version: 2.1\nName: fz\n" + strings.Repeat("Classifier: x\n", 5000) + "\n")

	f.Fuzz(func(t *testing.T, metadata string) {
		path := filepath.Join(t.TempDir(), "fz-1.0-py3-none-any.whl")
		writeWheelFixture(t, path, []fixtureEntry{
			{name: "fz-1.0.dist-info/METADATA", contents: metadata},
			{name: "fz-1.0.dist-info/WHEEL", contents: "Wheel-Version: 1.0\nTag: py3-none-any\n"},
		})
		start := time.Now()
		pkgs, err := distribution.Parse(path)
		fuzzseed.Within(t, start, metadata)
		if err != nil {
			if pkgs != nil {
				t.Fatalf("Parse returned packages and an error: %v", err)
			}
			return
		}
		if len(pkgs) != 1 || pkgs[0] == nil {
			t.Fatalf("Parse of one wheel returned %d packages and no error", len(pkgs))
		}
		_ = pkgs[0].MetadataMap()
	})
}
