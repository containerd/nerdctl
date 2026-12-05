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
	"strconv"
	"syscall"
	"testing"

	"github.com/moby/sys/signal"
	"github.com/opencontainers/image-spec/specs-go/v1"
	"gotest.tools/v3/assert"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/core/runtime/restart"

	"github.com/containerd/nerdctl/v2/pkg/imgutil"
	"github.com/containerd/nerdctl/v2/pkg/labels"
)

func TestShouldUpdateExplicitlyStopped(t *testing.T) {
	t.Parallel()

	sigUSR2, err := signal.ParseSignal("USR2")
	assert.NilError(t, err)

	tests := []struct {
		name      string
		labels    map[string]string
		sig       syscall.Signal
		want      bool
		wantError bool
	}{
		{
			name:   "no stop signal with always policy and SIGHUP marks stopped",
			labels: map[string]string{restart.PolicyLabel: "always"},
			sig:    syscall.SIGHUP,
			want:   true,
		},
		{
			name:   "no stop signal with unless-stopped policy and SIGHUP marks stopped",
			labels: map[string]string{restart.PolicyLabel: "unless-stopped"},
			sig:    syscall.SIGHUP,
			want:   true,
		},
		{
			name: "custom stop signal USR2 with always policy and SIGHUP does not mark stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "USR2",
				restart.PolicyLabel:        "always",
			},
			sig:  syscall.SIGHUP,
			want: false,
		},
		{
			name: "custom stop signal USR2 with on-failure policy and SIGHUP does not mark stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "USR2",
				restart.PolicyLabel:        "on-failure:3",
			},
			sig:  syscall.SIGHUP,
			want: false,
		},
		{
			name: "custom stop signal USR2 with unless-stopped policy and SIGHUP marks stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "USR2",
				restart.PolicyLabel:        "unless-stopped",
			},
			sig:  syscall.SIGHUP,
			want: true,
		},
		{
			name: "custom stop signal USR2 with always policy and matching SIGUSR2 marks stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "USR2",
				restart.PolicyLabel:        "always",
			},
			sig:  sigUSR2,
			want: true,
		},
		{
			name: "custom stop signal USR2 with always policy and SIGKILL marks stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "USR2",
				restart.PolicyLabel:        "always",
			},
			sig:  syscall.SIGKILL,
			want: true,
		},
		{
			name: "explicit SIGTERM stop signal with always policy and SIGHUP does not mark stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "SIGTERM",
				restart.PolicyLabel:        "always",
			},
			sig:  syscall.SIGHUP,
			want: false,
		},
		{
			name: "explicit SIGTERM stop signal with always policy and SIGTERM marks stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "SIGTERM",
				restart.PolicyLabel:        "always",
			},
			sig:  syscall.SIGTERM,
			want: true,
		},
		{
			name: "numeric stop signal matches parsed signal",
			labels: map[string]string{
				containerd.StopSignalLabel: strconv.Itoa(int(sigUSR2)),
				restart.PolicyLabel:        "always",
			},
			sig:  sigUSR2,
			want: true,
		},
		{
			name: "SIGQUIT stop signal with always policy and SIGHUP does not mark stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "SIGQUIT",
				restart.PolicyLabel:        "always",
			},
			sig:  syscall.SIGHUP,
			want: false,
		},
		{
			name: "invalid stop signal label returns error",
			labels: map[string]string{
				containerd.StopSignalLabel: "INVALID",
				restart.PolicyLabel:        "always",
			},
			sig:       syscall.SIGHUP,
			wantError: true,
		},
		{
			name: "custom stop signal with empty restart policy and SIGHUP does not mark stopped",
			labels: map[string]string{
				containerd.StopSignalLabel: "USR2",
			},
			sig:  syscall.SIGHUP,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := shouldUpdateExplicitlyStopped(tc.labels, tc.sig)
			if tc.wantError {
				assert.Assert(t, err != nil, "expected error")
				return
			}
			assert.NilError(t, err)
			assert.Equal(t, got, tc.want)
		})
	}
}

func TestWithStop(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		stopSignal     string
		stopTimeout    int
		ensuredImage   *imgutil.EnsuredImage
		wantLabel      string
		wantHasLabel   bool
		wantTimeout    string
		wantHasTimeout bool
		wantError      bool
	}{
		{
			name:         "empty stop signal and no image STOPSIGNAL leaves label unset",
			ensuredImage: &imgutil.EnsuredImage{ImageConfig: v1.ImageConfig{}},
			wantHasLabel: false,
		},
		{
			name:         "empty stop signal falls back to image STOPSIGNAL",
			ensuredImage: &imgutil.EnsuredImage{ImageConfig: v1.ImageConfig{StopSignal: "SIGQUIT"}},
			wantLabel:    "SIGQUIT",
			wantHasLabel: true,
		},
		{
			name:         "explicit CLI stop signal sets label when image has none",
			stopSignal:   "USR2",
			ensuredImage: &imgutil.EnsuredImage{ImageConfig: v1.ImageConfig{}},
			wantLabel:    "USR2",
			wantHasLabel: true,
		},
		{
			name:         "explicit CLI stop signal overrides image STOPSIGNAL",
			stopSignal:   "USR2",
			ensuredImage: &imgutil.EnsuredImage{ImageConfig: v1.ImageConfig{StopSignal: "SIGQUIT"}},
			wantLabel:    "USR2",
			wantHasLabel: true,
		},
		{
			name:         "invalid stop signal returns error",
			stopSignal:   "NOTASIG",
			ensuredImage: &imgutil.EnsuredImage{ImageConfig: v1.ImageConfig{}},
			wantError:    true,
		},
		{
			name:           "stop timeout sets StopTimeout label without forcing StopSignalLabel",
			stopTimeout:    15,
			ensuredImage:   &imgutil.EnsuredImage{ImageConfig: v1.ImageConfig{}},
			wantHasLabel:   false,
			wantHasTimeout: true,
			wantTimeout:    "15",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &containers.Container{}
			opt := withStop(tc.stopSignal, tc.stopTimeout, tc.ensuredImage)
			err := opt(context.Background(), nil, c)
			if tc.wantError {
				assert.Assert(t, err != nil, "expected error")
				return
			}
			assert.NilError(t, err)

			gotLabel, hasLabel := c.Labels[containerd.StopSignalLabel]
			assert.Equal(t, hasLabel, tc.wantHasLabel)
			if tc.wantHasLabel {
				assert.Equal(t, gotLabel, tc.wantLabel)
			}

			gotTimeout, hasTimeout := c.Labels[labels.StopTimeout]
			assert.Equal(t, hasTimeout, tc.wantHasTimeout)
			if tc.wantHasTimeout {
				assert.Equal(t, gotTimeout, tc.wantTimeout)
			}
		})
	}
}
