use crate::mcp_bridge::validate_workspace_endpoint;
use crate::proto::pb::{self, CapabilityKind, McpFilterMode, SkillFilterMode, WorkspaceAccessMode};
use regex::Regex;
use serde::Deserialize;
use serde_json::{Value, json};
use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::env;
use std::ffi::{OsStr, OsString};
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::LazyLock;

pub const WORKSPACE_MCP_NAME: &str = "wuwei_workspace";
const AGENTS: [&str; 3] = ["codex", "claude", "agy"];
const INSTRUCTIONS: &str = "Use only wuwei_workspace for Wuwei notes. Call inspect_workspace before each turn and read_note by exact path for current bodies. If unavailable, report it. Never use vault-wide tools as a fallback.";
const METADATA: &str =
    "Use inspect_workspace for metadata only. Do not read notes or use vault-wide tools.";
const WORKSPACE_ENV: [&str; 3] = ["WUWEI_MCP_URL", "WUWEI_MCP_TOKEN", "WUWEI_CONTEXT_URL"];

static SERVER_NAME: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,127}$").unwrap());
static CAPABILITY_NAME: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"^[a-zA-Z0-9_][a-zA-Z0-9_.:-]{0,127}$").unwrap());
static CODEX_KEY: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"^[\w-]+$").unwrap());
static FRONTMATTER_NAME: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r#"(?m)^name:[ \t]*['"]?([\w.:-]+)"#).unwrap());

fn io_error(e: io::Error) -> String {
    format!("Wuwei: {e}")
}

fn env_path(name: &str) -> Option<PathBuf> {
    env::var_os(name)
        .filter(|v| !v.is_empty())
        .map(PathBuf::from)
}

struct Paths {
    home: PathBuf,
    codex: PathBuf,
    claude: Option<PathBuf>,
    cwd: PathBuf,
}

impl Paths {
    fn resolve(root: Option<&Path>) -> Result<Self, String> {
        let home = env::home_dir().ok_or("Wuwei: user home directory unavailable.")?;
        let cwd = env::current_dir()
            .map_err(io_error)?
            .join(root.unwrap_or(Path::new("")));
        Ok(Self {
            codex: env_path("CODEX_HOME").unwrap_or_else(|| home.join(".codex")),
            claude: env_path("CLAUDE_CONFIG_DIR"),
            home,
            cwd: cwd.canonicalize().unwrap_or(cwd),
        })
    }

    fn config(&self, agent: &str) -> Result<Config, String> {
        let path = match agent {
            "codex" => self.codex.join("config.toml"),
            "claude" => self
                .claude
                .as_ref()
                .unwrap_or(&self.home)
                .join(".claude.json"),
            "agy" => self.home.join(".gemini/config/mcp_config.json"),
            _ => return Err(format!("Wuwei: unsupported CLI: {agent}")),
        };
        let raw = match fs::read_to_string(&path) {
            Ok(raw) => raw,
            Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(Config::default()),
            Err(e) => return Err(io_error(e)),
        };
        let raw = raw.trim_start_matches('\u{feff}');
        // TOML diagnostics can include full lines of credentials.
        let invalid = || format!("Wuwei: invalid configuration in {}.", path.display());
        if agent == "codex" {
            toml::from_str(raw).map_err(|_| invalid())
        } else {
            #[derive(Deserialize)]
            struct JsonConfig {
                #[serde(default, rename = "mcpServers")]
                servers: Servers,
            }
            let config: JsonConfig = serde_json::from_str(raw).map_err(|_| invalid())?;
            Ok(Config {
                mcp_servers: config.servers,
                ..Default::default()
            })
        }
    }

    fn local_skills(&self, agent: &str) -> Result<BTreeSet<String>, String> {
        let mut roots = BTreeSet::new();
        match agent {
            "codex" => {
                roots.insert(self.codex.join("skills"));
                roots.insert(self.home.join(".agents/skills"));
                // A worktree can have a .git file instead of a directory.
                let boundary = self
                    .cwd
                    .ancestors()
                    .find(|base| base.join(".git").exists())
                    .unwrap_or(&self.cwd);
                for base in self.cwd.ancestors() {
                    roots.insert(base.join(".agents/skills"));
                    if base == boundary {
                        break;
                    }
                }
            }
            "claude" => {
                roots.insert(
                    self.claude
                        .clone()
                        .unwrap_or_else(|| self.home.join(".claude"))
                        .join("skills"),
                );
                roots.insert(self.cwd.join(".claude/skills"));
            }
            _ => return Ok(BTreeSet::new()),
        }
        let mut result = BTreeSet::new();
        for root in roots {
            let entries = match fs::read_dir(root) {
                Ok(entries) => entries,
                Err(e) if e.kind() == io::ErrorKind::NotFound => continue,
                Err(e) => return Err(io_error(e)),
            };
            for entry in entries {
                let entry = entry.map_err(io_error)?;
                let mut key = entry.file_name().to_string_lossy().into_owned();
                let file = entry.path().join("SKILL.md");
                if key.starts_with('.') || !file.is_file() {
                    continue;
                }
                if agent == "codex" {
                    let mut bytes = Vec::new();
                    fs::File::open(file)
                        .map_err(io_error)?
                        .take(4096)
                        .read_to_end(&mut bytes)
                        .map_err(io_error)?;
                    let text = String::from_utf8_lossy(&bytes);
                    let mut sections = text.splitn(3, "---");
                    if let (Some(front), Some(_)) = (sections.nth(1), sections.next())
                        && let Some(captures) = FRONTMATTER_NAME.captures(front)
                    {
                        key = captures[1].into();
                    }
                }
                if CAPABILITY_NAME.is_match(&key) {
                    result.insert(key);
                }
            }
        }
        Ok(result)
    }

    fn catalog(
        &self,
        kind: CapabilityKind,
        url: &str,
    ) -> Result<HashMap<String, pb::AgentCapabilityCatalog>, String> {
        let mut result = HashMap::new();
        for agent in AGENTS {
            let mut catalog = pb::AgentCapabilityCatalog::default();
            if kind != CapabilityKind::Skill {
                catalog.servers = self
                    .config(agent)?
                    .mcp_servers
                    .into_iter()
                    .filter(|(key, cfg)| SERVER_NAME.is_match(key) && !vault_server(key, cfg, url))
                    .map(|(key, _)| key)
                    .collect();
            }
            if kind != CapabilityKind::Mcp {
                catalog.skills = self.local_skills(agent)?.into_iter().collect();
            }
            result.insert(agent.into(), catalog);
        }
        Ok(result)
    }
}

