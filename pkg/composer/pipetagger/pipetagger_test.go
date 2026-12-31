/*
   Copyright The containerd Authors.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package pipetagger

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
)

// Regression test for https://github.com/containerd/nerdctl/issues/3370
func TestPipeTaggerRunLongLine(t *testing.T) {
	long := strings.Repeat("x", 4*bufio.MaxScanTokenSize)
	input := "before\n" + long + "\nafter\nno newline at EOF"

	testCases := []struct {
		name  string
		width int
	}{
		{name: "with prefix", width: 5},
		{name: "without prefix", width: -1},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			tagger := New(&out, strings.NewReader(input), "foo", tc.width, true)
			assert.NilError(t, tagger.Run())

			var prefix string
			if tc.width >= 0 {
				prefix = tagger.color.Sprint("foo") + "  |"
			}
			var expected strings.Builder
			for _, line := range []string{"before", long, "after", "no newline at EOF"} {
				expected.WriteString(prefix + line + "\n")
			}
			// Not assert.Equal, which would print the long line on failure.
			assert.Assert(t, out.String() == expected.String(), "got %d bytes, expected %d", out.Len(), expected.Len())
		})
	}
}
