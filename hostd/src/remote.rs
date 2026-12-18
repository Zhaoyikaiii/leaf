//! Offline installation and one-hop federation with another wuwei-hostd.
use crate::{
    events::EventBus,
    proto::pb::{self, host_event::Payload, host_service_client::HostServiceClient},
};
use std::{
    collections::HashMap,
    env,
    net::{Ipv4Addr, SocketAddrV4},
    path::{Path, PathBuf},
    process::Stdio,
    sync::{Arc, Mutex},
    time::{Duration, Instant},
};
use tokio::{
    fs::File,
    io::{self, AsyncBufReadExt, AsyncReadExt, BufReader},
    net::TcpListener,
    process::{Child, Command},
    task::{JoinHandle, JoinSet},
    time::{sleep, timeout},
};
use tonic::transport::Channel;

pub fn parse_remote_platform(uname_output: &str) -> Option<String> {
    let mut words = uname_output.split_whitespace();
    let platform = match (words.next()?, words.next()?) {
        ("Linux", "x86_64" | "amd64") => "linux-x86_64",
        ("Linux", "aarch64" | "arm64") => "linux-aarch64",
        ("Darwin", "arm64" | "aarch64") => "darwin-arm64",
        ("Darwin", "x86_64") => "darwin-x86_64",
        _ => return None,
    };
    words.next().is_none().then(|| platform.to_owned())
}

pub fn find_dist_binary(platform: &str, exe_path: &Path) -> Option<PathBuf> {
    let dirs = [
        env::var_os("WUWEI_HOSTD_DIST_DIR")
            .filter(|p| !p.is_empty())
            .map(PathBuf::from),
        exe_path.parent().map(|dir| dir.join("hostd-dist")),
        env::current_dir()
            .ok()
            .map(|dir| dir.join("bin/hostd-dist")),
    ];
    let name = format!("wuwei-hostd-{platform}");
    for dir in dirs.into_iter().flatten() {
        let path = dir.join(&name);
        if path.is_file() {
            return Some(path);
        }
        if platform.starts_with("windows-") && path.with_extension("exe").is_file() {
            return Some(path.with_extension("exe"));
        }
    }
    None
}

pub fn validate_ssh_target(target: &str) -> Result<(), String> {
    let dest = target.strip_prefix("ssh://").unwrap_or(target);
    let (user, host) = dest.split_once('@').unwrap_or(("", dest));
    if dest.starts_with('-')
        || dest.starts_with('@')
        || !user
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
        || host.is_empty()
        || host.starts_with('-')
        || !host
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"._-:[]".contains(&b))
    {
        return Err("invalid SSH target".into());
    }
    if host.contains(['[', ']']) {
        let (addr, port) = host
            .strip_prefix('[')
            .and_then(|h| h.split_once(']'))
            .ok_or("invalid bracketed SSH host")?;
        if addr.parse::<std::net::Ipv6Addr>().is_err()
            || !(port.is_empty()
                || port
                    .strip_prefix(':')
                    .is_some_and(|p| p.parse::<u16>().is_ok()))
        {
            return Err("invalid IPv6 SSH target".into());
        }
    }
    Ok(())
}

pub fn needs_provision(
    remote_version: &str,
    local_version: &str,
    remote_size: Option<u64>,
    local_size: Option<u64>,
) -> bool {
    remote_version.trim().is_empty()
        || !remote_version.contains(local_version)
        || remote_size.zip(local_size).is_some_and(|(r, l)| r != l)
}

const PROBE: &str = r#"set -e
uname -sm
p="$HOME/.local/bin/wuwei-hostd"
if [ -x "$p" ]; then
    wc -c < "$p"
    if "$p" --version 2>/dev/null && [ ! -x "$HOME/.local/bin/herdr-core" ]; then
        ln -sf "$p" "$HOME/.local/bin/herdr-core"
    fi
fi"#;

// The caller supplies the byte count as $1. EOF alone could mean a failed
// SSH connection, so do not rename a truncated binary over a working one.
pub const REMOTE_INSTALL_SCRIPT: &str = r#"set -eu
umask 077
mkdir -p "$HOME/.local/bin"
tmp="$HOME/.local/bin/.wuwei-hostd.tmp.$$"
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
(set -C; cat > "$tmp")
test -s "$tmp"
if [ "$#" -gt 0 ]; then test "$(wc -c < "$tmp")" -eq "$1"; fi
chmod 700 "$tmp"
mv -f "$tmp" "$HOME/.local/bin/wuwei-hostd"
ln -sf "$HOME/.local/bin/wuwei-hostd" "$HOME/.local/bin/herdr-core"
"$HOME/.local/bin/wuwei-hostd" --version"#;

