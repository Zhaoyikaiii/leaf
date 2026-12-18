use clap::{Parser, Subcommand, ValueEnum};
use serde_json::{Value, json};
use std::{
    env,
    ffi::OsString,
    io::{IsTerminal, Read},
    net::SocketAddr,
    path::PathBuf,
    process::{self, Command},
    time::Duration,
};
use wuwei_hostd::{capabilities, herdr_bridge::herdr_executable, mcp_bridge, proto::pb, server};

#[derive(Parser)]
#[command(name = "wuwei-hostd", version, about = "Wuwei machine and agent host")]
struct Cli {
    #[command(subcommand)]
    command: Action,
}

#[derive(Subcommand)]
enum Action {
    /// Serve the local gRPC control plane and JSON hooks.
    Daemon {
        #[arg(long, default_value = "127.0.0.1:0")]
        listen: SocketAddr,
        #[arg(long, default_value = "127.0.0.1:0")]
        hook_listen: SocketAddr,
    },
    /// Launch a CLI using the capability policy in the environment.
    Launch {
        #[arg(long,value_parser=["codex","claude","agy"])]
        agent: String,
        #[arg(long)]
        target: Option<String>,
        #[arg(trailing_var_arg = true, allow_hyphen_values = true)]
        args: Vec<String>,
    },
    /// Forward MCP stdio to the workspace endpoint.
    McpBridge,
    /// Write the local capability catalog as JSON.
    Catalog {
        #[arg(long, value_enum, default_value = "all")]
        kind: Kind,
        #[arg(long)]
        root: Option<PathBuf>,
    },
    /// Forward a JSON hook from stdin, with optional field overrides.
    Hook {
        hook_name: String,
        #[arg(long)]
        endpoint: Option<String>,
        #[arg(long)]
        agent_id: Option<String>,
        #[arg(long)]
        agent_kind: Option<String>,
        #[arg(long)]
        tool_name: Option<String>,
        #[arg(long)]
        message: Option<String>,
    },
    /// Forward arguments to Herdr, including hc --help and hc --licenses.
    #[command(disable_help_flag = true)]
    Hc {
        #[arg(trailing_var_arg = true, allow_hyphen_values = true)]
        args: Vec<OsString>,
    },
}

#[derive(Clone, Copy, ValueEnum)]
enum Kind {
    Mcp,
    Skill,
    All,
}

#[cfg(feature = "embedded-herdr")]
const HC_DISPATCH: &str = "WUWEI_HOSTD_HC_DISPATCH";

#[cfg(feature = "embedded-herdr")]
fn dispatch_herdr() {
    // Herdr can fork here on macOS. Do this before clap, Tokio or any other threads.
    if herdr_core::platform::daemon_startup() {
        process::exit(herdr_core::cli::main())
    }
    if env::var_os(HC_DISPATCH).is_some() {
        // SAFETY: single-threaded startup. Do not pass this marker on to hosted programs.
        unsafe {
            env::remove_var(HC_DISPATCH);
        }
        process::exit(herdr_core::cli::main())
    }
    if matches!(
        env::args_os().nth(1).as_deref().and_then(|s| s.to_str()),
        Some("serve" | "hold" | "__resume" | "connect" | "--hc-dump-login-env")
    ) {
        process::exit(herdr_core::cli::main())
    }
}

fn hc(args: Vec<OsString>) -> Result<i32, String> {
    let mut cmd = Command::new(herdr_executable()?);
    // cli::main reads args_os itself. Re-enter without the "hc" prefix even
    // for flags that overlap with wuwei-hostd (e.g. --help).
    #[cfg(feature = "embedded-herdr")]
    cmd.env(HC_DISPATCH, "1");
    cmd.args(args);
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        Err(format!("start Herdr: {}", cmd.exec()))
    }
    #[cfg(not(unix))]
    {
        cmd.status()
            .map(|s| s.code().unwrap_or(1))
            .map_err(|e| format!("start Herdr: {e}"))
    }
}

