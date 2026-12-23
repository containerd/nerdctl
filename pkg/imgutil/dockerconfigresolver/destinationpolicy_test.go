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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"gotest.tools/v3/assert"

	"github.com/containerd/callscreen"
)

// metadataURL is in an address class that a registry on a loopback address must not redirect to.
// The policy denies the address before connecting to it.
const metadataURL = "http://169.254.169.254/"

const testManifest = `{"schemaVersion":2}`

func serveManifest(w http.ResponseWriter) {
	w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
	w.Header().Set("Docker-Content-Digest", digest.FromString(testManifest).String())
	w.Header().Set("Content-Length", fmt.Sprint(len(testManifest)))
	io.WriteString(w, testManifest)
}

func hostOf(server *httptest.Server) string {
	_, host, _ := strings.Cut(server.URL, "://")
	return host
}

func TestResolverAllowsTokenServerInSameClass(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"token":"dummy"}`)
	}))
	defer tokenServer.Close()
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer dummy" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="test"`, tokenServer.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		serveManifest(w)
	}))
	defer registry.Close()

	host := hostOf(registry)
	resolver, err := New(t.Context(), host)
	assert.NilError(t, err)
	_, desc, err := resolver.Resolve(t.Context(), host+"/foo:latest")
	assert.NilError(t, err)
	assert.Equal(t, desc.Digest, digest.FromString(testManifest))
}

func TestResolverDeniesInternalAddress(t *testing.T) {
	testCases := []struct {
		description string
		handler     http.HandlerFunc
	}{
		{
			description: "token realm",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="test"`, metadataURL))
				w.WriteHeader(http.StatusUnauthorized)
			},
		},
		{
			description: "redirect",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, metadataURL, http.StatusTemporaryRedirect)
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			t.Setenv("DOCKER_CONFIG", t.TempDir())

			registry := httptest.NewServer(tc.handler)
			defer registry.Close()

			// Connecting to metadataURL may hang if it is not denied.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			host := hostOf(registry)
			resolver, err := New(ctx, host)
			assert.NilError(t, err)
			_, _, err = resolver.Resolve(ctx, host+"/foo:latest")
			assert.ErrorIs(t, err, callscreen.ErrDenied)
		})
	}
}

func TestResolverDeniesDowngradeToPlainHTTP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hosts directory name contains a colon")
	}
	t.Setenv("DOCKER_CONFIG", t.TempDir())

	var tokenRequests atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		tokenRequests.Add(1)
		io.WriteString(w, `{"token":"dummy"}`)
	}))
	defer tokenServer.Close()
	registry := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="test"`, tokenServer.URL))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer registry.Close()

	host := hostOf(registry)
	hostsDir := t.TempDir()
	assert.NilError(t, os.Mkdir(filepath.Join(hostsDir, host), 0o755))
	hostsTOML := fmt.Sprintf("server = %q\nskip_verify = true\n", registry.URL)
	assert.NilError(t, os.WriteFile(filepath.Join(hostsDir, host, "hosts.toml"), []byte(hostsTOML), 0o644))

	resolver, err := New(t.Context(), host, WithHostsDirs([]string{hostsDir}))
	assert.NilError(t, err)
	_, _, err = resolver.Resolve(t.Context(), host+"/foo:latest")
	assert.ErrorIs(t, err, callscreen.ErrDenied)
	assert.Equal(t, tokenRequests.Load(), int32(0))

	resolver, err = New(t.Context(), host, WithHostsDirs([]string{hostsDir}), WithUnsafeRedirect(true))
	assert.NilError(t, err)
	_, _, err = resolver.Resolve(t.Context(), host+"/foo:latest")
	assert.Assert(t, !errors.Is(err, callscreen.ErrDenied))
	assert.Assert(t, tokenRequests.Load() > 0)
}

func TestResolverDeniesInternalLayerURL(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())

	const layer = "layer"
	var internalRequests atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalRequests.Add(1)
		io.WriteString(w, layer)
	}))
	defer internal.Close()
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/blobs/") {
			io.WriteString(w, layer)
			return
		}
		serveManifest(w)
	}))
	defer registry.Close()

	host := hostOf(registry)
	for _, unsafeRedirect := range []bool{false, true} {
		internalRequests.Store(0)
		resolver, err := New(t.Context(), host, WithUnsafeRedirect(unsafeRedirect))
		assert.NilError(t, err)
		fetcher, err := resolver.Fetcher(t.Context(), host+"/foo:latest")
		assert.NilError(t, err)
		rc, err := fetcher.Fetch(t.Context(), ocispec.Descriptor{
			MediaType: ocispec.MediaTypeImageLayer,
			Digest:    digest.FromString(layer),
			Size:      int64(len(layer)),
			URLs:      []string{internal.URL},
		})
		assert.NilError(t, err)
		got, err := io.ReadAll(rc)
		rc.Close()
		assert.NilError(t, err)
		assert.Equal(t, string(got), layer)

		// Unless unsafeRedirect is set, the layer has to come from the registry, not from the
		// URL in the descriptor.
		assert.Equal(t, internalRequests.Load() > 0, unsafeRedirect)
	}
}
