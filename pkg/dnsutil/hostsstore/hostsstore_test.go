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
	"slices"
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

func addressLine(t *testing.T, hosts, ip string) []string {
	t.Helper()
	for _, line := range strings.Split(hosts, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && fields[0] == ip {
			return fields[1:]
		}
	}
	return nil
}

// Regression test for https://github.com/containerd/nerdctl/issues/5323
// A stopped container keeps its entry, but IPAM gives its address to the next container.
// The next container must get that address in /etc/hosts.
func TestAcquireWithdrawsStaleClaim(t *testing.T) {
	for _, tc := range []struct {
		description string
		staleNet    string
		newNet      string
	}{
		{"same network key", "mynet", "mynet"},
		// The OCI hook stores the network string that the user gave: a name or an ID.
		{"network given by name, then by ID", "mynet", "0123456789ab"},
	} {
		t.Run(tc.description, func(t *testing.T) {
			dataStore := t.TempDir()
			hs, err := New(dataStore, "default")
			assert.NilError(t, err)

			// Without the fix, updateAllHosts publishes the entry that it reads last for an address.
			// It reads the entries in ID order, so the stale entry must sort after the new one.
			acquire(t, hs, Meta{ID: "ffff", Name: "lab-a", Hostname: "ffff", Networks: networks(tc.staleNet, "10.4.0.231/24")})
			acquire(t, hs, Meta{ID: "peer", Name: "peer", Hostname: "peer", Networks: networks(tc.newNet, "10.4.0.10/24")})
			// lab-a is stopped: its lease is gone, its entry is not. lab-b gets the same address.
			acquire(t, hs, Meta{ID: "bbbb", Name: "lab-b", Hostname: "bbbb", Networks: networks(tc.newNet, "10.4.0.231/24")})

			for _, id := range []string{"peer", "bbbb"} {
				line := addressLine(t, hostsContent(t, dataStore, id), "10.4.0.231")
				assert.Assert(t, slices.Contains(line, "lab-b"), "%s: %v", id, line)
				assert.Assert(t, !slices.Contains(line, "lab-a"), "%s: %v", id, line)
			}

			// The entry of lab-a stays, so its hosts file continues to get updates.
			// A container with --network=container:lab-a shares that file.
			assert.Assert(t, hasMeta(dataStore, "ffff"))
			acquire(t, hs, Meta{ID: "cccc", Name: "lab-c", Hostname: "cccc", Networks: networks(tc.staleNet, "10.4.0.12/24")})
			assert.Assert(t, strings.Contains(hostsContent(t, dataStore, "ffff"), "lab-c"))
		})
	}
}

func TestAcquireKeepsOtherClaims(t *testing.T) {
	dataStore := t.TempDir()
	hs, err := New(dataStore, "default")
	assert.NilError(t, err)

	acquire(t, hs, Meta{ID: "aaaa", Name: "lab-a", Hostname: "aaaa", Networks: networks("bridge", "10.4.0.2/24")})
	acquire(t, hs, Meta{ID: "cccc", Name: "lab-c", Hostname: "cccc", Networks: networks("bridge", "10.4.0.3/24")})
	// No network (for example --network=none or host).
	acquire(t, hs, Meta{ID: "eeee", Name: "lab-e", Hostname: "eeee"})
	// The container acquires again, for example on restart.
	acquire(t, hs, Meta{ID: "aaaa", Name: "lab-a", Hostname: "aaaa", Networks: networks("bridge", "10.4.0.2/24")})

	hosts := hostsContent(t, dataStore, "cccc")
	assert.Assert(t, slices.Contains(addressLine(t, hosts, "10.4.0.2"), "lab-a"), hosts)
	assert.Assert(t, slices.Contains(addressLine(t, hosts, "10.4.0.3"), "lab-c"), hosts)
}