fn shell_line(script: &str) -> String {
    format!("sh -c '{}' sh", script.replace('\'', "'\\''"))
}

fn ssh() -> Command {
    let mut cmd = Command::new("ssh");
    for option in [
        "BatchMode=yes",
        "ConnectTimeout=10",
        "ServerAliveInterval=15",
        "ServerAliveCountMax=3",
    ] {
        cmd.args(["-o", option]);
    }
    cmd
}

fn ssh_destination(target: &str) -> Result<String, String> {
    validate_ssh_target(target)?;
    // Herdr also accepts [user@]host:port on machine.add.
    let host = target.rsplit('@').next().unwrap();
    if !target.starts_with("ssh://")
        && let Some((host, port)) = host.rsplit_once(':')
        && (!host.contains(':') || host.ends_with(']'))
        && port.parse::<u16>().is_ok()
    {
        return Ok(format!("ssh://{target}"));
    }
    Ok(target.into())
}

#[cfg(unix)]
fn via_command(via: &str, line: &str) -> Result<Command, String> {
    // Herdr's Unix --via is a user-supplied shell command. Its final
    // argument is always data, even when the remote script contains quotes.
    let mut cmd = Command::new("sh");
    cmd.args(["-c", &format!(r#"{via} "$1""#), "sh", line]);
    Ok(cmd)
}

#[cfg(windows)]
fn via_command(via: &str, line: &str) -> Result<Command, String> {
    // Herdr uses Windows argv quoting, never cmd.exe. Only backslashes
    // immediately preceding a quote have special meaning.
    let mut words = Vec::new();
    let mut chars = via.chars().peekable();
    while chars.peek().is_some() {
        if chars.next_if_eq(&' ').is_some() {
            continue;
        }
        let mut word = String::new();
        let mut quoted = false;
        while chars.peek().is_some() {
            let mut slashes = 0;
            while chars.next_if_eq(&'\\').is_some() {
                slashes += 1;
            }
            if chars.next_if_eq(&'"').is_some() {
                word.extend(std::iter::repeat_n('\\', slashes / 2));
                if slashes % 2 == 1 {
                    word.push('"');
                } else {
                    quoted = !quoted;
                }
            } else {
                word.extend(std::iter::repeat_n('\\', slashes));
                match chars.next() {
                    Some(' ') if !quoted => break,
                    Some(c) => word.push(c),
                    None => break,
                }
            }
        }
        words.push(word);
    }
    if words.first().is_none_or(String::is_empty) {
        return Err("missing via executable".into());
    }
    let mut cmd = Command::new(&words[0]);
    cmd.args(&words[1..]).arg(line);
    Ok(cmd)
}

fn remote_command(target: &str, via: bool, line: &str) -> Result<Command, String> {
    let mut cmd = if via {
        if target.trim().is_empty() || target.chars().any(char::is_control) {
            return Err("invalid via command".into());
        }
        via_command(target, line)?
    } else {
        let mut ssh = ssh();
        ssh.args(["-T", &ssh_destination(target)?, "--", line]);
        ssh
    };
    #[cfg(windows)]
    cmd.creation_flags(0x08000000); // CREATE_NO_WINDOW
    cmd.kill_on_drop(true).stdout(Stdio::piped());
    Ok(cmd)
}

struct Transport<'a> {
    target: &'a str,
    via: bool,
}

trait RemoteCommand {
    async fn run(&self, line: &str, upload: Option<File>) -> Result<String, String>;
}

impl RemoteCommand for Transport<'_> {
    async fn run(&self, line: &str, upload: Option<File>) -> Result<String, String> {
        let limit = if upload.is_some() { 180 } else { 15 };
        let mut child = remote_command(self.target, self.via, line)?
            .stderr(Stdio::piped())
            .stdin(if upload.is_some() {
                Stdio::piped()
            } else {
                Stdio::null()
            })
            .spawn()
            .map_err(|e| format!("start transport: {e}"))?;
        let stdin = child.stdin.take();
        let send = async move {
            if let (Some(mut file), Some(mut pipe)) = (upload, stdin) {
                io::copy(&mut file, &mut pipe).await?;
            }
            Ok::<_, io::Error>(())
        };
        let (_, out) = timeout(Duration::from_secs(limit), async {
            tokio::try_join!(send, child.wait_with_output())
        })
        .await
        .map_err(|_| "remote command timed out")?
        .map_err(|e| e.to_string())?;
        if !out.status.success() {
            return Err(format!(
                "remote command {}: {}",
                out.status,
                String::from_utf8_lossy(&out.stderr).trim()
            ));
        }
        Ok(String::from_utf8_lossy(&out.stdout).into_owned())
    }
}

#[derive(Debug)]
pub struct ProvisionOutcome {
    pub platform: String,
    pub installed: bool,
    pub uploaded: bool,
    pub warning: Option<String>,
}

pub async fn provision_remote(
    target: &str,
    via: bool,
    exe_path: &Path,
) -> Result<ProvisionOutcome, String> {
    provision(&Transport { target, via }, |platform| {
        find_dist_binary(platform, exe_path)
    })
    .await
}

async fn provision(
    transport: &impl RemoteCommand,
    resolve: impl FnOnce(&str) -> Option<PathBuf>,
) -> Result<ProvisionOutcome, String> {
    let probe = transport.run(&shell_line(PROBE), None).await?;
    let mut lines = probe.lines();
    let uname = lines.next().unwrap_or_default();
    let platform = parse_remote_platform(uname)
        .ok_or_else(|| format!("unsupported remote platform: {uname}"))?;
    let size = lines.next().and_then(|s| s.trim().parse().ok());
    let version = lines.next().unwrap_or_default();
    let mut outcome = ProvisionOutcome {
        installed: size.is_some() || !version.is_empty(),
        platform,
        uploaded: false,
        warning: None,
    };
    let Some(path) = resolve(&outcome.platform) else {
        if !outcome.installed {
            outcome.warning = Some(format!(
                "missing local dist binary wuwei-hostd-{}",
                outcome.platform
            ));
        }
        return Ok(outcome);
    };
    let file = File::open(&path)
        .await
        .map_err(|e| format!("open {}: {e}", path.display()))?;
    let local_size = file.metadata().await.map_err(|e| e.to_string())?.len();
    if needs_provision(version, env!("CARGO_PKG_VERSION"), size, Some(local_size)) {
        let line = format!("{} {local_size}", shell_line(REMOTE_INSTALL_SCRIPT));
        transport.run(&line, Some(file)).await?;
        outcome.installed = true;
        outcome.uploaded = true;
    }
    Ok(outcome)
}

type Client = HostServiceClient<Channel>;
type Events = tonic::Streaming<pb::SubscribeEventsResponse>;

#[derive(serde::Deserialize)]
struct Ready {
    addr: SocketAddrV4,
    #[serde(default)]
    hook_url: String,
}

struct RemotePeer {
    machine: pb::MachineInfo,
    client: Client,
    hook_url: String,
    tunnel_child: Option<Child>,
    daemon_child: Option<Child>,
    event_task: Option<JoinHandle<()>>,
}

impl Drop for RemotePeer {
    fn drop(&mut self) {
        if let Some(task) = self.event_task.take() {
            task.abort();
        }
        // Both SSH processes also have kill_on_drop for cancelled handshakes.
        for child in [&mut self.tunnel_child, &mut self.daemon_child]
            .into_iter()
            .flatten()
        {
            let _ = child.start_kill();
        }
    }
}

async fn start_daemon(machine: &pb::MachineInfo) -> Result<(Child, Ready), String> {
    let mut script = String::from("export WUWEI_HOSTD_EXIT_ON_EOF=1\n");
    if !machine.session.is_empty() {
        if !machine
            .session
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
        {
            return Err("invalid Herdr session".into());
        }
        script.push_str(&format!("export HC_SESSION={}\n", machine.session));
    }
    script.push_str(r#"exec "$HOME/.local/bin/wuwei-hostd" daemon --listen 127.0.0.1:0 --hook-listen 127.0.0.1:0"#);
    let mut child = remote_command(&machine.target, false, &shell_line(&script))?
        .stdin(Stdio::piped())
        .spawn()
        .map_err(|e| format!("start remote daemon: {e}"))?;
    let mut line = String::new();
    let mut stdout = BufReader::new(child.stdout.take().ok_or("missing daemon stdout")?).take(8192);
    timeout(Duration::from_secs(10), stdout.read_line(&mut line))
        .await
        .map_err(|_| "remote daemon ready timed out")?
        .map_err(|e| e.to_string())?;
    let ready: Ready = serde_json::from_str(&line)
        .map_err(|e| format!("invalid remote daemon ready line: {e}"))?;
    if !line.ends_with('\n') || *ready.addr.ip() != Ipv4Addr::LOCALHOST || ready.addr.port() == 0 {
        return Err("invalid remote daemon address".into());
    }
    Ok((child, ready))
}

async fn start_tunnel(target: &str, port: u16) -> Result<(Child, String), String> {
    let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, 0))
        .await
        .map_err(|e| e.to_string())?;
    let addr = listener.local_addr().map_err(|e| e.to_string())?;
    let mut cmd = ssh();
    cmd.args(["-o", "ExitOnForwardFailure=yes", "-N", "-L"])
        .arg(format!("{addr}:127.0.0.1:{port}"))
        .arg(ssh_destination(target)?)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .kill_on_drop(true);
    #[cfg(windows)]
    cmd.creation_flags(0x08000000);
    drop(listener);
    let child = cmd.spawn().map_err(|e| format!("start SSH tunnel: {e}"))?;
    Ok((child, format!("http://{addr}")))
}

