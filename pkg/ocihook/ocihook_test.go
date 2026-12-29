//go:build !windows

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

package ocihook

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/opencontainers/runtime-spec/specs-go"

	"github.com/containerd/nerdctl/v2/pkg/clientutil"
	"github.com/containerd/nerdctl/v2/pkg/labels"
)

func TestDataStoreFromState(t *testing.T) {
	t.Chdir(t.TempDir())
	socket, err := net.Listen("unix", "real.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := os.Symlink("real.sock", "alias.sock"); err != nil {
		t.Fatal(err)
	}
	store, err := clientutil.DataStore(t.TempDir(), "unix://alias.sock")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("real.sock"); err != nil {
		t.Fatal(err)
	}
	state := specs.State{ID: "id", Annotations: map[string]string{
		labels.Namespace: "ns",
		labels.StateDir:  filepath.Join(store, "containers", "ns", "id"),
	}}
	if got, err := dataStoreFromState(&state); err != nil || got != store {
		t.Fatalf("got (%q, %v), want %q", got, err, store)
	}
	for _, suffix := range []string{"containers/other/id", "containers/ns/other", "other/ns/id"} {
		state.Annotations[labels.StateDir] = filepath.Join(store, suffix)
		if _, err := dataStoreFromState(&state); err == nil {
			t.Errorf("accepted malformed state dir %q", suffix)
		}
	}
}
