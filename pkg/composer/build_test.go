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

package composer

import (
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"gotest.tools/v3/assert"
)

func buildService(name string, contexts ...string) types.ServiceConfig {
	svc := types.ServiceConfig{Name: name}
	svc.Build = &types.BuildConfig{Context: "."}
	if len(contexts) > 0 {
		svc.Build.AdditionalContexts = types.Mapping{}
		for _, c := range contexts {
			svc.Build.AdditionalContexts["ctx_"+c] = "service:" + c
		}
	}
	return svc
}

func TestBuildOrder(t *testing.T) {
	t.Parallel()

	project := &types.Project{
		Name: "proj",
		Services: types.Services{
			"app":    buildService("app", "middle", "base"),
			"middle": buildService("middle", "base"),
			"base":   buildService("base"),
			"other":  buildService("other"),
			"loopa":  buildService("loopa", "loopb"),
			"loopb":  buildService("loopb", "loopa"),
		},
	}

	testCases := []struct {
		name     string
		selected []string
		expected []string
		err      string
	}{
		{
			name:     "dependencies come first",
			selected: []string{"app"},
			expected: []string{"base", "middle", "app"},
		},
		{
			name:     "dependency order wins over name order",
			selected: []string{"app", "base", "middle"},
			expected: []string{"base", "middle", "app"},
		},
		{
			name:     "unrelated services are kept, sorted by name",
			selected: []string{"other", "base"},
			expected: []string{"base", "other"},
		},
		{
			name:     "cycle",
			selected: []string{"loopa"},
			err:      "form a cycle",
		},
		{
			name:     "unknown service",
			selected: []string{"nope"},
			err:      "no such service",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := buildOrder(project, tc.selected)
			if tc.err != "" {
				assert.ErrorContains(t, err, tc.err)
				return
			}
			assert.NilError(t, err)
			assert.DeepEqual(t, tc.expected, got)
		})
	}
}

func TestBuildOrderDisabledContextService(t *testing.T) {
	t.Parallel()

	base := buildService("base")
	base.Profiles = []string{"extra"}
	project := &types.Project{
		Name:             "proj",
		Services:         types.Services{"app": buildService("app", "base")},
		DisabledServices: types.Services{"base": base},
	}

	got, err := buildOrder(project, []string{"app"})
	assert.NilError(t, err)
	assert.DeepEqual(t, []string{"base", "app"}, got)

	_, err = buildOrder(project, []string{"nope"})
	assert.ErrorContains(t, err, "no such service")
}