impl RemotePeer {
    async fn open(
        mut machine: pb::MachineInfo,
        endpoint: Option<String>,
    ) -> Result<(Self, Events), String> {
        let (endpoint, mut hook_url, daemon_child, mut tunnel_child) = match endpoint {
            Some(url) => {
                let url = if url.contains("://") {
                    url
                } else {
                    format!("http://{url}")
                };
                (url, String::new(), None, None)
            }
            None => {
                if machine.local || machine.via || machine.target.is_empty() {
                    return Err("federation requires an SSH target".into());
                }
                let (daemon, ready) = start_daemon(&machine).await?;
                let (tunnel, url) = start_tunnel(&machine.target, ready.addr.port()).await?;
                (url, ready.hook_url, Some(daemon), Some(tunnel))
            }
        };
        let (mut client, events) = timeout(Duration::from_secs(5), async {
            loop {
                if let Some(child) = &mut tunnel_child
                    && let Some(status) = child.try_wait().map_err(|e| e.to_string())?
                {
                    return Err(format!("SSH tunnel exited: {status}"));
                }
                match Client::connect(endpoint.clone()).await {
                    Ok(mut client) => {
                        // Subscribe before advertising the peer. Only request the peer's
                        // local events, so reciprocal links cannot echo each other.
                        let events = client
                            .subscribe_events(pb::SubscribeEventsRequest {
                                machine: "local".into(),
                                include_unmanaged: true,
                                ..Default::default()
                            })
                            .await
                            .map_err(|e| format!("subscribe remote events: {e}"))?
                            .into_inner();
                        return Ok((client, events));
                    }
                    Err(_) if tunnel_child.is_some() => sleep(Duration::from_millis(100)).await,
                    Err(e) => return Err(format!("connect remote host: {e}")),
                }
            }
        })
        .await
        .map_err(|_| "remote gRPC connection timed out")??;
        // A direct endpoint has no daemon ready line or Herdr profile.
        if hook_url.is_empty()
            && let Ok(Ok(response)) = timeout(
                Duration::from_secs(2),
                client.get_host_info(pb::GetHostInfoRequest {}),
            )
            .await
            && let Some(info) = response.into_inner().host
        {
            hook_url = info.hook_endpoint;
            if machine.host.is_empty() {
                machine.host = if info.herdr_core_name.is_empty() {
                    info.hostname
                } else {
                    info.herdr_core_name
                };
            }
        }
        Ok((
            Self {
                machine,
                client,
                hook_url,
                tunnel_child,
                daemon_child,
                event_task: None,
            },
            events,
        ))
    }
}