type Servers = BTreeMap<String, serde_json::Map<String, Value>>;

#[derive(Default, Deserialize)]
#[serde(default)]
struct Config {
    mcp_servers: Servers,
    skills: Skills,
}

#[derive(Default, Deserialize)]
struct Skills {
    #[serde(default)]
    config: Vec<Selector>,
}

#[derive(Deserialize)]
struct Selector {
    path: Option<String>,
    name: Option<String>,
    enabled: Option<bool>,
}

fn vault_server(key: &str, cfg: &serde_json::Map<String, Value>, workspace_url: &str) -> bool {
    if matches!(
        key.to_ascii_lowercase().as_str(),
        "wuwei" | "theforest" | WORKSPACE_MCP_NAME
    ) {
        return true;
    }
    let command = cfg
        .get("command")
        .and_then(Value::as_str)
        .unwrap_or_default();
    let basename = command.rsplit(['/', '\\']).next().unwrap_or_default();
    if Path::new(basename)
        .file_stem()
        .is_some_and(|s| s.eq_ignore_ascii_case("wuwei"))
    {
        return true;
    }
    let url = cfg
        .get("url")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .or_else(|| cfg.get("serverUrl").and_then(Value::as_str))
        .unwrap_or_default();
    workspace_url.strip_suffix("/workspace") == Some(url.trim_end_matches('/'))
}

pub fn discover_capabilities(
    kind: pb::CapabilityKind,
    root: Option<&Path>,
) -> Result<HashMap<String, pb::AgentCapabilityCatalog>, String> {
    Paths::resolve(root)?.catalog(kind, &env::var("WUWEI_MCP_URL").unwrap_or_default())
}

pub fn catalog_json(kind: pb::CapabilityKind, root: Option<&Path>) -> Result<String, String> {
    let catalogs = discover_capabilities(kind, root)?;
    let mut output = serde_json::Map::new();
    for (name, catalog) in catalogs {
        output.insert(
            name,
            json!({"servers": catalog.servers, "skills": catalog.skills}),
        );
    }
    Ok(Value::Object(output).to_string())
}

// WUWEI_CLI_RULES is the resolved Go map. In particular, tools are plain
// arrays here, whereas the protobuf wraps each array in a ToolAllowlist.
#[derive(Default, Deserialize)]
#[serde(default)]
struct JsonRule {
    workspace: String,
    mcp: String,
    servers: Vec<String>,
    tools: HashMap<String, Vec<String>>,
    skills: String,
    skill_names: Vec<String>,
}

fn launch_rule(name: &str, raw: &str) -> Result<pb::CapabilityRule, String> {
    let mut rules: HashMap<String, JsonRule> =
        serde_json::from_str(raw).map_err(|_| "Wuwei: invalid WUWEI_CLI_RULES.")?;
    let rule = rules.remove(name).unwrap_or_default();
    Ok(pb::CapabilityRule {
        workspace: match rule.workspace.as_str() {
            "" => WorkspaceAccessMode::Unspecified,
            "read" => WorkspaceAccessMode::Read,
            "metadata" => WorkspaceAccessMode::Metadata,
            "off" => WorkspaceAccessMode::Off,
            _ => return Err("Wuwei: invalid workspace mode.".into()),
        } as i32,
        mcp: match rule.mcp.as_str() {
            "" => McpFilterMode::Unspecified,
            "default" => McpFilterMode::Default,
            "only" => McpFilterMode::Only,
            _ => return Err("Wuwei: invalid MCP mode.".into()),
        } as i32,
        skills: match rule.skills.as_str() {
            "" => SkillFilterMode::Unspecified,
            "default" => SkillFilterMode::Default,
            "only" => SkillFilterMode::Only,
            "except" => SkillFilterMode::Except,
            "off" => SkillFilterMode::Off,
            _ => return Err("Wuwei: invalid skill mode.".into()),
        } as i32,
        servers: rule.servers,
        tools: rule
            .tools
            .into_iter()
            .map(|(k, tools)| (k, pb::ToolAllowlist { tools }))
            .collect(),
        skill_names: rule.skill_names,
        ..Default::default()
    })
}

fn validate_rule(rule: &pb::CapabilityRule) -> Result<(), String> {
    if WorkspaceAccessMode::try_from(rule.workspace).is_err()
        || McpFilterMode::try_from(rule.mcp).is_err()
        || SkillFilterMode::try_from(rule.skills).is_err()
    {
        return Err("Wuwei: invalid capability mode.".into());
    }
    if rule
        .servers
        .iter()
        .chain(&rule.skill_names)
        .chain(rule.tools.keys())
        .chain(rule.tools.values().flat_map(|v| &v.tools))
        .any(|key| !CAPABILITY_NAME.is_match(key))
        || rule.tools.values().any(|list| list.tools.is_empty())
    {
        return Err("Wuwei: invalid capability name or tool list.".into());
    }
    Ok(())
}

fn denied_skills(
    paths: &Paths,
    agent: &str,
    rule: &pb::CapabilityRule,
) -> Result<Vec<String>, String> {
    if agent == "agy" {
        return Ok(Vec::new());
    }
    let names: BTreeSet<_> = rule.skill_names.iter().cloned().collect();
    Ok(match rule.skills() {
        SkillFilterMode::Except => names.into_iter().collect(),
        SkillFilterMode::Off => paths.local_skills(agent)?.into_iter().collect(),
        SkillFilterMode::Only => paths
            .local_skills(agent)?
            .difference(&names)
            .cloned()
            .collect(),
        _ => Vec::new(),
    })
}

fn codex_skills(selectors: &[Selector], denied: &[String]) -> Result<String, String> {
    // A CLI array replaces the entire setting. Preserve the order, selector
    // type and enabled flag of each entry before appending our denials.
    let mut entries = Vec::new();
    for selector in selectors {
        let (key, value) = if let Some(path) = &selector.path {
            ("path", path)
        } else {
            (
                "name",
                selector
                    .name
                    .as_ref()
                    .ok_or("Wuwei: missing Codex skill selector.")?,
            )
        };
        entries.push(format!(
            "{{{key}={},enabled={}}}",
            json!(value),
            selector.enabled.unwrap_or(true)
        ));
    }
    entries.extend(
        denied
            .iter()
            .map(|key| format!("{{name={},enabled=false}}", json!(key))),
    );
    Ok(format!("skills.config=[{}]", entries.join(",")))
}

