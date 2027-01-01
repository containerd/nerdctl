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

package serviceparser

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"gotest.tools/v3/assert"

	"github.com/containerd/nerdctl/v2/pkg/internal/filesystem"
	"github.com/containerd/nerdctl/v2/pkg/strutil"
	"github.com/containerd/nerdctl/v2/pkg/testutil"
)

func getContainersFromService(t *testing.T, project *types.Project, svcName string) []Container {
	t.Helper()
	svcConfig, err := project.GetService(svcName)
	assert.NilError(t, err)
	svc, err := Parse(project, svcConfig)
	assert.NilError(t, err)
	return svc.Containers
}

func TestServicePortConfigToFlagP(t *testing.T) {
	t.Parallel()
	type testCase struct {
		types.ServicePortConfig
		expected string
	}
	testCases := []testCase{
		{
			ServicePortConfig: types.ServicePortConfig{
				Mode:      "ingress",
				Target:    80,
				Published: "8080",
				Protocol:  "tcp",
			},
			expected: "8080:80/tcp",
		},
		{
			ServicePortConfig: types.ServicePortConfig{
				HostIP:    "127.0.0.1",
				Target:    80,
				Published: "8080",
			},
			expected: "127.0.0.1:8080:80",
		},
		{
			ServicePortConfig: types.ServicePortConfig{
				HostIP: "127.0.0.1",
				Target: 80,
			},
			expected: "127.0.0.1::80",
		},
	}
	for i, tc := range testCases {
		got, err := servicePortConfigToFlagP(tc.ServicePortConfig)
		if tc.expected == "" {
			if err == nil {
				t.Errorf("#%d: error is expected", i)
			}
			continue
		}
		assert.NilError(t, err)
		assert.Equal(t, tc.expected, got)
	}
}

var in = strutil.InStringSlice

