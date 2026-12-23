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
	"testing"
	"time"

	"gotest.tools/v3/assert"
)

func TestPruneFiltersMatch(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	createdAt := now.Add(-2 * time.Hour)
	labels := map[string]string{"foo": "bar", "list": "a,b", "eq": "a=b", "empty": "", "space": "a "}

	testCases := []struct {
		name     string
		filters  []string
		labels   map[string]string
		expected bool
	}{
		{"no filter", nil, labels, true},
		{"until duration, older", []string{"until=1h"}, labels, true},
		{"until duration, newer", []string{"until=3h"}, labels, false},
		{"until is inclusive", []string{"until=2h"}, labels, true},
		{"until RFC3339, older", []string{"until=2026-01-02T11:00:00Z"}, labels, true},
		{"until RFC3339, newer", []string{"until=2026-01-02T09:00:00Z"}, labels, false},
		{"until date", []string{"until=2026-01-02"}, labels, false},
		{"until unix timestamp, older", []string{"until=1767351600"}, labels, true},
		{"until unix timestamp, newer", []string{"until=1767344400"}, labels, false},
		{"until unix epoch", []string{"until=0"}, labels, false},
		{"label key", []string{"label=foo"}, labels, true},
		{"label key and value", []string{"label=foo=bar"}, labels, true},
		{"label other value", []string{"label=foo=baz"}, labels, false},
		{"label empty value is not a wildcard", []string{"label=foo="}, labels, false},
		{"label empty value", []string{"label=empty="}, labels, true},
		{"label missing", []string{"label=missing"}, labels, false},
		{"label value with comma", []string{"label=list=a,b"}, labels, true},
		{"label value with equal sign", []string{"label=eq=a=b"}, labels, true},
		{"labels are ANDed", []string{"label=foo", "label=missing"}, labels, false},
		{"label without any label", []string{"label=foo"}, nil, false},
		{"not label key", []string{"label!=foo"}, labels, false},
		{"not label key and value", []string{"label!=foo=bar"}, labels, false},
		{"not label other value", []string{"label!=foo=baz"}, labels, true},
		{"not label missing", []string{"label!=missing"}, labels, true},
		{"not label without any label", []string{"label!=foo"}, nil, true},
		{"not labels, all present", []string{"label!=foo", "label!=list"}, labels, false},
		{"not labels, some present", []string{"label!=foo", "label!=missing"}, labels, true},
		{"empty label key matches nothing", []string{"label="}, labels, false},
		{"not empty label key excludes nothing", []string{"label!="}, labels, true},
		{"until and label", []string{"until=1h", "label=foo"}, labels, true},
		{"until and label, newer", []string{"until=3h", "label=foo"}, labels, false},
		{"name is case-insensitive and trimmed", []string{" Label =foo"}, labels, true},
		{"until is trimmed", []string{"until= 1h "}, labels, true},
		{"label value with space", []string{"label=space=a "}, labels, true},
		{"label value missing the space", []string{"label=space=a"}, labels, false},
		{"label value with extra space", []string{"label=foo=bar "}, labels, false},
		{"not label value with space", []string{"label!=space=a "}, labels, false},
		{"not label value with extra space", []string{"label!=foo=bar "}, labels, true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			filters, err := parsePruneFilters(tc.filters, now)
			assert.NilError(t, err)
			assert.Equal(t, filters.match(createdAt, tc.labels), tc.expected)
		})
	}
}

func TestParsePruneFiltersInvalid(t *testing.T) {
	t.Parallel()

	for _, filters := range [][]string{
		{""},
		{"label"},
		{"=foo"},
		{"unknown=foo"},
		{"until="},
		{"until=invalid"},
		{"until=2026-13-01"},
		{"until=1h", "until=2h"},
	} {
		_, err := parsePruneFilters(filters, time.Now())
		assert.Assert(t, err != nil, "expected an error for %q", filters)
	}
}