fn codex_server(
    args: &mut Vec<String>,
    key: &str,
    cfg: &serde_json::Map<String, Value>,
    mut blocked: bool,
    requested: Option<&pb::ToolAllowlist>,
) -> Result<bool, String> {
    let mut tools = requested.map(|v| v.tools.clone()).unwrap_or_default();
    if !tools.is_empty()
        && let Some(enabled) = cfg.get("enabled_tools")
    {
        let enabled = enabled
            .as_array()
            .ok_or("Wuwei: invalid Codex enabled_tools.")?;
        tools.retain(|t| enabled.iter().any(|v| v.as_str() == Some(t)));
        blocked |= tools.is_empty();
    }
    if blocked || !tools.is_empty() {
        // The name becomes a TOML dotted key. Fail closed for nested keys.
        if !CODEX_KEY.is_match(key) {
            return Err("Wuwei: unsupported global MCP server name.".into());
        }
        let setting = if blocked {
            "enabled=false".into()
        } else {
            format!("enabled_tools={}", json!(tools))
        };
        args.extend(["-c".into(), format!("mcp_servers.{key}.{setting}")]);
    }
    Ok(blocked)
}

// Only the public plan is returned to callers. Server definitions, which may
// include credentials, are kept separately for the launcher's temporary file.
struct Prepared {
    plan: pb::LaunchPlan,
    servers: BTreeMap<String, Value>,
}

fn prepare(
    paths: &Paths,
    agent: &str,
    workspace: bool,
    rule: &pb::CapabilityRule,
    url: &str,
    temp: Option<&Path>,
) -> Result<Prepared, String> {
    validate_rule(rule)?;
    let only = rule.mcp() == McpFilterMode::Only;
    let scoped_mcp = workspace && rule.workspace() != WorkspaceAccessMode::Off;
    let strict = agent == "agy" || (agent == "claude" && (workspace || only));
    // A preview inventories blocked servers too. During isolated launches
    // without a selection, Claude and agy need no access to global settings.
    let config = if agent == "codex" || temp.is_none() || (only && !rule.servers.is_empty()) {
        paths.config(agent)?
    } else {
        Config::default()
    };
    let temp = temp.unwrap_or(Path::new("<temp>"));
    let mut plan = pb::LaunchPlan {
        agent: agent.into(),
        denied_skills: denied_skills(paths, agent, rule)?,
        uses_stdio_bridge: agent == "agy" && scoped_mcp,
        ..Default::default()
    };
    if workspace && !scoped_mcp {
        for key in WORKSPACE_ENV {
            plan.env_overrides.insert(key.into(), String::new());
        }
    }
    let mut servers = BTreeMap::new();
    let args = &mut plan.extra_args;
    for (key, cfg) in config.mcp_servers {
        if agent == "codex" && workspace && key == WORKSPACE_MCP_NAME {
            return Err(
                "Wuwei: reserved Codex MCP name wuwei_workspace is already configured.".into(),
            );
        }
        let mut blocked = (workspace && vault_server(&key, &cfg, url))
            || (only && !rule.servers.contains(&key))
            || (strict && !only);
        if agent == "codex" {
            blocked = codex_server(args, &key, &cfg, blocked, rule.tools.get(&key))?;
        }
        if blocked {
            plan.blocked_servers.push(key);
        } else {
            if strict {
                servers.insert(key.clone(), Value::Object(cfg));
            }
            plan.allowed_servers.push(key);
        }
    }
    if scoped_mcp {
        plan.allowed_servers.push(WORKSPACE_MCP_NAME.into());
        plan.allowed_servers.sort();
    }
    match agent {
        "codex" => {
            if scoped_mcp {
                let entry = format!(
                    r#"{{url={},bearer_token_env_var="WUWEI_MCP_TOKEN",required=true}}"#,
                    json!(url)
                );
                args.extend([
                    "-c".into(),
                    format!("mcp_servers.{WORKSPACE_MCP_NAME}={entry}"),
                ]);
            }
            if !plan.denied_skills.is_empty() {
                args.extend([
                    "-c".into(),
                    codex_skills(&config.skills.config, &plan.denied_skills)?,
                ]);
            }
        }
        "claude" => {
            if scoped_mcp {
                servers.insert(WORKSPACE_MCP_NAME.into(), json!({
                    "type":"http", "url":url, "headers":{"Authorization":"Bearer ${WUWEI_MCP_TOKEN}"}
                }));
                let hint = if rule.workspace() == WorkspaceAccessMode::Metadata {
                    METADATA
                } else {
                    INSTRUCTIONS
                };
                args.extend(["--append-system-prompt".into(), hint.into()]);
            }
            if strict {
                args.push("--strict-mcp-config".into());
                if !servers.is_empty() {
                    args.push(format!("--mcp-config={}", temp.join("mcp.json").display()));
                }
            }
            if rule.skills() == SkillFilterMode::Off {
                args.push("--disable-slash-commands".into());
            } else if !plan.denied_skills.is_empty() {
                let deny: Vec<_> = plan
                    .denied_skills
                    .iter()
                    .flat_map(|k| [format!("Skill({k})"), format!("Skill({k} *)")])
                    .collect();
                args.extend([
                    "--settings".into(),
                    json!({"permissions":{"deny":deny}}).to_string(),
                ]);
            }
        }
        "agy" => {
            if scoped_mcp {
                servers.insert(
                    WORKSPACE_MCP_NAME.into(),
                    json!({
                        "command": env::current_exe().map_err(io_error)?, "args":["mcp-bridge"]
                    }),
                );
            }
            for key in ["HOME", "USERPROFILE"] {
                plan.env_overrides
                    .insert(key.into(), temp.to_string_lossy().into_owned());
            }
            args.push("--no-server".into());
        }
        _ => return Err(format!("Wuwei: unsupported CLI: {agent}")),
    }
    Ok(Prepared { plan, servers })
}

