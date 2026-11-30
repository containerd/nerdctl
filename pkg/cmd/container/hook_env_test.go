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
	"strings"
	"testing"

	"github.com/containerd/nerdctl/v2/pkg/rootlessutil"
)

func TestOCIHookEnv(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/4242")

	env := ociHookEnv()

	var hasXDG, hasPath bool
	for _, e := range env {
		if e == "XDG_RUNTIME_DIR=/run/user/4242" {
			hasXDG = true
		}
		if strings.HasPrefix(e, "PATH=") && strings.HasSuffix(e, ":/usr/sbin:/sbin") {
			hasPath = true
		}
	}

	if !hasPath {
		t.Fatalf("expected PATH with /usr/sbin:/sbin appended, got %v", env)
	}

	// Rootful hooks must not inherit the client's runtime dir, otherwise the
	// AppArmor loader writes its temp file to a path that may not exist after
	// a reboot. Rootless keeps it because the runtime dir lives there.
	if rootlessutil.IsRootless() {
		if !hasXDG {
			t.Fatalf("expected XDG_RUNTIME_DIR to be kept for rootless, got %v", env)
		}
	} else if hasXDG {
		t.Fatalf("expected XDG_RUNTIME_DIR to be dropped for rootful, got %v", env)
	}
}
