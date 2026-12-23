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

package compose

import (
	"errors"
	"fmt"
	"testing"

	"github.com/containerd/nerdctl/mod/tigron/expect"
	"github.com/containerd/nerdctl/mod/tigron/test"
	"github.com/containerd/nerdctl/mod/tigron/tig"

	"github.com/containerd/nerdctl/v2/pkg/testutil"
	"github.com/containerd/nerdctl/v2/pkg/testutil/nerdtest"
)

func TestComposeBuild(t *testing.T) {
	dockerfile := "FROM " + testutil.CommonImage

	testCase := nerdtest.Setup()

	testCase.Require = nerdtest.Build

	testCase.Setup = func(data test.Data, helpers test.Helpers) {
		// Make sure we shard the image name to something unique to the test to avoid conflicts with other tests
		imageSvc0 := data.Identifier("svc0")
		imageSvc1 := data.Identifier("svc1")
		imageSvc2 := data.Identifier("svc2")

		// We are not going to run them, so, ports conflicts should not matter here
		dockerComposeYAML := fmt.Sprintf(`
services:
  svc0:
    build: .
    image: %s
    depends_on:
    - svc1
  svc1:
    build: .
    image: %s
  svc2:
    image: %s
    build:
      context: .
      dockerfile_inline: |
        FROM %s
`, imageSvc0, imageSvc1, imageSvc2, testutil.CommonImage)

		data.Temp().Save(dockerComposeYAML, "compose.yaml")
		data.Temp().Save(dockerfile, "Dockerfile")

		data.Labels().Set("composeYaml", data.Temp().Path("compose.yaml"))
		data.Labels().Set("imageSvc0", imageSvc0)
		data.Labels().Set("imageSvc1", imageSvc1)
		data.Labels().Set("imageSvc2", imageSvc2)
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "build svc0",
			NoParallel:  true,
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("compose", "-f", data.Labels().Get("composeYaml"), "build", "svc0")
			},

			Command: test.Command("images"),

			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					Output: expect.All(
						expect.Contains(data.Labels().Get("imageSvc0")),
						expect.DoesNotContain(data.Labels().Get("imageSvc1")),
						expect.DoesNotContain(data.Labels().Get("imageSvc2")),
					),
				}
			},
		},
		{
			Description: "build svc2",
			NoParallel:  true,
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("compose", "-f", data.Labels().Get("composeYaml"), "build", "svc2")
			},

			Command: test.Command("images"),

			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					Output: expect.All(
						expect.Contains(data.Labels().Get("imageSvc2")),
						expect.DoesNotContain(data.Labels().Get("imageSvc1")),
					),
				}
			},
		},
		{
			Description: "build svc0, svc1, svc2",
			NoParallel:  true,
			Setup: func(data test.Data, helpers test.Helpers) {
				helpers.Ensure("compose", "-f", data.Labels().Get("composeYaml"), "build", "svc0", "svc1", "svc2")
			},

			Command: test.Command("images"),

			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					Output: expect.Contains(data.Labels().Get("imageSvc0"), data.Labels().Get("imageSvc1"), data.Labels().Get("imageSvc2")),
				}
			},
		},
		{
			Description: "build no arg",
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command("compose", "-f", data.Labels().Get("composeYaml"), "build")
			},

			Expected: test.Expects(expect.ExitCodeSuccess, nil, nil),
		},
		{
			Description: "build bogus",
			Command: func(data test.Data, helpers test.Helpers) test.TestableCommand {
				return helpers.Command(
					"compose",
					"-f",
					data.Labels().Get("composeYaml"),
					"build",
					"svc0",
					"svc100",
				)
			},

			Expected: test.Expects(1, []error{errors.New("no such service: svc100")}, nil),
		},
	}

	testCase.Cleanup = func(data test.Data, helpers test.Helpers) {
		if data.Labels().Get("imageSvc0") != "" {
			helpers.Anyhow("rmi", data.Labels().Get("imageSvc0"), data.Labels().Get("imageSvc1"), data.Labels().Get("imageSvc2"))
		}
	}

	testCase.Run(t)
}

func TestComposeBuildServiceContext(t *testing.T) {
	testCase := nerdtest.Setup()

	testCase.Require = nerdtest.Build

	// app is listed before base on purpose: base has to be built first
	// because app uses its image as a build context.
	composeYAML := func(imageApp, imageBase, baseProfiles string) string {
		return fmt.Sprintf(`
services:
  app:
    image: %s
    build:
      context: .
      dockerfile: App.Dockerfile
      additional_contexts:
        base_image: service:base
  base:
    image: %s%s
    build:
      context: .
      dockerfile: Base.Dockerfile
`, imageApp, imageBase, baseProfiles)
	}

	setup := func(baseProfiles string) func(data test.Data, helpers test.Helpers) {
		return func(data test.Data, helpers test.Helpers) {
			imageBase := data.Identifier("base")
			imageApp := data.Identifier("app")

			data.Temp().Save(composeYAML(imageApp, imageBase, baseProfiles), "compose.yaml")
			data.Temp().Save("FROM "+testutil.CommonImage+"\nCMD [\"echo\", \"from-base\"]\n", "Base.Dockerfile")
			data.Temp().Save("FROM base_image\n", "App.Dockerfile")

			data.Labels().Set("composeYaml", data.Temp().Path("compose.yaml"))
			data.Labels().Set("imageBase", imageBase)
			data.Labels().Set("imageApp", imageApp)
		}
	}

	build := func(data test.Data, helpers test.Helpers) test.TestableCommand {
		return helpers.Command("compose", "-f", data.Labels().Get("composeYaml"), "build", "app")
	}

	cleanup := func(data test.Data, helpers test.Helpers) {
		if data.Labels().Get("imageApp") != "" {
			helpers.Anyhow("rmi", "-f", data.Labels().Get("imageApp"), data.Labels().Get("imageBase"))
		}
	}

	testCase.SubTests = []*test.Case{
		{
			Description: "builds the context service first",
			Setup:       setup(""),
			Command:     build,
			Cleanup:     cleanup,
			Expected: func(data test.Data, helpers test.Helpers) *test.Expected {
				return &test.Expected{
					ExitCode: expect.ExitCodeSuccess,
					Output: func(stdout string, t tig.T) {
						helpers.Ensure("image", "inspect", data.Labels().Get("imageBase"))
						helpers.Ensure("image", "inspect", data.Labels().Get("imageApp"))
					},
				}
			},
		},
		{
			// docker compose rejects a context service that profiles leave
			// disabled, so nerdctl does too.
			Description: "rejects a context service disabled by profiles",
			Setup:       setup("\n    profiles: [\"extra\"]"),
			Command:     build,
			Cleanup:     cleanup,
			Expected:    test.Expects(expect.ExitCodeGenericFail, nil, nil),
		},
	}

	testCase.Run(t)
}