func TestParse(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}

	const dockerComposeYAML = `
version: '3.1'

services:

  wordpress:
    ulimits:
      nproc: 500
      nofile:
        soft: 20000
        hard: 20000
    image: wordpress:7.1.3
    restart: always
    ports:
      - 8080:80
    extra_hosts:
      test.com: 172.19.1.1
      test2.com: 172.19.1.2
    environment:
      WORDPRESS_DB_HOST: db
      WORDPRESS_DB_USER: exampleuser
      WORDPRESS_DB_PASSWORD: examplepass
      WORDPRESS_DB_NAME: exampledb
    volumes:
      - wordpress:/var/www/html
    pids_limit: 100
    shm_size: 1G
    dns:
      - 8.8.8.8
      - 8.8.4.4
    dns_search: example.com
    dns_opt:
      - no-tld-query
    logging:
      driver: json-file
      options:
        max-size: "5K"
        max-file: "2"
    user: 1001:1001
    group_add:
      - "1001"

  db:
    image: mariadb:13.0.2
    restart: always
    environment:
      MYSQL_DATABASE: exampledb
      MYSQL_USER: exampleuser
      MYSQL_PASSWORD: examplepass
      MYSQL_RANDOM_ROOT_PASSWORD: '1'
    volumes:
      - db:/var/lib/mysql
    stop_grace_period: 1m30s
    stop_signal: SIGUSR1

volumes:
  wordpress:
  db:
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	wpSvc, err := project.GetService("wordpress")
	assert.NilError(t, err)

	wp, err := Parse(project, wpSvc)
	assert.NilError(t, err)

	t.Logf("wordpress: %+v", wp)
	assert.Assert(t, wp.PullMode == "missing")
	assert.Assert(t, wp.Image == "wordpress:7.1.3")
	assert.Assert(t, len(wp.Containers) == 1)
	wp1 := wp.Containers[0]
	assert.Assert(t, wp1.Name == DefaultContainerName(project.Name, "wordpress", "1"))
	assert.Assert(t, in(wp1.RunArgs, "--name="+wp1.Name))
	assert.Assert(t, in(wp1.RunArgs, "--hostname=wordpress"))
	assert.Assert(t, in(wp1.RunArgs, fmt.Sprintf("--net=%s_default", project.Name)))
	assert.Assert(t, in(wp1.RunArgs, "--restart=always"))
	assert.Assert(t, in(wp1.RunArgs, "-e=WORDPRESS_DB_HOST=db"))
	assert.Assert(t, in(wp1.RunArgs, "-e=WORDPRESS_DB_USER=exampleuser"))
	assert.Assert(t, in(wp1.RunArgs, "-p=8080:80/tcp"))
	assert.Assert(t, in(wp1.RunArgs, fmt.Sprintf("-v=%s_wordpress:/var/www/html", project.Name)))
	assert.Assert(t, in(wp1.RunArgs, "--pids-limit=100"))
	assert.Assert(t, in(wp1.RunArgs, "--ulimit=nproc=500"))
	assert.Assert(t, in(wp1.RunArgs, "--ulimit=nofile=20000:20000"))
	assert.Assert(t, in(wp1.RunArgs, "--dns=8.8.8.8"))
	assert.Assert(t, in(wp1.RunArgs, "--dns=8.8.4.4"))
	assert.Assert(t, in(wp1.RunArgs, "--dns-search=example.com"))
	assert.Assert(t, in(wp1.RunArgs, "--dns-option=no-tld-query"))
	assert.Assert(t, in(wp1.RunArgs, "--log-driver=json-file"))
	assert.Assert(t, in(wp1.RunArgs, "--log-opt=max-size=5K"))
	assert.Assert(t, in(wp1.RunArgs, "--log-opt=max-file=2"))
	assert.Assert(t, in(wp1.RunArgs, "--add-host=test.com:172.19.1.1"))
	assert.Assert(t, in(wp1.RunArgs, "--add-host=test2.com:172.19.1.2"))
	assert.Assert(t, in(wp1.RunArgs, "--shm-size=1073741824"))
	assert.Assert(t, in(wp1.RunArgs, "--user=1001:1001"))
	assert.Assert(t, in(wp1.RunArgs, "--group-add=1001"))

	dbSvc, err := project.GetService("db")
	assert.NilError(t, err)

	db, err := Parse(project, dbSvc)
	assert.NilError(t, err)

	t.Logf("db: %+v", db)
	assert.Assert(t, len(db.Containers) == 1)
	db1 := db.Containers[0]
	assert.Assert(t, db1.Name == DefaultContainerName(project.Name, "db", "1"))
	assert.Assert(t, in(db1.RunArgs, "--hostname=db"))
	assert.Assert(t, in(db1.RunArgs, fmt.Sprintf("-v=%s_db:/var/lib/mysql", project.Name)))
	assert.Assert(t, in(db1.RunArgs, "--stop-signal=SIGUSR1"))
	assert.Assert(t, in(db1.RunArgs, "--stop-timeout=90"))
}

func TestParseDeprecated(t *testing.T) {
	t.Parallel()
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    # scale was deprecated in favor of deploy.replicas, and is now ignored
    scale: 2
    # cpus is deprecated in favor of deploy.resources.limits.cpu, but still valid
    cpus: 0.42
    # mem_limit is deprecated in favor of deploy.resources.limits.memory, but still valid
    mem_limit: 42m
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	assert.Assert(t, len(foo.Containers) == 1)
	for i, c := range foo.Containers {
		assert.Assert(t, c.Name == DefaultContainerName(project.Name, "foo", strconv.Itoa(i+1)))
		assert.Assert(t, in(c.RunArgs, "--name="+c.Name))
		assert.Assert(t, in(c.RunArgs, fmt.Sprintf("--cpus=%f", 0.42)))
		assert.Assert(t, in(c.RunArgs, "-m=44040192"))
	}
}

func TestParseDeploy(t *testing.T) {
	t.Parallel()
	const dockerComposeYAML = `
