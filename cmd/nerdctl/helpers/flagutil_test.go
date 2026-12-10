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

package helpers

import (
	"testing"

	"gotest.tools/v3/assert"
)

// TestParseLogDriverBinaries covers the `<driver>=<binary>` pairs accepted by
// the hidden `--log-driver-binaries` flag and by $NERDCTL_LOG_DRIVER_BINARIES.
func TestParseLogDriverBinaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		values   []string
		expected map[string]string
	}{
		{
			name:     "no value",
			values:   nil,
			expected: map[string]string{},
		},
		{
			name:     "single driver",
			values:   []string{"json-file=nerdctl-json-logger"},
			expected: map[string]string{"json-file": "nerdctl-json-logger"},
		},
		{
			name:   "several drivers",
			values: []string{"json-file=/usr/local/bin/nerdctl-json-logger", "fluentd=/usr/local/bin/nerdctl-fluentd-logger"},
			expected: map[string]string{
				"json-file": "/usr/local/bin/nerdctl-json-logger",
				"fluentd":   "/usr/local/bin/nerdctl-fluentd-logger",
			},
		},
		{
			name:     "value may contain an equals sign",
			values:   []string{"json-file=/usr/local/bin/logger?opt=value"},
			expected: map[string]string{"json-file": "/usr/local/bin/logger?opt=value"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			binaries, err := parseLogDriverBinaries(tc.values)
			assert.NilError(t, err)
			assert.DeepEqual(t, binaries, tc.expected)
		})
	}

	for _, value := range []string{"json-file", "=nerdctl-json-logger", "json-file=", ""} {
		t.Run("invalid "+value, func(t *testing.T) {
			t.Parallel()

			_, err := parseLogDriverBinaries([]string{value})
			assert.ErrorContains(t, err, "expected <driver>=<binary>")
		})
	}
}