pub fn preview_launch_plan(
    agent: &str,
    root: Option<&Path>,
    workspace_scoped: bool,
    rule: Option<&pb::CapabilityRule>,
    grant: Option<&pb::WorkspaceGrant>,
) -> Result<pb::LaunchPlan, String> {
    let paths = Paths::resolve(root)?;
    // The Go caller can preview before a workspace grant is issued. Never
    // put a token (even one supplied via a grant) into a public plan.
    let url = grant
        .map(|g| g.mcp_url.clone())
        .filter(|s| !s.is_empty())
        .or_else(|| env::var("WUWEI_MCP_URL").ok().filter(|s| !s.is_empty()))
        .unwrap_or_else(|| "${WUWEI_MCP_URL}".into());
    let default = pb::CapabilityRule::default();
    Ok(prepare(
        &paths,
        agent,
        workspace_scoped,
        rule.unwrap_or(&default),
        &url,
        None,
    )?
    .plan)
}

fn search_path(path: &OsStr, shim: Option<&Path>, exe: &Path) -> Result<OsString, String> {
    let excluded: Vec<_> = shim
        .into_iter()
        .chain(exe.parent())
        .filter_map(|p| p.canonicalize().ok())
        .collect();
    let dirs: Vec<_> = env::split_paths(path)
        .filter(|dir| {
            !dir.as_os_str().is_empty() && dir.canonicalize().is_ok_and(|d| !excluded.contains(&d))
        })
        .collect();
    env::join_paths(dirs).map_err(|e| format!("Wuwei: invalid PATH: {e}"))
}

fn resolve_command(name: &str, target: Option<&str>, path: &OsStr) -> Result<Command, String> {
    let cwd = env::current_dir().map_err(io_error)?;
    let target = target.filter(|s| !s.is_empty()).unwrap_or(name);
    let find = |program: &str| {
        if path.is_empty() && Path::new(program).components().count() == 1 {
            return None;
        }
        which::which_in(program, Some(path), &cwd).ok()
    };
    let binary = find(target);
    #[cfg(windows)]
    let binary = binary.or_else(|| find(&format!("{target}.ps1")));
    let binary = binary.ok_or_else(|| format!("Wuwei: {name} not found on PATH."))?;

    #[cfg(windows)]
    if binary.extension().is_some_and(|ext| {
        ["cmd", "bat", "ps1"]
            .iter()
            .any(|s| ext.eq_ignore_ascii_case(s))
    }) {
        // cmd.exe would re-parse TOML, JSON, and prompts. Only bypass known
        // npm shims with their corresponding installed script.
        let package = match name {
            "codex" => Some("@openai/codex/bin/codex.js"),
            "claude" => Some("@anthropic-ai/claude-code/cli.js"),
            _ => None,
        };
        let script = package
            .and_then(|package| Some(binary.parent()?.join("node_modules").join(package)))
            .filter(|script| script.is_file())
            .ok_or_else(|| format!("Wuwei: unsupported CLI batch shim: {}", binary.display()))?;
        let mut command =
            Command::new(find("node.exe").ok_or("Wuwei: node.exe not found on PATH.")?);
        command.arg(script);
        return Ok(command);
    }
    Ok(Command::new(binary))
}

fn link_directory(src: &Path, dst: &Path) -> Result<(), String> {
    if !src.is_dir() {
        return Ok(());
    }
    #[cfg(unix)]
    std::os::unix::fs::symlink(src, dst).map_err(io_error)?;
    #[cfg(windows)]
    if std::os::windows::fs::symlink_dir(src, dst).is_err() {
        // Directory junctions also work on machines without Developer Mode.
        // Paths are data, never interpolated into the PowerShell source.
        let powershell = env_path("SystemRoot")
            .ok_or("Wuwei: missing SystemRoot.")?
            .join(r"System32\WindowsPowerShell\v1.0\powershell.exe");
        let status = Command::new(powershell)
            .args(["-NoProfile", "-NonInteractive", "-Command",
                "$ErrorActionPreference='Stop'; New-Item -ItemType Junction -Path $env:WUWEI_LINK_DST -Target $env:WUWEI_LINK_SRC | Out-Null"])
            .env_remove("WUWEI_MCP_TOKEN")
            .env_remove("WUWEI_CLI_RULES")
            .env("WUWEI_LINK_SRC", src)
            .env("WUWEI_LINK_DST", dst)
            .status().map_err(io_error)?;
        if !status.success() {
            return Err("Wuwei: failed to link the Antigravity profile.".into());
        }
    }
    Ok(())
}

fn temporary_home(agent: &str) -> Result<tempfile::TempDir, String> {
    let mut builder = tempfile::Builder::new();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        builder.permissions(fs::Permissions::from_mode(0o700));
    }
    builder
        .prefix(&format!("wuwei-{agent}-"))
        .tempdir()
        .map_err(io_error)
}

fn write_config(paths: &Paths, temp: &Path, prepared: &Prepared) -> Result<(), String> {
    let dest = match prepared.plan.agent.as_str() {
        "claude" if !prepared.servers.is_empty() => temp.join("mcp.json"),
        "agy" => {
            let base = temp.join(".gemini");
            fs::create_dir_all(base.join("config")).map_err(io_error)?;
            for name in ["antigravity-cli", "antigravity"] {
                link_directory(&paths.home.join(".gemini").join(name), &base.join(name))?;
            }
            base.join("config/mcp_config.json")
        }
        _ => return Ok(()),
    };
    fs::write(dest, json!({"mcpServers":prepared.servers}).to_string()).map_err(io_error)
}

fn configure_child(
    command: &mut Command,
    plan: &pb::LaunchPlan,
    args: &[String],
) -> Result<(), String> {
    command
        .env_remove("WUWEI_CLI_MODE")
        .env_remove("WUWEI_CLI_RULES");
    for (key, value) in &plan.env_overrides {
        if value.is_empty() {
            command.env_remove(key);
        } else {
            command.env(key, value);
        }
    }
    if plan.agent == "agy" {
        if args
            .iter()
            .any(|arg| arg == "--server" || arg.starts_with("--server="))
        {
            return Err("Wuwei: agy shared servers cannot isolate workspace sessions.".into());
        }
        if args.iter().any(|arg| arg == "--no-server") {
            command.args(args);
            return Ok(());
        }
    }
    command.args(&plan.extra_args).args(args);
    Ok(())
}

