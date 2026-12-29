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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gotest.tools/v3/assert"

	"github.com/containerd/nerdctl/mod/tigron/expect"
	"github.com/containerd/nerdctl/mod/tigron/require"
	"github.com/containerd/nerdctl/mod/tigron/test"
	"github.com/containerd/nerdctl/mod/tigron/tig"

	"github.com/containerd/nerdctl/v2/pkg/healthcheck"
	"github.com/containerd/nerdctl/v2/pkg/inspecttypes/dockercompat"
	"github.com/containerd/nerdctl/v2/pkg/rootlessutil"
	"github.com/containerd/nerdctl/v2/pkg/testutil"
	"github.com/containerd/nerdctl/v2/pkg/testutil/nerdtest"
)

func TestContainerHealthCheckBasic(t *testing.T) {
	testCase := nerdtest.Setup()

	// Docker CLI does not provide a standalone healthcheck command.
	testCase.Require = require.Not(nerdtest.Docker)

	// Skip systemd tests in rootless environment to bypass dbus permission issues
	if rootlessutil.IsRootless() {
		t.Skip("systemd healthcheck tests are skipped in rootless environment")
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "Container does not exist",
			Command:     test.Command("container", "healthcheck", "non-existent"),
			Expected:    test.Expects(1, []error{errors.New("no such container non-existent")}, nil),
		},
		{
			Description: "Missing health check config",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: test.Expects(1, []error{errors.New("container has no health check configured")}, nil),
		},
		{
			Description: "Basic health check success",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "45s",
					"--health-timeout", "30s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state to be present")
						assert.Equal(t, healthcheck.Healthy, h.Status)
						assert.Equal(t, 0, h.FailingStreak)
						assert.Assert(t, len(h.Log) > 0, "expected at least one health check log entry")
					}),
				}
			},
		},
		{
			Description: "Health check on stopped container",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "3s",
					testutil.CommonImage, "sleep", "2")
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
				helpers.Ensure("stop", data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: test.Expects(1, []error{errors.New("container is not running (status: stopped)")}, nil),
		},
		{
			Description: "Health check without task",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("create", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: test.Expects(1, []error{errors.New("failed to get container task: no running task found")}, nil),
		},
	}

	testCase.Run(t)
}

func TestContainerHealthCheckDefaults(t *testing.T) {
	testCase := nerdtest.Setup()

	// Docker CLI does not provide a standalone healthcheck command.
	testCase.Require = require.Not(nerdtest.Docker)

	// Skip systemd tests in rootless environment to bypass dbus permission issues
	if rootlessutil.IsRootless() {
		t.Skip("systemd healthcheck tests are skipped in rootless environment")
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "Health check applies default values when not explicitly set",
			Setup: func(data test.Data, helpers test.Helpers) {
				// Create container with only --health-cmd, no other health flags
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())

						// Parse the healthcheck config from container labels
						hcLabel := inspect.Config.Labels["nerdctl/healthcheck"]
						assert.Assert(t, hcLabel != "", "expected healthcheck label to be present")

						var hc healthcheck.Healthcheck
						err := json.Unmarshal([]byte(hcLabel), &hc)
						assert.NilError(t, err, "failed to parse healthcheck config")

						// Verify default values are applied
						assert.Equal(t, hc.Interval, 30*time.Second, "expected default interval of 30s")
						assert.Equal(t, hc.Timeout, 30*time.Second, "expected default timeout of 30s")
						assert.Equal(t, hc.Retries, 3, "expected default retries of 3")
						assert.Equal(t, hc.StartPeriod, 0*time.Second, "expected default start period of 0s")
						assert.Equal(t, hc.StartInterval, 5*time.Second, "expected default start interval of 5s")

						// Verify the command was set correctly
						assert.DeepEqual(t, hc.Test, []string{"CMD-SHELL", "echo healthy"})
					}),
				}
			},
		},
		{
			Description: "CLI flags override default values correctly",
			Setup: func(data test.Data, helpers test.Helpers) {
				// Create container with custom health flags that override defaults
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo custom",
					"--health-interval", "45s",
					"--health-timeout", "15s",
					"--health-retries", "5",
					"--health-start-period", "10s",
					"--health-start-interval", "3s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())

						// Parse the healthcheck config from container labels
						hcLabel := inspect.Config.Labels["nerdctl/healthcheck"]
						assert.Assert(t, hcLabel != "", "expected healthcheck label to be present")

						var hc healthcheck.Healthcheck
						err := json.Unmarshal([]byte(hcLabel), &hc)
						assert.NilError(t, err, "failed to parse healthcheck config")

						// Verify CLI overrides are applied (not defaults)
						assert.Equal(t, hc.Interval, 45*time.Second, "expected custom interval of 45s")
						assert.Equal(t, hc.Timeout, 15*time.Second, "expected custom timeout of 15s")
						assert.Equal(t, hc.Retries, 5, "expected custom retries of 5")
						assert.Equal(t, hc.StartPeriod, 10*time.Second, "expected custom start period of 10s")
						assert.Equal(t, hc.StartInterval, 3*time.Second, "expected custom start interval of 3s")

						// Verify the command was set correctly
						assert.DeepEqual(t, hc.Test, []string{"CMD-SHELL", "echo custom"})
					}),
				}
			},
		},
		{
			Description: "No defaults applied when no healthcheck is configured",
			Setup: func(data test.Data, helpers test.Helpers) {
				// Create container without any health flags
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())

						// Verify no healthcheck label is present
						hcLabel := inspect.Config.Labels["nerdctl/healthcheck"]
						assert.Equal(t, hcLabel, "", "expected no healthcheck label when no healthcheck is configured")

						// Verify no health state
						assert.Assert(t, inspect.State.Health == nil, "expected no health state when no healthcheck is configured")
					}),
				}
			},
		},
	}

	testCase.Run(t)
}

