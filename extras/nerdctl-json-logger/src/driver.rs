// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! The containerd runtime v2 logging plugin side of the binary.
//!
//! containerd's shim starts the logger as
//!
//! ```text
//! <binary> _NERDCTL_INTERNAL_LOGGING <data-root>
//! ```
//!
//! with the container's stdout on fd 3, stderr on fd 4, and a "ready" pipe on
//! fd 5 (writing one byte to it, then closing it, lets the container start).
//! `CONTAINER_ID` and `CONTAINER_NAMESPACE` are passed through the environment.
//! This matches `pkg/logging` in nerdctl and
//! `core/runtime/v2/logging.Run` in containerd.

use crate::config::{self, LogConfig};
use crate::entry::{self, Entry};
use crate::lock::FileLock;
use crate::rotate::RotatingFile;
use crate::units;
use anyhow::{bail, Context, Result};
use std::collections::BTreeMap;
use std::env;
use std::fs::{self, File, OpenOptions};
use std::io::{self, Read, Write};
use std::os::fd::{AsRawFd, FromRawFd, RawFd};
use std::os::unix::fs::{OpenOptionsExt, PermissionsExt};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

/// Magic argv[1] that selects the containerd logging plugin mode.
pub const MAGIC_ARGV1: &str = "_NERDCTL_INTERNAL_LOGGING";

/// Poll timeout, so that SIGTERM is handled promptly.
const POLL_TIMEOUT_MS: libc::c_int = 100;

/// Rotation settings derived from `log-config.json`'s `opts`.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct DriverOptions {
    /// `max-size` in bytes; `0` means go-logrotate's 100 MiB default.
    pub max_bytes: i64,
    /// `max-file - 1`, i.e. how many rotated files to keep.
    pub max_backups: usize,
}

impl DriverOptions {
    /// Parse `max-size` / `max-file` exactly like `JSONLogger.PreProcess`.
    pub fn from_opts(opts: &BTreeMap<String, String>) -> Result<Self> {
        let max_bytes = match opts.get(config::MAX_SIZE) {
            Some(value) => {
                let parsed = units::from_human_size(value).map_err(anyhow::Error::msg)?;
                if parsed <= 0 {
                    bail!("max-size must be a positive number");
                }
                parsed
            }
            None => 0,
        };

        let max_file: i64 = match opts.get(config::MAX_FILE) {
            Some(value) => value
                .parse()
                .with_context(|| format!("invalid max-file value {value:?}"))?,
            None => 1,
        };
        if max_file < 1 {
            bail!("max-file cannot be less than 1");
        }

        Ok(DriverOptions {
            max_bytes,
            max_backups: (max_file - 1) as usize,
        })
    }
}

/// Writes entries to the (rotating) json-file log.
pub struct LogSink {
    writer: RotatingFile,
}

impl LogSink {
    pub fn new(path: PathBuf, options: DriverOptions) -> Self {
        LogSink {
            writer: RotatingFile::new(path, options.max_bytes, options.max_backups),
        }
    }

    /// Split a chunk of container output into entries.
    ///
    /// This reproduces nerdctl's synchronous driver: every complete line is
    /// written as it is read, and a trailing fragment without a newline is
    /// written immediately as its own entry (so that the last output of a
    /// container is not lost when the shim tears the logger down).
    pub fn emit_bytes(&mut self, stream: &str, bytes: &[u8]) -> io::Result<()> {
        let mut start = 0;
        while let Some(pos) = bytes[start..].iter().position(|&b| b == b'\n') {
            let end = start + pos + 1;
            self.emit_line(stream, &bytes[start..end])?;
            start = end;
        }
        if start < bytes.len() {
            self.emit_line(stream, &bytes[start..])?;
        }
        Ok(())
    }

    fn emit_line(&mut self, stream: &str, line: &[u8]) -> io::Result<()> {
        let entry = Entry::new(stream, entry::from_bytes(line));
        self.writer.write(entry.encode().as_bytes())
    }

    /// Flush and close the log file.
    pub fn close(&mut self) -> io::Result<()> {
        self.writer.close()
    }
}

struct StreamState {
    fd: RawFd,
    name: &'static str,
    open: bool,
}

/// Read one chunk from `file`, writing it to the sink.
///
/// Returns `true` when more data may be available immediately.
fn read_once(
    file: &mut File,
    state: &mut StreamState,
    sink: &mut LogSink,
    buf: &mut [u8],
) -> io::Result<bool> {
    if !state.open {
        return Ok(false);
    }
    loop {
        match file.read(buf) {
            Ok(0) => {
                state.open = false;
                return Ok(false);
            }
            Ok(n) => {
                sink.emit_bytes(state.name, &buf[..n])?;
                return Ok(true);
            }
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) if e.kind() == io::ErrorKind::WouldBlock => return Ok(false),
            Err(e) => return Err(e),
        }
    }
}

