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

package config

import (
	"github.com/containerd/containerd/v2/defaults"
	"github.com/containerd/containerd/v2/pkg/namespaces"

	ncdefaults "github.com/containerd/nerdctl/v2/pkg/defaults"
)

// Config corresponds to nerdctl.toml .
// See docs/config.md .
type Config struct {
	Debug            bool     `toml:"debug"`
	DebugFull        bool     `toml:"debug_full"`
	LogFile          string   `toml:"log_file,omitempty"`
	Address          string   `toml:"address"`
	Namespace        string   `toml:"namespace"`
	Snapshotter      string   `toml:"snapshotter"`
	CNIPath          string   `toml:"cni_path"`
	CNINetConfPath   string   `toml:"cni_netconfpath"`
	DataRoot         string   `toml:"data_root"`
	CgroupManager    string   `toml:"cgroup_manager"`
	InsecureRegistry bool     `toml:"insecure_registry"`
	HostsDir         []string `toml:"hosts_dir"`
	Experimental     bool     `toml:"experimental"`
	HostGatewayIP    string   `toml:"host_gateway_ip"`
	BridgeIP         string   `toml:"bridge_ip, omitempty"`
	KubeHideDupe     bool     `toml:"kube_hide_dupe"`
	CDISpecDirs      []string `toml:"cdi_spec_dirs,omitempty"` // CDISpecDirs is a list of directories in which CDI specifications can be found.
	UsernsRemap      string   `toml:"userns_remap, omitempty"`
	DNS              []string `toml:"dns,omitempty"`
	DNSOpts          []string `toml:"dns_opts,omitempty"`
	DNSSearch        []string `toml:"dns_search,omitempty"`
	DisableHCSystemd bool     `toml:"disable_hc_systemd"`
	SelinuxEnabled   bool     `toml:"selinux_enabled"`
	// LogDriverBinaries maps a log driver name to the path (or to the name to be
	// looked up in $PATH) of an external binary implementing that driver through
	// the same logging plugin protocol as nerdctl (that is, a binary accepting the
	// `_NERDCTL_INTERNAL_LOGGING <data-store>` arguments and reading the driver
	// name and options from `log-config.json`). For a driver with an entry here,
	// the external binary is used instead of the nerdctl executable; for any other
	// driver, or when the binary cannot be found, nerdctl falls back to using its
	// own executable.
	//
	// Example:
	//
	//	[log_driver_binaries]
	//	json-file = "/usr/local/bin/nerdctl-json-logger"
	LogDriverBinaries map[string]string `toml:"log_driver_binaries,omitempty"`
}

// New creates a default Config object statically,
// without interpolating CLI flags, env vars, and toml.
func New() *Config {
	return &Config{
		Debug:             false,
		DebugFull:         false,
		LogFile:           "",
		Address:           defaults.DefaultAddress,
		Namespace:         namespaces.Default,
		Snapshotter:       defaults.DefaultSnapshotter,
		CNIPath:           ncdefaults.CNIPath(),
		CNINetConfPath:    ncdefaults.CNINetConfPath(),
		DataRoot:          ncdefaults.DataRoot(),
		CgroupManager:     ncdefaults.CgroupManager(),
		InsecureRegistry:  false,
		SelinuxEnabled:    false,
		HostsDir:          ncdefaults.HostsDirs(),
		Experimental:      true,
		HostGatewayIP:     ncdefaults.HostGatewayIP(),
		KubeHideDupe:      false,
		CDISpecDirs:       ncdefaults.CDISpecDirs(),
		UsernsRemap:       "",
		DNS:               []string{},
		DNSOpts:           []string{},
		DNSSearch:         []string{},
		DisableHCSystemd:  false,
		LogDriverBinaries: map[string]string{},
	}
}