func TestContainerHealthCheckAdvance(t *testing.T) {
	testCase := nerdtest.Setup()

	// Docker CLI does not provide a standalone healthcheck command.
	testCase.Require = require.Not(nerdtest.Docker)

	// Skip systemd tests in rootless environment to bypass dbus permission issues
	if rootlessutil.IsRootless() {
		t.Skip("systemd healthcheck tests are skipped in rootless environment")
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "Health check timeout scenario",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "sleep 10",
					"--health-timeout", "2s",
					"--health-interval", "1s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Assert(t, h.FailingStreak >= 1, "expected at least one failing streak")
						assert.Assert(t, len(inspect.State.Health.Log) > 0, "expected health log to have entries")
						last := inspect.State.Health.Log[0]
						assert.Equal(t, -1, last.ExitCode)
					}),
				}
			},
		},
		{
			Description: "Health check failing streak behavior",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "exit 1",
					"--health-interval", "1s",
					"--health-retries", "2",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				// Run healthcheck twice to ensure failing streak
				for i := 0; i < 2; i++ {
					helpers.Ensure("container", "healthcheck", data.Identifier())
					time.Sleep(2 * time.Second)
				}
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Unhealthy)
						assert.Assert(t, h.FailingStreak >= 1, "expected atleast one FailingStreak")
					}),
				}
			},
		},
		{
			Description: "Health check with start period",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "exit 1",
					"--health-interval", "1s",
					"--health-start-period", "60s",
					"--health-retries", "2",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Starting)
						assert.Equal(t, h.FailingStreak, 0)
					}),
				}
			},
		},
		{
			Description: "Health check with invalid command",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "not-a-real-cmd",
					"--health-interval", "1s",
					"--health-retries", "1",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Unhealthy)
						assert.Assert(t, h.FailingStreak >= 1, "expected at least one failing streak")
					}),
				}
			},
		},
		{
			Description: "No healthcheck flag disables health status",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--no-healthcheck", testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						assert.Assert(t, inspect.State.Health == nil, "expected health to be nil with --no-healthcheck")
					}),
				}
			},
		},
		{
			Description: "Healthcheck using CMD-SHELL format",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo shell-format", "--health-interval", "1s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(_ string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Healthy)
						assert.Assert(t, len(h.Log) > 0)
						assert.Assert(t, strings.Contains(h.Log[0].Output, "shell-format"))
					}),
				}
			},
		},
		{
			Description: "Health check uses container environment variables",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--env", "MYVAR=test-value",
					"--health-cmd", "echo $MYVAR",
					"--health-interval", "1s",
					"--health-timeout", "1s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Healthy)
						assert.Assert(t, h.FailingStreak == 0)
						assert.Assert(t, strings.Contains(h.Log[0].Output, "test"), "expected health log output to contain 'test'")
					}),
				}
			},
		},
		{
			Description: "Health check respects container WorkingDir",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--workdir", "/tmp",
					"--health-cmd", "pwd",
					"--health-interval", "1s",
					"--health-timeout", "1s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Healthy)
						assert.Equal(t, h.FailingStreak, 0)
						assert.Assert(t, strings.Contains(h.Log[0].Output, "/tmp"), "expected health log output to contain '/tmp'")
					}),
				}
			},
		},
		{
			Description: "Healthcheck emits large output repeatedly",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "yes X | head -c 60000",
					"--health-interval", "1s", "--health-timeout", "2s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				for i := 0; i < 3; i++ {
					helpers.Ensure("container", "healthcheck", data.Identifier())
					time.Sleep(2 * time.Second)
				}
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(_ string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Healthy)
						assert.Assert(t, len(h.Log) >= 3, "expected at least 3 health log entries")
						for _, log := range h.Log {
							assert.Assert(t, len(log.Output) >= 1024, fmt.Sprintf("each output should be >= 1024 bytes, was: %s", log.Output))
						}
					}),
				}
			},
		},
		{
			Description: "Health log in inspect keeps only the latest 5 entries",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "exit 1",
					"--health-interval", "1s",
					"--health-retries", "1",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				for i := 0; i < 7; i++ {
					helpers.Ensure("container", "healthcheck", data.Identifier())
					time.Sleep(1 * time.Second)
				}
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(_ string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Unhealthy)
						assert.Assert(t, len(h.Log) <= 5, "expected health log to contain at most 5 entries")
					}),
				}
			},
		},
		{
			Description: "Healthcheck with large output gets truncated in health log",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "yes X | head -c 1048576", // 1MB output
					"--health-interval", "1s", "--health-timeout", "2s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(_ string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Healthy)
						assert.Equal(t, h.FailingStreak, 0)
						assert.Assert(t, len(h.Log) >= 1, "expected at least one log entry")
						output := h.Log[0].Output
						assert.Assert(t, strings.HasSuffix(output, "[truncated]"), "expected output to be truncated with '[truncated]'")
					}),
				}
			},
		},
		{
			Description: "Health status transitions from healthy to unhealthy after retries",
			Setup: func(data test.Data, helpers test.Helpers) {
				containerName := data.Identifier()
				helpers.Ensure("run", "-d", "--name", containerName,
					"--health-cmd", "exit 1",
					"--health-timeout", "10s",
					"--health-retries", "3",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				for i := 0; i < 4; i++ {
					helpers.Ensure("container", "healthcheck", data.Identifier())
					time.Sleep(2 * time.Second)
				}
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Unhealthy)
						assert.Assert(t, h.FailingStreak >= 3)
					}),
				}
			},
		},
		{
			Description: "Failed healthchecks in start-period do not change status",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "ls /foo || exit 1", "--health-retries", "2",
					"--health-start-period", "30s", // long enough to stay in "starting"
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				// Run healthcheck 3 times (should still be in start period)
				for i := 0; i < 3; i++ {
					helpers.Ensure("container", "healthcheck", data.Identifier())
					time.Sleep(1 * time.Second)
				}
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Starting)
						assert.Equal(t, h.FailingStreak, 0, "failing streak should not increase during start period")
					}),
				}
			},
		},
		{
			Description: "Successful healthcheck in start-period sets status to healthy",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "ls || exit 1", "--health-retries", "2",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				helpers.Ensure("container", "healthcheck", data.Identifier())
				time.Sleep(1 * time.Second)
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						assert.Equal(t, h.Status, healthcheck.Healthy, "expected healthy status even during start-period")
						assert.Equal(t, h.FailingStreak, 0)
					}),
				}
			},
		},
	}

	testCase.Run(t)
}

