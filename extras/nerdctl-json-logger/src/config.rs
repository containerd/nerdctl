// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! On-disk layout used by nerdctl's `json-file` log driver.
//!
//! For a container `<id>` in namespace `<ns>` under the data store
//! `<data-root>` nerdctl uses:
//!
//! ```text
//! <data-root>/containers/<ns>/<id>/log-config.json
//! <data-root>/containers/<ns>/<id>/logger-lock
//! <data-root>/containers/<ns>/<id>/<id>-json.log
//! ```
//!
//! `log-config.json` is written by `nerdctl create` and read by both the
//! logging process and `nerdctl logs`, so this module mirrors
//! `pkg/logging.LogConfig` exactly (including the `opts` field being omitted
//! when empty).

use anyhow::{bail, Context, Result};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};

/// Default data store used by rootful nerdctl.
pub const DEFAULT_DATA_ROOT: &str = "/var/lib/nerdctl";

/// Log driver options understood by the json-file driver.
pub const LOG_PATH: &str = "log-path";
pub const MAX_SIZE: &str = "max-size";
pub const MAX_FILE: &str = "max-file";

/// Mirrors `logging.LogConfig` (`LogURI` is never marshalled).
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogConfig {
    #[serde(default)]
    pub driver: String,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub opts: BTreeMap<String, String>,
    #[serde(default)]
    pub address: String,
}

impl LogConfig {
    /// Load `<data-root>/containers/<ns>/<id>/log-config.json`.
    pub fn load(data_root: &Path, namespace: &str, id: &str) -> Result<Self> {
        let path = log_config_path(data_root, namespace, id);
        let data = fs::read(&path)
            .with_context(|| format!("failed to read log config file {}", path.display()))?;
        let config: LogConfig = serde_json::from_slice(&data).with_context(|| {
            format!("failed to load JSON logging config file {}", path.display())
        })?;
        Ok(config)
    }

    /// The log file configured by `log-path`, if any.
    pub fn log_path_opt(&self) -> Option<&str> {
        self.opts.get(LOG_PATH).map(String::as_str)
    }

    /// Resolve the container's log file: `log-path` wins over the default.
    pub fn log_file(&self, data_root: &Path, namespace: &str, id: &str) -> PathBuf {
        match self.log_path_opt() {
            Some(path) => PathBuf::from(path),
            None => log_file_path(data_root, namespace, id),
        }
    }
}

/// `<data-root>/containers/<ns>/<id>`
pub fn container_dir(data_root: &Path, namespace: &str, id: &str) -> PathBuf {
    data_root.join("containers").join(namespace).join(id)
}

/// `<data-root>/containers/<ns>/<id>/log-config.json`
pub fn log_config_path(data_root: &Path, namespace: &str, id: &str) -> PathBuf {
    container_dir(data_root, namespace, id).join("log-config.json")
}

/// `<data-root>/containers/<ns>/<id>/logger-lock`
pub fn lock_path(data_root: &Path, namespace: &str, id: &str) -> PathBuf {
    container_dir(data_root, namespace, id).join("logger-lock")
}

/// `<data-root>/containers/<ns>/<id>/<id>-json.log` (same name as Docker).
pub fn log_file_path(data_root: &Path, namespace: &str, id: &str) -> PathBuf {
    container_dir(data_root, namespace, id).join(format!("{id}-json.log"))
}

/// Reject container IDs / namespaces that would escape the data store.
pub fn validate_component(kind: &str, value: &str) -> Result<()> {
    if value.is_empty() {
        bail!("{kind} must not be empty");
    }
    if value.contains('/') || value == "." || value == ".." {
        bail!("invalid {kind} {value:?}");
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::{lock_path, log_config_path, log_file_path, LogConfig, DEFAULT_DATA_ROOT};
    use std::collections::BTreeMap;
    use std::path::Path;

    #[test]
    fn builds_nerdctl_paths() {
        let root = Path::new(DEFAULT_DATA_ROOT);
        assert_eq!(
            log_config_path(root, "default", "abc"),
            Path::new("/var/lib/nerdctl/containers/default/abc/log-config.json")
        );
        assert_eq!(
            lock_path(root, "default", "abc"),
            Path::new("/var/lib/nerdctl/containers/default/abc/logger-lock")
        );
        assert_eq!(
            log_file_path(root, "default", "abc"),
            Path::new("/var/lib/nerdctl/containers/default/abc/abc-json.log")
        );
    }

    #[test]
    fn parses_log_config_json() {
        let json = r#"{"driver":"json-file","opts":{"max-size":"1m","max-file":"3"},"address":"/run/containerd/containerd.sock"}"#;
        let config: LogConfig = serde_json::from_str(json).unwrap();
        assert_eq!(config.driver, "json-file");
        assert_eq!(config.opts.get("max-size").unwrap(), "1m");
        assert_eq!(config.address, "/run/containerd/containerd.sock");
    }

    #[test]
    fn serializes_like_go() {
        let mut opts = BTreeMap::new();
        opts.insert("max-size".to_string(), "1m".to_string());
        let config = LogConfig {
            driver: "json-file".to_string(),
            opts,
            address: "/run/containerd/containerd.sock".to_string(),
        };
        assert_eq!(
            serde_json::to_string(&config).unwrap(),
            r#"{"driver":"json-file","opts":{"max-size":"1m"},"address":"/run/containerd/containerd.sock"}"#
        );

        let empty = LogConfig {
            driver: "none".to_string(),
            ..Default::default()
        };
        assert_eq!(
            serde_json::to_string(&empty).unwrap(),
            r#"{"driver":"none","address":""}"#
        );
    }

    #[test]
    fn log_path_option_overrides_default() {
        let mut config = LogConfig::default();
        config
            .opts
            .insert("log-path".to_string(), "/tmp/custom.log".to_string());
        assert_eq!(
            config.log_file(Path::new(DEFAULT_DATA_ROOT), "default", "abc"),
            Path::new("/tmp/custom.log")
        );
    }
}
