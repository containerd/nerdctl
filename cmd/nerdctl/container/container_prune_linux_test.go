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
	"testing"
	"time"

	"github.com/containerd/nerdctl/mod/tigron/expect"
	"github.com/containerd/nerdctl/mod/tigron/test"

	"github.com/containerd/nerdctl/v2/pkg/testutil"
	"github.com/containerd/nerdctl/v2/pkg/testutil/nerdtest"
)

func TestPruneContainer(t *testing.T) {
	testCase := nerdtest.Setup()

	testCase.Require = nerdtest.Private

	testCase.Cleanup = func(data test.Data, helpers test.Helpers) {
		helpers.Anyhow("rm", "-f", data.Identifier("1"))
		helpers.Anyhow("rm", "-f", data.Identifier("2"))
	}

	testCase.Setup = func(data test.Data, helpers test.Helpers) {
		helpers.Ensure("run", "-d", "--name", data.Identifier("1"), "-v", "/anonymous", testutil.CommonImage, "sleep", nerdtest.Infinity)
		helpers.Ensure("exec", data.Identifier("1"), "touch", "/anonymous/foo")
		helpers.Ensure("create", "--name", data.Identifier("2"), testutil.CommonImage, "sleep", nerdtest.Infinity)
	}

	testCase.Command = func(data test.Data, helpers test.Helpers) test.TestableCommand {
		helpers.Ensure("container", "prune", "-f")
		helpers.Ensure("inspect", data.Identifier("1"))
		helpers.Fail("inspect", data.Identifier("2"))
		// https://github.com/containerd/nerdctl/issues/3134
		helpers.Ensure("exec", data.Identifier("1"), "ls", "-lA", "/anonymous/foo")
		helpers.Ensure("kill", data.Identifier("1"))
		helpers.Ensure("container", "prune", "-f")
		return helpers.Command("inspect", data.Identifier("1"))
	}

	testCase.Expected = test.Expects(1, nil, nil)
}

func TestPruneContainerFilter(t *testing.T) {
	testCase := nerdtest.Setup()

	// Prune acts on the whole namespace
	testCase.Require = nerdtest.Private

	setup := func(data test.Data, helpers test.Helpers) {
		helpers.Ensure("create", "--name", data.Identifier("foo"), "--label", "foo=bar", testutil.CommonImage)
		helpers.Ensure("create", "--name", data.Identifier("other"), "--label", "other=a,b", testutil.CommonImage)
	}

	cleanup := func(data test.Data, helpers test.Helpers) {
		helpers.Anyhow("rm", "-f", data.Identifier("foo"))
		helpers.Anyhow("rm", "-f", data.Identifier("other"))
	}

	// prune runs a prune with the given filters, then lists the containers that are left
	prune := func(filters ...string) test.Executor {
		return func(data test.Data, helpers test.Helpers) test.TestableCommand {
			args := []string{"container", "prune", "--force"}
			for _, filter := range filters {
				args = append(args, "--filter", filter)
			}
			helpers.Ensure(args...)
			return helpers.Command("ps", "-a", "--format", "{{.Names}}")
		}
	}

	// left expects only the given containers to be left
	left := func(names ...string) test.Manager {
		return func(data test.Data, helpers test.Helpers) *test.Expected {
			comparators := []test.Comparator{}
			for _, name := range []string{"foo", "other"} {
				comparator := expect.DoesNotContain(data.Identifier(name))
				for _, l := range names {
					if l == name {
						comparator = expect.Contains(data.Identifier(name))
					}
				}
				comparators = append(comparators, comparator)
			}
			return &test.Expected{Output: expect.All(comparators...)}
		}
	}

	subTest := func(description string, expected test.Manager, filters ...string) *test.Case {
		return &test.Case{
			Description: description,
			NoParallel:  true,
			Setup:       setup,
			Cleanup:     cleanup,
			Command:     prune(filters...),
			Expected:    expected,
		}
	}

	testCase.SubTests = []*test.Case{
		subTest("label key", left("other"), "label=foo"),
		subTest("label key and value", left("other"), "label=foo=bar"),
		subTest("label with another value", left("foo", "other"), "label=foo=baz"),
		subTest("label value with a comma", left("foo"), "label=other=a,b"),
		subTest("negated label", left("foo"), "label!=foo"),
		subTest("until excludes newer containers", left("foo", "other"), "until=1h"),
		subTest("until includes older containers", left(), "until="+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)),
		subTest("empty filter is ignored", left(), ""),
		subTest("empty filter does not disable the others", left("other"), "", "label=foo"),
		subTest("until and label", left("foo", "other"), "until=1h", "label=foo"),
		{
			Description: "invalid filters remove nothing",
			NoParallel:  true,
			Setup:       setup,
			Cleanup:     cleanup,
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				for _, filter := range []string{"label", "until=", "until=invalid", "unknown=foo"} {
					helpers.Fail("container", "prune", "--force", "--filter", filter)
				}
				return helpers.Command("ps", "-a", "--format", "{{.Names}}")
			},
			Expected: left("foo", "other"),
		},
	}

	testCase.Run(t)
}
