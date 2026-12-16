// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! A small port of the subset of `github.com/fahedouch/go-logrotate` v0.3.0
//! that nerdctl's json-file driver uses.
//!
//! Behavioural notes (all inherited from go-logrotate):
//!
//! * The default maximum size is 100 MiB even when `max-size` is not set.
//! * Rotated files are named `<filename>.<n>`, starting at `.1`.
//! * `max_backups == 0` means "keep all rotated files" (this is what nerdctl
//!   produces when `max-file` is unset, because it sets
//!   `MaxBackups = max-file - 1` with a default `max-file` of 1).
//! * The backup counter is per `RotatingFile` instance; it is not restored
//!   from the files already present on disk.

use std::ffi::OsStr;
use std::fs::{self, File, FileTimes, OpenOptions};
use std::io::{self, Write};
use std::os::unix::fs::{OpenOptionsExt, PermissionsExt};
use std::path::PathBuf;
use std::time::SystemTime;

/// Default max size used by go-logrotate when `MaxBytes` is zero.
pub const DEFAULT_MAX_BYTES: i64 = 100 * 1024 * 1024;

pub struct RotatingFile {
    filename: PathBuf,
    max_bytes: i64,
    max_backups: usize,
    file_order: u64,
    file: Option<File>,
    size: i64,
}

impl RotatingFile {
    /// Create a writer. `max_bytes == 0` selects go-logrotate's 100 MiB
    /// default; `max_backups == 0` keeps every rotated file.
    pub fn new(filename: PathBuf, max_bytes: i64, max_backups: usize) -> Self {
        RotatingFile {
            filename,
            max_bytes,
            max_backups,
            file_order: 0,
            file: None,
            size: 0,
        }
    }

    /// Write one encoded log entry. Rotates first if the write would exceed
    /// the configured maximum size.
    pub fn write(&mut self, p: &[u8]) -> io::Result<()> {
        let write_len = p.len() as i64;
        let max = self.max(write_len);
        if write_len > max {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                format!("write length {write_len} exceeds maximum file size {max}"),
            ));
        }

        if self.file.is_none() {
            self.open_existing_or_new()?;
        }

        if self.size + write_len > max {
            self.rotate()?;
        }

        let file = self
            .file
            .as_mut()
            .expect("file is opened above or by rotate()");
        let n = file.write(p)?;
        self.size += n as i64;
        if n < p.len() {
            return Err(io::Error::new(
                io::ErrorKind::WriteZero,
                "failed to write the whole log entry",
            ));
        }
        Ok(())
    }

    /// Close the current log file.
    pub fn close(&mut self) -> io::Result<()> {
        if let Some(file) = self.file.take() {
            file.sync_all()?;
        }
        Ok(())
    }

    /// `go-logrotate`'s `max(writeLen)`.
    fn max(&self, write_len: i64) -> i64 {
        if self.max_bytes != 0 {
            if self.max_bytes == -1 {
                return write_len + self.size + 1;
            }
            return self.max_bytes;
        }
        DEFAULT_MAX_BYTES
    }

    fn rotate(&mut self) -> io::Result<()> {
        self.close()?;
        self.open_new()?;
        self.mill_run()
    }

    fn open_existing_or_new(&mut self) -> io::Result<()> {
        self.mill_run()?;

        match fs::metadata(&self.filename) {
            Ok(meta) => match OpenOptions::new().append(true).open(&self.filename) {
                Ok(file) => {
                    self.file = Some(file);
                    self.size = meta.len() as i64;
                    Ok(())
                }
                // If the old log file cannot be opened, start a new one.
                Err(_) => self.open_new(),
            },
            Err(e) if e.kind() == io::ErrorKind::NotFound => self.open_new(),
            Err(e) => Err(e),
        }
    }

    fn open_new(&mut self) -> io::Result<()> {
        if let Some(dir) = self.filename.parent() {
            fs::create_dir_all(dir)?;
        }

        let mut mode = 0o600_u32;
        if let Ok(meta) = fs::metadata(&self.filename) {
            mode = meta.permissions().mode() & 0o777;
            self.file_order += 1;
            let backup = self.backup_path(self.file_order);
            fs::rename(&self.filename, &backup)?;

            // go-logrotate resets access/modification times so that backups
            // can be ordered by mtime. Best effort, like the original.
            let now = SystemTime::now();
            if let Ok(f) = File::open(&backup) {
                let _ = f.set_times(FileTimes::new().set_accessed(now).set_modified(now));
            }
        }

        let file = OpenOptions::new()
            .create(true)
            .write(true)
            .truncate(true)
            .mode(mode)
            .open(&self.filename)?;
        self.file = Some(file);
        self.size = 0;
        Ok(())
    }

    fn backup_path(&self, order: u64) -> PathBuf {
        let mut name = self.filename.clone().into_os_string();
        name.push(format!(".{order}"));
        PathBuf::from(name)
    }

    /// Remove rotated files beyond `max_backups`, newest first.
    fn mill_run(&self) -> io::Result<()> {
        if self.max_backups == 0 {
            return Ok(());
        }

        let dir = match self.filename.parent() {
            Some(dir) => dir,
            None => return Ok(()),
        };
        let prefix = match self.filename.file_name() {
            Some(name) => name.to_os_string(),
            None => return Ok(()),
        };

        let mut backups: Vec<(SystemTime, PathBuf)> = Vec::new();
        for entry in fs::read_dir(dir)? {
            let entry = entry?;
            if !entry.file_type()?.is_file() {
                continue;
            }
            if !is_backup_name(&entry.file_name(), &prefix) {
                continue;
            }
            let meta = entry.metadata()?;
            // go-logrotate prefers the birth time and falls back to mtime.
            let mtime = meta
                .created()
                .or_else(|_| meta.modified())
                .unwrap_or(SystemTime::UNIX_EPOCH);
            backups.push((mtime, entry.path()));
        }

        backups.sort_by(|a, b| b.0.cmp(&a.0));
        for (_, path) in backups.into_iter().skip(self.max_backups) {
            match fs::remove_file(&path) {
                Ok(()) => {}
                Err(e) if e.kind() == io::ErrorKind::NotFound => {}
                Err(e) => return Err(e),
            }
        }
        Ok(())
    }
}