/// Build a `pollfd` for a stream, ignoring it once it reached EOF.
///
/// `poll()` skips entries with a negative fd; without this, a stream that is
/// at EOF keeps reporting `POLLIN` and the loop would spin at 100% CPU until
/// the other stream closes.
fn poll_fd_for(state: &StreamState) -> libc::pollfd {
    libc::pollfd {
        fd: if state.open { state.fd } else { -1 },
        events: libc::POLLIN,
        revents: 0,
    }
}

/// Check that a file descriptor inherited from the shim is open.
///
/// `File::from_raw_fd` takes ownership without validating the fd, and
/// dropping a `File` whose fd was never open aborts the process with an
/// "IO Safety violation"; report a proper error instead.
fn check_inherited_fd(fd: RawFd, what: &str) -> Result<()> {
    if unsafe { libc::fcntl(fd, libc::F_GETFD) } < 0 {
        let err = io::Error::last_os_error();
        bail!("{what} is expected on fd {fd}, which is not open: {err}");
    }
    Ok(())
}

fn set_nonblocking(fd: RawFd) -> io::Result<()> {
    let flags = unsafe { libc::fcntl(fd, libc::F_GETFL) };
    if flags < 0 {
        return Err(io::Error::last_os_error());
    }
    if unsafe { libc::fcntl(fd, libc::F_SETFL, flags | libc::O_NONBLOCK) } < 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(())
}

/// Copy container output to the sink until both streams reach EOF or `stop`
/// is set (SIGTERM). On stop, data already buffered in the pipes is drained
/// first.
pub fn pump(
    stdout: &mut File,
    stderr: &mut File,
    sink: &mut LogSink,
    stop: &AtomicBool,
) -> io::Result<()> {
    let mut states = [
        StreamState {
            fd: stdout.as_raw_fd(),
            name: "stdout",
            open: true,
        },
        StreamState {
            fd: stderr.as_raw_fd(),
            name: "stderr",
            open: true,
        },
    ];
    set_nonblocking(states[0].fd)?;
    set_nonblocking(states[1].fd)?;

    let mut buf = vec![0_u8; 32 * 1024];

    while !stop.load(Ordering::Relaxed) && states.iter().any(|s| s.open) {
        let mut fds = [poll_fd_for(&states[0]), poll_fd_for(&states[1])];
        let rc =
            unsafe { libc::poll(fds.as_mut_ptr(), fds.len() as libc::nfds_t, POLL_TIMEOUT_MS) };
        if rc < 0 {
            let err = io::Error::last_os_error();
            if err.kind() == io::ErrorKind::Interrupted {
                continue;
            }
            return Err(err);
        }
        if rc == 0 {
            continue;
        }

        if fds[0].revents != 0 {
            while read_once(stdout, &mut states[0], sink, &mut buf)? {}
        }
        if fds[1].revents != 0 {
            while read_once(stderr, &mut states[1], sink, &mut buf)? {}
        }
    }

    if stop.load(Ordering::Relaxed) {
        // Best effort: write whatever is already sitting in the pipes.
        while read_once(stdout, &mut states[0], sink, &mut buf)? {}
        while read_once(stderr, &mut states[1], sink, &mut buf)? {}
    }

    Ok(())
}

/// Create `path` (and its parents) with mode 0700 when it does not exist yet,
/// like `os.MkdirAll(dir, 0700)` in nerdctl.
fn ensure_dir(path: &Path) -> io::Result<()> {
    if path.as_os_str().is_empty() || path.exists() {
        return Ok(());
    }
    // Remember every directory that does not exist yet, so that all of them end
    // up with mode 0700 and not with the default 0777 & !umask.
    let mut created: Vec<&Path> = Vec::new();
    for ancestor in path.ancestors() {
        if ancestor.as_os_str().is_empty() || ancestor.exists() {
            break;
        }
        created.push(ancestor);
    }
    fs::create_dir_all(path)?;
    for dir in created {
        let _ = fs::set_permissions(dir, fs::Permissions::from_mode(0o700));
    }
    Ok(())
}

/// Create the log file (and its directory) if it does not exist yet, like
/// `JSONLogger.Init`.
pub fn init_log_file(path: &Path) -> io::Result<()> {
    if let Some(dir) = path.parent() {
        ensure_dir(dir)?;
    }
    if !path.exists() {
        OpenOptions::new()
            .create(true)
            .write(true)
            .truncate(false)
            .mode(0o600)
            .open(path)?;
    }
    Ok(())
}