services:
  foo: # restart=no
    image: nginx:alpine
    deploy:
      replicas: 3
      resources:
        limits:
          cpus: "0.42"
          memory: "42m"
  bar: # restart=always
    image: nginx:alpine
    deploy:
      restart_policy: {}
      resources:
        reservations:
          devices:
          - capabilities: ["gpu", "utility", "compute"]
            driver: nvidia
            count: 2
          - capabilities: ["nvidia"]
            device_ids: ["dummy", "dummy2"]
  baz: # restart=no
    image: nginx:alpine
    deploy:
      restart_policy:
        condition: none
      resources:
        reservations:
          devices:
          - capabilities: ["utility"]
            count: all
  qux: # replicas=0
    image: nginx:alpine
    deploy:
      replicas: 0
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	assert.Assert(t, len(foo.Containers) == 3)
	for i, c := range foo.Containers {
		assert.Assert(t, c.Name == DefaultContainerName(project.Name, "foo", strconv.Itoa(i+1)))
		assert.Assert(t, in(c.RunArgs, "--name="+c.Name))

		assert.Assert(t, in(c.RunArgs, "--restart=no"))
		assert.Assert(t, in(c.RunArgs, "--cpus=0.42"))
		assert.Assert(t, in(c.RunArgs, "-m=44040192"))
	}

	barSvc, err := project.GetService("bar")
	assert.NilError(t, err)

	bar, err := Parse(project, barSvc)
	assert.NilError(t, err)

	t.Logf("bar: %+v", bar)
	assert.Assert(t, len(bar.Containers) == 1)
	for _, c := range bar.Containers {
		assert.Assert(t, in(c.RunArgs, "--restart=always"))
		assert.Assert(t, in(c.RunArgs, `--gpus="capabilities=gpu,utility,compute",driver=nvidia,count=2`))
		assert.Assert(t, in(c.RunArgs, `--gpus=capabilities=nvidia,"device=dummy,dummy2"`))
	}

	bazSvc, err := project.GetService("baz")
	assert.NilError(t, err)

	baz, err := Parse(project, bazSvc)
	assert.NilError(t, err)

	t.Logf("baz: %+v", baz)
	assert.Assert(t, len(baz.Containers) == 1)
	for _, c := range baz.Containers {
		assert.Assert(t, in(c.RunArgs, "--restart=no"))
		assert.Assert(t, in(c.RunArgs, `--gpus=capabilities=utility,count=-1`))
	}

	quxSvc, err := project.GetService("qux")
	assert.NilError(t, err)

	qux, err := Parse(project, quxSvc)
	assert.NilError(t, err)

	t.Logf("qux: %+v", qux)
	assert.Assert(t, len(qux.Containers) == 0)

}

func TestParseDevices(t *testing.T) {
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    devices:
      - /dev/a
      - /dev/b:/dev/b
      - /dev/c:/dev/c:rw
      - vendor.com/class=name
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, "--device=/dev/a:/dev/a:rwm"))
		assert.Assert(t, in(c.RunArgs, "--device=/dev/b:/dev/b:rwm"))
		assert.Assert(t, in(c.RunArgs, "--device=/dev/c:/dev/c:rw"))
		assert.Assert(t, in(c.RunArgs, "--device=vendor.com/class=name"))
	}
}

func TestParseDeviceCgroupRules(t *testing.T) {
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    device_cgroup_rules:
      - "c 189:* rmw"
      - "b 8:0 r"
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, "--device-cgroup-rule=c 189:* rmw"))
		assert.Assert(t, in(c.RunArgs, "--device-cgroup-rule=b 8:0 r"))
	}
}

func TestParseCgroup(t *testing.T) {
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    cgroup: host
    cgroup_parent: foo.slice
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, "--cgroupns=host"))
		assert.Assert(t, in(c.RunArgs, "--cgroup-parent=foo.slice"))
	}
}

func TestParseRelative(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    volumes:
    - "/file1:/file1"
    - "./file2:/file2"
    # break out the project dir, but this is fine
    - "../../../../../../../../../../../../../../../../../../../../../../../../../../../../../../../../../../../file3:/file3"
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, "-v=/file1:/file1"))
		assert.Assert(t, in(c.RunArgs, fmt.Sprintf("-v=%s:/file2", filepath.Join(project.WorkingDir, "file2"))))
		assert.Assert(t, in(c.RunArgs, "-v=/file3:/file3"))
	}
}

func TestParseVolumeLongSyntax(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    volumes:
    - type: bind
      source: /src/dir1
      target: /tgt/dir1
      read_only: true
      bind:
        propagation: rshared
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, "-v=/src/dir1:/tgt/dir1:rshared,ro"))
	}
}

