// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Reader for nerdctl's json-file logs, mirroring `viewLogsJSONFileDirect`
//! (`--tail`, `--since`, `--until`, `--timestamps`, `--follow`).
//!
//! nerdctl uses fsnotify to wait for new log data and to notice rotation.
//! This implementation polls the file instead (100 ms), which needs no extra
//! dependency and behaves the same for interactive use. Unlike nerdctl it also
//! drains the old inode before switching to the rotated file, so entries
//! written right before a rotation are never skipped.

use crate::entry::{self, Entry};
use crate::tail;
use crate::timestamp;
use anyhow::{bail, Context, Result};
use std::fs::{self, File};
use std::io::{Read, Seek, SeekFrom, Write};
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::thread;
use std::time::Duration;
use time::OffsetDateTime;

/// How long to wait for new data in `--follow` mode.
const POLL_INTERVAL: Duration = Duration::from_millis(100);

/// How long nerdctl pauses when the log file has not been created yet.
const CREATE_RETRY_DELAY: Duration = Duration::from_millis(200);

/// Options for reading a container's log file.
#[derive(Debug, Clone, Default)]
pub struct ViewOptions {
    pub follow: bool,
    pub timestamps: bool,
    /// Number of most recent lines to show; `0` means "all".
    pub tail: u64,
    pub since: Option<String>,
    pub until: Option<String>,
}

/// `--since` / `--until`, resolved to whole seconds once, like nerdctl's
/// `writeEntry` does with `timestamp.GetTimestamp`.
#[derive(Debug, Clone, Copy, Default)]
pub struct Filters {
    since: Option<i64>,
    until: Option<i64>,
}

impl Filters {
    pub fn new(
        since: Option<&str>,
        until: Option<&str>,
        reference: OffsetDateTime,
    ) -> Result<Self> {
        Ok(Filters {
            since: parse_bound("since", since, reference)?,
            until: parse_bound("until", until, reference)?,
        })
    }

    /// `writeEntry` compares against `time.Unix(seconds, 0)`.
    pub fn accepts(&self, entry_time: OffsetDateTime) -> bool {
        if let Some(since) = self.since {
            if let Ok(bound) = OffsetDateTime::from_unix_timestamp(since) {
                if entry_time < bound {
                    return false;
                }
            }
        }
        if let Some(until) = self.until {
            if let Ok(bound) = OffsetDateTime::from_unix_timestamp(until) {
                if entry_time > bound {
                    return false;
                }
            }
        }
        true
    }
}

fn parse_bound(kind: &str, value: Option<&str>, reference: OffsetDateTime) -> Result<Option<i64>> {
    match value {
        None => Ok(None),
        Some(value) => {
            let ts = timestamp::get_timestamp(value, reference)
                .map_err(|e| anyhow::anyhow!("invalid value for \"{kind}\": {e}"))?;
            let seconds = timestamp::timestamp_seconds(&ts)
                .map_err(|e| anyhow::anyhow!("invalid value for \"{kind}\": {e}"))?;
            Ok(Some(seconds))
        }
    }
}

/// Print a container's json-file log to `stdout` / `stderr`.
///
/// `stop` is polled while following; it is set by the caller's SIGINT/SIGTERM
/// handler (and can also be set when the container exits).
pub fn view_logs(
    path: &Path,
    options: &ViewOptions,
    stdout: &mut dyn Write,
    stderr: &mut dyn Write,
    stop: &AtomicBool,
) -> Result<()> {
    let meta = stat_with_retry(path)?;
    let mut file =
        File::open(path).with_context(|| format!("failed to open JSON logfile {path:?}"))?;

    let start = tail::find_tail_line_start_index(&mut file, options.tail).with_context(|| {
        format!(
            "failed to tail {} lines of JSON logfile {path:?}",
            options.tail
        )
    })?;

    let mut pos = start;
    let mut dev = meta.dev();
    let mut ino = meta.ino();

    // Resolve --since/--until against a single reference time, like nerdctl.
    let filters = Filters::new(
        options.since.as_deref(),
        options.until.as_deref(),
        OffsetDateTime::now_utc(),
    )?;

    let mut buf = vec![0_u8; 32 * 1024];

    loop {
        pos = read_and_emit(
            &mut file, pos, &filters, options, &mut buf, stdout, stderr, path,
        )?;

        if stop.load(Ordering::Relaxed) || !options.follow {
            return Ok(());
        }

        thread::sleep(POLL_INTERVAL);

        let meta = match fs::metadata(path) {
            Ok(meta) => meta,
            // Between the rename and the creation of the new file there is a
            // short window where the log file does not exist.
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => continue,
            Err(e) => {
                return Err(e).with_context(|| format!("failed to stat JSON logfile {path:?}"))
            }
        };

        if meta.dev() != dev || meta.ino() != ino {
            // Rotation: pick up anything written to the old inode first.
            read_and_emit(
                &mut file, pos, &filters, options, &mut buf, stdout, stderr, path,
            )?;
            file = File::open(path)
                .with_context(|| format!("failed to open JSON logfile {path:?}"))?;
            pos = 0;
            dev = meta.dev();
            ino = meta.ino();
        } else if meta.len() < pos {
            // The file was truncated in place; start over.
            pos = 0;
        }
    }
}

