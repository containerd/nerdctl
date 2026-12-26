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
	"syscall"
	"testing"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/core/runtime/restart"
	"github.com/containerd/containerd/v2/pkg/cio"
)

type fakeCtr struct {
	containerd.Container
	labels map[string]string
	task   fakeTask
}

func (f *fakeCtr) ID() string                                                { return "id" }
func (f *fakeCtr) Labels(context.Context) (map[string]string, error)         { return f.labels, nil }
func (f *fakeCtr) Task(context.Context, cio.Attach) (containerd.Task, error) { return &f.task, nil }
func (f *fakeCtr) Update(ctx context.Context, opts ...containerd.UpdateContainerOpts) error {
	var c containers.Container
	err := opts[0](ctx, nil, &c)
	if v, ok := c.Labels[restart.ExplicitlyStoppedLabel]; ok {
		f.task.log += "stop=" + v + ","
	}
	return err
}

type fakeTask struct {
	containerd.Task
	status containerd.Status
	log    string
}

func (f *fakeTask) Status(context.Context) (containerd.Status, error) { return f.status, nil }
func (f *fakeTask) Resume(context.Context) error                      { f.log += "resume,"; return nil }
func (f *fakeTask) Kill(_ context.Context, sig syscall.Signal, _ ...containerd.KillOpts) error {
	f.log += sig.String() + ","
	return nil
}

func TestKillContainer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		stop, want string
		sig        syscall.Signal
		status     containerd.ProcessStatus
		wantErr    bool
	}{
		{"", "hangup,", syscall.SIGHUP, containerd.Paused, false},
		{"", "net,stop=true,terminated,resume,", syscall.SIGTERM, containerd.Paused, false},
		{"INT", "terminated,", syscall.SIGTERM, containerd.Running, false},
		{"SIGINT", "net,stop=true,interrupt,", syscall.SIGINT, containerd.Running, false},
		{"BAD", "net,stop=true,killed,", syscall.SIGKILL, containerd.Running, false},
		{"", "", syscall.SIGKILL, containerd.Stopped, true},
		{"BAD", "", syscall.SIGHUP, containerd.Running, true},
	} {
		ctr := &fakeCtr{labels: map[string]string{containerd.StopSignalLabel: tc.stop}, task: fakeTask{status: containerd.Status{Status: tc.status}}}
		err := killContainer(t.Context(), ctr, tc.sig, func(context.Context, containerd.Container) error { ctr.task.log += "net,"; return nil })
		if (err != nil) != tc.wantErr || ctr.task.log != tc.want {
			t.Errorf("%+v: err=%v log=%q want=%q", tc, err, ctr.task.log, tc.want)
		}
	}
}