func TestParseVolumeCreateHostPathAll(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}
	base := t.TempDir()
	dir1 := filepath.Join(base, "missing1")
	dir2 := filepath.Join(base, "missing2")
	dockerComposeYAML := fmt.Sprintf(`
services:
  foo:
    image: nginx:alpine
    volumes:
    - type: bind
      source: %s
      target: /tgt/dir1
      bind:
        create_host_path: true
    - type: bind
      source: %s
      target: /tgt/dir2
      bind:
        create_host_path: true
    - type: bind
      source: %s
      target: /tgt/existing
`, dir1, dir2, base)
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	assert.Assert(t, len(foo.Containers) > 0)
	for _, c := range foo.Containers {
		assert.DeepEqual(t, c.Mkdir, []string{dir1, dir2})
	}
}

func TestServiceVolumeConfigToImageMount(t *testing.T) {
	t.Parallel()

	target := "/website"
	if runtime.GOOS == "windows" {
		target = `C:\website`
	}

	testCases := []struct {
		name    string
		volume  types.ServiceVolumeConfig
		want    string
		wantErr string
	}{
		{
			name: "whole image",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
				Target: target,
			},
			want: fmt.Sprintf("type=image,source=nginx:alpine,target=%s", target),
		},
		{
			name: "explicit read only",
			volume: types.ServiceVolumeConfig{
				Type:     types.VolumeTypeImage,
				Source:   "nginx:alpine",
				Target:   target,
				ReadOnly: true,
			},
			want: fmt.Sprintf("type=image,source=nginx:alpine,target=%s,readonly", target),
		},
		{
			name: "missing source",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Target: target,
			},
			wantErr: "image volume source is missing",
		},
		{
			name: "missing target",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
			},
			wantErr: "volume target is missing",
		},
		{
			name: "relative target",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
				Target: "website",
			},
			wantErr: `volume target must be an absolute path, got "website"`,
		},
		{
			name: "image subpath",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
				Target: target,
				Image:  &types.ServiceVolumeImage{SubPath: "usr/share/nginx/html"},
			},
			wantErr: "image.subpath is not yet supported",
		},
		{
			name: "bind options",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
				Target: target,
				Bind:   &types.ServiceVolumeBind{},
			},
			wantErr: "image volume does not support bind options",
		},
		{
			name: "volume options",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
				Target: target,
				Volume: &types.ServiceVolumeVolume{},
			},
			wantErr: "image volume does not support volume options",
		},
		{
			name: "tmpfs options",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
				Target: target,
				Tmpfs:  &types.ServiceVolumeTmpfs{},
			},
			wantErr: "image volume does not support tmpfs options",
		},
		{
			name: "consistency options",
			volume: types.ServiceVolumeConfig{
				Type:        types.VolumeTypeImage,
				Source:      "nginx:alpine",
				Target:      target,
				Consistency: "cached",
			},
			wantErr: "image volume does not support consistency options",
		},
		{
			name: "source containing comma",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine,type=bind,source=/",
				Target: target,
			},
			wantErr: "image volume source must not contain commas",
		},
		{
			name: "target containing comma",
			volume: types.ServiceVolumeConfig{
				Type:   types.VolumeTypeImage,
				Source: "nginx:alpine",
				Target: target + ",type=bind,source=/,target=/host",
			},
			wantErr: "volume target must not contain commas",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := serviceVolumeConfigToImageMount(tc.volume)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			assert.NilError(t, err)
			assert.Equal(t, got, tc.want)
		})
	}
}

