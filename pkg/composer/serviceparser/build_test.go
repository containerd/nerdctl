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

package serviceparser

import (
	"runtime"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"gotest.tools/v3/assert"

	"github.com/containerd/nerdctl/v2/pkg/testutil"
)

func lastOf(ss []string) string {
	return ss[len(ss)-1]
}

func TestParseBuild(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}

	const dockerComposeYAML = `
services:
  foo:
    build: ./fooctx
    pull_policy: always
  bar:
    image: barimg
    pull_policy: build
    build:
      context: ./barctx
      target: bartgt
      labels:
        bar: baz
      secrets:
        - source: src_secret
          target: tgt_secret
        - simple_secret
        - absolute_secret
  baz:
    image: bazimg
    build:
      context: ./bazctx
      dockerfile_inline: |
       FROM random
secrets:
  src_secret:
    file: test_secret1
  simple_secret:
    file: test_secret2
  absolute_secret:
    file: /tmp/absolute_secret
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	assert.Equal(t, DefaultImageName(project.Name, "foo"), foo.Image)
	assert.Equal(t, false, foo.Build.Force)
	assert.Equal(t, project.RelativePath("fooctx"), lastOf(foo.Build.BuildArgs))

	barSvc, err := project.GetService("bar")
	assert.NilError(t, err)

	bar, err := Parse(project, barSvc)
	assert.NilError(t, err)

	t.Logf("bar: %+v", bar)
	assert.Equal(t, "barimg", bar.Image)
	assert.Equal(t, true, bar.Build.Force)
	assert.Equal(t, project.RelativePath("barctx"), lastOf(bar.Build.BuildArgs))
	assert.Assert(t, in(bar.Build.BuildArgs, "--target=bartgt"))
	assert.Assert(t, in(bar.Build.BuildArgs, "--label=bar=baz"))
	secretPath := project.WorkingDir
	assert.Assert(t, in(bar.Build.BuildArgs, "--secret=id=tgt_secret,src="+secretPath+"/test_secret1"))
	assert.Assert(t, in(bar.Build.BuildArgs, "--secret=id=simple_secret,src="+secretPath+"/test_secret2"))
	assert.Assert(t, in(bar.Build.BuildArgs, "--secret=id=absolute_secret,src=/tmp/absolute_secret"))

	bazSvc, err := project.GetService("baz")
	assert.NilError(t, err)

	baz, err := Parse(project, bazSvc)
	assert.NilError(t, err)

	t.Logf("baz: %+v", baz)
	t.Logf("baz.Build.BuildArgs: %+v", baz.Build.BuildArgs)
	t.Logf("baz.Build.DockerfileInline: %q", baz.Build.DockerfileInline)
	assert.Assert(t, func() bool {
		return strings.TrimSpace(baz.Build.DockerfileInline) == "FROM random"
	}())
}

func TestParseBuildServiceContext(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}

	const dockerComposeYAML = `
services:
  base:
    build: ./basectx
  named:
    image: namedimg
    build: ./namedctx
  app:
    build:
      context: ./appctx
      additional_contexts:
        base_image: service:base
        named_image: service:named
        tools: ./tools
        pinned: docker-image://alpine:3.20
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	appSvc, err := project.GetService("app")
	assert.NilError(t, err)

	assert.DeepEqual(t, []string{"base", "named"}, BuildContextServices(&appSvc))

	app, err := Parse(project, appSvc)
	assert.NilError(t, err)
	assert.Assert(t, in(app.Build.BuildArgs, "--build-context=base_image=docker-image://"+DefaultImageName(project.Name, "base")))
	assert.Assert(t, in(app.Build.BuildArgs, "--build-context=named_image=docker-image://namedimg"))
	assert.Assert(t, in(app.Build.BuildArgs, "--build-context=tools="+project.RelativePath("tools")))
	assert.Assert(t, in(app.Build.BuildArgs, "--build-context=pinned=docker-image://alpine:3.20"))

	baseSvc, err := project.GetService("base")
	assert.NilError(t, err)
	assert.Equal(t, 0, len(BuildContextServices(&baseSvc)))
}

func TestBuildContextServiceImageErrors(t *testing.T) {
	t.Parallel()

	plain := types.ServiceConfig{Name: "plain"}
	plain.Image = "plainimg"
	project := &types.Project{
		Name:     "proj",
		Services: types.Services{"plain": plain},
	}

	_, err := buildContextServiceImage(project, "missing")
	assert.ErrorContains(t, err, `unknown service "missing"`)

	_, err = buildContextServiceImage(project, "plain")
	assert.ErrorContains(t, err, `service "plain" has no build section`)
}

func TestBuildContextServiceImageDisabled(t *testing.T) {
	t.Parallel()

	base := types.ServiceConfig{Name: "base", Profiles: []string{"extra"}}
	base.Build = &types.BuildConfig{Context: "."}
	project := &types.Project{
		Name:             "proj",
		DisabledServices: types.Services{"base": base},
	}

	image, err := buildContextServiceImage(project, "base")
	assert.NilError(t, err)
	assert.Equal(t, DefaultImageName("proj", "base"), image)
}