fn qualify_id(id: &str, name: &str, managed: bool) -> String {
    if let Some(process) = id.strip_prefix("proc:")
        && let Some((_, pid)) = process.rsplit_once(':')
    {
        return format!("proc:{name}:{pid}");
    }
    if let Some((kind, key)) = id.split_once(':')
        && matches!(kind, "codex-structured" | "agy-conv")
    {
        return format!("{kind}:{name}:{key}");
    }
    if !id.is_empty()
        && (managed
            || id
                .strip_prefix('t')
                .is_some_and(|n| n.parse::<u64>().is_ok()))
    {
        return format!("{name}/{}", id.rsplit('/').next().unwrap());
    }
    id.into()
}

fn qualify_agent(agent: &mut pb::AgentInstance, name: &str) {
    agent.machine = name.into();
    agent.agent_id = qualify_id(
        &agent.agent_id,
        name,
        agent.source() == pb::AgentSource::ManagedHerdr,
    );
    if !agent.address.is_empty() {
        agent.address = qualify_id(&agent.address, name, true);
    }
}

async fn forward_events(mut stream: Events, name: &str, bus: EventBus) {
    while let Ok(Some(response)) = stream.message().await {
        let Some(mut event) = response.event else {
            continue;
        };
        if matches!(event.payload, Some(Payload::Heartbeat(_))) {
            continue;
        }
        event.seq = 0; // Allocate a sequence in the receiving bus's replay order.
        event.machine = name.into();
        event.agent_id = qualify_id(
            &event.agent_id,
            name,
            event.layer() == pb::EventSourceLayer::Herdr,
        );
        if let Some(Payload::Lifecycle(life)) = &mut event.payload
            && let Some(agent) = &mut life.agent
        {
            qualify_agent(agent, name);
        }
        bus.publish(event);
    }
}