// TestContainerHealthCheckStartInterval checks the probe cadence around --health-start-interval.
func TestContainerHealthCheckStartInterval(t *testing.T) {
	testCase := nerdtest.Setup()

	// Docker CLI does not provide a standalone healthcheck command.
	testCase.Require = require.Not(nerdtest.Docker)

	// Skip systemd tests in rootless environment to bypass dbus permission issues
	if rootlessutil.IsRootless() {
		t.Skip("systemd healthcheck tests are skipped in rootless environment")
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "Scheduled check probes every start-interval during the start period",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "exit 1",
					"--health-interval", "60s",
					"--health-start-period", "30s",
					"--health-start-interval", "1s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				// No manual probe here: the timer-started check does all of them.
				time.Sleep(6 * time.Second)
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						h := inspect.State.Health
						debug, _ := json.MarshalIndent(h, "", "  ")
						t.Log(string(debug))
						assert.Assert(t, h != nil, "expected health state")
						// Failures inside the start period keep the status at starting.
						assert.Equal(t, h.Status, healthcheck.Starting)
						assert.Assert(t, len(h.Log) >= 3,
							"expected at least 3 probes within a few start intervals")
					}),
				}
			},
		},
		{
			Description: "Timer keeps ticking at health-interval",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "exit 1",
					"--health-interval", "30s",
					"--health-start-period", "30s",
					"--health-start-interval", "1s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				id := nerdtest.InspectContainer(helpers, data.Identifier()).ID
				return helpers.Custom("systemctl", "show", id+".timer", "-p", "TimersMonotonic")
			},
			Expected: test.Expects(0, nil, expect.Contains("OnUnitInactiveUSec=30s")),
		},
		{
			Description: "Manual healthcheck always runs one probe",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "true",
					"--health-interval", "60s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
				before := nerdtest.InspectContainer(helpers, data.Identifier()).State.Health
				n := 0
				if before != nil {
					n = len(before.Log)
				}
				data.Labels().Set("before", strconv.Itoa(n))
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				helpers.Ensure("container", "healthcheck", data.Identifier())
				return helpers.Command("container", "healthcheck", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						assert.Assert(t, !strings.Contains(stdout, "skipping"), "expected no skipped probe")
						before, err := strconv.Atoi(data.Labels().Get("before"))
						assert.NilError(t, err)
						h := nerdtest.InspectContainer(helpers, data.Identifier()).State.Health
						assert.Assert(t, h != nil, "expected health state")
						assert.Assert(t, len(h.Log) >= before+2,
							"expected both manual runs to add a log entry, had %d before and %d after", before, len(h.Log))
					}),
				}
			},
		},
	}

	testCase.Run(t)
}

