# nerdctl-json-logger

A standalone Rust implementation of nerdctl's `json-file` logging driver.

It is a drop-in logging binary for the [containerd runtime v2 logging plugin
protocol](https://github.com/containerd/containerd/blob/main/docs/runtime-v2.md#logging):
it reads a container's stdout/stderr from fd 3/fd 4, writes Docker-compatible
JSON log entries to the same on-disk location as nerdctl, and signals readiness
on fd 5 (`CONTAINER_WAIT`). It also implements `logs`/`path` subcommands that
read those files back.

The on-disk format, the `log-config.json`/`logger-lock` files and the rotation
semantics are ports of the corresponding Go code (`pkg/logging`,
`pkg/logging/jsonfile`, `pkg/logging/tail`, `pkg/timestamp`,
`github.com/fahedouch/go-logrotate`, `github.com/docker/go-units`), so log
files produced by this binary are interchangeable with nerdctl's.

## Build

From the top level of the repository:

```console
$ make                               # builds nerdctl and _output/nerdctl-json-logger
$ make log-driver-binaries           # builds only _output/nerdctl-json-logger
$ make install-log-driver-binaries   # builds it and installs it to $(BINDIR), /usr/local/bin by default
```

The logger is part of the default `make` target (`all`), while `make binaries`
still builds nerdctl alone, so nerdctl can be built without a Rust toolchain.
`make install` installs the logger as well when it has already been built (it is
skipped with a hint otherwise). Use `PREFIX`, `BINDIR` or `DESTDIR` to change
the destination, e.g. `make install-log-driver-binaries BINDIR=/usr/bin`.

The Makefile builds the logger for the musl variant of the host triple
(`x86_64-unknown-linux-musl` on amd64, `aarch64-unknown-linux-musl` on arm64)
with `-C target-feature=+crt-static -C relocation-model=static`, so the result
is a fully static executable:

```console
$ file _output/nerdctl-json-logger
_output/nerdctl-json-logger: ELF 64-bit LSB executable, ..., statically linked, ...
```

That target has to be installed once with
`rustup target add x86_64-unknown-linux-musl`. Cross-compile by overriding
`LOG_DRIVER_TARGET=aarch64-unknown-linux-musl`, and override
`LOG_DRIVER_RUSTFLAGS=` if a different linkage is wanted.

Or build it directly with cargo:

```console
$ cd extras/nerdctl-json-logger
$ cargo build --release --target x86_64-unknown-linux-musl
$ cargo test
```

The Makefile target builds with `--release --locked`; pass
`CARGO_BUILD_FLAGS=` to relax that.

## Usage

### As a containerd logging binary (`ctr`)

```console
$ ctr run --rm \
    --log-uri 'binary:///abs/path/nerdctl-json-logger?_NERDCTL_INTERNAL_LOGGING=/var/lib/nerdctl' \
    docker.io/library/busybox:latest mycontainer /bin/sh -c 'echo hello; echo oops >&2'
$ cat /var/lib/nerdctl/containers/default/mycontainer/mycontainer-json.log
{"log":"hello\n","stream":"stdout","time":"2024-07-12T03:09:24.123456789Z"}
{"log":"oops\n","stream":"stderr","time":"2024-07-12T03:09:24.123456790Z"}
```

The shim starts the binary as

```text
<binary> _NERDCTL_INTERNAL_LOGGING <data-root>
```

with `CONTAINER_ID`/`CONTAINER_NAMESPACE` in the environment, the container's
stdout on fd 3, stderr on fd 4 and the readiness pipe on fd 5.

### As a nerdctl log driver

nerdctl accepts a URI as the value of `--log-driver`. The data root in the URI
must be the directory that directly contains `containers/`, which for nerdctl
is *not* `--data-root` but `<data-root>/<addr-hash>`: nerdctl keeps
per-containerd-address state under a directory named after the first 8 hex
digits of the SHA-256 of the containerd socket path
(`clientutil.DataStore`). With the default socket:

```console
$ addr_hash=$(printf %s /run/containerd/containerd.sock | sha256sum | cut -c1-8)
$ data_store=/var/lib/nerdctl/$addr_hash   # e.g. /var/lib/nerdctl/1935db59
$ nerdctl run --name mycontainer \
    --log-driver "binary://$PWD/nerdctl-json-logger?_NERDCTL_INTERNAL_LOGGING=$data_store" \
    busybox echo hello
$ id=$(nerdctl inspect mycontainer --format '{{.Id}}')
$ cat "$data_store/containers/default/$id/$id-json.log"
```

(Avoid `nerdctl run --rm` here: removing the container also removes its
directory and therefore the log file, exactly like nerdctl's own logger.)

In this mode nerdctl does not write `log-config.json`, so the binary falls back
to the `json-file` defaults (100 MiB rotation threshold, keep every rotated
file) and creates `<data_store>/containers/<ns>/<id>/` on demand. `nerdctl
logs` refuses to read a container that has no `log-config.json`, so use
`nerdctl create` + `start` when both rotation limits and `nerdctl logs` are
wanted:

```console
$ id=$(nerdctl create --name mycontainer-rot \
    --log-driver "binary://$PWD/nerdctl-json-logger?_NERDCTL_INTERNAL_LOGGING=$data_store" \
    busybox echo hello)
$ mkdir -p "$data_store/containers/default/$id"
$ printf '{"driver":"json-file","opts":{"max-size":"10m","max-file":"3"},"address":""}' \
    > "$data_store/containers/default/$id/log-config.json"
$ nerdctl start mycontainer-rot
$ nerdctl logs mycontainer-rot
```

(Containers created with `nerdctl --log-driver json-file` already have this
file, and can be pointed at this binary by replacing the `binary://` log URI
with the one above. `nerdctl rm` deletes the container directory, including the
log file, like it does for its own logger.)

### As the default log driver

Instead of passing `--log-driver` every time, nerdctl can be told to use an
external binary as its logging driver: plain `nerdctl run` (and `create`,
`compose up`, ...) then uses this binary, while keeping the `json-file` driver
semantics — nerdctl still writes `log-config.json`, so `nerdctl logs`,
`--log-opt max-size/max-file` and rotation keep working, and the
`<data-root>/<addr-hash>` data store is filled in automatically.

The setting maps a **driver name** to a binary, so other drivers can be
implemented by other binaries (or by nerdctl itself) later on; only drivers
listed here use an external binary:

```toml
# /etc/nerdctl/nerdctl.toml
[log_driver_binaries]
json-file = "/usr/local/bin/nerdctl-json-logger"
```

The binary may also be a name looked up in `$PATH`. The same mapping can be
given as `<driver>=<binary>` pairs through `$NERDCTL_LOG_DRIVER_BINARIES`:

```console
$ export NERDCTL_LOG_DRIVER_BINARIES=json-file=nerdctl-json-logger
```

```console
$ nerdctl run -d --name date-printer busybox sh -c 'while true; do date; sleep 1; done'
$ nerdctl logs -t --tail 3 date-printer
2024-07-12T03:09:24.123456789Z Fri Jul 12 03:09:24 UTC 2024
2024-07-12T03:09:25.123456789Z Fri Jul 12 03:09:25 UTC 2024
2024-07-12T03:09:26.123456789Z Fri Jul 12 03:09:26 UTC 2024
```

If the binary cannot be found (wrong path, not executable, removed) nerdctl logs
a warning and falls back to its own executable, so the setting is safe to leave
in place on hosts where the binary is only sometimes installed. The lookup
happens when the container is created: containers created earlier keep the log
URI they were created with, and switching them means recreating the container.

### Reading logs

```console
$ nerdctl-json-logger logs --data-root /var/lib/nerdctl/1935db59 --namespace default <id>
$ nerdctl-json-logger logs -f -t -n 20 --since 10m <id>
$ nerdctl-json-logger path <id>
```

`--data-root` is the directory that contains `containers/` (see
[above](#as-a-nerdctl-log-driver) for the nerdctl `addr-hash` level), and the
container must be identified by its full ID: these subcommands do not talk to
containerd, so they cannot resolve names.

`logs` mirrors `nerdctl logs`: `-f/--follow`, `-t/--timestamps`, `-n/--tail`
(`all` by default), `--since` and `--until` (RFC 3339 timestamps, Unix
timestamps or Go durations such as `42m`).

## Compatibility notes

* One JSON entry per line, field order `log`, `stream`, `time`, Go's HTML
  escaping (`<`, `>`, `&` become `\u003c`, `\u003e`, `\u0026`), trailing
  newline, `time` formatted as RFC 3339 with nanoseconds in UTC, `log`/`stream`
  omitted when empty, invalid UTF-8 replaced by one U+FFFD per invalid byte.
* The log file is `<data-root>/containers/<ns>/<id>/<id>-json.log` (or the
  `log-path` option), created with mode 0600 without truncating an existing
  file. `<data-root>` is the value of `_NERDCTL_INTERNAL_LOGGING`, i.e. whatever
  the shim/nerdctl passes, so the path matches the Go implementation for the
  same container directory.
* `logger-lock` is held with `flock(LOCK_EX)` for the whole container lifetime,
  exactly like nerdctl's `WaitForLogger`, so `nerdctl logs -f` can wait for the
  final entries.
* Rotation follows go-logrotate: `<file>.<n>` backups with a monotonically
  increasing counter (not renumbered, not restored from disk), `max-size`
  parsed with `go-units.FromHumanSize` (decimal units), `max-backups =
  max-file - 1`, `max-file` unset keeps every rotated file. Rotated files are
  ordered by birth time; when several backups share a birth time (renames keep
  the original file's birth time, so this is the common case) the newest by
  modification time is kept.
* A trailing fragment without a newline is written immediately as its own entry
  (nerdctl issue #5006), and is not given a trailing newline.
* `SIGTERM` (shim teardown) drains whatever is already in the pipes, closes the
  log file and exits 0.
* Drivers other than `json-file` are rejected; `none` is a no-op that still
  signals readiness.
* When `log-config.json` is missing (nerdctl given a URI log driver, or a
  container created by nerdctl < 0.20) the `json-file` defaults are used, and
  the container directory is created on demand. nerdctl's own logger is a no-op
  in that case, so this is a deliberate extension that makes the binary usable
  as a standalone plugin.
* The readiness byte written to fd 5 satisfies both the legacy `binary://`
  scheme (which only requires the pipe to be closed) and `binary-v2://`.

## Verified against nerdctl

Checked on a Linux host with containerd 2.4 and nerdctl HEAD, using both
`ctr run --log-uri binary://...` and `nerdctl run/create/start` with the URI
above:

* the same container output written by nerdctl's own `json-file` logger and by
  this binary produces byte-identical files once the `time` fields are
  normalized (`nerdctl --log-driver json-file` vs `--log-driver binary://...`);
* `nerdctl logs <name>` reads the log file written by this binary;
* with `json-file` mapped in `log_driver_binaries` (in `nerdctl.toml` or through
  `$NERDCTL_LOG_DRIVER_BINARIES`), a plain `nerdctl run -d` starts this binary as
  the logger for the container (the shim's process table shows
  `<binary> _NERDCTL_INTERNAL_LOGGING <data-store>`) while nerdctl still writes
  `log-config.json`, so `nerdctl logs -t --tail` works; when the configured
  binary is missing, nerdctl warns and starts itself as the logger instead;
* `max-size`/`max-file` produce the same set of `<file>.<n>` backups as the Go
  implementation, with entries in the same order;
* the binary is started by the shim for detached containers (and by the nerdctl
  client through `pkg/cioutil` for foreground `run`), keeps writing after
  `nerdctl stop` while the shim still owns the fifos, and exits releasing
  `logger-lock` once the task is deleted.

Note that containers whose image defines an `ENTRYPOINT` keep it when a command
is passed to `nerdctl run`, so use an image with a plain entrypoint (e.g.
`busybox`) when the goal is only to produce log output.

## Source layout

| Module | Ported from |
| --- | --- |
| `src/driver.rs` | `core/runtime/v2/logging`, `pkg/logging/logging.go` |
| `src/entry.rs` | `pkg/logging/jsonfile` (`Entry`, Go `encoding/json`) |
| `src/rotate.rs` | `github.com/fahedouch/go-logrotate` v0.3.0 |
| `src/tail.rs` | `pkg/logging/tail` |
| `src/timestamp.rs` | `pkg/timestamp` |
| `src/units.rs` | `github.com/docker/go-units` (`FromHumanSize`) |
| `src/viewer.rs` | `pkg/logging/log_viewer.go`, `json_logger.go` |
| `src/config.rs` | `pkg/logging` (`LogConfig`, on-disk layout) |
| `src/lock.rs` | `pkg/internal/filesystem.WithLock` |