/// Tell the shim that the logging binary is ready and the container may start.
///
/// This is `ready()` from containerd's `logging.Run`: write one byte to the
/// `CONTAINER_WAIT` pipe (fd 5) and close it.
fn signal_ready(ready: &mut File) -> Result<()> {
    ready
        .write_all(&[0])
        .context("failed to signal readiness to the shim")
}

/// Entry point for `_NERDCTL_INTERNAL_LOGGING <data-root>`.
pub fn run(data_root: &str) -> Result<()> {
    let id = env::var("CONTAINER_ID").context("CONTAINER_ID is not set")?;
    let namespace = env::var("CONTAINER_NAMESPACE").context("CONTAINER_NAMESPACE is not set")?;
    config::validate_component("container ID", &id)?;
    config::validate_component("namespace", &namespace)?;

    // fds 3, 4 and 5 are set up by the shim (see logging.Run in containerd).
    check_inherited_fd(3, "container stdout")?;
    check_inherited_fd(4, "container stderr")?;
    check_inherited_fd(5, "logging readiness pipe")?;
    let mut stdout = unsafe { File::from_raw_fd(3) };
    let mut stderr = unsafe { File::from_raw_fd(4) };
    let mut ready = unsafe { File::from_raw_fd(5) };

    let data_root = PathBuf::from(data_root);
    let config_path = config::log_config_path(&data_root, &namespace, &id);
    let config = if config_path.exists() {
        LogConfig::load(&data_root, &namespace, &id)?
    } else {
        // nerdctl only writes log-config.json when the driver is given by name
        // (`--log-driver json-file`). When it is given as a URI
        // (`--log-driver 'binary://...'`), or for containers created by
        // nerdctl < 0.20, there is no config file: fall back to the json-file
        // defaults instead of silently dropping the container's output.
        LogConfig {
            driver: "json-file".to_string(),
            ..LogConfig::default()
        }
    };

    if config.driver == "none" {
        // Nothing to log, but the container still has to be allowed to start.
        signal_ready(&mut ready)?;
        return Ok(());
    }
    if config.driver != "json-file" {
        bail!(
            "unsupported log driver {:?}: this binary only implements \"json-file\"",
            config.driver
        );
    }
    let options = DriverOptions::from_opts(&config.opts)?;
    let log_file = config.log_file(&data_root, &namespace, &id);

    // `nerdctl create` normally creates the container directory when it writes
    // log-config.json; do it here as well so that the logger also works for
    // containers created with a URI log driver, where no config file exists.
    ensure_dir(&config::container_dir(&data_root, &namespace, &id))
        .context("failed to create container state directory")?;
    init_log_file(&log_file).context("failed to initialize log file")?;

    // Hold the logger lock for the whole lifetime of the container, so that
    // `nerdctl logs -f` can wait for the final log entries.
    let _lock = FileLock::acquire(&config::lock_path(&data_root, &namespace, &id))
        .context("failed to acquire logger lock")?;

    let mut sink = LogSink::new(log_file, options);

    signal_ready(&mut ready)?;
    drop(ready);

    let stop = Arc::new(AtomicBool::new(false));
    signal_hook::flag::register(libc::SIGTERM, Arc::clone(&stop))
        .context("failed to install SIGTERM handler")?;

    pump(&mut stdout, &mut stderr, &mut sink, &stop).context("failed to process container logs")?;
    sink.close().context("failed to close log file")?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::{check_inherited_fd, init_log_file, pump, DriverOptions, LogSink};
    use crate::entry::Entry;
    use std::collections::BTreeMap;
    use std::fs::{self, File};
    use std::io::Write;
    use std::os::fd::{AsRawFd, FromRawFd};
    use std::os::unix::fs::PermissionsExt;
    use std::sync::atomic::AtomicBool;

    fn pipe_pair() -> (File, File) {
        let mut fds = [0 as libc::c_int; 2];
        let rc = unsafe { libc::pipe(fds.as_mut_ptr()) };
        assert_eq!(rc, 0, "pipe() failed");
        unsafe { (File::from_raw_fd(fds[0]), File::from_raw_fd(fds[1])) }
    }

    fn opts(pairs: &[(&str, &str)]) -> BTreeMap<String, String> {
        pairs
            .iter()
            .map(|(k, v)| (k.to_string(), v.to_string()))
            .collect()
    }

    #[test]
    fn parses_driver_options() {
        let default = DriverOptions::from_opts(&BTreeMap::new()).unwrap();
        assert_eq!(default.max_bytes, 0);
        assert_eq!(default.max_backups, 0);

        let parsed =
            DriverOptions::from_opts(&opts(&[("max-size", "1m"), ("max-file", "3")])).unwrap();
        assert_eq!(parsed.max_bytes, 1_000_000);
        assert_eq!(parsed.max_backups, 2);

        assert!(DriverOptions::from_opts(&opts(&[("max-size", "0")])).is_err());
        assert!(DriverOptions::from_opts(&opts(&[("max-size", "bogus")])).is_err());
        assert!(DriverOptions::from_opts(&opts(&[("max-file", "0")])).is_err());
        assert!(DriverOptions::from_opts(&opts(&[("max-file", "x")])).is_err());
    }

    #[test]
    fn splits_lines_and_flushes_trailing_fragment() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("abc-json.log");
        let mut sink = LogSink::new(
            path.clone(),
            DriverOptions {
                max_bytes: 0,
                max_backups: 0,
            },
        );

        let (mut out_r, mut out_w) = pipe_pair();
        let (mut err_r, mut err_w) = pipe_pair();
        out_w.write_all(b"hello\nwor").unwrap();
        err_w.write_all(b"oops\n").unwrap();
        drop(out_w);
        drop(err_w);

        let stop = AtomicBool::new(false);
        pump(&mut out_r, &mut err_r, &mut sink, &stop).unwrap();
        sink.close().unwrap();

        let data = fs::read_to_string(&path).unwrap();
        let entries: Vec<Entry> = data.lines().map(|l| Entry::decode(l).unwrap()).collect();
        assert_eq!(entries.len(), 3, "got {data:?}");
        assert_eq!(entries[0].stream, "stdout");
        assert_eq!(entries[0].log, "hello\n");
        assert_eq!(entries[1].stream, "stdout");
        assert_eq!(entries[1].log, "wor");
        assert_eq!(entries[2].stream, "stderr");
        assert_eq!(entries[2].log, "oops\n");
    }

    #[test]
    fn stop_flag_drains_buffered_output() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("abc-json.log");
        let mut sink = LogSink::new(
            path.clone(),
            DriverOptions {
                max_bytes: 0,
                max_backups: 0,
            },
        );

        let (mut out_r, mut out_w) = pipe_pair();
        let (mut err_r, err_w) = pipe_pair();
        out_w.write_all(b"last line\n").unwrap();
        drop(out_w);
        drop(err_w);

        let stop = AtomicBool::new(true);
        pump(&mut out_r, &mut err_r, &mut sink, &stop).unwrap();
        sink.close().unwrap();

        let data = fs::read_to_string(&path).unwrap();
        assert!(data.contains("\"log\":\"last line\\n\""), "got {data:?}");
    }

    #[test]
    fn continues_with_remaining_stream_after_eof() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("abc-json.log");
        let mut sink = LogSink::new(
            path.clone(),
            DriverOptions {
                max_bytes: 0,
                max_backups: 0,
            },
        );

        // stdout is already at EOF, stderr only produces data later on: the
        // closed stream must not prevent (or spin on) the other one.
        let (mut out_r, out_w) = pipe_pair();
        let (mut err_r, mut err_w) = pipe_pair();
        drop(out_w);
        let writer = std::thread::spawn(move || {
            std::thread::sleep(std::time::Duration::from_millis(150));
            err_w.write_all(b"late\n").unwrap();
            drop(err_w);
        });

        let stop = AtomicBool::new(false);
        pump(&mut out_r, &mut err_r, &mut sink, &stop).unwrap();
        writer.join().unwrap();
        sink.close().unwrap();

        let data = fs::read_to_string(&path).unwrap();
        let entries: Vec<Entry> = data.lines().map(|l| Entry::decode(l).unwrap()).collect();
        assert_eq!(entries.len(), 1, "got {data:?}");
        assert_eq!(entries[0].stream, "stderr");
        assert_eq!(entries[0].log, "late\n");
    }

    #[test]
    fn checks_inherited_fds() {
        assert!(check_inherited_fd(-1, "test").is_err());

        let file = File::open("/dev/null").unwrap();
        assert!(check_inherited_fd(file.as_raw_fd(), "test").is_ok());
    }

    #[test]
    fn init_creates_file_with_0600() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("containers/default/abc/abc-json.log");
        init_log_file(&path).unwrap();
        let meta = fs::metadata(&path).unwrap();
        assert_eq!(meta.permissions().mode() & 0o777, 0o600);
        assert_eq!(meta.len(), 0);

        // Every directory created on the way gets mode 0700, like
        // os.MkdirAll(..., 0700) in nerdctl.
        for relative in ["containers", "containers/default", "containers/default/abc"] {
            let meta = fs::metadata(dir.path().join(relative)).unwrap();
            assert_eq!(
                meta.permissions().mode() & 0o777,
                0o700,
                "unexpected mode for {relative}"
            );
        }

        // Calling it again must not truncate existing content.
        fs::write(&path, b"data").unwrap();
        init_log_file(&path).unwrap();
        assert_eq!(fs::read(&path).unwrap(), b"data");
    }
}
