use crate::proto::pb;
use std::collections::HashSet;
use sysinfo::{ProcessRefreshKind, ProcessStatus, RefreshKind, System, UpdateKind};

const CLIS: [&str; 4] = ["codex", "claude", "agy", "gemini"];

pub fn detect_installed_clis() -> Vec<pb::InstalledCli> {
    CLIS.into_iter()
        .map(|name| {
            // Discovery must not execute anything from the user's PATH.
            let path = which::which(name).ok();
            pb::InstalledCli {
                name: name.into(),
                available: path.is_some(),
                path: path
                    .map(|p| p.to_string_lossy().into_owned())
                    .unwrap_or_default(),
                version: String::new(),
            }
        })
        .collect()
}

pub fn collect_host_info(
    machine_id: &str,
    herdr_core_name: &str,
    herdr_version: &str,
    herdr_embedded: bool,
    hook_endpoint: &str,
) -> pb::HostInfo {
    pb::HostInfo {
        machine_id: machine_id.to_string(),
        hostname: System::host_name().unwrap_or_else(|_| machine_id.into()),
        os: std::env::consts::OS.to_string(),
        arch: std::env::consts::ARCH.to_string(),
        hostd_version: env!("CARGO_PKG_VERSION").to_string(),
        herdr_core_name: herdr_core_name.to_string(),
        herdr_version: herdr_version.to_string(),
        herdr_embedded,
        hook_endpoint: hook_endpoint.to_string(),
        installed_clis: detect_installed_clis(),
    }
}

fn program(path: &str) -> String {
    let name = path
        .trim_matches(['"', '\''])
        .rsplit(['/', '\\'])
        .next()
        .unwrap_or_default()
        .to_ascii_lowercase();
    match name.rsplit_once('.') {
        Some((stem, "exe" | "cmd" | "bat" | "ps1" | "js" | "mjs" | "cjs")) => stem.into(),
        _ => name,
    }
}

fn agent_name(name: &str) -> Option<&'static str> {
    match name {
        "codex" => Some("codex"),
        "claude" | "claude-code" => Some("claude"),
        "agy" | "antigravity" | "antigravity-cli" => Some("agy"),
        "gemini" | "gemini-cli" => Some("gemini"),
        _ => None,
    }
}

fn node_script(args: &[String]) -> Option<&'static str> {
    // Only the script identifies the process. Prompts, eval strings and
    // arguments to unrelated scripts may mention any number of agents.
    let mut iter = args.iter();
    while let Some(arg) = iter.next() {
        match arg.as_str() {
            "-e" | "--eval" | "-p" | "--print" => return None,
            "-r" | "--require" | "--import" | "--loader" => {
                iter.next();
                continue;
            }
            _ if arg.starts_with('-') => continue,
            _ => {}
        }
        let path = arg
            .trim_matches(['"', '\''])
            .replace('\\', "/")
            .to_ascii_lowercase();
        let mut parent = "";
        for part in path.split('/') {
            match (parent, part) {
                ("@openai", "codex") => return Some("codex"),
                ("@anthropic-ai", "claude-code") => return Some("claude"),
                (_, "gemini-cli") => return Some("gemini"),
                (_, "antigravity" | "antigravity-cli") => return Some("agy"),
                _ => {}
            }
            parent = part;
        }
        return agent_name(&program(arg));
    }
    None
}

pub fn classify_agent_process(proc_name: &str, argv: &[String]) -> Option<String> {
    let name = program(proc_name);
    let first = argv.first().map(|s| program(s));
    if name == "wuwei-hostd" || first.as_deref() == Some("wuwei-hostd") {
        return None;
    }
    if let Some(agent) = agent_name(&name) {
        return Some(agent.into());
    }
    let args = match (name.as_str(), first.as_deref()) {
        ("nodejs" | "node", Some("node" | "nodejs")) => &argv[1..],
        (exe, Some(arg)) if exe == arg => &argv[1..],
        _ => argv,
    };
    match name.as_str() {
        "node" | "nodejs" | "bun" | "npx" => node_script(args).map(String::from),
        "sh" | "bash" | "zsh" | "fish" | "cmd" | "pwsh" | "powershell" => {
            let command = args
                .iter()
                .find(|s| !s.starts_with('-') && !(name == "cmd" && s.starts_with('/')))?;
            let mut words = command.split_whitespace();
            let first = words.next()?;
            let exec = if first == "exec" {
                words.next()?
            } else {
                first
            };
            agent_name(&program(exec)).map(String::from)
        }
        _ => None,
    }
}