#[allow(clippy::too_many_arguments)]
fn read_and_emit(
    file: &mut File,
    pos: u64,
    filters: &Filters,
    options: &ViewOptions,
    buf: &mut [u8],
    stdout: &mut dyn Write,
    stderr: &mut dyn Write,
    path: &Path,
) -> Result<u64> {
    file.seek(SeekFrom::Start(pos))
        .with_context(|| format!("failed to seek in log file {path:?} from {pos} position"))?;

    let mut data = Vec::new();
    loop {
        let n = file
            .read(buf)
            .with_context(|| format!("failed to read JSON logfile {path:?}"))?;
        if n == 0 {
            break;
        }
        data.extend_from_slice(&buf[..n]);
    }

    // Only complete (newline terminated) entries are decoded. A trailing
    // partial line stays unread so that it is decoded once the logger has
    // finished writing it.
    let mut start = 0;
    while let Some(idx) = data[start..].iter().position(|&b| b == b'\n') {
        let end = start + idx + 1;
        let entry = decode_entry(&data[start..end], path)?;
        write_entry(
            &entry,
            filters,
            options.timestamps,
            &mut *stdout,
            &mut *stderr,
        )?;
        start = end;
    }

    Ok(pos + start as u64)
}

fn decode_entry(line: &[u8], path: &Path) -> Result<Entry> {
    let text = entry::from_bytes(line);
    Entry::decode(&text).map_err(|e| {
        anyhow::anyhow!("error occurred while doing read of JSON logfile {path:?}: {e}")
    })
}

fn write_entry(
    entry: &Entry,
    filters: &Filters,
    timestamps: bool,
    stdout: &mut dyn Write,
    stderr: &mut dyn Write,
) -> Result<()> {
    if !filters.accepts(entry.time) {
        return Ok(());
    }

    let mut output = String::with_capacity(entry.log.len() + 40);
    if timestamps {
        output.push_str(&entry::format_rfc3339_nano(entry.time));
        output.push(' ');
    }
    output.push_str(&entry.log);

    let writer: &mut dyn Write = match entry.stream.as_str() {
        "stdout" => stdout,
        "stderr" => stderr,
        // nerdctl logs an error and skips unknown streams.
        _ => return Ok(()),
    };
    writer
        .write_all(output.as_bytes())
        .context("error while writing log entry to output stream")?;
    let _ = writer.flush();
    Ok(())
}

fn stat_with_retry(path: &Path) -> Result<fs::Metadata> {
    match fs::metadata(path) {
        Ok(meta) => Ok(meta),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
            // Work around the race between `nerdctl run` creating the
            // container and its log file (nerdctl issue #3187).
            thread::sleep(CREATE_RETRY_DELAY);
            fs::metadata(path).with_context(|| format!("failed to stat JSON log file {path:?}"))
        }
        Err(e) => Err(e).with_context(|| format!("failed to stat JSON log file {path:?}")),
    }
}

/// Convenience wrapper: `<data-root>/containers/<ns>/<id>/<id>-json.log`.
pub fn default_log_path(data_root: &Path, namespace: &str, id: &str) -> PathBuf {
    crate::config::log_file_path(data_root, namespace, id)
}

/// Return the path of the log file for a container, honouring `log-path`.
pub fn resolve_log_path(data_root: &Path, namespace: &str, id: &str) -> Result<PathBuf> {
    let config = crate::config::LogConfig::load(data_root, namespace, id)?;
    Ok(config.log_file(data_root, namespace, id))
}