func TestHealthCheck_SystemdIntegration_Basic(t *testing.T) {
	testCase := nerdtest.Setup()
	testCase.Require = require.Not(nerdtest.Docker)
	// Skip systemd tests in rootless environment to bypass dbus permission issues
	if rootlessutil.IsRootless() {
		t.Skip("systemd healthcheck tests are skipped in rootless environment")
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "Basic healthy container with systemd-triggered healthcheck",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "2s",
					testutil.CommonImage, "sleep", "30")
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				// Ensure proper cleanup of systemd units
				helpers.Anyhow("stop", data.Identifier())
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						var h *healthcheck.Health

						// Poll up to 5 times for health status
						maxAttempts := 5
						var finalStatus string

						for i := 0; i < maxAttempts; i++ {
							inspect := nerdtest.InspectContainer(helpers, data.Identifier())
							h = inspect.State.Health

							assert.Assert(t, h != nil, "expected health state to be present")
							finalStatus = h.Status

							// If healthy, break and pass the test
							if finalStatus == "healthy" {
								t.Log(fmt.Sprintf("Container became healthy on attempt %d/%d", i+1, maxAttempts))
								break
							}

							// If unhealthy, fail immediately
							if finalStatus == "unhealthy" {
								assert.Assert(t, false, fmt.Sprintf("Container became unhealthy on attempt %d/%d, status: %s", i+1, maxAttempts, finalStatus))
								return
							}

							// If not the last attempt, wait before retrying
							if i < maxAttempts-1 {
								t.Log(fmt.Sprintf("Attempt %d/%d: status is '%s', waiting 1 second before retry", i+1, maxAttempts, finalStatus))
								time.Sleep(1 * time.Second)
							}
						}

						if finalStatus != "healthy" {
							assert.Assert(t, false, fmt.Sprintf("Container did not become healthy after %d attempts, final status: %s", maxAttempts, finalStatus))
							return
						}

						assert.Assert(t, len(h.Log) > 0, "expected at least one health check log entry")
					}),
				}
			},
		},
		{
			Description: "Kill stops healthcheck execution and cleans up systemd timer",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "1s",
					testutil.CommonImage, "sleep", "30")
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
				helpers.Ensure("kill", data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				// Container is already killed, just remove it
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: expect.ExitCodeNoCheck,
					Output: func(stdout string, t tig.T) {
						// Get container info for verification
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						containerID := inspect.ID
						h := inspect.State.Health

						// Verify health state and logs exist
						assert.Assert(t, h != nil, "expected health state to be present")
						assert.Assert(t, len(h.Log) > 0, "expected at least one health check log entry")

						// Ensure systemd timers are removed
						result := helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
						result.Run(&test.Expected{
							ExitCode: expect.ExitCodeNoCheck,
							Output: func(stdout string, _ tig.T) {
								assert.Assert(t, !strings.Contains(stdout, containerID),
									"expected nerdctl healthcheck timer for container ID %s to be removed after container stop", containerID)
							},
						})
					},
				}
			},
		},
		{
			Description: "Remove cleans up systemd timer",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "1s",
					testutil.CommonImage, "sleep", "30")
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
				helpers.Ensure("rm", "-f", data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				// Container is already removed, no cleanup needed
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: expect.ExitCodeNoCheck,
					Output: func(stdout string, t tig.T) {
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						containerID := inspect.ID

						// Check systemd timers to ensure cleanup
						result := helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
						result.Run(&test.Expected{
							ExitCode: expect.ExitCodeNoCheck,
							Output: func(stdout string, _ tig.T) {
								// Verify systemd timer has been cleaned up by checking systemctl output
								// We check that no timer contains our test identifier
								assert.Assert(t, !strings.Contains(stdout, containerID),
									"expected nerdctl healthcheck timer for container ID %s to be removed after container removal", containerID)
							},
						})
					},
				}
			},
		},
		{
			Description: "Stop cleans up systemd timer",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "1s",
					testutil.CommonImage, "sleep", "30")
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
				helpers.Ensure("stop", data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				// Container is already stopped, just remove it
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: expect.ExitCodeNoCheck,
					Output: func(stdout string, t tig.T) {
						// Get container info for verification
						inspect := nerdtest.InspectContainer(helpers, data.Identifier())
						containerID := inspect.ID

						// Ensure systemd timers are removed
						result := helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
						result.Run(&test.Expected{
							ExitCode: expect.ExitCodeNoCheck,
							Output: func(stdout string, _ tig.T) {
								assert.Assert(t, !strings.Contains(stdout, containerID),
									"expected nerdctl healthcheck timer for container ID %s to be removed after container stop", containerID)
							},
						})
					},
				}
			},
		},
	}
	testCase.Run(t)
}

