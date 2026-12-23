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
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/log"

	"github.com/containerd/nerdctl/v2/pkg/api/types"
	"github.com/containerd/nerdctl/v2/pkg/timestamp"
)

// pruneFilters selects the containers that may be pruned.
type pruneFilters struct {
	// until excludes the containers created after it, unless it is zero
	until time.Time
	// labels are the "label" filters, as <key> or <key>=<value>
	labels []string
	// notLabels are the "label!" filters, as <key> or <key>=<value>
	notLabels []string
}

// parsePruneFilters parses "until=<timestamp>", "label=<key>[=<value>]" and "label!=<key>[=<value>]" filters.
// Durations are relative to now.
func parsePruneFilters(filters []string, now time.Time) (*pruneFilters, error) {
	parsed := &pruneFilters{}
	for _, filter := range filters {
		name, value, ok := strings.Cut(filter, "=")
		if !ok {
			return nil, fmt.Errorf("invalid filter %q (expected name=value)", filter)
		}
		name = strings.ToLower(strings.TrimSpace(name))

		switch name {
		case "until":
			if !parsed.until.IsZero() {
				return nil, errors.New("more than one until filter specified")
			}
			ts, err := timestamp.GetTimestamp(strings.TrimSpace(value), now)
			if err != nil {
				return nil, fmt.Errorf("invalid filter %q: %w", filter, err)
			}
			sec, nsec, err := timestamp.ParseTimestamps(ts, 0)
			if err != nil {
				return nil, fmt.Errorf("invalid filter %q: %w", filter, err)
			}
			parsed.until = time.Unix(sec, nsec)
		// Unlike the Docker CLI, do not trim label filters: spaces are significant in label values
		case "label":
			parsed.labels = append(parsed.labels, value)
		case "label!":
			parsed.notLabels = append(parsed.notLabels, value)
		default:
			return nil, fmt.Errorf("invalid filter %q: unsupported filter name %q", filter, name)
		}
	}
	return parsed, nil
}

// match returns whether a container may be pruned.
// As in Docker, several "label!" filters only exclude the containers that have all of these labels.
func (f *pruneFilters) match(createdAt time.Time, labels map[string]string) bool {
	if !f.until.IsZero() && createdAt.After(f.until) {
		return false
	}
	if !hasAllLabels(labels, f.labels) {
		return false
	}
	return len(f.notLabels) == 0 || !hasAllLabels(labels, f.notLabels)
}

// hasAllLabels returns whether labels satisfy every <key> or <key>=<value> in wanted.
func hasAllLabels(labels map[string]string, wanted []string) bool {
	for _, w := range wanted {
		key, wantedValue, hasValue := strings.Cut(w, "=")
		value, ok := labels[key]
		if !ok || (hasValue && value != wantedValue) {
			return false
		}
	}
	return true
}

// Prune removes all stopped containers that match the filters
func Prune(ctx context.Context, client *containerd.Client, options types.ContainerPruneOptions) error {
	filters, err := parsePruneFilters(options.Filters, time.Now())
	if err != nil {
		return err
	}

	containers, err := client.Containers(ctx)
	if err != nil {
		return err
	}

	var deleted []string
	for _, c := range containers {
		info, err := c.Info(ctx, containerd.WithoutRefreshedMetadata)
		if err != nil {
			log.G(ctx).WithError(err).Warnf("failed to get info of container %s", c.ID())
			continue
		}
		if !filters.match(info.CreatedAt, info.Labels) {
			continue
		}
		if err = RemoveContainer(ctx, c, options.GOptions, false, true, client); err == nil {
			deleted = append(deleted, c.ID())
			continue
		}
		if errors.As(err, &ErrContainerStatus{}) {
			continue
		}
		log.G(ctx).WithError(err).Warnf("failed to remove container %s", c.ID())
	}

	if len(deleted) > 0 {
		fmt.Fprintln(options.Stdout, "Deleted Containers:")
		fmt.Fprintln(options.Stdout, strings.Join(deleted, "\n"))
	}

	return nil
}