/// Bail out with nerdctl's wording when a driver has no viewer here.
pub fn ensure_json_file_driver(data_root: &Path, namespace: &str, id: &str) -> Result<()> {
    let config = crate::config::LogConfig::load(data_root, namespace, id)?;
    if config.driver != "json-file" {
        bail!(
            "no log viewer available for logging driver {:?}",
            config.driver
        );
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::{view_logs, Filters, ViewOptions};
    use crate::entry::Entry;
    use std::fs::OpenOptions;
    use std::io::Write;
    use std::path::Path;
    use std::sync::atomic::AtomicBool;
    use std::sync::Arc;
    use std::thread;
    use std::time::Duration;
    use time::macros::datetime;
    use time::OffsetDateTime;

    fn append(path: &Path, stream: &str, log: &str, time: OffsetDateTime) {
        let entry = Entry {
            log: log.to_string(),
            stream: stream.to_string(),
            time,
        };
        let mut file = OpenOptions::new()
            .create(true)
            .append(true)
            .open(path)
            .unwrap();
        file.write_all(entry.encode().as_bytes()).unwrap();
    }

    fn fixture() -> (tempfile::TempDir, std::path::PathBuf) {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("abc-json.log");
        append(&path, "stdout", "one\n", datetime!(2024-07-12 03:09:24 UTC));
        append(&path, "stderr", "two\n", datetime!(2024-07-12 03:09:25 UTC));
        append(
            &path,
            "stdout",
            "three\n",
            datetime!(2024-07-12 03:09:26 UTC),
        );
        (dir, path)
    }

    fn run(path: &Path, options: &ViewOptions) -> (String, String) {
        let mut stdout = Vec::new();
        let mut stderr = Vec::new();
        let stop = AtomicBool::new(false);
        view_logs(path, options, &mut stdout, &mut stderr, &stop).unwrap();
        (
            String::from_utf8(stdout).unwrap(),
            String::from_utf8(stderr).unwrap(),
        )
    }

    #[test]
    fn prints_stdout_and_stderr_separately() {
        let (_dir, path) = fixture();
        let (stdout, stderr) = run(&path, &ViewOptions::default());
        assert_eq!(stdout, "one\nthree\n");
        assert_eq!(stderr, "two\n");
    }

    #[test]
    fn tail_limits_to_last_lines() {
        let (_dir, path) = fixture();
        let options = ViewOptions {
            tail: 1,
            ..Default::default()
        };
        let (stdout, stderr) = run(&path, &options);
        assert_eq!(stdout, "three\n");
        assert_eq!(stderr, "");
    }

    #[test]
    fn timestamps_prefix_each_line() {
        let (_dir, path) = fixture();
        let options = ViewOptions {
            timestamps: true,
            tail: 1,
            ..Default::default()
        };
        let (stdout, _) = run(&path, &options);
        assert_eq!(stdout, "2024-07-12T03:09:26Z three\n");
    }

    #[test]
    fn since_and_until_filter_entries() {
        let (_dir, path) = fixture();

        let options = ViewOptions {
            since: Some("1720753765".to_string()),
            ..Default::default()
        };
        let (stdout, stderr) = run(&path, &options);
        assert_eq!(stdout, "three\n");
        assert_eq!(stderr, "two\n");

        let options = ViewOptions {
            until: Some("1720753765".to_string()),
            ..Default::default()
        };
        let (stdout, stderr) = run(&path, &options);
        assert_eq!(stdout, "one\n");
        assert_eq!(stderr, "two\n");
    }

    #[test]
    fn invalid_since_is_rejected() {
        let (_dir, path) = fixture();
        let options = ViewOptions {
            since: Some("not-a-time".to_string()),
            ..Default::default()
        };
        let mut stdout = Vec::new();
        let mut stderr = Vec::new();
        let stop = AtomicBool::new(false);
        let err = view_logs(&path, &options, &mut stdout, &mut stderr, &stop).unwrap_err();
        assert!(
            err.to_string().contains("invalid value for \"since\""),
            "{err}"
        );
    }

    #[test]
    fn follow_prints_new_entries_until_stopped() {
        let (_dir, path) = fixture();
        let stop = Arc::new(AtomicBool::new(false));

        let writer_path = path.clone();
        let writer_stop = Arc::clone(&stop);
        let writer = thread::spawn(move || {
            thread::sleep(Duration::from_millis(150));
            append(
                &writer_path,
                "stdout",
                "four\n",
                datetime!(2024-07-12 03:09:27 UTC),
            );
            thread::sleep(Duration::from_millis(300));
            writer_stop.store(true, std::sync::atomic::Ordering::Relaxed);
        });

        let mut stdout = Vec::new();
        let mut stderr = Vec::new();
        let options = ViewOptions {
            follow: true,
            ..Default::default()
        };
        view_logs(&path, &options, &mut stdout, &mut stderr, &stop).unwrap();
        writer.join().unwrap();

        assert_eq!(String::from_utf8(stdout).unwrap(), "one\nthree\nfour\n");
        assert_eq!(String::from_utf8(stderr).unwrap(), "two\n");
    }

    #[test]
    fn filters_compare_with_nanosecond_precision() {
        let reference = datetime!(2024-07-12 03:09:24 UTC);
        let filters = Filters::new(Some("1720753765"), Some("1720753765"), reference).unwrap();
        assert!(!filters.accepts(datetime!(2024-07-12 03:09:24.999 UTC)));
        assert!(filters.accepts(datetime!(2024-07-12 03:09:25 UTC)));
        // `until` uses `time.Unix(i, 0)`, so nanoseconds in the same second
        // are filtered out, exactly like nerdctl.
        assert!(!filters.accepts(datetime!(2024-07-12 03:09:25.001 UTC)));
    }
}