#[derive(Default)]
struct State {
    peers: HashMap<String, Arc<RemotePeer>>,
    attempts: HashMap<String, Attempt>,
}

struct Attempt {
    started: Instant,
    background: Option<JoinHandle<()>>,
}

impl Drop for Attempt {
    fn drop(&mut self) {
        if let Some(task) = self.background.take() {
            task.abort();
        }
    }
}

#[derive(Clone, Default)]
pub struct RemoteManager(Arc<Mutex<State>>);

impl RemoteManager {
    pub fn new() -> Self {
        Self::default()
    }

    pub async fn connect_peer(
        &self,
        machine: pb::MachineInfo,
        bus: EventBus,
    ) -> Result<(), String> {
        self.connect(machine, None, bus).await
    }

    pub async fn attach_peer_endpoint(
        &self,
        machine: pb::MachineInfo,
        endpoint: String,
        bus: EventBus,
    ) -> Result<(), String> {
        self.connect(machine, Some(endpoint), bus).await
    }

    async fn connect(
        &self,
        machine: pb::MachineInfo,
        endpoint: Option<String>,
        bus: EventBus,
    ) -> Result<(), String> {
        let started = Instant::now();
        self.0.lock().unwrap().attempts.insert(
            machine.name.clone(),
            Attempt {
                started,
                background: None,
            },
        );
        let (peer, events) = RemotePeer::open(machine, endpoint).await?;
        self.install(peer, events, bus, started)
    }

    fn install(
        &self,
        mut peer: RemotePeer,
        events: Events,
        bus: EventBus,
        started: Instant,
    ) -> Result<(), String> {
        let name = peer.machine.name.clone();
        let mut state = self.0.lock().unwrap();
        // A remove or a newer connection can supersede an in-flight dial.
        if state
            .attempts
            .get(&name)
            .is_none_or(|a| a.started != started)
        {
            return Err("remote connection superseded".into());
        }
        let manager = Arc::downgrade(&self.0);
        peer.event_task = Some(tokio::spawn(async move {
            forward_events(events, &name, bus).await;
            if let Some(manager) = manager.upgrade() {
                let mut state = manager.lock().unwrap();
                if state
                    .peers
                    .get(&name)
                    .and_then(|p| p.event_task.as_ref())
                    .is_some_and(|task| task.id() == tokio::task::id())
                {
                    state.peers.remove(&name);
                }
            }
        }));
        state
            .peers
            .insert(peer.machine.name.clone(), Arc::new(peer));
        Ok(())
    }

    pub fn disconnect(&self, name: &str) {
        let mut state = self.0.lock().unwrap();
        state.attempts.remove(name);
        state.peers.remove(name);
    }

    pub fn disconnect_all(&self) {
        *self.0.lock().unwrap() = State::default();
    }

    pub fn get_client(&self, name: &str) -> Option<Client> {
        self.0
            .lock()
            .unwrap()
            .peers
            .get(name)
            .map(|peer| peer.client.clone())
    }

    pub fn list_connected_names(&self) -> Vec<String> {
        let mut names: Vec<_> = self.0.lock().unwrap().peers.keys().cloned().collect();
        names.sort();
        names
    }

