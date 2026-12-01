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
	"path/filepath"
	"testing"
)

func TestHookEnv(t *testing.T) {
	t.Run("existing XDG_RUNTIME_DIR is preserved", func(t *testing.T) {
		dir := t.TempDir()
		env := []string{"FOO=bar", "XDG_RUNTIME_DIR=" + dir, "BAZ=qux"}
		got := hookEnv(env)
		want := map[string]bool{
			"FOO=bar":                true,
			"XDG_RUNTIME_DIR=" + dir: true,
			"BAZ=qux":                true,
		}
		if len(got) != len(want) {
			t.Fatalf("expected %d entries, got %d: %v", len(want), len(got), got)
		}
		for _, e := range got {
			if !want[e] {
				t.Fatalf("unexpected entry %q in %v", e, got)
			}
		}
	})

	t.Run("missing XDG_RUNTIME_DIR is dropped", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		env := []string{"FOO=bar", "XDG_RUNTIME_DIR=" + missing, "BAZ=qux"}
		got := hookEnv(env)
		for _, e := range got {
			if e == "XDG_RUNTIME_DIR="+missing {
				t.Fatalf("stale XDG_RUNTIME_DIR should have been dropped, got %v", got)
			}
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 entries, got %d: %v", len(got), got)
		}
	})

	t.Run("empty XDG_RUNTIME_DIR is dropped", func(t *testing.T) {
		env := []string{"FOO=bar", "XDG_RUNTIME_DIR=", "BAZ=qux"}
		got := hookEnv(env)
		for _, e := range got {
			if e == "XDG_RUNTIME_DIR=" {
				t.Fatalf("empty XDG_RUNTIME_DIR should have been dropped, got %v", got)
			}
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 entries, got %d: %v", len(got), got)
		}
	})

	t.Run("env without XDG_RUNTIME_DIR is unchanged", func(t *testing.T) {
		env := []string{"FOO=bar", "BAZ=qux"}
		got := hookEnv(env)
		if len(got) != 2 {
			t.Fatalf("expected 2 entries, got %d: %v", len(got), got)
		}
	})
}

var _ = os.Getenv
