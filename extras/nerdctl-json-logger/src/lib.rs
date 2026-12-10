// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Standalone Rust implementation of the nerdctl `json-file` logging driver.
//!
//! The crate contains two halves:
//!
//! * [`driver`] implements the containerd runtime v2 logging plugin protocol
//!   (the `_NERDCTL_INTERNAL_LOGGING` magic argument) and writes Docker
//!   compatible `json-file` entries with rotation.
//! * [`viewer`] reads those files back, mirroring `nerdctl logs`.
//!
//! Everything else ([`entry`], [`rotate`], [`tail`], [`timestamp`], [`units`])
//! is a direct port of the corresponding Go code in nerdctl, so that the
//! on-disk format and the command line behaviour stay compatible.

#[cfg(not(unix))]
compile_error!("nerdctl-json-logger only supports unix platforms");

pub mod config;
pub mod driver;
pub mod entry;
pub mod lock;
pub mod rotate;
pub mod tail;
pub mod timestamp;
pub mod units;
pub mod viewer;