    pub(crate) fn hook_url(&self, name: &str) -> Option<String> {
        self.0
            .lock()
            .unwrap()
            .peers
            .get(name)
            .filter(|p| !p.hook_url.is_empty())
            .map(|p| p.hook_url.clone())
    }

    pub(crate) fn route_agent(&self, id: &mut String) -> Option<Client> {
        let state = self.0.lock().unwrap();
        let (peer, remote_id) = if let Some((kind, rest)) = id.split_once(':')
            && matches!(kind, "proc" | "codex-structured" | "agy-conv")
        {
            let (name, key) = rest.split_once(':')?;
            let peer = state.peers.get(name)?;
            let remote_id = if kind == "proc" {
                let host = if peer.machine.host.is_empty() {
                    "local"
                } else {
                    &peer.machine.host
                };
                format!("proc:{host}:{key}")
            } else {
                format!("{kind}:{key}")
            };
            (peer, remote_id)
        } else {
            let (name, terminal) = id.split_once('/')?;
            (state.peers.get(name)?, terminal.to_owned())
        };
        *id = remote_id;
        Some(peer.client.clone())
    }

    pub fn reconcile_machines(&self, machines: Vec<pb::MachineInfo>, bus: EventBus) {
        let mut state = self.0.lock().unwrap();
        for machine in machines {
            let name = machine.name.clone();
            if machine.local
                || machine.via
                || machine.target.is_empty()
                || name.is_empty()
                || state.peers.contains_key(&name)
                || state.attempts.get(&name).is_some_and(|a| {
                    a.started.elapsed() < Duration::from_secs(30)
                        || a.background
                            .as_ref()
                            .is_some_and(|task| !task.is_finished())
                })
            {
                continue;
            }
            let started = Instant::now();
            let manager = Arc::downgrade(&self.0);
            let bus = bus.clone();
            let alias = name.clone();
            let task = tokio::spawn(async move {
                match RemotePeer::open(machine, None).await {
                    Ok((peer, events)) => {
                        if let Some(inner) = manager.upgrade() {
                            let _ = RemoteManager(inner).install(peer, events, bus, started);
                        }
                    }
                    Err(e) => eprintln!("wuwei-hostd: federation for {alias}: {e}"),
                }
            });
            state.attempts.insert(
                name,
                Attempt {
                    started,
                    background: Some(task),
                },
            );
        }
    }

    pub async fn discover_remote_capabilities(
        &self,
        machine: &str,
        mut req: pb::DiscoverCapabilitiesRequest,
    ) -> Result<pb::DiscoverCapabilitiesResponse, String> {
        let mut client = self
            .get_client(machine)
            .ok_or_else(|| format!("no wuwei-hostd connection to {machine}"))?;
        req.machine.clear();
        timeout(Duration::from_secs(10), client.discover_capabilities(req))
            .await
            .map_err(|_| "remote capability discovery timed out")?
            .map(tonic::Response::into_inner)
            .map_err(|e| e.to_string())
    }