// TestHealthCheck_StopDoesNotWaitOnCleanup checks that stop returns once the
// healthcheck cleanup is done, well within the 3 seconds the cleanup allows its
// systemd calls.
func TestHealthCheck_StopDoesNotWaitOnCleanup(t *testing.T) {
	testCase := nerdtest.Setup()

	testCase.SubTests = []*test.Case{
		{
			Description: "--no-healthcheck",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(), "--no-healthcheck",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				cmd := helpers.Command("stop", "--time=0", data.Identifier())
				cmd.WithTimeout(2 * time.Second)
				return cmd
			},
			Expected: test.Expects(expect.ExitCodeSuccess, nil, nil),
		},
		{
			Description: "--health-cmd",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy", "--health-interval", "1s",
					testutil.CommonImage, "sleep", nerdtest.Infinity)
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				cmd := helpers.Command("stop", "--time=0", data.Identifier())
				cmd.WithTimeout(2 * time.Second)
				return cmd
			},
			Expected: test.Expects(expect.ExitCodeSuccess, nil, nil),
		},
	}
	testCase.Run(t)
}

func TestHealthCheck_GlobalFlags(t *testing.T) {
	testCase := nerdtest.Setup()
	testCase.Require = require.Not(nerdtest.Docker)
	// Skip systemd tests in rootless environment to bypass dbus permission issues
	if rootlessutil.IsRootless() {
		t.Skip("systemd healthcheck tests are skipped in rootless environment")
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "Healthcheck works with custom namespace flag",
			Setup: func(data test.Data, helpers test.Helpers) {
				// Create container in custom namespace with healthcheck
				helpers.Ensure("--namespace=healthcheck-test", "run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "2s",
					testutil.CommonImage, "sleep", "30")
				// Wait a bit to ensure container is running (can't use EnsureContainerStarted with custom namespace)
				time.Sleep(1 * time.Second)
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("--namespace=healthcheck-test", "rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				// Wait a bit for healthcheck to run
				time.Sleep(3 * time.Second)
				// Verify container is accessible in the custom namespace
				return helpers.Command("--namespace=healthcheck-test", "inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: func(stdout string, t tig.T) {
						var inspectResults []dockercompat.Container
						err := json.Unmarshal([]byte(stdout), &inspectResults)
						assert.NilError(t, err, "failed to parse inspect output")
						assert.Assert(t, len(inspectResults) > 0, "expected at least one container in inspect results")

						inspect := inspectResults[0]
						h := inspect.State.Health
						assert.Assert(t, h != nil, "expected health state to be present")
						assert.Assert(t, h.Status == healthcheck.Healthy || h.Status == healthcheck.Starting,
							"expected health status to be healthy or starting, got: %s", h.Status)
						assert.Assert(t, len(h.Log) > 0, "expected at least one health check log entry")
					},
				}
			},
		},
		{
			Description: "Healthcheck works correctly with namespace after container restart",
			Setup: func(data test.Data, helpers test.Helpers) {
				// Create container in custom namespace
				helpers.Ensure("--namespace=restart-test", "run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "2s",
					testutil.CommonImage, "sleep", "60")
				// Wait a bit to ensure container is running (can't use EnsureContainerStarted with custom namespace)
				time.Sleep(1 * time.Second)
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("--namespace=restart-test", "rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				// Wait for initial healthcheck
				time.Sleep(3 * time.Second)

				// Stop and restart the container
				helpers.Ensure("--namespace=restart-test", "stop", data.Identifier())
				helpers.Ensure("--namespace=restart-test", "start", data.Identifier())
				// Wait a bit to ensure container is running after restart
				time.Sleep(1 * time.Second)

				// Wait for healthcheck to run after restart
				time.Sleep(3 * time.Second)

				return helpers.Command("--namespace=restart-test", "inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: func(stdout string, t tig.T) {
						// Parse the inspect JSON output directly since we're in a custom namespace
						var inspectResults []dockercompat.Container
						err := json.Unmarshal([]byte(stdout), &inspectResults)
						assert.NilError(t, err, "failed to parse inspect output")
						assert.Assert(t, len(inspectResults) > 0, "expected at least one container in inspect results")

						inspect := inspectResults[0]
						h := inspect.State.Health
						assert.Assert(t, h != nil, "expected health state after restart")
						assert.Assert(t, h.Status == healthcheck.Healthy || h.Status == healthcheck.Starting,
							"expected health status to be healthy or starting after restart, got: %s", h.Status)
						assert.Assert(t, len(h.Log) > 0, "expected health check logs after restart")
					},
				}
			},
		},
	}
	testCase.Run(t)
}