fn is_backup_name(name: &OsStr, prefix: &OsStr) -> bool {
    let name = match name.to_str() {
        Some(name) => name,
        None => return false,
    };
    let prefix = match prefix.to_str() {
        Some(prefix) => prefix,
        None => return false,
    };
    let rest = match name.strip_prefix(prefix) {
        Some(rest) => rest,
        None => return false,
    };
    let rest = match rest.strip_prefix('.') {
        Some(rest) => rest,
        None => return false,
    };
    !rest.is_empty() && rest.bytes().all(|b| b.is_ascii_digit())
}

#[cfg(test)]
mod tests {
    use super::RotatingFile;
    use std::fs;
    use std::path::Path;

    fn log_files(dir: &Path) -> Vec<String> {
        let mut names: Vec<String> = fs::read_dir(dir)
            .unwrap()
            .map(|e| e.unwrap().file_name().to_string_lossy().into_owned())
            .collect();
        names.sort();
        names
    }

    #[test]
    fn rotates_and_keeps_configured_backups() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("id-json.log");
        let mut writer = RotatingFile::new(path.clone(), 100, 2);

        for _ in 0..6 {
            writer.write(&[b'x'; 60]).unwrap();
        }
        writer.close().unwrap();

        let files = log_files(dir.path());
        assert_eq!(files.len(), 3, "current + 2 backups, got {files:?}");
        assert!(files.iter().any(|f| f == "id-json.log"));
        assert!(files.iter().any(|f| f == "id-json.log.4"));
        assert!(files.iter().any(|f| f == "id-json.log.5"));
        assert!(fs::metadata(&path).unwrap().len() <= 100);
    }

    #[test]
    fn keeps_all_backups_when_max_backups_is_zero() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("id-json.log");
        let mut writer = RotatingFile::new(path, 100, 0);

        for _ in 0..4 {
            writer.write(&[b'x'; 60]).unwrap();
        }
        writer.close().unwrap();

        let files = log_files(dir.path());
        assert_eq!(files.len(), 4, "current + 3 backups, got {files:?}");
    }

    #[test]
    fn appends_to_existing_file() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("id-json.log");
        fs::write(&path, b"hello\n").unwrap();

        let mut writer = RotatingFile::new(path.clone(), 100, 1);
        writer.write(b"world\n").unwrap();
        writer.close().unwrap();

        assert_eq!(fs::read(&path).unwrap(), b"hello\nworld\n");
    }

    #[test]
    fn rejects_entry_larger_than_max_size() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("id-json.log");
        let mut writer = RotatingFile::new(path, 10, 0);
        assert!(writer.write(&[b'x'; 11]).is_err());
    }

    #[test]
    fn default_max_size_is_100mib() {
        assert_eq!(super::DEFAULT_MAX_BYTES, 100 * 1024 * 1024);
    }
}
