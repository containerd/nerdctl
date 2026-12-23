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
	"slices"
	"sort"
	"time"

	"github.com/compose-spec/compose-go/v2/types"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/errdefs"
	"github.com/containerd/log"

	"github.com/containerd/nerdctl/v2/pkg/composer/serviceparser"
	"github.com/containerd/nerdctl/v2/pkg/healthcheck"
	"github.com/containerd/nerdctl/v2/pkg/labels"
)

// dependencyPollInterval is how often the health of a dependency is checked.
// A variable so that tests can shorten it.
var dependencyPollInterval = time.Second

// waitForDependencies blocks until the dependencies of a service that declare
// a `service_healthy` or `service_completed_successfully` condition are
// satisfied, like `docker compose up` does before it starts the service.
// Dependencies with the default `service_started` condition need no waiting,
// since the services are started in dependency order. planned maps a service
// name to the names of the replica containers `compose up` manages for it, so
// that one-off containers left by `compose run` are not waited on.
func (c *Composer) waitForDependencies(ctx context.Context, ps *serviceparser.Service, planned map[string][]string) error {
	names := make([]string, 0, len(ps.Unparsed.DependsOn))
	for name := range ps.Unparsed.DependsOn {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		var err error
		switch ps.Unparsed.DependsOn[name].Condition {
		case types.ServiceConditionHealthy:
			log.G(ctx).Infof("Waiting for service %s to be healthy", name)
			err = c.waitServiceHealthy(ctx, name, planned[name])
		case types.ServiceConditionCompletedSuccessfully:
			log.G(ctx).Infof("Waiting for service %s to complete successfully", name)
			err = c.waitServiceCompleted(ctx, name, planned[name])
		}
		if err != nil {
			if !ps.Unparsed.DependsOn[name].Required {
				log.G(ctx).Warnf("optional dependency %s of service %s failed to start: %v", name, ps.Unparsed.Name, err)
				continue
			}
			return fmt.Errorf("dependency %s of service %s failed to start: %w", name, ps.Unparsed.Name, err)
		}
	}
	return nil
}

func (c *Composer) waitServiceHealthy(ctx context.Context, service string, planned []string) error {
	if !healthcheck.ProbesScheduled(c.config) {
		// Nothing would ever move the health state off "starting", so fail now instead of waiting forever.
		return fmt.Errorf("service %s can't be waited on: health probes need systemd, and are not scheduled on this host (rootless, no systemd, or disable_hc_systemd)", service)
	}
	containers, err := c.plannedContainers(ctx, service, planned)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return fmt.Errorf("service %s has no containers", service)
	}
	for _, container := range containers {
		if err := waitContainerHealthy(ctx, container); err != nil {
			return err
		}
	}
	return nil
}

func waitContainerHealthy(ctx context.Context, container containerd.Container) error {
	ticker := time.NewTicker(dependencyPollInterval)
	defer ticker.Stop()
	for {
		lbs, err := container.Labels(ctx)
		if err != nil {
			return err
		}
		if !healthcheckEnabled(lbs[labels.HealthCheck]) {
			return fmt.Errorf("container %s has no healthcheck configured", container.ID())
		}
		// A stopped container keeps the health state it had when it exited, so
		// check the task first or a stale healthy state would pass.
		if task, err := container.Task(ctx, nil); err == nil {
			if status, err := task.Status(ctx); err == nil && status.Status == containerd.Stopped {
				return fmt.Errorf("container %s exited with status code %d before it became healthy", container.ID(), status.ExitStatus)
			}
		}
		if state := lbs[labels.HealthState]; state != "" {
			hs, err := healthcheck.HealthStateFromJSON(state)
			if err != nil {
				return fmt.Errorf("failed to parse the health state of container %s: %w", container.ID(), err)
			}
			switch hs.Status {
			case healthcheck.Healthy:
				return nil
			case healthcheck.Unhealthy:
				return fmt.Errorf("container %s is unhealthy", container.ID())
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// healthcheckEnabled reports whether the healthcheck label of a container
// describes a probe that runs. `healthcheck.disable: true` and `test: ["NONE"]`
// still set the label, with a NONE test, but no probe ever reports health.
func healthcheckEnabled(label string) bool {
	if label == "" {
		return false
	}
	hc, err := healthcheck.HealthCheckFromJSON(label)
	if err != nil {
		return false
	}
	return len(hc.Test) > 0 && hc.Test[0] != healthcheck.CmdNone
}

func (c *Composer) waitServiceCompleted(ctx context.Context, service string, planned []string) error {
	containers, err := c.plannedContainers(ctx, service, planned)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return fmt.Errorf("service %s has no containers", service)
	}
	for _, container := range containers {
		task, err := container.Task(ctx, nil)
		if err != nil {
			if errdefs.IsNotFound(err) {
				return fmt.Errorf("container %s was not started", container.ID())
			}
			return err
		}
		statusC, err := task.Wait(ctx)
		if err != nil {
			return err
		}
		select {
		case status := <-statusC:
			code, _, err := status.Result()
			if err != nil {
				return err
			}
			if code != 0 {
				return fmt.Errorf("service %q didn't complete successfully: exit %d", service, code)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// plannedContainers returns the containers of a service whose name is one of
// the planned replica names. `compose run` containers carry the same project
// and service labels, so they would otherwise be waited on too. Without
// planned names every container of the service is returned.
func (c *Composer) plannedContainers(ctx context.Context, service string, planned []string) ([]containerd.Container, error) {
	containers, err := c.Containers(ctx, service)
	if err != nil || len(planned) == 0 {
		return containers, err
	}
	return filterByName(ctx, containers, planned)
}

func filterByName(ctx context.Context, containers []containerd.Container, names []string) ([]containerd.Container, error) {
	var res []containerd.Container
	for _, container := range containers {
		lbs, err := container.Labels(ctx)
		if err != nil {
			return nil, err
		}
		if slices.Contains(names, lbs[labels.Name]) {
			res = append(res, container)
		}
	}
	return res, nil
}