func TestHealthCheck_SystemdIntegration_Advanced(t *testing.T) {
	testCase := nerdtest.Setup()
	testCase.Require = require.Not(nerdtest.Docker)
	// Skip systemd tests in rootless environment to bypass dbus permission issues
	if rootlessutil.IsRootless() {
		t.Skip("systemd healthcheck tests are skipped in rootless environment")
	}

	testCase.SubTests = []*test.Case{
		{
			// Tests that CreateTimer() successfully creates systemd timer units and
			// RemoveTransientHealthCheckFiles() properly cleans up units when container stops.
			Description: "Systemd timer unit creation and cleanup",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo healthy",
					"--health-interval", "1s",
					testutil.CommonImage, "sleep", "30")
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("inspect", data.Identifier())
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: 0,
					Output: expect.All(func(stdout string, t tig.T) {
						// Get container ID and check systemd timer
						containerInspect := nerdtest.InspectContainer(helpers, data.Identifier())
						containerID := containerInspect.ID

						// Check systemd timer
						result := helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
						result.Run(&test.Expected{
							ExitCode: expect.ExitCodeNoCheck,
							Output: func(stdout string, _ tig.T) {
								// Verify that a timer exists for this specific container
								assert.Assert(t, strings.Contains(stdout, containerID),
									"expected to find nerdctl healthcheck timer containing container ID: %s", containerID)
							},
						})
						// Stop container and verify cleanup
						helpers.Ensure("stop", data.Identifier())

						// Check that timer is gone
						result = helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
						result.Run(&test.Expected{
							ExitCode: expect.ExitCodeNoCheck,
							Output: func(stdout string, _ tig.T) {
								assert.Assert(t, !strings.Contains(stdout, containerID),
									"expected nerdctl healthcheck timer for container ID %s to be removed after container stop", containerID)
							},
						})
					}),
				}
			},
		},
		{
			Description: "Container restart recreates systemd timer",
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("run", "-d", "--name", data.Identifier(),
					"--health-cmd", "echo restart-test",
					"--health-interval", "2s",
					testutil.CommonImage, "sleep", "60")
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())
			},
			Cleanup: func(data test.Data, helpers test.Helpers) {
				helpers.Anyhow("rm", "-f", data.Identifier())
			},
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				// Get container ID for verification
				containerInspect := nerdtest.InspectContainer(helpers, data.Identifier())
				containerID := containerInspect.ID

				// Step 1: Verify timer exists initially
				result := helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
				result.Run(&test.Expected{
					ExitCode: expect.ExitCodeNoCheck,
					Output: func(stdout string, t tig.T) {
						assert.Assert(t, strings.Contains(stdout, containerID),
							"expected timer for container %s to exist initially", containerID)
					},
				})

				// Step 2: Stop container
				helpers.Ensure("stop", data.Identifier())

				// Step 3: Verify timer is removed after stop
				result = helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
				result.Run(&test.Expected{
					ExitCode: expect.ExitCodeNoCheck,
					Output: func(stdout string, t tig.T) {
						assert.Assert(t, !strings.Contains(stdout, containerID),
							"expected timer for container %s to be removed after stop", containerID)
					},
				})

				// Step 4: Restart container
				helpers.Ensure("start", data.Identifier())
				nerdtest.EnsureContainerStarted(helpers, data.Identifier())

				// Step 5: Verify timer is recreated after restart - this is our final verification
				return helpers.Custom("systemctl", "list-timers", "--all", "--no-pager")
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: expect.ExitCodeNoCheck,
					Output: func(stdout string, t tig.T) {
						containerInspect := nerdtest.InspectContainer(helpers, data.Identifier())
						containerID := containerInspect.ID
						assert.Assert(t, strings.Contains(stdout, containerID),
							"expected timer for container %s to be recreated after restart", containerID)
					},
				}
			},
		},
	}
	testCase.Run(t)
}

