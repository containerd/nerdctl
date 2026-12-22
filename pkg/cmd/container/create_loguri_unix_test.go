//go:build unix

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

package container

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"gotest.tools/v3/assert"

	"github.com/containerd/nerdctl/v2/pkg/api/types"
	"github.com/containerd/nerdctl/v2/pkg/logging"
)

// TestResolveLogBinary covers the lookup of the external logging binary: it is
// used when it can be found, and nerdctl falls back to its own executable
// otherwise.
func TestResolveLogBinary(t *testing.T) {
	// Not parallel: t.Setenv is used to exercise the $PATH lookup.
	loggerDir := t.TempDir()
	loggerPath := filepath.Join(loggerDir, "nerdctl-json-logger")
	assert.NilError(t, os.WriteFile(loggerPath, []byte("#!/bin/sh\n"), 0o755))

	notExecutablePath := filepath.Join(t.TempDir(), "nerdctl-json-logger-not-executable")
	assert.NilError(t, os.WriteFile(notExecutablePath, []byte("#!/bin/sh\n"), 0o644))

	t.Setenv("PATH", loggerDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	const selfExe = "/usr/bin/nerdctl"
	tests := []struct {
		name      string
		logBinary string
		expected  string
	}{
		{
			name:      "unset falls back to nerdctl itself",
			logBinary: "",
			expected:  "",
		},
		{
			name:      "absolute path is used",
			logBinary: loggerPath,
			expected:  loggerPath,
		},
		{
			name:      "name is looked up in PATH",
			logBinary: filepath.Base(loggerPath),
			expected:  loggerPath,
		},
		{
			name:      "missing binary falls back to nerdctl itself",
			logBinary: filepath.Join(t.TempDir(), "does-not-exist"),
			expected:  "",
		},
		{
			name:      "non executable binary falls back to nerdctl itself",
			logBinary: notExecutablePath,
			expected:  "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, resolveLogBinary(tc.logBinary, selfExe), tc.expected)
		})
	}
}

func TestGenerateLogURI(t *testing.T) {
	t.Parallel()

	const dataStore = "/var/lib/nerdctl/1935db59"

	t.Run("falls back to the nerdctl executable", func(t *testing.T) {
		t.Parallel()

		u, err := GenerateLogURI(dataStore, "")
		assert.NilError(t, err)
		selfExe, err := os.Executable()
		assert.NilError(t, err)
		assert.Equal(t, u.Scheme, "binary")
		assert.Equal(t, u.Path, filepath.ToSlash(filepath.Clean(selfExe)))
		assert.Equal(t, u.Query().Get(logging.MagicArgv1), dataStore)
	})

	t.Run("uses the external logging binary", func(t *testing.T) {
		t.Parallel()

		loggerPath := filepath.Join(t.TempDir(), "nerdctl-json-logger")
		assert.NilError(t, os.WriteFile(loggerPath, []byte("#!/bin/sh\n"), 0o755))

		u, err := GenerateLogURI(dataStore, loggerPath)
		assert.NilError(t, err)
		assert.Equal(t, u.Scheme, "binary")
		assert.Equal(t, u.Path, loggerPath)
		assert.Equal(t, u.Query().Get(logging.MagicArgv1), dataStore)
	})
}

// TestGenerateLogConfigLogDriverBinaries covers the per-driver lookup of the
// external logging binary: only drivers mapped in `log_driver_binaries` use the
// configured binary, everything else keeps using nerdctl itself.
func TestGenerateLogConfigLogDriverBinaries(t *testing.T) {
	// Not parallel: the log config is written under the data store.
	dataStore := t.TempDir()

	loggerPath := filepath.Join(t.TempDir(), "nerdctl-json-logger")
	assert.NilError(t, os.WriteFile(loggerPath, []byte("#!/bin/sh\n"), 0o755))

	selfExe, err := os.Executable()
	assert.NilError(t, err)

	tests := []struct {
		name      string
		logDriver string
		binaries  map[string]string
		expected  string
	}{
		{
			name:      "mapped driver uses the external binary",
			logDriver: "json-file",
			binaries:  map[string]string{"json-file": loggerPath},
			expected:  loggerPath,
		},
		{
			name:      "another driver may be mapped to another binary",
			logDriver: "json-file",
			binaries:  map[string]string{"fluentd": loggerPath},
			expected:  filepath.ToSlash(filepath.Clean(selfExe)),
		},
		{
			name:      "unmapped driver falls back to nerdctl itself",
			logDriver: "json-file",
			binaries:  map[string]string{},
			expected:  filepath.ToSlash(filepath.Clean(selfExe)),
		},
	}

	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logConfig, err := generateLogConfig(dataStore, fmt.Sprintf("test-container-%d", i), types.ContainerCreateOptions{
				LogDriver: tc.logDriver,
				GOptions: types.GlobalCommandOptions{
					Namespace:         "default",
					LogDriverBinaries: tc.binaries,
				},
			})
			assert.NilError(t, err)
			assert.Equal(t, logConfig.Driver, tc.logDriver)

			u, err := url.Parse(logConfig.LogURI)
			assert.NilError(t, err)
			assert.Equal(t, u.Scheme, "binary")
			assert.Equal(t, u.Path, tc.expected)
			assert.Equal(t, u.Query().Get(logging.MagicArgv1), dataStore)
		})
	}

	t.Run("URI log drivers are left untouched", func(t *testing.T) {
		const logURI = "binary:///usr/local/bin/other-logger?_NERDCTL_INTERNAL_LOGGING=/var/lib/nerdctl/1935db59"
		logConfig, err := generateLogConfig(dataStore, "test-container-uri", types.ContainerCreateOptions{
			LogDriver: logURI,
			GOptions: types.GlobalCommandOptions{
				Namespace:         "default",
				LogDriverBinaries: map[string]string{"json-file": loggerPath},
			},
		})
		assert.NilError(t, err)
		assert.Equal(t, logConfig.LogURI, logURI)
	})
}