func TestParseImageVolume(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}

	const dockerComposeYAML = `
services:
  foo:
    image: alpine
    volumes:
      - type: image
        source: nginx:alpine
        target: /website
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)
	assert.Equal(t, len(foo.Containers), 1)
	assert.Assert(t, in(foo.Containers[0].RunArgs, "--mount=type=image,source=nginx:alpine,target=/website"))
	assert.Assert(t, !in(foo.Containers[0].RunArgs, "-v=nginx:alpine:/website"))
}

func TestParseImageVolumeServiceNameIsLiteral(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}

	testCases := []struct {
		name              string
		referencedService types.ServiceConfig
		disabled          bool
	}{
		{
			name: "build service",
			referencedService: types.ServiceConfig{
				Name:          "builder",
				ContainerSpec: types.ContainerSpec{Platform: "linux/amd64"},
				WorkloadSpec:  types.WorkloadSpec{Build: &types.BuildConfig{}},
			},
		},
		{
			name: "explicit image",
			referencedService: types.ServiceConfig{
				Name: "builder",
				ContainerSpec: types.ContainerSpec{
					Image:    "nginx:alpine",
					Platform: "linux/amd64",
				},
			},
		},
		{
			name: "disabled explicit image service",
			referencedService: types.ServiceConfig{
				Name: "builder",
				ContainerSpec: types.ContainerSpec{
					Image:    "nginx:alpine",
					Platform: "linux/amd64",
				},
			},
			disabled: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app := types.ServiceConfig{
				Name: "app",
				ContainerSpec: types.ContainerSpec{
					Image:    "alpine",
					Platform: "linux/arm64",
					Volumes: []types.ServiceVolumeConfig{{
						Type:   types.VolumeTypeImage,
						Source: "builder",
						Target: "/website",
					}},
				},
			}
			project := &types.Project{
				Name:     "project",
				Services: types.Services{"app": app},
			}
			if tc.disabled {
				project.DisabledServices = types.Services{"builder": tc.referencedService}
			} else {
				project.Services["builder"] = tc.referencedService
			}

			parsed, err := Parse(project, app)
			assert.NilError(t, err)
			assert.Equal(t, parsed.Unparsed.Volumes[0].Source, "builder")
			assert.DeepEqual(t, parsed.ImageMountSources, []ImageMountSource{{
				Source:   "builder",
				Platform: "linux/arm64",
			}})
			assert.Assert(t, in(parsed.Containers[0].RunArgs,
				"--mount=type=image,source=builder,target=/website"))
			assert.Equal(t, project.Services["app"].Volumes[0].Source, "builder")
		})
	}
}

func TestParseImageVolumePreservesOtherVolumeTypes(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}

	const dockerComposeYAML = `
services:
  foo:
    image: alpine
    volumes:
      - type: image
        source: nginx:alpine
        target: /website
      - type: bind
        source: /host
        target: /bind
      - type: volume
        source: named
        target: /named
      - type: volume
        target: /anonymous
      - type: tmpfs
        target: /tmpfs
volumes:
  named:
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)
	assert.Equal(t, len(foo.Containers), 1)
	runArgs := foo.Containers[0].RunArgs
	assert.Assert(t, in(runArgs, "--mount=type=image,source=nginx:alpine,target=/website"))
	assert.Assert(t, in(runArgs, "-v=/host:/bind"))
	assert.Assert(t, in(runArgs, fmt.Sprintf("-v=%s_named:/named", project.Name)))
	assert.Assert(t, in(runArgs, "-v=/anonymous"))
	assert.Assert(t, in(runArgs, "--tmpfs=/tmpfs"))
}

func TestTmpfsVolumeLongSyntax(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}

	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    volumes:
      - type: tmpfs
        target: /target
        read_only: true
        tmpfs:
          size: 2G
          mode: 0o1770
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, "--tmpfs=/target:ro,size=2147483648,mode=1770"))
	}
}

func TestParseNetworkMode(t *testing.T) {
	t.Parallel()
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    network_mode: host
    container_name: nginx
  bar:
    image: alpine:3.14
    network_mode: container:nginx
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, "--net=host"))
	}

	barSvc, err := project.GetService("bar")
	assert.NilError(t, err)

	bar, err := Parse(project, barSvc)
	assert.NilError(t, err)

	t.Logf("bar: %+v", bar)
	for _, c := range bar.Containers {
		assert.Assert(t, in(c.RunArgs, "--net=container:nginx"))
		assert.Assert(t, !in(c.RunArgs, "--hostname=bar"))
	}

}

