// Copyright The containerd Authors.
// SPDX-License-Identifier: Apache-2.0

//! Command line front end.
//!
//! * `_NERDCTL_INTERNAL_LOGGING <data-root>` is the containerd runtime v2
//!   logging plugin mode (see [`nerdctl_json_logger::driver`]).
//! * `logs` and `path` are convenience commands for inspecting the log files
//!   without a containerd client.

use anyhow::{anyhow, Context, Result};
use clap::{Args, Parser, Subcommand};
use nerdctl_json_logger::{config, driver, timestamp, viewer};
use std::path::PathBuf;
use std::sync::atomic::AtomicBool;
use std::sync::Arc;

#[derive(Parser)]
#[command(
    name = "nerdctl-json-logger",
    version,
    about = "Standalone implementation of nerdctl's json-file logging driver",
    long_about = "Writes Docker compatible json-file logs for containerd runtime v2 \
                  containers, using the same on-disk layout and log-config.json as nerdctl."
)]
struct Cli {
    /// nerdctl data root (the directory that contains `containers/`)
    #[arg(
        long,
        global = true,
        value_name = "DIR",
        default_value = config::DEFAULT_DATA_ROOT
    )]
    data_root: PathBuf,

    /// nerdctl namespace
    #[arg(
        long,
        global = true,
        value_name = "NAMESPACE",
        default_value = "default"
    )]
    namespace: String,

    #[command(subcommand)]
    command: Command,
}

#[derive(Subcommand)]
enum Command {
    /// Print the logs of a container written by the json-file driver
    Logs(LogsArgs),
    /// Print the log file path of a container
    Path(PathArgs),
}

#[derive(Args)]
struct LogsArgs {
    /// Container ID
    container: String,

    /// Follow log output
    #[arg(short = 'f', long)]
    follow: bool,

    /// Show timestamps
    #[arg(short = 't', long)]
    timestamps: bool,

    /// Number of lines to show from the end of the logs ("all" for everything)
    #[arg(short = 'n', long, value_name = "N", default_value = "all", value_parser = parse_tail)]
    tail: u64,

    /// Show logs since a timestamp or relative duration (e.g. 2013-01-02T13:23:37Z, 42m)
    #[arg(long, value_name = "TIME")]
    since: Option<String>,

    /// Show logs before a timestamp or relative duration
    #[arg(long, value_name = "TIME")]
    until: Option<String>,
}

#[derive(Args)]
struct PathArgs {
    /// Container ID
    container: String,
}

/// Parse `-n/--tail` like nerdctl's `getTailArgAsUint`.
fn parse_tail(value: &str) -> Result<u64, String> {
    if value == "all" {
        return Ok(0);
    }
    let parsed: i64 = value
        .parse()
        .map_err(|e| format!("failed to parse `-n/--tail` argument {value:?}: {e}"))?;
    if parsed < 0 {
        return Err(format!(
            "`-n/--tail` argument must be positive, got: {parsed}"
        ));
    }
    Ok(parsed as u64)
}

fn main() {
    let code = match run() {
        Ok(()) => 0,
        Err(err) => {
            eprintln!("nerdctl-json-logger: {err:#}");
            1
        }
    };
    std::process::exit(code);
}

fn run() -> Result<()> {
    // The `time` crate may only read the local timezone while the process is
    // single-threaded, and --since/--until accept local timestamps, so cache
    // it before anything (signal handlers, log pumps) spawns a thread.
    timestamp::prime_local_offset();

    if let Some(data_root) = internal_mode_arg()? {
        return driver::run(&data_root);
    }

    let cli = Cli::parse();
    match &cli.command {
        Command::Logs(args) => run_logs(&cli, args),
        Command::Path(args) => run_path(&cli, args),
    }
}

/// Return the data root when started as a containerd logging plugin.
fn internal_mode_arg() -> Result<Option<String>> {
    let mut argv = std::env::args_os().skip(1);
    let first = argv.next();
    let second = argv.next();
    if first.as_deref().map(|a| a == driver::MAGIC_ARGV1) == Some(true) && argv.next().is_none() {
        let data_root = second
            .ok_or_else(|| anyhow!("missing data root argument"))?
            .into_string()
            .map_err(|_| anyhow!("data root argument is not valid UTF-8"))?;
        return Ok(Some(data_root));
    }
    Ok(None)
}

fn run_logs(cli: &Cli, args: &LogsArgs) -> Result<()> {
    config::validate_component("container ID", &args.container)?;

    let config_path = config::log_config_path(&cli.data_root, &cli.namespace, &args.container);
    let log_path = if config_path.exists() {
        viewer::ensure_json_file_driver(&cli.data_root, &cli.namespace, &args.container)?;
        viewer::resolve_log_path(&cli.data_root, &cli.namespace, &args.container)?
    } else {
        // Containers created before nerdctl 0.20 have no log-config.json.
        viewer::default_log_path(&cli.data_root, &cli.namespace, &args.container)
    };

    let options = viewer::ViewOptions {
        follow: args.follow,
        timestamps: args.timestamps,
        tail: args.tail,
        since: args.since.clone(),
        until: args.until.clone(),
    };

    // Validate --since/--until while still single-threaded (see run()).
    viewer::Filters::new(
        options.since.as_deref(),
        options.until.as_deref(),
        time::OffsetDateTime::now_utc(),
    )?;

    let stop = Arc::new(AtomicBool::new(false));
    signal_hook::flag::register(libc::SIGINT, Arc::clone(&stop))
        .context("failed to install SIGINT handler")?;
    signal_hook::flag::register(libc::SIGTERM, Arc::clone(&stop))
        .context("failed to install SIGTERM handler")?;

    let stdout = std::io::stdout();
    let stderr = std::io::stderr();
    let mut stdout = stdout.lock();
    let mut stderr = stderr.lock();

    viewer::view_logs(&log_path, &options, &mut stdout, &mut stderr, &stop)
}

fn run_path(cli: &Cli, args: &PathArgs) -> Result<()> {
    config::validate_component("container ID", &args.container)?;

    let config_path = config::log_config_path(&cli.data_root, &cli.namespace, &args.container);
    let log_path = if config_path.exists() {
        viewer::resolve_log_path(&cli.data_root, &cli.namespace, &args.container)?
    } else {
        viewer::default_log_path(&cli.data_root, &cli.namespace, &args.container)
    };

    println!("{}", log_path.display());
    Ok(())
}
