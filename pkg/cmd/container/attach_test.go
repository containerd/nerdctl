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
	"testing"
	"time"

	"gotest.tools/v3/assert"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/errdefs"

	"github.com/containerd/nerdctl/v2/pkg/errutil"
)

// deletedTask is a task that another session has already deleted.
type deletedTask struct {
	containerd.Task
}

func (deletedTask) Status(context.Context) (containerd.Status, error) {
	return containerd.Status{}, fmt.Errorf("no running task found: %w", errdefs.ErrNotFound)
}

// With several sessions on a --rm container, the foreground `run --rm` can
// delete the task while a slower session is still draining. That session
// already has the exit from task.Wait, and must report it rather than the
// failed status lookup. It must not claim the container stopped either, or its
// deferred auto-remove would race the session doing the cleanup.
func TestExitResultSurvivesADeletedTask(t *testing.T) {
	ctx := context.Background()

	cStatus, err := exitResult(ctx, deletedTask{}, *containerd.NewExitStatus(3, time.Now(), nil), nil)
	var exitErr errutil.ExitCoder
	assert.Assert(t, errors.As(err, &exitErr), "expected an exit code, got %v", err)
	assert.Equal(t, exitErr.ExitCode(), 3)
	assert.Equal(t, cStatus.Status, containerd.ProcessStatus(""))

	cStatus, err = exitResult(ctx, deletedTask{}, *containerd.NewExitStatus(0, time.Now(), nil), nil)
	assert.NilError(t, err)
	assert.Equal(t, cStatus.Status, containerd.ProcessStatus(""))
}