func TestParseHostname(t *testing.T) {
	t.Parallel()
	const dockerComposeYAML = `
services:
  implicit:
    image: nginx:alpine
  explicit:
    image: nginx:alpine
    hostname: myhost
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	// An explicit hostname is always passed through.
	for _, c := range getContainersFromService(t, project, "explicit") {
		assert.Assert(t, in(c.RunArgs, "--hostname=myhost"))
	}

	// Without a hostname, the service name is used as the default, except on Windows
	// where --hostname is rejected.
	for _, c := range getContainersFromService(t, project, "implicit") {
		if runtime.GOOS == "windows" {
			for _, arg := range c.RunArgs {
				assert.Assert(t, !strings.HasPrefix(arg, "--hostname"), "unexpected %q", arg)
			}
		} else {
			assert.Assert(t, in(c.RunArgs, "--hostname=implicit"))
		}
	}
}

func TestParseConfigs(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("test is not compatible with windows")
	}
	const dockerComposeYAML = `
services:
  foo:
    image: nginx:alpine
    secrets:
    - secret1
    - source: secret2
      target: secret2-foo
    - source: secret3
      target: /mnt/secret3-foo
    configs:
    - config1
    - source: config2
      target: /mnt/config2-foo
secrets:
  secret1:
    file: ./secret1
  secret2:
    file: ./secret2
  secret3:
    file: ./secret3
configs:
  config1:
    file: ./config1
  config2:
    file: ./config2
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	for _, f := range []string{"secret1", "secret2", "secret3", "config1", "config2"} {
		err = filesystem.WriteFile(filepath.Join(project.WorkingDir, f), []byte("content-"+f), 0444)
		assert.NilError(t, err)
	}

	fooSvc, err := project.GetService("foo")
	assert.NilError(t, err)

	foo, err := Parse(project, fooSvc)
	assert.NilError(t, err)

	t.Logf("foo: %+v", foo)
	for _, c := range foo.Containers {
		assert.Assert(t, in(c.RunArgs, fmt.Sprintf("-v=%s:/run/secrets/secret1:ro", filepath.Join(project.WorkingDir, "secret1"))))
		assert.Assert(t, in(c.RunArgs, fmt.Sprintf("-v=%s:/run/secrets/secret2-foo:ro", filepath.Join(project.WorkingDir, "secret2"))))
		assert.Assert(t, in(c.RunArgs, fmt.Sprintf("-v=%s:/mnt/secret3-foo:ro", filepath.Join(project.WorkingDir, "secret3"))))
		assert.Assert(t, in(c.RunArgs, fmt.Sprintf("-v=%s:/config1:ro", filepath.Join(project.WorkingDir, "config1"))))
		assert.Assert(t, in(c.RunArgs, fmt.Sprintf("-v=%s:/mnt/config2-foo:ro", filepath.Join(project.WorkingDir, "config2"))))
	}
}

func TestParseRestartPolicy(t *testing.T) {
	t.Parallel()
	const dockerComposeYAML = `
services:
  onfailure_no_count:
    image: alpine:3.14
    restart: on-failure
  onfailure_with_count:
    image: alpine:3.14
    restart: on-failure:10
  onfailure_ignore:
    image: alpine:3.14
    restart: on-failure:3.14
  unless_stopped:
    image: alpine:3.14
    restart: unless-stopped
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	var c Container
	c = getContainersFromService(t, project, "onfailure_no_count")[0]
	assert.Assert(t, in(c.RunArgs, "--restart=on-failure"))

	c = getContainersFromService(t, project, "onfailure_with_count")[0]
	assert.Assert(t, in(c.RunArgs, "--restart=on-failure:10"))

	c = getContainersFromService(t, project, "onfailure_ignore")[0]
	assert.Assert(t, !in(c.RunArgs, "--restart=on-failure:3.14"))

	c = getContainersFromService(t, project, "unless_stopped")[0]
	assert.Assert(t, in(c.RunArgs, "--restart=unless-stopped"))
}

func TestParseDeployRestartPolicy(t *testing.T) {
	t.Parallel()
	const dockerComposeYAML = `
services:
  any:
    image: alpine:3.14
    deploy:
      restart_policy:
        condition: any
        max_attempts: 5
  none:
    image: alpine:3.14
    deploy:
      restart_policy:
        condition: none
  onfailure_no_count:
    image: alpine:3.14
    deploy:
      restart_policy:
        condition: on-failure
  onfailure_with_count:
    image: alpine:3.14
    deploy:
      restart_policy:
        condition: on-failure
        max_attempts: 5
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	var c Container
	c = getContainersFromService(t, project, "any")[0]
	assert.Assert(t, in(c.RunArgs, "--restart=always"))

	c = getContainersFromService(t, project, "none")[0]
	assert.Assert(t, in(c.RunArgs, "--restart=no"))

	c = getContainersFromService(t, project, "onfailure_no_count")[0]
	assert.Assert(t, in(c.RunArgs, "--restart=on-failure"))

	c = getContainersFromService(t, project, "onfailure_with_count")[0]
	assert.Assert(t, in(c.RunArgs, "--restart=on-failure:5"))
}