func TestStartHealthcheckedContainerAfterExited(t *testing.T) {
	testCase := nerdtest.Setup()
	testCase.Require = require.All(
		require.Not(nerdtest.Rootless),
		// Docker CLI does not provide a standalone healthcheck command.
		require.Not(nerdtest.Docker),
	)

	testCase.Cleanup = func(data test.Data, helpers test.Helpers) {
		helpers.Anyhow("rm", "-f", data.Identifier())
	}

	testCase.Setup = func(data test.Data, helpers test.Helpers) {
		helpers.Ensure("run", "-d", "--name", data.Identifier(),
			"--health-cmd", "true", "--health-interval", "1s",
			testutil.CommonImage, "sleep", "1",
		)
		nerdtest.EnsureContainerExited(helpers, data.Identifier(), expect.ExitCodeSuccess)

		data.Labels().Set("containerName", data.Identifier())
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "transient service unit is garbage-collected from systemd after container exit",
			NoParallel:  true,
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				containerID := nerdtest.InspectContainer(helpers, data.Labels().Get("containerName")).ID
				return helpers.Custom("systemctl", "list-units", "--all", containerID+".service", containerID+".timer")
			},
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: expect.ExitCodeNoCheck,
					Output: func(stdout string, t tig.T) {
						containerID := nerdtest.InspectContainer(helpers, data.Labels().Get("containerName")).ID
						assert.Assert(t, !strings.Contains(stdout, containerID),
							"expected transient service unit to be cleaned up, but got: %s", stdout)
					},
				}
			},
		},
		{
			Description: "exited container with healthcheck can be started again",
			NoParallel:  true,
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("start", data.Labels().Get("containerName"))
			},
			Expected: test.Expects(expect.ExitCodeSuccess, nil, nil),
		},
	}

	testCase.Run(t)
}

