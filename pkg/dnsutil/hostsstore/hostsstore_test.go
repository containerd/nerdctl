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

package hostsstore

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	types100 "github.com/containernetworking/cni/pkg/types/100"
	"gotest.tools/v3/assert"
)

func networks(netName string, cidrs ...string) map[string]*types100.Result {
	res := &types100.Result{}
	for _, cidr := range cidrs {
		ip, ipNet, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		ipNet.IP = ip
		res.IPs = append(res.IPs, &types100.IPConfig{Address: *ipNet})
	}
	return map[string]*types100.Result{netName: res}
}

func acquire(t *testing.T, hs Store, meta Meta) {
	t.Helper()
	_, err := hs.AllocHostsFile(meta.ID, []byte{})
	assert.NilError(t, err)
	assert.NilError(t, hs.Acquire(meta))
}

func hostsContent(t *testing.T, dataStore, id string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dataStore, hostsDirBasename, "default", id, hostsFile))
	assert.NilError(t, err)
	return string(content)
}

func hasMeta(dataStore, id string) bool {
	_, err := os.Stat(filepath.Join(dataStore, hostsDirBasename, "default", id, metaJSON))
	return err == nil
}

// Regression test for https://github.com/containerd/nerdctl/issues/5323
// A stopped container keeps its entry, but IPAM gives its address to the next container.
// The next container must get that address in /etc/hosts, and the stale entry must go.
func TestAcquireEvictsStaleEntryWithSameAddress(t *testing.T) {
	dataStore := t.TempDir()
	hs, err := New(dataStore, "default")
	assert.NilError(t, err)

	acquire(t, hs, Meta{ID: "aaaa", Name: "lab-a", Hostname: "aaaa", Networks: networks("bridge", "10.4.0.231/24")})
	acquire(t, hs, Meta{ID: "peer", Name: "peer", Hostname: "peer", Networks: networks("bridge", "10.4.0.10/24")})
	// lab-a is stopped: its lease is gone, its entry is not. lab-b gets the same address.
	acquire(t, hs, Meta{ID: "bbbb", Name: "lab-b", Hostname: "bbbb", Networks: networks("bridge", "10.4.0.231/24")})

	assert.Assert(t, !hasMeta(dataStore, "aaaa"), "stale entry of lab-a was not removed")
	assert.Assert(t, hasMeta(dataStore, "bbbb"))
	assert.Assert(t, hasMeta(dataStore, "peer"))

	for _, id := range []string{"peer", "bbbb"} {
		hosts := hostsContent(t, dataStore, id)
		assert.Assert(t, strings.Contains(hosts, "lab-b"), "%s: %s", id, hosts)
		assert.Assert(t, !strings.Contains(hosts, "lab-a"), "%s: %s", id, hosts)
	}

	// Starting lab-a again runs the Poststop hook for its old task. Release must not fail.
	assert.NilError(t, hs.Release("aaaa"))
}

func TestAcquireKeepsEntriesWithOtherAddresses(t *testing.T) {
	dataStore := t.TempDir()
	hs, err := New(dataStore, "default")
	assert.NilError(t, err)

	acquire(t, hs, Meta{ID: "aaaa", Name: "lab-a", Hostname: "aaaa", Networks: networks("bridge", "10.4.0.2/24")})
	// The same address on another network is a different address.
	acquire(t, hs, Meta{ID: "cccc", Name: "lab-c", Hostname: "cccc", Networks: networks("other", "10.4.0.3/24")})
	acquire(t, hs, Meta{ID: "dddd", Name: "lab-d", Hostname: "dddd", Networks: networks("other", "10.4.0.2/24")})
	// No network (for example --network=none or host).
	acquire(t, hs, Meta{ID: "eeee", Name: "lab-e", Hostname: "eeee"})
	// The container acquires again, for example on restart.
	acquire(t, hs, Meta{ID: "aaaa", Name: "lab-a", Hostname: "aaaa", Networks: networks("bridge", "10.4.0.2/24")})

	for _, id := range []string{"aaaa", "cccc", "dddd", "eeee"} {
		assert.Assert(t, hasMeta(dataStore, id), "entry of %s was removed", id)
	}
}

func TestReleaseIsIdempotent(t *testing.T) {
	dataStore := t.TempDir()
	hs, err := New(dataStore, "default")
	assert.NilError(t, err)

	const id = "0123456789abcdef"
	acquire(t, hs, Meta{ID: id, Name: "foo"})

	assert.NilError(t, hs.Release(id))
	assert.NilError(t, hs.Release(id))

	// The hosts file must survive Release, as it is needed to restart the container.
	_, err = os.Stat(filepath.Join(dataStore, hostsDirBasename, "default", id, hostsFile))
	assert.NilError(t, err)
	assert.Assert(t, !hasMeta(dataStore, id))
}

func TestReleaseUnknownContainer(t *testing.T) {
	hs, err := New(t.TempDir(), "default")
	assert.NilError(t, err)
	assert.NilError(t, hs.Release("unknown"))
}