    pub async fn list_remote_agents(
        &self,
        machine_filter: &str,
        mut req: pb::ListAgentsRequest,
    ) -> Vec<pb::AgentInstance> {
        req.machine = "local".into();
        let mut tasks = JoinSet::new();
        for name in self.list_connected_names() {
            if !machine_filter.is_empty() && machine_filter != name {
                continue;
            }
            let Some(mut client) = self.get_client(&name) else {
                continue;
            };
            let req = req.clone();
            tasks.spawn(async move {
                let result = timeout(Duration::from_secs(5), client.list_agents(req)).await;
                let Ok(Ok(response)) = result else {
                    return Vec::new();
                };
                let mut agents = response.into_inner().agents;
                for agent in &mut agents {
                    qualify_agent(agent, &name);
                }
                agents
            });
        }
        let mut agents = Vec::new();
        while let Some(result) = tasks.join_next().await {
            if let Ok(found) = result {
                agents.extend(found);
            }
        }
        agents
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    #[test]
    fn platforms() {
        for (uname, expected) in [
            ("Linux x86_64\n", "linux-x86_64"),
            ("Linux amd64", "linux-x86_64"),
            ("Linux aarch64", "linux-aarch64"),
            ("Linux arm64", "linux-aarch64"),
            ("Darwin arm64", "darwin-arm64"),
            (" Darwin   aarch64\r\n", "darwin-arm64"),
            ("Darwin x86_64", "darwin-x86_64"),
        ] {
            assert_eq!(parse_remote_platform(uname).as_deref(), Some(expected));
        }
        for bad in [
            "",
            "Linux",
            "Darwin amd64",
            "Linux riscv64",
            "FreeBSD x86_64",
            "Linux x86_64 junk",
        ] {
            assert_eq!(parse_remote_platform(bad), None);
        }
    }

    #[test]
    fn dist_search_order() {
        // Isolate both the environment override and cwd from parallel tests.
        if env::var_os("WUWEI_TEST_DIST_CHILD").is_none() {
            let dir = tempfile::tempdir().unwrap();
            let status = std::process::Command::new(env::current_exe().unwrap())
                .args(["--exact", "remote::tests::dist_search_order"])
                .env("WUWEI_TEST_DIST_CHILD", "1")
                .env("WUWEI_HOSTD_DIST_DIR", dir.path().join("override"))
                .current_dir(dir.path())
                .status()
                .unwrap();
            assert!(status.success());
            return;
        }
        let root = env::current_dir().unwrap();
        let exe = root.join("app/wuwei-hostd");
        let check = |platform: &str, file: PathBuf| {
            fs::write(&file, []).unwrap();
            let found = find_dist_binary(platform, &exe).unwrap();
            // macOS 的临时目录可能经由 /var 链接访问，而当前目录使用 /private/var。
            assert_eq!(found.canonicalize().unwrap(), file.canonicalize().unwrap());
        };
        let platform = "linux-x86_64";
        assert!(find_dist_binary(platform, &exe).is_none());
        for dir in ["bin/hostd-dist", "app/hostd-dist", "override"] {
            let dir = root.join(dir);
            fs::create_dir_all(&dir).unwrap();
            check(platform, dir.join("wuwei-hostd-linux-x86_64"));
        }
        check(
            "windows-x86_64",
            root.join("override/wuwei-hostd-windows-x86_64.exe"),
        );
    }

    #[test]
    fn ssh_targets_and_arguments() {
        for target in [
            "devbox",
            "me@example.org",
            "user@192.0.2.1:22",
            "ssh://me@host:2222",
            "[::1]",
            "user@[::1]:22",
        ] {
            assert!(validate_ssh_target(target).is_ok());
        }
        for target in [
            "",
            "-oProxyCommand=run",
            "--",
            "ssh://-v",
            "a b",
            "\thost",
            "host\n",
            "a\0b",
            "a;b",
            "a|b",
            "a&b",
            "a$(x)",
            "'host'",
            "x>out",
            "x\\AB",
            "a*",
            "x[ab]",
            "user@-v",
            "user@",
        ] {
            assert!(validate_ssh_target(target).is_err(), "{target:?}");
            assert!(remote_command(target, false, "hello").is_err());
        }
        let line = shell_line(REMOTE_INSTALL_SCRIPT);
        let command = remote_command("me@server:2222", false, &line).unwrap();
        let args = command
            .as_std()
            .get_args()
            .map(|arg| arg.to_str().unwrap())
            .collect::<Vec<_>>();
        assert!(args.ends_with(&["ssh://me@server:2222", "--", &line]));
        assert!(args.contains(&"BatchMode=yes"));
        let via = remote_command(r#""my cli" -d "my distro" -e sh -c"#, true, &line).unwrap();
        let via = via.as_std();
        assert_eq!(via.get_args().last().unwrap(), line.as_str());
        #[cfg(windows)]
        {
            assert_eq!(via.get_program(), "my cli");
            assert_eq!(via.get_args().nth(1).unwrap(), "my distro");
        }
        assert!(remote_command("via\nsecond", true, "line").is_err());
    }

    #[test]
    fn provision_decision() {
        assert!(needs_provision("", "1.0", None, None));
        assert!(needs_provision(
            "wuwei-hostd 0.9",
            "1.0",
            Some(42),
            Some(42)
        ));
        assert!(needs_provision(
            "wuwei-hostd 1.0",
            "1.0",
            Some(10),
            Some(42)
        ));
        assert!(!needs_provision(
            "wuwei-hostd 1.0",
            "1.0",
            Some(42),
            Some(42)
        ));
        assert!(!needs_provision("wuwei-hostd 1.0", "1.0", None, Some(42)));
    }

    struct FakeRemote {
        probe: String,
        uploads: Mutex<Vec<Vec<u8>>>,
    }

    impl RemoteCommand for FakeRemote {
        async fn run(&self, line: &str, upload: Option<File>) -> Result<String, String> {
            let Some(mut file) = upload else {
                assert_eq!(line, shell_line(PROBE));
                return Ok(self.probe.clone());
            };
            let mut bytes = Vec::new();
            file.read_to_end(&mut bytes).await.unwrap();
            assert_eq!(
                line,
                format!("{} {}", shell_line(REMOTE_INSTALL_SCRIPT), bytes.len())
            );
            self.uploads.lock().unwrap().push(bytes);
            Ok("wuwei-hostd installed".into())
        }
    }

    #[tokio::test]
    async fn offline_install_update_and_herdr_only() {
        let mut transport = FakeRemote {
            probe: "Linux arm64\n".into(),
            uploads: Mutex::default(),
        };
        let result = provision(&transport, |_| None).await.unwrap();
        assert!(!result.installed && !result.uploaded);
        assert!(
            result
                .warning
                .unwrap()
                .contains("wuwei-hostd-linux-aarch64")
        );

        let dir = tempfile::tempdir().unwrap();
        let binary = dir.path().join("wuwei-hostd-linux-aarch64");
        let bytes = b"\x7fELF\0\xff\r\n";
        fs::write(&binary, bytes).unwrap();
        let resolve = |platform: &str| Some(dir.path().join(format!("wuwei-hostd-{platform}")));
        let result = provision(&transport, resolve).await.unwrap();
        assert!(result.installed && result.uploaded);
        assert_eq!(transport.uploads.lock().unwrap()[0], bytes);
        transport.probe = format!(
            "Linux arm64\n  {}\nwuwei-hostd {}\n",
            bytes.len(),
            env!("CARGO_PKG_VERSION")
        );
        for result in [
            provision(&transport, resolve).await,
            provision(&transport, |_| None).await,
        ] {
            let result = result.unwrap();
            assert!(result.installed && !result.uploaded && result.warning.is_none());
        }
        transport.probe = "Linux arm64\n8\nwuwei-hostd old\n".into();
        assert!(provision(&transport, resolve).await.unwrap().uploaded);
        assert_eq!(transport.uploads.lock().unwrap().len(), 2);
        transport.probe = "unsupported platform\n".into();
        assert!(provision(&transport, resolve).await.is_err());
    }

    #[cfg(unix)]
    #[tokio::test]
    async fn via_install_is_atomic_and_executable() {
        use std::os::unix::fs::PermissionsExt;
        let home = tempfile::tempdir().unwrap();
        let script = b"#!/bin/sh\necho 'wuwei-hostd test'\n";
        let source = home.path().join("dist");
        fs::write(&source, script).unwrap();
        let via = format!("env HOME='{}' sh -c", home.path().display());
        let transport = Transport {
            target: &via,
            via: true,
        };
        let line = format!("{} {}", shell_line(REMOTE_INSTALL_SCRIPT), script.len());
        let output = transport
            .run(&line, Some(File::open(&source).await.unwrap()))
            .await
            .unwrap();
        assert_eq!(output.trim(), "wuwei-hostd test");
        let bin = home.path().join(".local/bin");
        let path = bin.join("wuwei-hostd");
        assert_eq!(fs::read_link(bin.join("herdr-core")).unwrap(), path);
        assert_eq!(
            fs::metadata(&path).unwrap().permissions().mode() & 0o777,
            0o700
        );
        fs::write(&source, b"truncated").unwrap();
        assert!(
            transport
                .run(&line, Some(File::open(&source).await.unwrap()))
                .await
                .is_err()
        );
        assert_eq!(fs::read(path).unwrap(), script);
        assert_eq!(fs::read_dir(bin).unwrap().count(), 2);
    }

    #[tokio::test]
    async fn reconcile_throttles_and_disconnect_cancels_pending_peers() {
        let manager = RemoteManager::new();
        let machine = pb::MachineInfo {
            name: "devbox".into(),
            target: "-invalid".into(),
            ..Default::default()
        };
        let bus = EventBus::new();
        manager.reconcile_machines(vec![machine.clone()], bus.clone());
        let first = manager.0.lock().unwrap().attempts["devbox"].started;
        tokio::task::yield_now().await;
        manager.reconcile_machines(vec![machine], bus);
        assert_eq!(first, manager.0.lock().unwrap().attempts["devbox"].started);
        manager.disconnect("devbox");
        assert!(manager.0.lock().unwrap().attempts.is_empty());
        assert!(manager.list_connected_names().is_empty());
    }
}
