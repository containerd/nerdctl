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

package composer

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/compose-spec/compose-go/v2/types"

	"github.com/containerd/errdefs"
	"github.com/containerd/log"

	"github.com/containerd/nerdctl/v2/pkg/composer/serviceparser"
)

type BuildOptions struct {
	Args     []string // --build-arg strings
	NoCache  bool
	Progress string
}

func (c *Composer) Build(ctx context.Context, bo BuildOptions, services []string) error {
	var selected []string
	if err := c.project.ForEachService(services, func(name string, _ *types.ServiceConfig) error {
		selected = append(selected, name)
		return nil
	}, types.IgnoreDependencies); err != nil {
		return err
	}
	order, err := buildOrder(c.project, selected)
	if err != nil {
		return err
	}
	for _, name := range order {
		if err := c.buildService(ctx, name, bo); err != nil {
			return err
		}
	}
	return nil
}

func (c *Composer) buildService(ctx context.Context, name string, bo BuildOptions) error {
	svc, err := buildServiceConfig(c.project, name)
	if err != nil {
		return err
	}
	ps, err := serviceparser.Parse(c.project, svc)
	if err != nil {
		return err
	}
	if ps.Build == nil {
		return nil
	}
	return c.buildServiceImage(ctx, ps.Image, ps.Build, ps.Unparsed.Platform, bo)
}

// buildServiceConfig looks up a service that is built, either because it was
// asked for or because another service uses it as a "service:<name>" build
// context. A service that profiles leave disabled is an error, as with docker
// compose, which rejects such a reference when it loads the project.
func buildServiceConfig(project *types.Project, name string) (types.ServiceConfig, error) {
	if _, ok := project.DisabledServices[name]; ok {
		return types.ServiceConfig{}, fmt.Errorf("service %q is used as a build context but is disabled by its profiles: %w", name, errdefs.ErrInvalidArgument)
	}
	return project.GetService(name)
}

// buildOrder returns names together with the services they use as
// "service:<name>" additional build contexts, directly or not, so that every
// service comes after the services it depends on for its build.
func buildOrder(project *types.Project, names []string) ([]string, error) {
	var (
		order   []string
		visited = make(map[string]bool)
		onStack = make(map[string]bool)
		visit   func(name string) error
	)
	visit = func(name string) error {
		if onStack[name] {
			return fmt.Errorf("service %q: build contexts form a cycle: %w", name, errdefs.ErrInvalidArgument)
		}
		if visited[name] {
			return nil
		}
		svc, err := buildServiceConfig(project, name)
		if err != nil {
			return err
		}
		onStack[name] = true
		for _, dep := range serviceparser.BuildContextServices(&svc) {
			if err := visit(dep); err != nil {
				return err
			}
		}
		onStack[name] = false
		visited[name] = true
		order = append(order, name)
		return nil
	}
	sorted := slices.Clone(names)
	slices.Sort(sorted)
	for _, name := range sorted {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func (c *Composer) buildServiceImage(ctx context.Context, image string, b *serviceparser.Build, platform string, bo BuildOptions) error {
	log.G(ctx).Infof("Building image %s", image)

	var args []string // nolint: prealloc
	if platform != "" {
		args = append(args, "--platform="+platform)
	}
	for _, a := range bo.Args {
		args = append(args, "--build-arg="+a)
	}
	if bo.NoCache {
		args = append(args, "--no-cache")
	}
	if bo.Progress != "" {
		args = append(args, "--progress="+bo.Progress)
	}

	if b.DockerfileInline != "" {
		// if DockerfileInline is specified, write it to a temporary file
		// and use -f flag to use that docker file with project's ctxdir
		tmpFile, err := os.CreateTemp("", "inline-dockerfile-*.Dockerfile")
		if err != nil {
			return fmt.Errorf("failed to create temp file for DockerfileInline: %w", err)
		}
		defer os.Remove(tmpFile.Name())
		defer tmpFile.Close()

		if _, err := tmpFile.Write([]byte(b.DockerfileInline)); err != nil {
			return fmt.Errorf("failed to write DockerfileInline: %w", err)
		}
		b.BuildArgs = append(b.BuildArgs, "-f="+tmpFile.Name())
	}

	args = append(args, b.BuildArgs...)

	cmd := c.createNerdctlCmd(ctx, append([]string{"build"}, args...)...)
	if c.DebugPrintFull {
		log.G(ctx).Debugf("Running %v", cmd.Args)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("error while building image %s: %w", image, err)
	}
	return nil
}