// TestHealthCheckDoesNotLeakShimPipeFDs ensures that running a health check does not leak anonymous pipe files in the containerd shim.
func TestHealthCheckDoesNotLeakShimPipeFDs(t *testing.T) {
	testCase := nerdtest.Setup()
	testCase.Require = require.All(
		require.Not(nerdtest.Rootless),
		// Docker CLI does not provide a standalone healthcheck command.
		require.Not(nerdtest.Docker),
	)

	testCase.Cleanup = func(data test.Data, helpers test.Helpers) {
		helpers.Anyhow("rm", "-f", data.Identifier())
	}

	testCase.Setup = func(data test.Data, helpers test.Helpers) {
		helpers.Ensure("run", "-d", "--name", data.Identifier(),
			"--health-cmd", "true", "--health-interval", "1h",
			testutil.CommonImage, "sleep", nerdtest.Infinity,
		)
		nerdtest.EnsureContainerStarted(helpers, data.Identifier())

		inspect := nerdtest.InspectContainer(helpers, data.Identifier())
		shimPID, err := parentPID(inspect.State.Pid)
		assert.NilError(helpers.T(), err)

		oldPipes, err := countShimPipeFDs(shimPID)
		assert.NilError(helpers.T(), err)

		data.Labels().Set("shimPID", strconv.Itoa(shimPID))
		data.Labels().Set("oldPipes", strconv.Itoa(oldPipes))
	}

	testCase.Command = func(data test.Data, helpers test.Helpers) test.TestableCommand {
		return helpers.Command("container", "healthcheck", data.Identifier())
	}

	testCase.Expected = func(data test.Data, helpers test.Helpers) *test.Expected {
		return &test.Expected{
			ExitCode: expect.ExitCodeSuccess,
			Output: func(stdout string, t tig.T) {
				shimPID, _ := strconv.Atoi(data.Labels().Get("shimPID"))
				oldPipes, _ := strconv.Atoi(data.Labels().Get("oldPipes"))

				newPipes, err := countShimPipeFDs(shimPID)
				assert.NilError(t, err)
				assert.Equal(t, oldPipes, newPipes,
					"pipes leaked after health check: was %d, now %d",
					oldPipes, newPipes)
			},
		}
	}

	testCase.Run(t)
}

func parentPID(pid int) (int, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "PPid:"); ok {
			return strconv.Atoi(strings.TrimSpace(v))
		}
	}
	return 0, fmt.Errorf("PPid not found in /proc/%d/status", pid)
}

func countShimPipeFDs(shimPID int) (int, error) {
	fdDir := fmt.Sprintf("/proc/%d/fd", shimPID)
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(fdDir, e.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(target, "pipe:") {
			count++
		}
	}
	return count, nil
}