fn hook_body() -> Result<Value, String> {
    let stdin = std::io::stdin();
    if stdin.is_terminal() {
        return Ok(json!({}));
    }
    let mut data = String::new();
    stdin
        .lock()
        .read_to_string(&mut data)
        .map_err(|e| e.to_string())?;
    if data.trim().is_empty() {
        return Ok(json!({}));
    }
    let body: Value = serde_json::from_str(&data).map_err(|e| format!("invalid hook JSON: {e}"))?;
    if !body.is_object() {
        return Err("expected a JSON object on stdin".into());
    }
    Ok(body)
}

async fn run_async(cmd: Action) -> Result<(), String> {
    match cmd {
        Action::Daemon {
            listen,
            hook_listen,
        } => server::run_daemon(listen, hook_listen).await,
        Action::McpBridge => mcp_bridge::run_stdio_bridge_from_env().await,
        Action::Hook {
            hook_name,
            endpoint,
            agent_id,
            agent_kind,
            tool_name,
            message,
        } => {
            let endpoint = endpoint
                .or_else(|| env::var("WUWEI_HOSTD_HOOK_URL").ok())
                .ok_or("provide --endpoint or WUWEI_HOSTD_HOOK_URL")?;
            let mut url =
                reqwest::Url::parse(&endpoint).map_err(|e| format!("hook endpoint: {e}"))?;
            if url.path() == "/" {
                url.set_path("/hook");
            }
            let mut body = hook_body()?;
            let fields = body.as_object_mut().ok_or("expected a JSON object")?;
            fields.remove("hook_event_name");
            if message.is_some() {
                fields.remove("last_assistant_message");
            }
            fields.insert("hook_name".into(), hook_name.into());
            for (name, value) in [
                ("agent_id", agent_id),
                ("agent_kind", agent_kind),
                ("tool_name", tool_name),
                ("message", message),
            ] {
                if let Some(value) = value {
                    fields.insert(name.into(), value.into());
                }
            }
            if let Ok(id) = env::var("HC_TERMINAL_ID") {
                fields.entry("agent_id").or_insert(id.into());
            }
            reqwest::Client::builder()
                .no_proxy()
                .timeout(Duration::from_secs(5))
                .build()
                .map_err(|e| e.to_string())?
                .post(url)
                .json(&body)
                .send()
                .await
                .and_then(|r| r.error_for_status())
                .map_err(|e| format!("post hook: {e}"))?;
            Ok(())
        }
        _ => unreachable!(),
    }
}

fn run() -> Result<i32, String> {
    match Cli::parse().command {
        Action::Hc { args } => hc(args),
        Action::Launch {
            agent,
            target,
            args,
        } => capabilities::launch_agent(&agent, target.as_deref(), &args),
        Action::Catalog { kind, root } => {
            let kind = match kind {
                Kind::Mcp => pb::CapabilityKind::Mcp,
                Kind::Skill => pb::CapabilityKind::Skill,
                Kind::All => pb::CapabilityKind::All,
            };
            println!("{}", capabilities::catalog_json(kind, root.as_deref())?);
            Ok(0)
        }
        cmd => {
            tokio::runtime::Runtime::new()
                .map_err(|e| e.to_string())?
                .block_on(run_async(cmd))?;
            Ok(0)
        }
    }
}

fn main() {
    #[cfg(feature = "embedded-herdr")]
    dispatch_herdr();
    match run() {
        Ok(code) => process::exit(code),
        Err(e) => {
            eprintln!("wuwei-hostd: {e}");
            process::exit(1)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn forwards_nested_flags() {
        let cmd = Cli::try_parse_from(["wuwei-hostd", "hc", "--help"])
            .unwrap()
            .command;
        assert!(matches!(cmd,Action::Hc{args} if args==["--help"]));
        let cmd = Cli::try_parse_from([
            "wuwei-hostd",
            "launch",
            "--agent",
            "codex",
            "--target",
            "bin",
            "--",
            "-m",
            "test",
            "--",
            "hi",
        ])
        .unwrap()
        .command;
        assert!(
            matches!(cmd,Action::Launch{args,target:Some(target),..} if target=="bin" && args==["-m","test","--","hi"])
        );
    }
}
