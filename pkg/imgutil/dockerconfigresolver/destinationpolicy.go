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

package dockerconfigresolver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/containerd/callscreen"
	"github.com/containerd/containerd/v2/core/remotes/docker"
	dockerconfig "github.com/containerd/containerd/v2/core/remotes/docker/config"
	"github.com/containerd/log"
)

// newHostClientScreener returns a dockerconfig.HostOptions.UpdateHostClient hook that applies
// the containerd destination policy to the client of each registry host, so that a registry
// cannot make nerdctl send requests to internal addresses (CVE-2026-53490).
//
// The daemon enforces the same policy for the transfer service, but not for the resolvers that
// run in the nerdctl process.
//
// See https://containerd.io/docs/main/destination-policy/
func newHostClientScreener(unsafeRedirect bool) func(dockerconfig.HostClientInfo, *http.Client) error {
	type policyKey struct {
		target      string
		dialTimeout time.Duration
	}
	// containerd calls the hook again for every Resolve, Fetcher, and Pusher call. The policy has
	// to be reused across them, as it remembers the address class of the registry.
	var (
		mu       sync.Mutex
		policies = make(map[policyKey]*callscreen.Policy)
	)
	return func(info dockerconfig.HostClientInfo, client *http.Client) error {
		mu.Lock()
		defer mu.Unlock()

		key := policyKey{target: info.URL(), dialTimeout: info.Dialer.Timeout}
		policy, ok := policies[key]
		if !ok {
			var err error
			policy, err = newPolicy(unsafeRedirect,
				callscreen.WithTarget(key.target),
				callscreen.WithDialer(info.Dialer),
			)
			if err != nil {
				return err
			}
			policies[key] = policy
		}

		rt, err := policy.Wrap(client.Transport)
		if err != nil {
			return err
		}
		client.Transport = rt
		return nil
	}
}

// newDescriptorURLClient returns the client for the layer URLs embedded in image manifests.
// It only permits HTTPS to public addresses.
func newDescriptorURLClient(unsafeRedirect bool) (*http.Client, error) {
	policy, err := newPolicy(unsafeRedirect, callscreen.WithDialer(&net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}))
	if err != nil {
		return nil, err
	}
	rt, err := policy.Wrap(docker.DefaultHTTPTransport(nil))
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: rt}, nil
}

func newPolicy(unsafeRedirect bool, opts ...callscreen.Option) (*callscreen.Policy, error) {
	if unsafeRedirect {
		return callscreen.New(append(opts, callscreen.ReportOnly(),
			callscreen.OnDenial(func(ctx context.Context, d *callscreen.Denial) {
				log.G(ctx).Warnf("allowing an unsafe redirect (--unsafe-redirect): %s", describe(d))
			}))...)
	}
	return callscreen.New(append(opts,
		callscreen.OnDenial(func(ctx context.Context, d *callscreen.Denial) {
			log.G(ctx).Warnf("blocked an unsafe redirect: %s", describe(d))
			log.G(ctx).Info("Hint: you may want to try --unsafe-redirect to allow this (if you trust the registry and the image)")
		}))...)
}

// describe is similar to d.Error, but does not say "blocked", as d might have been allowed.
func describe(d *callscreen.Denial) string {
	if d.Reason == callscreen.ReasonScheme && d.URL != nil {
		return fmt.Sprintf("%s: %s", callscreen.RedactURL(d.URL.String()), d.Reason)
	}
	return fmt.Sprintf("%s port %d (%s): %s", d.Addr, d.Port, d.Class, d.Reason)
}