fn run(mut command: Command, agent: &str) -> Result<i32, String> {
    // The interactive child also gets Ctrl+C. Keep the one-shot launcher
    // alive (and its temporary files in place) until that child exits.
    #[cfg(windows)]
    let _interrupt = tokio::signal::windows::ctrl_c().ok();
    #[cfg(unix)]
    let (_runtime, _interrupt) = {
        use std::os::unix::process::CommandExt;
        use tokio::signal::unix::{SignalKind, signal};
        if agent == "codex" {
            return Err(io_error(command.exec()));
        }
        let runtime = if tokio::runtime::Handle::try_current().is_err() {
            Some(
                tokio::runtime::Builder::new_current_thread()
                    .enable_io()
                    .build()
                    .map_err(io_error)?,
            )
        } else {
            None
        };
        let guard = runtime.as_ref().map(|rt| rt.enter());
        let interrupt = signal(SignalKind::interrupt()).map_err(io_error)?;
        drop(guard);
        (runtime, interrupt)
    };
    let status = command
        .status()
        .map_err(|e| format!("Wuwei: cannot run {agent}: {e}"))?;
    #[cfg(unix)]
    {
        use std::os::unix::process::ExitStatusExt;
        if let Some(signal) = status.signal() {
            return Ok(-signal);
        }
    }
    Ok(status.code().unwrap_or(1))
}

pub fn launch_agent(name: &str, target: Option<&str>, args: &[String]) -> Result<i32, String> {
    if !AGENTS.contains(&name) {
        return Err(format!("Wuwei: unsupported CLI: {name}"));
    }
    let workspace = env::var_os("WUWEI_CLI_MODE").as_deref() != Some(OsStr::new("standalone"));
    let rule = match env::var("WUWEI_CLI_RULES") {
        Ok(raw) => launch_rule(name, &raw)?,
        Err(env::VarError::NotPresent) => pb::CapabilityRule::default(),
        Err(_) => return Err("Wuwei: invalid WUWEI_CLI_RULES.".into()),
    };
    let url = env::var("WUWEI_MCP_URL").unwrap_or_default();
    if workspace && rule.workspace() != WorkspaceAccessMode::Off {
        validate_workspace_endpoint(
            &url,
            env::var("WUWEI_MCP_TOKEN").ok().as_deref(),
            env::var("WUWEI_WORKSPACE_ID").ok().as_deref(),
        )?;
    }

    let path = search_path(
        &env::var_os("PATH").unwrap_or_default(),
        env_path("WUWEI_CLI_BIN").as_deref(),
        &env::current_exe().map_err(io_error)?,
    )?;
    let mut command = resolve_command(name, target, &path)?;
    let paths = Paths::resolve(None)?;
    let temp = (name != "codex")
        .then(|| temporary_home(name))
        .transpose()?;
    let prepared = prepare(
        &paths,
        name,
        workspace,
        &rule,
        &url,
        temp.as_ref().map(|t| t.path()),
    )?;
    configure_child(&mut command, &prepared.plan, args)?;
    if let Some(temp) = &temp {
        write_config(&paths, temp.path(), &prepared)?;
    }
    run(command, name)
}

#[cfg(test)]
mod tests {
    use super::*;