func TestParseHealthCheck(t *testing.T) {
	t.Parallel()
	const dockerComposeYAML = `
services:
  cmd_shell:
    image: alpine:3.14
    healthcheck:
      test: ["CMD-SHELL", "curl -f http://localhost || exit 1"]
      interval: 30s
      timeout: 10s
      retries: 3
      start_period: 5s
      start_interval: 2s
  cmd_exec:
    image: alpine:3.14
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost"]
      interval: 1m
  disabled_flag:
    image: alpine:3.14
    healthcheck:
      disable: true
      test: ["CMD", "curl", "-f", "http://localhost"]
  disabled_none:
    image: alpine:3.14
    healthcheck:
      test: ["NONE"]
`
	comp := testutil.NewComposeDir(t, dockerComposeYAML)
	defer comp.CleanUp()

	project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
	assert.NilError(t, err)

	var c Container

	c = getContainersFromService(t, project, "cmd_shell")[0]
	assert.Assert(t, in(c.RunArgs, "--health-cmd=curl -f http://localhost || exit 1"))
	assert.Assert(t, in(c.RunArgs, "--health-interval=30s"))
	assert.Assert(t, in(c.RunArgs, "--health-timeout=10s"))
	assert.Assert(t, in(c.RunArgs, "--health-retries=3"))
	assert.Assert(t, in(c.RunArgs, "--health-start-period=5s"))
	assert.Assert(t, in(c.RunArgs, "--health-start-interval=2s"))

	c = getContainersFromService(t, project, "cmd_exec")[0]
	assert.Assert(t, in(c.RunArgs, "--health-cmd=curl -f http://localhost"))
	assert.Assert(t, in(c.RunArgs, "--health-interval=1m0s"))

	c = getContainersFromService(t, project, "disabled_flag")[0]
	assert.Assert(t, in(c.RunArgs, "--no-healthcheck"))
	assert.Assert(t, !slices.ContainsFunc(c.RunArgs, func(s string) bool {
		return strings.HasPrefix(s, "--health-cmd=")
	}))

	c = getContainersFromService(t, project, "disabled_none")[0]
	assert.Assert(t, in(c.RunArgs, "--no-healthcheck"))
}

func TestParseDeployCPULimitPrecision(t *testing.T) {
	t.Parallel()
	for _, cpus := range []string{"0.125", "0.375", "0.001"} {
		t.Run(cpus, func(t *testing.T) {
			t.Parallel()
			comp := testutil.NewComposeDir(t, fmt.Sprintf(`
services:
  foo:
    image: nginx:alpine
    deploy:
      resources:
        limits:
          cpus: %q
`, cpus))
			defer comp.CleanUp()

			project, err := testutil.LoadProject(comp.YAMLFullPath(), comp.ProjectName(), nil)
			assert.NilError(t, err)
			fooSvc, err := project.GetService("foo")
			assert.NilError(t, err)
			foo, err := Parse(project, fooSvc)
			assert.NilError(t, err)
			assert.Assert(t, len(foo.Containers) == 1)
			assert.Assert(t, in(foo.Containers[0].RunArgs, "--cpus="+cpus), foo.Containers[0].RunArgs)
		})
	}
}