pub fn scan_unmanaged_agents(
    machine_name: &str,
    managed_pids: &HashSet<u32>,
) -> Result<Vec<pb::AgentInstance>, sysinfo::Error> {
    let system = System::new_with_specifics(
        RefreshKind::nothing().with_processes(
            ProcessRefreshKind::nothing()
                .with_cmd(UpdateKind::Always)
                .with_cwd(UpdateKind::Always),
        ),
    )?;
    let mut agents = Vec::new();
    for (pid, process) in system.processes() {
        let pid = pid.as_u32();
        if pid == std::process::id()
            || managed_pids.contains(&pid)
            || process.thread_kind().is_some()
            || matches!(
                process.status(),
                ProcessStatus::Zombie | ProcessStatus::Dead
            )
        {
            continue;
        }
        let name = process.name().to_string_lossy();
        let argv: Vec<_> = process
            .cmd()
            .iter()
            .map(|s| s.to_string_lossy().into_owned())
            .collect();
        let Some(kind) = classify_agent_process(&name, &argv) else {
            continue;
        };
        agents.push(pb::AgentInstance {
            agent_id: format!("proc:{machine_name}:{pid}"),
            machine: machine_name.into(),
            source: pb::AgentSource::UnmanagedProcess as i32,
            kind,
            pid,
            name: name.into_owned(),
            cwd: process
                .cwd()
                .map(|p| p.to_string_lossy().into_owned())
                .unwrap_or_default(),
            state: "live".into(),
            controllable: false,
            created_ms: process.start_time().saturating_mul(1000),
            argv,
            ..Default::default()
        });
    }
    agents.sort_unstable_by_key(|a| a.pid);
    Ok(agents)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn host_and_cli_inventory() {
        let host = collect_host_info("desktop", "core", "1.2", true, "local");
        assert_eq!(host.machine_id, "desktop");
        assert!(!host.hostname.is_empty());
        assert_eq!(host.os, std::env::consts::OS);
        assert_eq!(host.arch, std::env::consts::ARCH);
        assert_eq!(host.hostd_version, env!("CARGO_PKG_VERSION"));
        assert_eq!(host.herdr_core_name, "core");
        assert_eq!(host.herdr_version, "1.2");
        assert!(host.herdr_embedded);
        assert_eq!(host.hook_endpoint, "local");
        assert_eq!(host.installed_clis.len(), CLIS.len());
        for (cli, name) in host.installed_clis.iter().zip(CLIS) {
            assert_eq!(cli.name, name);
            assert_eq!(cli.available, which::which(name).is_ok());
            assert_eq!(cli.available, !cli.path.is_empty());
        }
    }

    #[test]
    fn native_names_and_script_paths() {
        for (proc_name, argv, expected) in [
            (r"C:\Program Files\Codex.EXE", vec![], "codex"),
            ("claude", vec!["claude", "--resume"], "claude"),
            ("agy.exe", vec![], "agy"),
            ("antigravity", vec![], "agy"),
            ("/usr/local/bin/gemini", vec![], "gemini"),
            (
                "node",
                vec![
                    "/usr/bin/node",
                    "--no-warnings",
                    "/npm/@openai/codex/bin/codex.js",
                ],
                "codex",
            ),
            (
                "node.exe",
                vec!["node", r"C:\npm\@anthropic-ai\claude-code\cli.js"],
                "claude",
            ),
            (
                "node",
                vec!["/opt/@google/gemini-cli/dist/index.js"],
                "gemini",
            ),
            (
                "node",
                vec!["node", "node_modules/antigravity/bin/cli.js"],
                "agy",
            ),
            ("cmd.exe", vec!["cmd", "/c", "codex.cmd --help"], "codex"),
            ("sh", vec!["sh", "-c", "exec agy acp"], "agy"),
            ("nodejs", vec!["node", "gemini-cli/dist/index.js"], "gemini"),
            ("node", vec!["antigravity-cli/bin/cli.js"], "agy"),
        ] {
            assert_eq!(
                classify_agent_process(
                    proc_name,
                    &argv.into_iter().map(String::from).collect::<Vec<_>>()
                )
                .as_deref(),
                Some(expected),
                "{proc_name}"
            );
        }
    }

    #[test]
    fn unrelated_processes_and_text_arguments_are_ignored() {
        for (name, args) in [
            ("wuwei-hostd.exe", "wuwei-hostd launch codex"),
            ("node", "node unrelated.js codex"),
            ("node", "node -e claude"),
            ("node", "node /opt/@openai/codex-tools/cli.js"),
            ("cmd.exe", "cmd /c echo gemini"),
            ("sh", "sh -c ls"),
            ("git", "git show codex"),
            ("codex-helper", ""),
        ] {
            assert_eq!(
                classify_agent_process(
                    name,
                    &args
                        .split_whitespace()
                        .map(String::from)
                        .collect::<Vec<_>>()
                ),
                None,
                "{name}"
            );
        }
    }

    #[test]
    fn scan_reports_live_read_only_processes_and_skips_managed_pids() {
        let agents = scan_unmanaged_agents("test", &HashSet::new()).unwrap();
        let mut excluded = HashSet::new();
        for a in agents {
            assert_ne!(a.pid, std::process::id());
            assert!(excluded.insert(a.pid));
            assert_eq!(a.agent_id, format!("proc:test:{}", a.pid));
            assert_eq!(a.machine, "test");
            assert_eq!(a.source(), pb::AgentSource::UnmanagedProcess);
            assert!(CLIS.contains(&a.kind.as_str()));
            assert_eq!(a.state, "live");
            assert!(!a.controllable);
        }
        assert!(
            scan_unmanaged_agents("test", &excluded)
                .unwrap()
                .iter()
                .all(|a| !excluded.contains(&a.pid))
        );
    }
}