    const URL: &str = "http://127.0.0.1:12345/mcp/workspace";
    const RULES: &str = r#"{
        "codex":{"mcp":"only","servers":["docs","wuwei","empty"],
            "tools":{"docs":["lookup","write"],"empty":["write"]},
            "skills":"only","skill_names":["review"]},
        "claude":{"workspace":"metadata","mcp":"only","servers":["docs","wuwei"],
            "skills":"except","skill_names":["review","review"]},
        "agy":{"mcp":"only","servers":["other","wuwei"]}
    }"#;

    fn write(path: impl AsRef<Path>, text: &str) {
        let path = path.as_ref();
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, text).unwrap();
    }

    fn fixture() -> (tempfile::TempDir, Paths) {
        let temp = tempfile::tempdir().unwrap();
        let paths = Paths {
            home: temp.path().join("home"),
            codex: temp.path().join("codex-home"),
            claude: Some(temp.path().join("claude-home")),
            cwd: temp.path().join("repo/sub"),
        };
        write(
            paths.codex.join("config.toml"),
            r#"﻿[mcp_servers.wuwei]
command = "wuwei"
[mcp_servers.docs]
enabled_tools = ["lookup"]
[mcp_servers.extra]
command = "noop"
[mcp_servers.empty]
enabled_tools = []
[[skills.config]]
name = "existing"
enabled = false
[[skills.config]]
path = 'C:\Notes\中文\SKILL.md'
"#,
        );
        write(
            paths.claude.as_ref().unwrap().join(".claude.json"),
            r#"﻿{"mcpServers":{"wuwei":{},"docs":{"env":{"TEST":"server-setting"}},"extra":{}}}"#,
        );
        write(
            paths.home.join(".gemini/config/mcp_config.json"),
            r#"{"mcpServers":{"other":{"command":"fake"},"wuwei":{}}}"#,
        );
        write(paths.home.join(".agents/skills/review/SKILL.md"), "");
        write(
            paths.codex.join("skills/first/SKILL.md"),
            "---\nname: 'first.v2:go'\n---",
        );
        write(temp.path().join(".agents/skills/unrelated/SKILL.md"), "");
        write(temp.path().join("repo/.git"), "gitdir: another/path");
        write(
            temp.path().join("repo/.agents/skills/folder/SKILL.md"),
            "---\r\nname: \"deploy\"\r\n---\r\n",
        );
        write(
            paths.cwd.join(".agents/skills/.hidden/SKILL.md"),
            "---\nname: hidden\n---",
        );
        write(paths.cwd.join(".agents/skills/bad name/SKILL.md"), "");
        write(paths.cwd.join(".agents/skills/review/SKILL.md"), "");
        write(
            paths.cwd.join(".claude/skills/local/SKILL.md"),
            "---\nname: ignored\n---",
        );
        write(
            paths
                .claude
                .as_ref()
                .unwrap()
                .join("skills/review/SKILL.md"),
            "",
        );
        (temp, paths)
    }

    #[test]
    fn public_catalog_and_grant_preview_in_an_isolated_home() {
        // Run under an isolated environment without mutating the process-wide
        // environment of concurrently running tests.
        if env::var_os("WUWEI_TEST_CATALOG_HOME").is_none() {
            let (temp, paths) = fixture();
            let output = Command::new(env::current_exe().unwrap())
                .args([
                    "--exact",
                    "capabilities::tests::public_catalog_and_grant_preview_in_an_isolated_home",
                ])
                .current_dir(temp.path())
                .env("WUWEI_TEST_CATALOG_HOME", "1")
                .env("USERPROFILE", &paths.home)
                .env("HOME", &paths.home)
                .env("CODEX_HOME", &paths.codex)
                .env("CLAUDE_CONFIG_DIR", paths.claude.unwrap())
                .env_remove("WUWEI_MCP_URL")
                .env_remove("WUWEI_CLI_MODE")
                .env_remove("WUWEI_CLI_RULES")
                .output()
                .unwrap();
            assert!(
                output.status.success(),
                "{}{}",
                String::from_utf8_lossy(&output.stdout),
                String::from_utf8_lossy(&output.stderr)
            );
            return;
        }
        let root = Some(Path::new("repo/sub"));
        let data: Value =
            serde_json::from_str(&catalog_json(CapabilityKind::All, root).unwrap()).unwrap();
        assert_eq!(
            data["codex"]["skills"],
            json!(["deploy", "first.v2:go", "review"])
        );
        assert_eq!(data["claude"]["servers"], json!(["docs", "extra"]));
        assert_eq!(data["agy"]["skills"], json!([]));
        let grant = pb::WorkspaceGrant {
            mcp_url: URL.into(),
            mcp_token: "preview-must-omit-this".into(),
            workspace_id: "test".into(),
            ..Default::default()
        };
        for agent in AGENTS {
            let rule = launch_rule(agent, RULES).unwrap();
            let plan = preview_launch_plan(agent, root, true, Some(&rule), Some(&grant)).unwrap();
            assert!(!format!("{plan:?}").contains(&grant.mcp_token));
            assert!(plan.allowed_servers.contains(&WORKSPACE_MCP_NAME.into()));
            if agent == "codex" {
                assert!(plan.extra_args.iter().any(|s| s.contains(URL)));
            }
            let preview = preview_launch_plan(agent, root, true, Some(&rule), None).unwrap();
            assert_eq!(preview.allowed_servers, plan.allowed_servers);
        }
        let err = launch_agent("claude", Some("missing-test-cli"), &[]).unwrap_err();
        assert!(err.contains("workspace unavailable"));
    }

    #[test]
    fn sorted_catalogs_for_all_kinds_and_skill_roots() {
        let (_temp, paths) = fixture();
        let all = paths.catalog(CapabilityKind::All, URL).unwrap();
        assert_eq!(
            all,
            paths.catalog(CapabilityKind::Unspecified, URL).unwrap()
        );
        assert_eq!(all.len(), 3);
        assert_eq!(all["codex"].servers, ["docs", "empty", "extra"]);
        assert_eq!(all["claude"].servers, ["docs", "extra"]);
        assert_eq!(all["agy"].servers, ["other"]);
        assert_eq!(all["codex"].skills, ["deploy", "first.v2:go", "review"]);
        assert_eq!(all["claude"].skills, ["local", "review"]);
        assert!(all["agy"].skills.is_empty());
        let skills = paths.catalog(CapabilityKind::Skill, URL).unwrap();
        let servers = paths.catalog(CapabilityKind::Mcp, URL).unwrap();
        for agent in AGENTS {
            assert_eq!(skills[agent].skills, all[agent].skills);
            assert_eq!(servers[agent].servers, all[agent].servers);
            assert!(skills[agent].servers.is_empty());
            assert!(servers[agent].skills.is_empty());
        }
    }

    #[test]
    fn no_repo_uses_cwd_only_and_claude_defaults_are_distinct() {
        let (temp, mut paths) = fixture();
        paths.claude = None;
        paths.cwd = temp.path().join("no-repo/sub");
        write(
            paths.home.join(".claude.json"),
            r#"{"mcpServers":{"default":{}}}"#,
        );
        write(paths.home.join(".claude/skills/default/SKILL.md"), "");
        write(paths.cwd.join(".claude/skills/new-local/SKILL.md"), "");
        write(
            temp.path().join("no-repo/.agents/skills/outside/SKILL.md"),
            "",
        );
        write(
            paths.cwd.join(".agents/skills/fallback/SKILL.md"),
            &format!("{}---\nname: too_late\n---", "a".repeat(4096)),
        );
        let all = paths.catalog(CapabilityKind::All, URL).unwrap();
        assert_eq!(all["codex"].skills, ["fallback", "first.v2:go", "review"]);
        assert_eq!(all["claude"].servers, ["default"]);
        assert_eq!(all["claude"].skills, ["default", "new-local"]);
    }

    #[test]
    fn vault_aliases_and_invalid_server_names_never_enter_catalog() {
        let (_temp, paths) = fixture();
        write(
            paths.claude.as_ref().unwrap().join(".claude.json"),
            r#"{
            "mcpServers":{
                "WUWEI":{}, "TheForest":{}, "Wuwei_Workspace":{},
                "windows":{"command":"C:\\bin\\WUWEI.exe"},
                "unix":{"command":"/bin/wuwei"},
                "base":{"url":"http://127.0.0.1:12345/mcp/"},
                "alias":{"url":"","serverUrl":"http://127.0.0.1:12345/mcp"},
                "-bad":{}, "bad.name":{}, "bad:name":{}, "ä":{},
                "safe-name":{"command":"/bin/wuwei-other"}, "_ok":{}
            }
        }"#,
        );
        let mcp = paths.catalog(CapabilityKind::Mcp, URL).unwrap();
        assert_eq!(mcp["claude"].servers, ["_ok", "safe-name"]);
        assert!(SERVER_NAME.is_match(&"a".repeat(128)));
        assert!(!SERVER_NAME.is_match(&"a".repeat(129)));
        assert!(!CAPABILITY_NAME.is_match(&"a".repeat(129)));
    }

    #[test]
    fn codex_intersects_tools_and_preserves_selectors() {
        let (_temp, paths) = fixture();
        let rule = launch_rule("codex", RULES).unwrap();
        let plan = prepare(&paths, "codex", true, &rule, URL, None)
            .unwrap()
            .plan;
        assert_eq!(plan.allowed_servers, ["docs", WORKSPACE_MCP_NAME]);
        assert_eq!(plan.blocked_servers, ["empty", "extra", "wuwei"]);
        assert_eq!(plan.denied_skills, ["deploy", "first.v2:go"]);
        let (overrides, rest) = plan.extra_args.as_chunks::<2>();
        assert!(rest.is_empty() && overrides.iter().all(|pair| pair[0] == "-c"));
        for key in &plan.blocked_servers {
            assert!(
                plan.extra_args
                    .contains(&format!("mcp_servers.{key}.enabled=false"))
            );
        }
        assert!(
            plan.extra_args
                .iter()
                .any(|v| v == r#"mcp_servers.docs.enabled_tools=["lookup"]"#)
        );
        assert!(plan.extra_args.iter().any(|v| v == r#"mcp_servers.wuwei_workspace={url="http://127.0.0.1:12345/mcp/workspace",bearer_token_env_var="WUWEI_MCP_TOKEN",required=true}"#));
        let skills = plan
            .extra_args
            .iter()
            .find(|v| v.starts_with("skills.config="))
            .unwrap();
        let parsed: Config = toml::from_str(skills).unwrap();
        let entries = parsed.skills.config;
        assert_eq!(entries.len(), 4);
        assert_eq!(entries[0].name.as_deref(), Some("existing"));
        assert_eq!(entries[0].enabled, Some(false));
        assert_eq!(entries[1].path.as_deref(), Some(r"C:\Notes\中文\SKILL.md"));
        assert_eq!(entries[1].enabled, Some(true));
        assert_eq!(entries[2].name.as_deref(), Some("deploy"));
        assert_eq!(entries[3].enabled, Some(false));
    }

    #[test]
    fn codex_rejects_collisions_and_unsafe_keys() {
        let (_temp, paths) = fixture();
        let rule = pb::CapabilityRule::default();
        write(
            paths.codex.join("config.toml"),
            "[mcp_servers.wuwei_workspace]",
        );
        assert!(prepare(&paths, "codex", true, &rule, URL, None).is_err());
        assert!(prepare(&paths, "codex", false, &rule, URL, None).is_ok());
        write(
            paths.codex.join("config.toml"),
            "[mcp_servers.'unsafe.key']\ncommand='wuwei'",
        );
        assert!(prepare(&paths, "codex", true, &rule, URL, None).is_err());
        write(
            paths.codex.join("config.toml"),
            "broken = {sensitive_setting",
        );
        let err = paths.catalog(CapabilityKind::Mcp, URL).unwrap_err();
        assert!(!err.contains("sensitive_setting"));
        assert!(paths.catalog(CapabilityKind::Skill, URL).is_ok());
    }

    #[test]
    fn claude_config_is_confined_to_file_and_skill_denials_cover_arguments() {
        let (_temp, paths) = fixture();
        let temp = temporary_home("claude").unwrap();
        let rule = launch_rule("claude", RULES).unwrap();
        let prepared = prepare(&paths, "claude", true, &rule, URL, Some(temp.path())).unwrap();
        let plan = &prepared.plan;
        assert_eq!(plan.allowed_servers, ["docs", WORKSPACE_MCP_NAME]);
        assert_eq!(plan.blocked_servers, ["extra", "wuwei"]);
        assert_eq!(plan.denied_skills, ["review"]);
        assert_eq!(
            plan.extra_args[..3],
            ["--append-system-prompt", METADATA, "--strict-mcp-config"]
        );
        assert_eq!(
            plan.extra_args[3],
            format!("--mcp-config={}", temp.path().join("mcp.json").display())
        );
        assert_eq!(plan.extra_args[4], "--settings");
        assert_eq!(
            serde_json::from_str::<Value>(&plan.extra_args[5]).unwrap(),
            json!({"permissions":{"deny":["Skill(review)","Skill(review *)"]}})
        );
        assert!(!format!("{plan:?}").contains("server-setting"));
        write_config(&paths, temp.path(), &prepared).unwrap();
        let data: Value =
            serde_json::from_slice(&fs::read(temp.path().join("mcp.json")).unwrap()).unwrap();
        let servers = &data["mcpServers"];
        assert_eq!(servers.as_object().unwrap().len(), 2);
        assert_eq!(servers["docs"]["env"]["TEST"], "server-setting");
        assert_eq!(
            servers[WORKSPACE_MCP_NAME]["headers"]["Authorization"],
            "Bearer ${WUWEI_MCP_TOKEN}"
        );
        assert_eq!(servers[WORKSPACE_MCP_NAME]["url"], URL);
    }

    #[test]
    fn standalone_and_workspace_defaults_differ() {
        let (_temp, paths) = fixture();
        let mut rule = pb::CapabilityRule::default();
        for agent in ["codex", "claude"] {
            let plan = prepare(&paths, agent, false, &rule, URL, None)
                .unwrap()
                .plan;
            assert!(plan.allowed_servers.contains(&"wuwei".into()));
            assert!(plan.blocked_servers.is_empty());
            assert!(plan.extra_args.is_empty());
        }
        let plan = prepare(&paths, "claude", true, &rule, URL, None)
            .unwrap()
            .plan;
        assert_eq!(plan.allowed_servers, [WORKSPACE_MCP_NAME]);
        assert_eq!(plan.extra_args[1], INSTRUCTIONS);
        rule.skills = SkillFilterMode::Off as i32;
        let plan = prepare(&paths, "claude", false, &rule, URL, None)
            .unwrap()
            .plan;
        assert_eq!(plan.extra_args, ["--disable-slash-commands"]);
        assert_eq!(plan.denied_skills, ["local", "review"]);
        rule.mcp = McpFilterMode::Only as i32;
        let plan = prepare(&paths, "claude", false, &rule, URL, None)
            .unwrap()
            .plan;
        assert_eq!(
            plan.extra_args,
            ["--strict-mcp-config", "--disable-slash-commands"]
        );
        assert!(plan.allowed_servers.is_empty());
    }

    #[test]
    fn workspace_off_removes_credentials_but_keeps_global_vault_blocked() {
        let (_temp, paths) = fixture();
        for agent in AGENTS {
            let mut rule = launch_rule(agent, RULES).unwrap();
            rule.workspace = WorkspaceAccessMode::Off as i32;
            let prepared = prepare(&paths, agent, true, &rule, URL, None).unwrap();
            let plan = prepared.plan;
            assert!(plan.blocked_servers.contains(&"wuwei".into()));
            assert!(!plan.allowed_servers.contains(&WORKSPACE_MCP_NAME.into()));
            assert!(!plan.uses_stdio_bridge);
            assert!(!prepared.servers.contains_key(WORKSPACE_MCP_NAME));
            let mut command = Command::new("unused");
            configure_child(&mut command, &plan, &[]).unwrap();
            let changes: HashMap<_, _> = command.get_envs().collect();
            for key in WORKSPACE_ENV
                .into_iter()
                .chain(["WUWEI_CLI_MODE", "WUWEI_CLI_RULES"])
            {
                assert_eq!(changes.get(OsStr::new(key)), Some(&None));
            }
            assert!(!changes.contains_key(OsStr::new("WUWEI_WORKSPACE_ID")));
        }
    }

    #[test]
    fn agy_isolated_home_contains_only_selected_servers_and_profile_links() {
        let (_temp, paths) = fixture();
        let temp = temporary_home("agy").unwrap();
        let original = paths.home.join(".gemini");
        for dir in ["antigravity-cli", "antigravity"] {
            write(original.join(dir).join("profile"), "profile data");
        }
        let rule = launch_rule("agy", RULES).unwrap();
        let prepared = prepare(&paths, "agy", true, &rule, URL, Some(temp.path())).unwrap();
        let plan = &prepared.plan;
        assert!(plan.uses_stdio_bridge);
        assert_eq!(plan.allowed_servers, ["other", WORKSPACE_MCP_NAME]);
        assert_eq!(plan.blocked_servers, ["wuwei"]);
        for name in ["HOME", "USERPROFILE"] {
            assert_eq!(plan.env_overrides[name], temp.path().to_string_lossy());
        }
        write_config(&paths, temp.path(), &prepared).unwrap();
        let base = temp.path().join(".gemini");
        let data: Value =
            serde_json::from_slice(&fs::read(base.join("config/mcp_config.json")).unwrap())
                .unwrap();
        let servers = &data["mcpServers"];
        assert_eq!(servers.as_object().unwrap().len(), 2);
        assert_eq!(servers["other"]["command"], "fake");
        assert_eq!(
            servers[WORKSPACE_MCP_NAME]["command"],
            json!(env::current_exe().unwrap())
        );
        assert_eq!(servers[WORKSPACE_MCP_NAME]["args"], json!(["mcp-bridge"]));
        for dir in ["antigravity-cli", "antigravity"] {
            assert_eq!(
                base.join(dir).canonicalize().unwrap(),
                original.join(dir).canonicalize().unwrap()
            );
        }
        let mut cmd = Command::new("unused");
        configure_child(&mut cmd, plan, &["acp".into()]).unwrap();
        assert_eq!(cmd.get_args().collect::<Vec<_>>(), ["--no-server", "acp"]);
        let mut cmd = Command::new("unused");
        configure_child(&mut cmd, plan, &["--no-server".into()]).unwrap();
        assert_eq!(cmd.get_args().count(), 1);
        for arg in ["--server", "--server=shared"] {
            assert!(configure_child(&mut cmd, plan, &[arg.into()]).is_err());
        }
        temp.close().unwrap();
        assert!(original.join("antigravity/profile").is_file());
        let standalone = prepare(&paths, "agy", false, &rule, URL, None)
            .unwrap()
            .plan;
        assert!(!standalone.uses_stdio_bridge);
        assert_eq!(standalone.allowed_servers, ["other", "wuwei"]);
    }

    #[test]
    fn rules_reject_unknown_modes_and_invalid_selectors() {
        assert!(launch_rule("codex", r#"{"codex":{"mcp":"unknown"}}"#).is_err());
        assert!(launch_rule("claude", "invalid").is_err());
        let mut rule = launch_rule("claude", RULES).unwrap();
        rule.skill_names = vec!["review)".into()];
        assert!(validate_rule(&rule).is_err());
        rule.skill_names.clear();
        rule.skills = 99;
        assert!(validate_rule(&rule).is_err());
        assert!(launch_agent("unsupported", None, &[]).is_err());
    }

    #[test]
    fn search_skips_shim_and_launcher_directories() {
        let temp = tempfile::tempdir().unwrap();
        let shim = temp.path().join("shim");
        let launcher = temp.path().join("launcher");
        let bin = temp.path().join("bin");
        for p in [&shim, &launcher, &bin] {
            fs::create_dir(p).unwrap();
        }
        let raw =
            env::join_paths([shim.clone(), launcher.clone(), PathBuf::new(), bin.clone()]).unwrap();
        let clean = search_path(&raw, Some(&shim), &launcher.join("wuwei-hostd")).unwrap();
        assert_eq!(env::split_paths(&clean).collect::<Vec<_>>(), [bin]);
        assert!(resolve_command("missing", None, OsStr::new("")).is_err());
    }

    #[cfg(windows)]
    #[test]
    fn windows_npm_shims_require_a_recognized_script() {
        let bin = tempfile::tempdir().unwrap();
        let path = bin.path();
        write(path.join("node.exe"), "");
        for (agent, script) in [
            ("codex", "@openai/codex/bin/codex.js"),
            ("claude", "@anthropic-ai/claude-code/cli.js"),
        ] {
            write(path.join(format!("{agent}.cmd")), "");
            assert!(resolve_command(agent, None, path.as_os_str()).is_err());
            let script = path.join("node_modules").join(script);
            write(&script, "");
            for ext in ["cmd", "bat", "ps1"] {
                let target = format!("{agent}.{ext}");
                write(path.join(&target), "");
                let cmd = resolve_command(agent, Some(&target), path.as_os_str()).unwrap();
                assert_eq!(cmd.get_program(), path.join("node.exe"));
                assert_eq!(cmd.get_args().next().unwrap(), script);
            }
        }
        write(path.join("agy.cmd"), "");
        assert!(resolve_command("agy", None, path.as_os_str()).is_err());
    }
}
