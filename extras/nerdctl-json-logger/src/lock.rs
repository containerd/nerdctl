// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Advisory file locking, compatible with nerdctl's `logger-lock`.
//!
//! nerdctl's `logs -f` waits for the logger process to release an exclusive
//! `flock` on `<datastore>/containers/<ns>/<id>/logger-lock`. This module
//! provides the same lock so that a container's logger and a log viewer can
//! coordinate even when the logger is this standalone binary.

use std::fs::{File, OpenOptions};
use std::io;
use std::os::fd::AsRawFd;
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

pub struct FileLock {
    file: File,
}

impl FileLock {
    /// Acquire an exclusive lock, blocking until it is available. The lock is
    /// released when the returned value is dropped (or the process exits).
    pub fn acquire(path: &Path) -> io::Result<Self> {
        let file = open_lock_file(path)?;
        loop {
            let rc = unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX) };
            if rc == 0 {
                return Ok(FileLock { file });
            }
            let err = io::Error::last_os_error();
            if err.kind() == io::ErrorKind::Interrupted {
                continue;
            }
            return Err(err);
        }
    }

    /// Try to acquire an exclusive lock without blocking. Returns `None` when
    /// another process (the logger) currently holds it.
    pub fn try_acquire(path: &Path) -> io::Result<Option<Self>> {
        let file = open_lock_file(path)?;
        let rc = unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) };
        if rc == 0 {
            return Ok(Some(FileLock { file }));
        }
        let err = io::Error::last_os_error();
        if err.kind() == io::ErrorKind::WouldBlock {
            return Ok(None);
        }
        Err(err)
    }
}

impl Drop for FileLock {
    fn drop(&mut self) {
        unsafe {
            libc::flock(self.file.as_raw_fd(), libc::LOCK_UN);
        }
    }
}

fn open_lock_file(path: &Path) -> io::Result<File> {
    match OpenOptions::new().read(true).open(path) {
        Ok(file) => Ok(file),
        Err(e) if e.kind() == io::ErrorKind::NotFound => OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .mode(0o600)
            .open(path),
        Err(e) => Err(e),
    }
}

#[cfg(test)]
mod tests {
    use super::FileLock;

    #[test]
    fn blocks_second_lock_until_first_is_dropped() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("logger-lock");

        let first = FileLock::acquire(&path).unwrap();
        assert!(FileLock::try_acquire(&path).unwrap().is_none());

        drop(first);
        assert!(FileLock::try_acquire(&path).unwrap().is_some());
    }
}
