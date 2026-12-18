use crate::{
    events::{EventBus, now_ms},
    proto::pb::{
        self, attach_terminal_request::Frame as Input, attach_terminal_response::Frame as Output,
        host_event::Payload,
    },
};
use serde_json::{Value, json};
use std::{
    collections::HashMap,
    future::Future,
    path::{Path, PathBuf},
    pin::Pin,
    process::Stdio,
    sync::{
        Arc, Mutex,
        atomic::{AtomicU64, Ordering},
    },
    time::Duration,
};
use tokio::{
    io::{AsyncBufReadExt, AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt, BufReader},
    process::{Child, Command},
    sync::{mpsc, oneshot},
    task::JoinHandle,
    time::timeout,
};

pub type BoxFuture<'a, T> = Pin<Box<dyn Future<Output = T> + Send + 'a>>;
type Call<'a, T> = BoxFuture<'a, Result<T, String>>;
type Terminals = (Vec<pb::AgentInstance>, Vec<pb::MachineInfo>);
type Labels = HashMap<String, String>;

pub struct AttachedTerminal {
    pub ready: pb::TerminalAttachReady,
    pub input: mpsc::Sender<Input>,
    pub output: mpsc::Receiver<Output>,
}

pub trait HerdrBackend: Send + Sync {
    fn core_meta(&self) -> (String, String, bool);
    fn list_machines(&self) -> Call<'_, Vec<pb::MachineInfo>>;
    fn add_machine(&self, req: pb::AddMachineRequest) -> Call<'_, pb::MachineInfo>;
    fn connect_machine(&self, name: String) -> Call<'_, pb::MachineInfo>;
    fn remove_machine(&self, name: String) -> Call<'_, ()>;
    fn list_terminals(&self) -> Call<'_, Terminals>;
    fn get_terminal(&self, address: String) -> Call<'_, pb::AgentInstance>;
    fn spawn_terminal(
        &self,
        req: pb::SpawnAgentRequest,
        launcher_exe: PathBuf,
    ) -> Call<'_, pb::AgentInstance>;
    fn kill_terminal(&self, address: String) -> Call<'_, ()>;
    fn label_terminal(&self, address: String, labels: Labels) -> Call<'_, pb::AgentInstance>;
    fn send_terminal(
        &self,
        address: String,
        text: String,
        wait: bool,
        force: bool,
        timeout_secs: u32,
    ) -> Call<'_, pb::SendPromptResponse>;
    fn send_keys(&self, address: String, keys: Vec<String>) -> Call<'_, ()>;
    fn interrupt_terminal(&self, address: String) -> Call<'_, ()>;
    fn read_terminal(&self, address: String, lines: u32) -> Call<'_, pb::ReadOutputResponse>;
    fn attach_terminal(&self, init: pb::TerminalAttachInit) -> Call<'_, AttachedTerminal>;
}

pub fn herdr_executable() -> Result<PathBuf, String> {
    #[cfg(feature = "embedded-herdr")]
    {
        std::env::current_exe().map_err(|e| format!("locate wuwei-hostd: {e}"))
    }
    #[cfg(not(feature = "embedded-herdr"))]
    {
        if let Some(path) = std::env::var_os("WUWEI_HERDR_BIN").filter(|p| !p.is_empty()) {
            return Ok(path.into());
        }
        which::which("hc")
            .or_else(|_| which::which("herdr-core"))
            .map_err(|_| "Herdr unavailable: install hc or set WUWEI_HERDR_BIN".into())
    }
}

const HELLO:&[u8]=b"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"hello\",\"params\":{\"generation\":1,\"framed\":true}}\n";
const DATA: u8 = 0;
const CREDIT: u8 = 1;
const CLOSE: u8 = 2;
const RESIZE: u8 = 3;
const FOCUS: u8 = 4;
const SIZE_CONTROL: u8 = 7;
const MAX_FRAME: usize = 16 << 20;
const DISCONNECTED: &str = "Herdr connection closed";

#[derive(Debug)]
struct Frame {
    channel: u32,
    kind: u8,
    bytes: Vec<u8>,
}

impl Frame {
    fn close(channel: u32) -> Self {
        Self {
            channel,
            kind: CLOSE,
            bytes: br#""client_close""#.to_vec(),
        }
    }

    async fn read(reader: &mut (impl AsyncRead + Unpin)) -> std::io::Result<Self> {
        let channel = reader.read_u32_le().await?;
        let kind = reader.read_u8().await?;
        let len = reader.read_u32_le().await? as usize;
        if len > MAX_FRAME {
            return Err(std::io::Error::other("oversize Herdr frame"));
        }
        let mut bytes = vec![0; len];
        reader.read_exact(&mut bytes).await?;
        Ok(Self {
            channel,
            kind,
            bytes,
        })
    }

    async fn write(&self, writer: &mut (impl AsyncWrite + Unpin)) -> std::io::Result<()> {
        let mut header = [0; 9];
        header[..4].copy_from_slice(&self.channel.to_le_bytes());
        header[4] = self.kind;
        header[5..].copy_from_slice(&(self.bytes.len() as u32).to_le_bytes());
        writer.write_all(&header).await?;
        writer.write_all(&self.bytes).await?;
        writer.flush().await
    }
}

fn result(v: Value) -> Result<Value, String> {
    if !v["error"].is_null() {
        let error = &v["error"];
        let msg = error["message"].as_str().unwrap_or("Herdr RPC error");
        return Err(match error["data"]["kind"].as_str() {
            Some(k) if k != msg => format!("{msg} ({k})"),
            _ => msg.into(),
        });
    }
    v.get("result")
        .cloned()
        .ok_or_else(|| "invalid Herdr response".into())
}

#[derive(Default)]
struct Routes {
    pending: HashMap<u64, oneshot::Sender<Result<Value, String>>>,
    channels: HashMap<u32, mpsc::Sender<Frame>>,
    // First paint may even precede the terminal.attach reply.
    early: HashMap<u32, Vec<Frame>>,
    early_count: usize,
    opening: usize,
}

impl Routes {
    fn route(&mut self, frame: Frame, writer: &mpsc::WeakSender<Frame>) -> Result<(), String> {
        let channel = frame.channel;
        if channel == 0 {
            if frame.kind == DATA {
                let v: Value =
                    serde_json::from_slice(&frame.bytes).map_err(|e| format!("Herdr RPC: {e}"))?;
                let channel = number(&v["result"]["channel"]);
                let delivered = v["id"]
                    .as_u64()
                    .and_then(|id| self.pending.remove(&id))
                    .is_some_and(|tx| tx.send(result(v)).is_ok());
                // A cancelled attach may still have opened a viewer on the core.
                if !delivered
                    && channel != 0
                    && let Some(writer) = writer.upgrade()
                {
                    let _ = writer.try_send(Frame::close(channel));
                }
            }
        } else if matches!(frame.kind, DATA | CLOSE | RESIZE | SIZE_CONTROL) {
            if let Some(tx) = self.channels.get(&channel) {
                // A stalled terminal must not block unrelated RPC replies.
                if tx.try_send(frame).is_err() {
                    self.channels.remove(&channel);
                }
            } else if self.opening != 0 {
                if self.early_count >= 256 {
                    return Err("too many early Herdr frames".into());
                }
                self.early.entry(channel).or_default().push(frame);
                self.early_count += 1;
            }
        }
        Ok(())
    }
}

struct Rpc {
    local: pb::MachineInfo,
    tx: mpsc::Sender<Frame>,
    routes: Arc<Mutex<Routes>>,
    next: AtomicU64,
}

struct Pending<'a>(&'a Rpc, u64);
impl Drop for Pending<'_> {
    fn drop(&mut self) {
        self.0.routes.lock().unwrap().pending.remove(&self.1);
    }
}

// Only buffer unknown channels while a stream is being negotiated. In
// particular, late bytes from a detached viewer must not consume this budget.
struct Opening<'a>(&'a Rpc);
impl Drop for Opening<'_> {
    fn drop(&mut self) {
        let mut routes = self.0.routes.lock().unwrap();
        routes.opening = routes.opening.saturating_sub(1);
        if routes.opening == 0 {
            routes.early.clear();
            routes.early_count = 0;
        }
    }
}

impl Rpc {
    async fn connect() -> Result<Arc<Self>, String> {
        let mut child = Command::new(herdr_executable()?)
            .arg("connect")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .kill_on_drop(true)
            .spawn()
            .map_err(|e| format!("Herdr connect: {e}"))?;
        let stdin = child.stdin.take().ok_or("no Herdr stdin")?;
        let stdout = child.stdout.take().ok_or("no Herdr stdout")?;
        timeout(
            Duration::from_secs(5),
            Self::start(stdout, stdin, Some(child)),
        )
        .await
        .map_err(|_| "Herdr hello timed out")?
    }

    async fn start(
        read: impl AsyncRead + Unpin + Send + 'static,
        mut write: impl AsyncWrite + Unpin + Send + 'static,
        child: Option<Child>,
    ) -> Result<Arc<Self>, String> {
        let mut read = BufReader::new(read);
        write
            .write_all(HELLO)
            .await
            .map_err(|e| format!("Herdr hello: {e}"))?;
        write.flush().await.map_err(|e| e.to_string())?;
        let mut line = Vec::new();
        (&mut read)
            .take(MAX_FRAME as u64)
            .read_until(b'\n', &mut line)
            .await
            .map_err(|e| e.to_string())?;
        if !line.ends_with(b"\n") {
            return Err("Herdr closed before hello".into());
        }
        let hello =
            result(serde_json::from_slice(&line).map_err(|e| format!("Herdr hello: {e}"))?)?;
        if hello["framed"] != true {
            return Err("Herdr does not support framed mode".into());
        }
        let name = hello["core"]["name"]
            .as_str()
            .unwrap_or("local")
            .to_string();
        let local = pb::MachineInfo {
            name: name.clone(),
            host: name,
            local: true,
            state: "connected".into(),
            id: string(&hello["core"]["id"]),
            version: string(&hello["version"]),
            ..Default::default()
        };
        let routes = Arc::new(Mutex::new(Routes::default()));
        let (tx, mut rx) = mpsc::channel::<Frame>(128);
        let writer = tx.downgrade();
        let rpc = Arc::new(Rpc {
            local,
            tx,
            routes: routes.clone(),
            next: AtomicU64::new(2),
        });
        tokio::spawn(async move {
            let read_loop = async {
                loop {
                    let frame = match Frame::read(&mut read).await {
                        Ok(frame) => frame,
                        Err(e) => break Err(format!("Herdr read: {e}")),
                    };
                    if let Err(e) = routes.lock().unwrap().route(frame, &writer) {
                        break Err(e);
                    }
                }
            };
            // Only this task writes. Dropping an RPC future cannot leave a partial frame.
            let write_loop = async {
                while let Some(frame) = rx.recv().await {
                    timeout(Duration::from_secs(5), frame.write(&mut write))
                        .await
                        .map_err(|_| "Herdr write timed out")?
                        .map_err(|e| format!("Herdr write: {e}"))?;
                }
                Ok::<(), String>(())
            };
            let end = tokio::select! {r=read_loop=>r,r=write_loop=>r};
            rx.close();
            let reason = end.err().unwrap_or_else(|| DISCONNECTED.into());
            let old = std::mem::take(&mut *routes.lock().unwrap());
            for tx in old.pending.into_values() {
                let _ = tx.send(Err(reason.clone()));
            }
            drop(old.channels);
            if let Some(mut child) = child {
                let _ = child.kill().await;
            }
        });
        Ok(rpc)
    }

    async fn send(&self, channel: u32, kind: u8, bytes: Vec<u8>) -> Result<(), String> {
        if bytes.len() > MAX_FRAME {
            return Err("Herdr frame too large".into());
        }
        self.tx
            .send(Frame {
                channel,
                kind,
                bytes,
            })
            .await
            .map_err(|_| DISCONNECTED.into())
    }

    async fn call(&self, method: &str, params: Value) -> Result<Value, String> {
        let id = self.next.fetch_add(1, Ordering::Relaxed);
        let seconds = if params["wait"] == true {
            params["timeout"].as_u64().unwrap_or(180) + 30
        } else {
            30
        };
        let (tx, rx) = oneshot::channel();
        self.routes.lock().unwrap().pending.insert(id, tx);
        let _guard = Pending(self, id);
        let raw = json!({"jsonrpc":"2.0","id":id,"method":method,"params":params}).to_string();
        timeout(Duration::from_secs(seconds), async {
            self.send(0, DATA, raw.into_bytes()).await?;
            rx.await.map_err(|_| DISCONNECTED)?
        })
        .await
        .map_err(|_| format!("Herdr {method} timed out"))?
    }

    async fn open(
        self: &Arc<Self>,
        method: &str,
        params: Value,
    ) -> Result<(Value, Stream), String> {
        self.routes.lock().unwrap().opening += 1;
        let _opening = Opening(self);
        let v = self.call(method, params).await?;
        let channel = number(&v["channel"]);
        if channel == 0 {
            return Err(format!("Herdr {method} returned no channel"));
        }
        let (tx, rx) = mpsc::channel(512);
        let mut routes = self.routes.lock().unwrap();
        if self.tx.is_closed() {
            return Err(DISCONNECTED.into());
        }
        if let Some(early) = routes.early.remove(&channel) {
            routes.early_count -= early.len();
            for frame in early {
                let _ = tx.try_send(frame);
            }
        }
        routes.channels.insert(channel, tx);
        Ok((
            v,
            Stream {
                rpc: self.clone(),
                channel,
                rx,
            },
        ))
    }
}

struct Stream {
    rpc: Arc<Rpc>,
    channel: u32,
    rx: mpsc::Receiver<Frame>,
}

impl Drop for Stream {
    fn drop(&mut self) {
        let mut routes = self.rpc.routes.lock().unwrap();
        routes.channels.remove(&self.channel);
        let _ = self.rpc.tx.try_send(Frame::close(self.channel));
    }
}

impl Stream {
    async fn credit(&self, n: usize) -> Result<(), String> {
        self.rpc
            .send(self.channel, CREDIT, (n as u32).to_le_bytes().to_vec())
            .await
    }
    async fn input(&self, frame: Input) -> Result<(), String> {
        let (kind, data) = match frame {
            Input::InputData(data) => (DATA, data),
            Input::Resize(size) => {
                let cols = u16::try_from(size.cols).map_err(|_| "invalid columns")?;
                let rows = u16::try_from(size.rows).map_err(|_| "invalid rows")?;
                (RESIZE, [cols.to_le_bytes(), rows.to_le_bytes()].concat())
            }
            Input::Focus(focused) => (FOCUS, vec![focused as u8]),
            Input::Init(_) => return Err("duplicate terminal init".into()),
        };
        self.rpc.send(self.channel, kind, data).await
    }
}

fn closed(reason: impl Into<String>) -> Output {
    Output::Closed(pb::TerminalClosed {
        reason: reason.into(),
    })
}

async fn relay(
    mut stream: Stream,
    mut input: mpsc::Receiver<Input>,
    output: mpsc::Sender<Output>,
    observe: bool,
) {
    let reason = loop {
        tokio::select! {
            _=output.closed()=>return,
            frame=input.recv()=>match frame{
                None=> break "client_close".into(),
                Some(frame) if !observe=>if let Err(e)=stream.input(frame).await {break e},
                _=>{}
            },
            frame=stream.rx.recv()=>{
                let Some(Frame{kind,bytes,..})=frame else {break DISCONNECTED.into()};
                let n=bytes.len();
                let out=match kind{
                    DATA=>Output::OutputData(bytes),
                    RESIZE|SIZE_CONTROL if n>=4=>Output::Resized(pb::TerminalResize{
                        cols:u16::from_le_bytes([bytes[0],bytes[1]]) as u32,
                        rows:u16::from_le_bytes([bytes[2],bytes[3]]) as u32,
                    }),
                    CLOSE=>break serde_json::from_slice::<String>(&bytes).unwrap_or_else(|_|String::from_utf8_lossy(&bytes).into_owned()),
                    _=>continue,
                };
                if output.send(out).await.is_err(){return}
                if kind==DATA && n>0 && stream.credit(n).await.is_err(){break DISCONNECTED.into()}
            }
        }
    };
    let _ = output.send(closed(reason)).await;
}

fn string(v: &Value) -> String {
    v.as_str().unwrap_or_default().into()
}
fn number(v: &Value) -> u32 {
    v.as_u64()
        .and_then(|n| n.try_into().ok())
        .unwrap_or_default()
}
fn array(v: &Value) -> &[Value] {
    v.as_array().map(Vec::as_slice).unwrap_or_default()
}

fn machine(v: &Value) -> pb::MachineInfo {
    pb::MachineInfo {
        name: string(&v["name"]),
        host: string(&v["host"]),
        id: string(&v["id"]),
        target: string(&v["target"]),
        state: string(&v["state"]),
        version: string(&v["version"]),
        session: string(&v["session"]),
        temporary: v["temporary"] == true,
        via: v["via"] == true,
        local: v["local"] == true,
    }
}

fn machines(v: &Value, local: &pb::MachineInfo) -> Vec<pb::MachineInfo> {
    std::iter::once(local.clone())
        .chain(
            array(&v["machines"])
                .iter()
                .map(machine)
                .filter(|m| m.name != local.name && !m.local),
        )
        .collect()
}

fn status(v: &Value) -> Option<pb::AgentStatus> {
    if v.is_null() {
        return None;
    }
    Some(pb::AgentStatus {
        state: v
            .as_str()
            .or_else(|| v["state"].as_str())
            .unwrap_or_else(|| v["word"].as_str().unwrap_or_default())
            .into(),
        kind: string(&v["kind"]),
        title: string(&v["title"]),
        progress: number(&v["progress"]),
        app: string(&v["app"]),
        message: ["msg", "message", "text"]
            .iter()
            .find_map(|k| v[k].as_str())
            .unwrap_or_default()
            .into(),
    })
}

fn update_labels(agent: &mut pb::AgentInstance) {
    agent.group_id = agent.labels.get("wuwei_group").cloned().unwrap_or_default();
    agent.vault_root = agent.labels.get("wuwei_vault").cloned().unwrap_or_default();
}

fn terminal(v: &Value, fallback: &str, local: &str) -> pb::AgentInstance {
    let address = v["address"]
        .as_str()
        .filter(|s| !s.is_empty())
        .unwrap_or(fallback);
    let fg = &v["foreground"];
    let argv: Vec<String> = array(&v["argv"]).iter().map(string).collect();
    let program = argv
        .first()
        .and_then(|path| path.rsplit(['/', '\\']).next())
        .unwrap_or("shell")
        .trim_end_matches(".exe");
    let kind = [
        &v["agent"],
        &v["template"],
        &v["labels"]["wuwei_kind"],
        &fg["name"],
    ]
    .into_iter()
    .filter_map(Value::as_str)
    .find(|s| !s.is_empty())
    .unwrap_or(program)
    .to_owned();
    let created_ms = v["created_ms"].as_u64().unwrap_or_default();
    let mut agent = pb::AgentInstance {
        agent_id: address.into(),
        address: address.into(),
        machine: address.split_once('/').map_or(local, |(m, _)| m).into(),
        source: pb::AgentSource::ManagedHerdr as i32,
        transport: pb::TransportMode::HerdrPty as i32,
        pid: number(&v["pid"]),
        kind,
        name: string(&v["name"]),
        title: string(&v["title"]),
        cwd: fg["cwd"]
            .as_str()
            .filter(|s| !s.is_empty())
            .or_else(|| v["cwd"].as_str())
            .unwrap_or_default()
            .into(),
        state: v["state"].as_str().unwrap_or("live").into(),
        status: status(&v["status"]),
        turn: v["turn"].as_u64().unwrap_or_default(),
        cols: number(&v["cols"]),
        rows: number(&v["rows"]),
        labels: serde_json::from_value(v["labels"].clone()).unwrap_or_default(),
        controllable: v["state"] != "finished",
        created_ms,
        updated_ms: ["updated_ms", "finished_ms", "status_ms"]
            .iter()
            .find_map(|k| v[k].as_u64())
            .unwrap_or(created_ms),
        exit_code: v["exit_code"].as_i64().unwrap_or_default() as i32,
        has_exit_code: v["exit_code"].is_number(),
        argv,
        ..Default::default()
    };
    update_labels(&mut agent);
    agent
}

fn rule_json(rule: &pb::CapabilityRule) -> Value {
    let tools: HashMap<_, _> = rule
        .tools
        .iter()
        .map(|(k, allow)| (k, &allow.tools))
        .collect();
    let workspace = match rule.workspace() {
        pb::WorkspaceAccessMode::Read => "read",
        pb::WorkspaceAccessMode::Metadata => "metadata",
        pb::WorkspaceAccessMode::Off => "off",
        _ => "",
    };
    let mcp = match rule.mcp() {
        pb::McpFilterMode::Only => "only",
        pb::McpFilterMode::Default => "default",
        _ => "",
    };
    let skills = match rule.skills() {
        pb::SkillFilterMode::Only => "only",
        pb::SkillFilterMode::Except => "except",
        pb::SkillFilterMode::Off => "off",
        pb::SkillFilterMode::Default => "default",
        _ => "",
    };
    json!({"workspace":workspace,"mcp":mcp,"servers":rule.servers,"tools":tools,
           "skills":skills,"skill_names":rule.skill_names})
}

// Keep the command and every user argument out of the shell source.
const REMOTE_LAUNCH: &str = r#"agent=$1
target=$2
shift 2
if [ -x "$HOME/.local/bin/wuwei-hostd" ]; then
    exec "$HOME/.local/bin/wuwei-hostd" launch --agent "$agent" --target "$target" -- "$@"
fi
exec "$target" "$@""#;

fn run_params(
    mut req: pb::SpawnAgentRequest,
    launcher: &Path,
    local: &str,
    hook_url: &str,
) -> Result<Value, String> {
    let here = req.machine.is_empty()
        || req.machine == local
        || matches!(req.machine.as_str(), "local" | "本机");
    let mut params = json!({"keep":true,"no_parent":true,"outlive_parent":true});
    if !here {
        params["on"] = req.machine.into();
    }
    if !req.name.is_empty() {
        params["name"] = req.name.into();
    }
    let wrapped = !req.capability_rules.is_empty() || req.workspace_grant.is_some();
    if let Some(grant) = req.workspace_grant {
        if req.vault_root.is_empty() {
            req.vault_root = grant.vault_root;
        }
        for (k, v) in [
            ("WUWEI_MCP_URL", grant.mcp_url),
            ("WUWEI_MCP_TOKEN", grant.mcp_token),
            ("WUWEI_WORKSPACE_ID", grant.workspace_id),
            ("WUWEI_CONTEXT_URL", grant.context_url),
        ] {
            req.env.insert(k.into(), v);
        }
    }
    if here && !req.vault_root.is_empty() {
        if req.cwd.is_empty() {
            req.cwd = req.vault_root.clone();
        }
        req.env
            .insert("WUWEI_VAULT_ROOT".into(), req.vault_root.clone());
    }
    if !req.cwd.is_empty() {
        params["cwd"] = req.cwd.into();
    }
    if here && !hook_url.is_empty() {
        req.env
            .insert("WUWEI_HOSTD_HOOK_URL".into(), hook_url.into());
    }
    if req.kind.is_empty() {
        req.kind = req
            .command
            .rsplit(['/', '\\'])
            .next()
            .unwrap_or_default()
            .trim_end_matches(".exe")
            .to_owned();
    }
    for (k, v) in [
        ("wuwei_vault", req.vault_root),
        ("wuwei_group", req.group_id),
        ("wuwei_card", req.card_id),
        ("wuwei_kind", req.kind.clone()),
    ] {
        if !v.is_empty() {
            req.labels.insert(k.into(), v);
        }
    }
    let mut args = req.args;
    if !req.prompt.is_empty() {
        if !matches!(
            args.last().map(String::as_str),
            Some("-i" | "-p" | "--prompt" | "--print" | "--prompt-interactive")
        ) && !args.iter().any(|s| s == "--")
        {
            args.push("--".into());
        }
        args.push(req.prompt);
    }
    let mut argv = Vec::new();
    if wrapped {
        if !matches!(req.kind.as_str(), "codex" | "claude" | "agy") {
            return Err("capability launch requires codex, claude or agy".into());
        }
        let rules: HashMap<_, _> = req
            .capability_rules
            .iter()
            .map(|(k, v)| (k, rule_json(v)))
            .collect();
        req.env
            .insert("WUWEI_CLI_RULES".into(), json!(rules).to_string());
        if req.standalone_cli_mode || !req.env.contains_key("WUWEI_WORKSPACE_ID") {
            req.env.insert("WUWEI_CLI_MODE".into(), "standalone".into());
        }
        if here {
            argv.extend([
                launcher
                    .to_str()
                    .ok_or("launcher path is not UTF-8")?
                    .into(),
                "launch".into(),
                "--agent".into(),
                req.kind,
            ]);
            if !req.command.is_empty() {
                argv.extend(["--target".into(), req.command]);
            }
            if !args.is_empty() {
                argv.push("--".into());
            }
        } else {
            if req.command.is_empty() {
                req.command = req.kind.clone();
            }
            argv.extend([
                "sh".into(),
                "-c".into(),
                REMOTE_LAUNCH.into(),
                "wuwei-launch".into(),
                req.kind,
                req.command,
            ]);
        }
    } else if !req.command.is_empty() {
        if args.is_empty()
            && req
                .command
                .contains([' ', '\t', '"', '\'', '|', '&', ';', '<', '>'])
            && !Path::new(&req.command).is_file()
        {
            params["line"] = req.command.into();
        } else {
            argv.push(req.command);
        }
    } else if !req.kind.is_empty() && req.kind != "shell" {
        argv.push(req.kind);
    }
    if !argv.is_empty() {
        argv.extend(args);
        params["argv"] = argv.into();
    } else if !args.is_empty() {
        return Err("terminal arguments require a command".into());
    }
    params["labels"] = json!(req.labels);
    params["env"] = json!(req.env);
    Ok(params)
}

fn emit(bus: &EventBus, a: &pb::AgentInstance, payload: Payload) {
    bus.publish(pb::HostEvent {
        machine: a.machine.clone(),
        agent_id: a.agent_id.clone(),
        agent_kind: a.kind.clone(),
        layer: pb::EventSourceLayer::Herdr as i32,
        payload: Some(payload),
        ..Default::default()
    });
}
fn lifecycle(bus: &EventBus, a: &pb::AgentInstance, action: &str) {
    emit(
        bus,
        a,
        Payload::Lifecycle(pb::AgentLifecycleEvent {
            action: action.into(),
            agent: Some(a.clone()),
        }),
    );
}
fn changed(bus: &EventBus, a: &pb::AgentInstance) {
    emit(
        bus,
        a,
        Payload::StatusChanged(pb::AgentStatusEvent {
            status: a.status.clone(),
            turn: a.turn,
            title: a.title.clone(),
        }),
    );
}

struct Facts<'a> {
    bus: &'a EventBus,
    local: &'a str,
    agents: HashMap<String, pb::AgentInstance>,
}

impl Facts<'_> {
    fn snapshot(&mut self, v: &Value) {
        let mut old = std::mem::take(&mut self.agents);
        for t in array(&v["terminals"]) {
            let a = terminal(t, "", self.local);
            old.remove(&a.address);
            lifecycle(self.bus, &a, "discovered");
            self.agents.insert(a.address.clone(), a);
        }
        for a in old.values() {
            lifecycle(self.bus, a, "removed");
        }
    }

    fn event(&mut self, v: &Value) {
        let p = &v["params"];
        if v["method"] == "missed" {
            self.snapshot(p);
            return;
        }
        let Some(addr) = p["terminal"].as_str() else {
            return;
        };
        let Some(kind) = p["type"].as_str() else {
            return;
        };
        let data = &p["data"];
        let agent = self
            .agents
            .entry(addr.into())
            .or_insert_with(|| terminal(&data["record"], addr, self.local));
        agent.updated_ms = now_ms();
        match kind {
            "created" | "restarted" => {
                *agent = terminal(data, addr, self.local);
                lifecycle(self.bus, agent, kind);
            }
            "finished" | "lost" | "removed" => {
                agent.state = "finished".into();
                agent.controllable = false;
                agent.has_exit_code = data["exit_code"].is_number();
                agent.exit_code = data["exit_code"].as_i64().unwrap_or_default() as i32;
                lifecycle(self.bus, agent, kind);
                if kind == "removed" {
                    self.agents.remove(addr);
                }
            }
            "labels" => {
                agent.labels = serde_json::from_value(data["labels"].clone()).unwrap_or_default();
                update_labels(agent);
                lifecycle(self.bus, agent, "labels_changed");
            }
            "status" | "turn" | "title" => {
                if kind == "status" {
                    agent.status = status(&data["status"]);
                }
                if kind == "title" {
                    agent.title = string(&data["title"]);
                }
                if kind == "turn" {
                    agent.turn = data["turn"].as_u64().unwrap_or(agent.turn);
                    if let Some(state) = data["state"].as_str() {
                        agent.status.get_or_insert_default().state = state.into();
                    }
                }
                changed(self.bus, agent);
            }
            "size" => {
                agent.cols = number(&data["cols"]);
                agent.rows = number(&data["rows"]);
            }
            "foreground" => {
                if let Some(cwd) = data["cwd"].as_str() {
                    agent.cwd = cwd.into();
                }
            }
            _ => {}
        }
    }
}

async fn watch(rpc: &Arc<Rpc>, bus: &EventBus) -> Result<(), String> {
    let (snapshot, mut stream) = rpc.open("events.subscribe", json!({})).await?;
    let mut facts = Facts {
        bus,
        local: &rpc.local.name,
        agents: HashMap::new(),
    };
    facts.snapshot(&snapshot);
    let mut partial = Vec::new();
    while let Some(frame) = stream.rx.recv().await {
        if frame.kind == CLOSE {
            break;
        }
        if frame.kind != DATA {
            continue;
        }
        for chunk in frame.bytes.split_inclusive(|b| *b == b'\n') {
            if partial.len() + chunk.len() > MAX_FRAME {
                return Err("oversize Herdr event".into());
            }
            partial.extend_from_slice(chunk);
            if chunk.ends_with(b"\n") {
                if let Ok(v) = serde_json::from_slice(&partial) {
                    facts.event(&v);
                }
                partial.clear();
            }
        }
        stream.credit(frame.bytes.len()).await?;
    }
    Ok(())
}

pub struct FramedHerdrBackend {
    bus: EventBus,
    hook_url: String,
    local: Mutex<pb::MachineInfo>,
    connection: tokio::sync::Mutex<Option<Connection>>,
}
struct Connection {
    rpc: Arc<Rpc>,
    events: JoinHandle<()>,
}
impl Drop for Connection {
    fn drop(&mut self) {
        self.events.abort();
    }
}

impl FramedHerdrBackend {
    pub fn new(bus: EventBus, hook_url: String) -> Self {
        Self {
            bus,
            hook_url,
            local: Mutex::default(),
            connection: tokio::sync::Mutex::new(None),
        }
    }
    async fn rpc(&self) -> Result<Arc<Rpc>, String> {
        let mut slot = self.connection.lock().await;
        if let Some(conn) = slot.as_ref()
            && !conn.rpc.tx.is_closed()
        {
            return Ok(conn.rpc.clone());
        }
        let rpc = Rpc::connect().await?;
        *self.local.lock().unwrap() = rpc.local.clone();
        let bus = self.bus.clone();
        let client = rpc.clone();
        let events = tokio::spawn(async move {
            while !client.tx.is_closed() {
                if let Err(e) = watch(&client, &bus).await {
                    eprintln!("Herdr events: {e}");
                }
                tokio::time::sleep(Duration::from_secs(2)).await;
            }
        });
        *slot = Some(Connection {
            rpc: rpc.clone(),
            events,
        });
        Ok(rpc)
    }

    /// Resolve the local core name before advertising the host to clients.
    pub(crate) async fn initialize(&self) -> Result<String, String> {
        Ok(self.rpc().await?.local.name.clone())
    }

    /// Keep events flowing even when there are no active gRPC calls.
    pub async fn maintain(&self) {
        loop {
            if let Ok(rpc) = self.rpc().await {
                rpc.tx.closed().await;
            }
            tokio::time::sleep(Duration::from_secs(5)).await;
        }
    }
}

fn attached(
    a: pb::AgentInstance,
    init: &pb::TerminalAttachInit,
) -> (
    AttachedTerminal,
    mpsc::Receiver<Input>,
    mpsc::Sender<Output>,
) {
    let (input, rx) = mpsc::channel(32);
    let (tx, output) = mpsc::channel(32);
    let ready = pb::TerminalAttachReady {
        cols: if a.cols == 0 { init.cols } else { a.cols },
        rows: if a.rows == 0 { init.rows } else { a.rows },
        can_control: !init.observe_only && a.controllable,
        agent: Some(a),
    };
    (
        AttachedTerminal {
            ready,
            input,
            output,
        },
        rx,
        tx,
    )
}

impl HerdrBackend for FramedHerdrBackend {
    fn core_meta(&self) -> (String, String, bool) {
        let local = self.local.lock().unwrap();
        (
            local.name.clone(),
            local.version.clone(),
            cfg!(feature = "embedded-herdr"),
        )
    }

    fn list_machines(&self) -> Call<'_, Vec<pb::MachineInfo>> {
        Box::pin(async move {
            let rpc = self.rpc().await?;
            Ok(machines(
                &rpc.call("machine.list", json!({})).await?,
                &rpc.local,
            ))
        })
    }
    fn add_machine(&self, req: pb::AddMachineRequest) -> Call<'_, pb::MachineInfo> {
        Box::pin(async move {
            let mut p = json!({"temporary":req.temporary});
            for (k, v) in [
                ("name", req.name),
                ("target", req.target),
                ("via", req.via),
                ("session", req.session),
            ] {
                if !v.is_empty() {
                    p[k] = v.into();
                }
            }
            Ok(machine(&self.rpc().await?.call("machine.add", p).await?))
        })
    }
    fn connect_machine(&self, name: String) -> Call<'_, pb::MachineInfo> {
        Box::pin(async move {
            Ok(machine(
                &self
                    .rpc()
                    .await?
                    .call("machine.connect", json!({"machine":name}))
                    .await?,
            ))
        })
    }
    fn remove_machine(&self, name: String) -> Call<'_, ()> {
        Box::pin(async move {
            self.rpc()
                .await?
                .call("machine.rm", json!({"machine":name}))
                .await?;
            Ok(())
        })
    }
    fn list_terminals(&self) -> Call<'_, Terminals> {
        Box::pin(async move {
            let rpc = self.rpc().await?;
            let v = rpc.call("terminal.list", json!({})).await?;
            let agents = array(&v["terminals"])
                .iter()
                .map(|t| terminal(t, "", &rpc.local.name))
                .collect();
            Ok((agents, machines(&v, &rpc.local)))
        })
    }
    fn get_terminal(&self, address: String) -> Call<'_, pb::AgentInstance> {
        Box::pin(async move {
            let rpc = self.rpc().await?;
            let v = rpc
                .call("terminal.get", json!({"terminal":address}))
                .await?;
            Ok(terminal(&v, &address, &rpc.local.name))
        })
    }
    fn spawn_terminal(
        &self,
        req: pb::SpawnAgentRequest,
        launcher_exe: PathBuf,
    ) -> Call<'_, pb::AgentInstance> {
        Box::pin(async move {
            let rpc = self.rpc().await?;
            let p = run_params(req, &launcher_exe, &rpc.local.name, &self.hook_url)?;
            let v = rpc.call("terminal.run", p).await?;
            let a = terminal(&v, "", &rpc.local.name);
            if a.address.is_empty() {
                return Err("terminal.run returned no address".into());
            }
            Ok(a)
        })
    }
    fn kill_terminal(&self, address: String) -> Call<'_, ()> {
        Box::pin(async move {
            self.rpc()
                .await?
                .call("terminal.kill", json!({"terminal":address}))
                .await?;
            Ok(())
        })
    }
    fn label_terminal(&self, address: String, labels: Labels) -> Call<'_, pb::AgentInstance> {
        Box::pin(async move {
            let rpc = self.rpc().await?;
            let v = rpc
                .call(
                    "terminal.label",
                    json!({"terminal":address,"labels":labels}),
                )
                .await?;
            Ok(terminal(&v, &address, &rpc.local.name))
        })
    }
    fn send_terminal(
        &self,
        address: String,
        text: String,
        wait: bool,
        force: bool,
        timeout_secs: u32,
    ) -> Call<'_, pb::SendPromptResponse> {
        Box::pin(async move {
            let mut p = json!({"terminal":address,"text":text,"wait":wait,"force":force});
            if timeout_secs != 0 {
                p["timeout"] = timeout_secs.into();
            }
            let v = self.rpc().await?.call("terminal.send", p).await?;
            Ok(pb::SendPromptResponse {
                accepted: v["accepted"] != false,
                turn: v["wait"]["turn"]
                    .as_u64()
                    .or_else(|| v["turn"].as_u64())
                    .unwrap_or_default(),
                reply_text: v["reply_text"]
                    .as_str()
                    .or_else(|| v["output"].as_str())
                    .unwrap_or_default()
                    .into(),
                conversation_id: string(&v["conversation_id"]),
            })
        })
    }
    fn send_keys(&self, address: String, keys: Vec<String>) -> Call<'_, ()> {
        Box::pin(async move {
            self.rpc()
                .await?
                .call("terminal.keys", json!({"terminal":address,"keys":keys}))
                .await?;
            Ok(())
        })
    }
    fn interrupt_terminal(&self, address: String) -> Call<'_, ()> {
        Box::pin(async move {
            self.rpc()
                .await?
                .call("terminal.interrupt", json!({"terminal":address}))
                .await?;
            Ok(())
        })
    }
    fn read_terminal(&self, address: String, lines: u32) -> Call<'_, pb::ReadOutputResponse> {
        Box::pin(async move {
            let rpc = self.rpc().await?;
            let v = rpc
                .call("terminal.read", json!({"terminal":address,"lines":lines}))
                .await?;
            let meta = if v.get("turn").is_none() {
                rpc.call("terminal.get", json!({"terminal":address}))
                    .await
                    .unwrap_or_default()
            } else {
                v.clone()
            };
            Ok(pb::ReadOutputResponse {
                text: string(&v["text"]),
                turn: meta["turn"].as_u64().unwrap_or_default(),
                status: status(&meta["status"]),
            })
        })
    }
    fn attach_terminal(&self, init: pb::TerminalAttachInit) -> Call<'_, AttachedTerminal> {
        Box::pin(async move {
            let rpc = self.rpc().await?;
            let (v,stream)=rpc.open("terminal.attach",json!({
                "terminal":init.agent_id,"cols":init.cols,"rows":init.rows,"history":init.history_lines,
                "observe":init.observe_only,"resize_notifications":true
            })).await?;
            let a = terminal(&v["terminal"], &init.agent_id, &rpc.local.name);
            let (attached, rx, tx) = attached(a, &init);
            tokio::spawn(relay(stream, rx, tx, !attached.ready.can_control));
            Ok(attached)
        })
    }
}

pub struct MockHerdrBackend {
    bus: EventBus,
    state: Mutex<MockState>,
}
#[derive(Default)]
struct MockState {
    machines: HashMap<String, pb::MachineInfo>,
    terminals: HashMap<String, pb::AgentInstance>,
    output: HashMap<String, String>,
    next: u32,
}

impl MockHerdrBackend {
    pub fn new(bus: EventBus) -> Self {
        let local = pb::MachineInfo {
            name: "local".into(),
            host: "local".into(),
            state: "connected".into(),
            local: true,
            ..Default::default()
        };
        Self {
            bus,
            state: Mutex::new(MockState {
                machines: HashMap::from([(local.name.clone(), local)]),
                ..Default::default()
            }),
        }
    }
}

impl HerdrBackend for MockHerdrBackend {
    fn core_meta(&self) -> (String, String, bool) {
        ("local".into(), "mock".into(), false)
    }
    fn list_machines(&self) -> Call<'_, Vec<pb::MachineInfo>> {
        Box::pin(async move {
            Ok(self
                .state
                .lock()
                .unwrap()
                .machines
                .values()
                .cloned()
                .collect())
        })
    }
    fn add_machine(&self, req: pb::AddMachineRequest) -> Call<'_, pb::MachineInfo> {
        Box::pin(async move {
            let mut state = self.state.lock().unwrap();
            let name = if req.name.is_empty() {
                req.target.clone()
            } else {
                req.name
            };
            if state.machines.contains_key(&name) {
                return Err("machine already exists".into());
            }
            let m = pb::MachineInfo {
                name,
                target: req.target,
                session: req.session,
                temporary: req.temporary,
                via: !req.via.is_empty(),
                state: "connected".into(),
                ..Default::default()
            };
            state.machines.insert(m.name.clone(), m.clone());
            Ok(m)
        })
    }
    fn connect_machine(&self, name: String) -> Call<'_, pb::MachineInfo> {
        Box::pin(async move {
            self.state
                .lock()
                .unwrap()
                .machines
                .get(&name)
                .cloned()
                .ok_or("machine not found".into())
        })
    }
    fn remove_machine(&self, name: String) -> Call<'_, ()> {
        Box::pin(async move {
            if name == "local" {
                return Err("cannot remove local machine".into());
            }
            self.state
                .lock()
                .unwrap()
                .machines
                .remove(&name)
                .ok_or("machine not found")?;
            Ok(())
        })
    }
    fn list_terminals(&self) -> Call<'_, Terminals> {
        Box::pin(async move {
            let s = self.state.lock().unwrap();
            Ok((
                s.terminals.values().cloned().collect(),
                s.machines.values().cloned().collect(),
            ))
        })
    }
    fn get_terminal(&self, address: String) -> Call<'_, pb::AgentInstance> {
        Box::pin(async move {
            self.state
                .lock()
                .unwrap()
                .terminals
                .get(&address)
                .cloned()
                .ok_or("terminal not found".into())
        })
    }
    fn spawn_terminal(
        &self,
        req: pb::SpawnAgentRequest,
        launcher_exe: PathBuf,
    ) -> Call<'_, pb::AgentInstance> {
        Box::pin(async move {
            let mut s = self.state.lock().unwrap();
            let prompt = req.prompt.clone();
            let mut v = run_params(req, &launcher_exe, "local", "")?;
            if v["on"]
                .as_str()
                .is_some_and(|m| !s.machines.contains_key(m))
            {
                return Err("machine not found".into());
            }
            s.next += 1;
            let prefix = v["on"]
                .as_str()
                .map(|m| format!("{m}/"))
                .unwrap_or_default();
            v["address"] = format!("{prefix}t{}", s.next).into();
            v["pid"] = (10000 + s.next).into();
            v["created_ms"] = now_ms().into();
            v["status"] = "idle".into();
            let a = terminal(&v, "", "local");
            s.output.insert(a.address.clone(), prompt);
            s.terminals.insert(a.address.clone(), a.clone());
            lifecycle(&self.bus, &a, "created");
            Ok(a)
        })
    }
    fn kill_terminal(&self, address: String) -> Call<'_, ()> {
        Box::pin(async move {
            let mut s = self.state.lock().unwrap();
            let a = s.terminals.get_mut(&address).ok_or("terminal not found")?;
            a.state = "finished".into();
            a.controllable = false;
            a.has_exit_code = true;
            a.updated_ms = now_ms();
            lifecycle(&self.bus, a, "finished");
            Ok(())
        })
    }
    fn label_terminal(&self, address: String, labels: Labels) -> Call<'_, pb::AgentInstance> {
        Box::pin(async move {
            let mut s = self.state.lock().unwrap();
            let a = s.terminals.get_mut(&address).ok_or("terminal not found")?;
            a.labels.extend(labels);
            a.labels.retain(|_, v| !v.is_empty());
            update_labels(a);
            lifecycle(&self.bus, a, "labels_changed");
            Ok(a.clone())
        })
    }
    fn send_terminal(
        &self,
        address: String,
        text: String,
        _wait: bool,
        _force: bool,
        _timeout_secs: u32,
    ) -> Call<'_, pb::SendPromptResponse> {
        Box::pin(async move {
            let mut s = self.state.lock().unwrap();
            let a = s.terminals.get_mut(&address).ok_or("terminal not found")?;
            if !a.controllable {
                return Err("terminal finished".into());
            }
            a.turn += 1;
            a.updated_ms = now_ms();
            let turn = a.turn;
            emit(
                &self.bus,
                a,
                Payload::Message(pb::MessageEvent {
                    role: "user".into(),
                    text: text.clone(),
                    turn_id: turn.to_string(),
                    r#final: true,
                    ..Default::default()
                }),
            );
            a.status.get_or_insert_default().state = "done".into();
            changed(&self.bus, a);
            let out = s.output.entry(address).or_default();
            if !out.is_empty() {
                out.push('\n');
            }
            out.push_str(&text);
            Ok(pb::SendPromptResponse {
                accepted: true,
                turn,
                reply_text: text,
                ..Default::default()
            })
        })
    }
    fn send_keys(&self, address: String, keys: Vec<String>) -> Call<'_, ()> {
        Box::pin(async move {
            let mut s = self.state.lock().unwrap();
            s.output
                .get_mut(&address)
                .ok_or("terminal not found")?
                .push_str(&keys.join(""));
            Ok(())
        })
    }
    fn interrupt_terminal(&self, address: String) -> Call<'_, ()> {
        Box::pin(async move {
            let mut s = self.state.lock().unwrap();
            let a = s.terminals.get_mut(&address).ok_or("terminal not found")?;
            a.status.get_or_insert_default().state = "idle".into();
            changed(&self.bus, a);
            Ok(())
        })
    }
    fn read_terminal(&self, address: String, lines: u32) -> Call<'_, pb::ReadOutputResponse> {
        Box::pin(async move {
            let s = self.state.lock().unwrap();
            let a = s.terminals.get(&address).ok_or("terminal not found")?;
            let out = &s.output[&address];
            let text = if lines == 0 {
                out.clone()
            } else {
                out.lines()
                    .skip(out.lines().count().saturating_sub(lines as usize))
                    .collect::<Vec<_>>()
                    .join("\n")
            };
            Ok(pb::ReadOutputResponse {
                text,
                turn: a.turn,
                status: a.status.clone(),
            })
        })
    }
    fn attach_terminal(&self, init: pb::TerminalAttachInit) -> Call<'_, AttachedTerminal> {
        Box::pin(async move {
            let a = self.get_terminal(init.agent_id.clone()).await?;
            let (attached, mut rx, tx) = attached(a, &init);
            let can_control = attached.ready.can_control;
            tokio::spawn(async move {
                while let Some(frame) = rx.recv().await {
                    if !can_control {
                        continue;
                    }
                    let out = match frame {
                        Input::InputData(data) => Output::OutputData(data),
                        Input::Resize(size) => Output::Resized(size),
                        _ => continue,
                    };
                    if tx.send(out).await.is_err() {
                        return;
                    }
                }
                let _ = tx.send(closed("client_close")).await;
            });
            Ok(attached)
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::DuplexStream;

    #[cfg(unix)]
    #[test]
    fn remote_launch_executes_installed_host_or_falls_back_to_target() {
        use std::os::unix::fs::PermissionsExt;
        let home = tempfile::tempdir().unwrap();
        let run = || {
            let output = std::process::Command::new("sh")
                .env("HOME", home.path())
                .args([
                    "-c",
                    REMOTE_LAUNCH,
                    "wuwei-launch",
                    "codex",
                    "printf",
                    "%s",
                    "a b'$()",
                ])
                .output()
                .unwrap();
            assert!(output.status.success());
            String::from_utf8(output.stdout).unwrap()
        };
        assert_eq!(run(), "a b'$()");
        let launcher = home.path().join(".local/bin/wuwei-hostd");
        std::fs::create_dir_all(launcher.parent().unwrap()).unwrap();
        std::fs::write(&launcher, "#!/bin/sh\nprintf '<%s>' \"$@\"\n").unwrap();
        std::fs::set_permissions(&launcher, std::fs::Permissions::from_mode(0o700)).unwrap();
        assert_eq!(
            run(),
            "<launch><--agent><codex><--target><printf><--><%s><a b'$()>"
        );
    }

    #[test]
    fn remote_launch_keeps_shell_arguments_and_secrets_separate() {
        let request = pb::SpawnAgentRequest {
            machine: "devbox".into(),
            kind: "codex".into(),
            command: "/opt/my cli".into(),
            args: vec!["-p".into(), "a 'quote' $(echo hello)".into(), "".into()],
            workspace_grant: Some(pb::WorkspaceGrant {
                mcp_token: "grant-token".into(),
                ..Default::default()
            }),
            env: HashMap::from([("WUWEI_HOSTD_HOOK_URL".into(), "remote-hook".into())]),
            ..Default::default()
        };
        let launcher = Path::new(r"C:\Wuwei\wuwei-hostd.exe");
        let params = run_params(request.clone(), launcher, "here", "local-hook").unwrap();
        assert_eq!(params["on"], "devbox");
        assert_eq!(params["env"]["WUWEI_HOSTD_HOOK_URL"], "remote-hook");
        assert_eq!(params["env"]["WUWEI_MCP_TOKEN"], "grant-token");
        assert_eq!(
            params["argv"],
            json!([
                "sh",
                "-c",
                REMOTE_LAUNCH,
                "wuwei-launch",
                "codex",
                "/opt/my cli",
                "-p",
                "a 'quote' $(echo hello)",
                ""
            ])
        );
        let params = run_params(
            pb::SpawnAgentRequest {
                command: String::new(),
                workspace_grant: None,
                capability_rules: HashMap::from([("codex".into(), pb::CapabilityRule::default())]),
                ..request
            },
            launcher,
            "here",
            "",
        )
        .unwrap();
        assert_eq!(params["argv"][5], "codex");
    }

    #[test]
    fn launch_uses_rules_and_grant_without_putting_token_in_argv() {
        let rule = pb::CapabilityRule {
            mcp: pb::McpFilterMode::Only as i32,
            skills: pb::SkillFilterMode::Except as i32,
            tools: HashMap::from([(
                "docs".into(),
                pb::ToolAllowlist {
                    tools: vec!["read".into()],
                },
            )]),
            ..Default::default()
        };
        let req = pb::SpawnAgentRequest {
            kind: "codex".into(),
            command: "my-codex".into(),
            prompt: "hi".into(),
            group_id: "g".into(),
            args: vec!["-p".into()],
            capability_rules: HashMap::from([("codex".into(), rule)]),
            workspace_grant: Some(pb::WorkspaceGrant {
                vault_root: "vault".into(),
                mcp_token: "secret".into(),
                mcp_url: "url".into(),
                context_url: "ctx".into(),
                workspace_id: "g".into(),
            }),
            ..Default::default()
        };
        let v = run_params(req, Path::new("launcher"), "m", "hook").unwrap();
        assert_eq!(
            v["argv"],
            json!([
                "launcher", "launch", "--agent", "codex", "--target", "my-codex", "--", "-p", "hi"
            ])
        );
        assert_eq!(v["cwd"], "vault");
        assert_eq!(v["env"]["WUWEI_MCP_TOKEN"], "secret");
        assert_eq!(v["env"]["WUWEI_HOSTD_HOOK_URL"], "hook");
        assert_eq!(v["labels"]["wuwei_group"], "g");
        let rules: Value =
            serde_json::from_str(v["env"]["WUWEI_CLI_RULES"].as_str().unwrap()).unwrap();
        assert_eq!(rules["codex"]["tools"]["docs"], json!(["read"]));
        assert_eq!(rules["codex"]["mcp"], "only");
        assert_eq!(rules["codex"]["skills"], "except");
    }

    async fn pair() -> (Arc<Rpc>, DuplexStream) {
        let (client, mut peer) = tokio::io::duplex(4096);
        let (read, write) = tokio::io::split(client);
        let server = async {
            let mut hello = vec![0; HELLO.len()];
            peer.read_exact(&mut hello).await.unwrap();
            assert_eq!(hello,b"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"hello\",\"params\":{\"generation\":1,\"framed\":true}}\n");
            peer.write_all(b"{\"id\":1,\"result\":{\"framed\":true,\"core\":{\"name\":\"test\"},\"version\":\"v1\"}}\n").await.unwrap();
        };
        let (rpc, ()) = tokio::join!(Rpc::start(read, write, None), server);
        (rpc.unwrap(), peer)
    }
    async fn request(peer: &mut DuplexStream) -> Value {
        let frame = Frame::read(peer).await.unwrap();
        assert_eq!((frame.channel, frame.kind), (0, DATA));
        serde_json::from_slice(&frame.bytes).unwrap()
    }
    async fn reply(peer: &mut DuplexStream, id: &Value, result: Value) {
        Frame {
            channel: 0,
            kind: DATA,
            bytes: json!({"id":id,"result":result}).to_string().into_bytes(),
        }
        .write(peer)
        .await
        .unwrap();
    }

    #[tokio::test]
    async fn wire_order_disconnect_and_size_limit() {
        let (rpc, mut peer) = pair().await;
        assert_eq!(rpc.local.name, "test");
        let serve = async move {
            let first = request(&mut peer).await;
            let second = request(&mut peer).await;
            reply(&mut peer, &second["id"], second["method"].clone()).await;
            reply(&mut peer, &first["id"], first["method"].clone()).await;
            request(&mut peer).await;
        };
        let (a, b, _, ()) = tokio::join!(
            rpc.call("a", json!({})),
            rpc.call("b", json!({})),
            async {
                tokio::task::yield_now().await;
                assert!(rpc.call("c", json!({})).await.is_err());
            },
            serve
        );
        assert_eq!(a.unwrap(), "a");
        assert_eq!(b.unwrap(), "b");
        assert!(rpc.routes.lock().unwrap().pending.is_empty());
        let mut header = &[0, 0, 0, 0, 0, 1, 0, 0, 1][..];
        assert!(
            Frame::read(&mut header)
                .await
                .unwrap_err()
                .to_string()
                .contains("oversize")
        );
    }

    #[tokio::test]
    async fn rejects_missing_or_unframed_hello() {
        for bytes in [
            &b""[..],
            b"{\"id\":1,\"result\":{\"framed\":false}}\n",
            b"{\"id\":1,\"error\":{\"message\":\"bad generation\"}}\n",
        ] {
            assert!(Rpc::start(bytes, tokio::io::sink(), None).await.is_err());
        }
    }

    #[tokio::test]
    async fn cancelled_call_does_not_poison_next_reply() {
        let (rpc, mut peer) = pair().await;
        let cancelled = {
            let rpc = rpc.clone();
            tokio::spawn(async move { rpc.open("terminal.attach", json!({})).await })
        };
        let first = request(&mut peer).await;
        cancelled.abort();
        assert!(cancelled.await.is_err());
        {
            let routes = rpc.routes.lock().unwrap();
            assert!(routes.pending.is_empty());
            assert_eq!(routes.opening, 0);
        }
        reply(&mut peer, &first["id"], json!({"channel":9})).await;
        let close = Frame::read(&mut peer).await.unwrap();
        assert_eq!((close.channel, close.kind), (9, CLOSE));
        let serve = async {
            let req = request(&mut peer).await;
            reply(&mut peer, &req["id"], json!({"machines":[]})).await;
        };
        let (response, ()) = tokio::join!(rpc.call("machine.list", json!({})), serve);
        assert_eq!(response.unwrap(), json!({"machines":[]}));
    }

    #[tokio::test]
    async fn early_paint_credit_control_and_close() {
        let (rpc, mut peer) = pair().await;
        let serve = async {
            let req = request(&mut peer).await;
            peer.write_all(&[42, 0, 0, 0, 0, 2, 0, 0, 0, b'h', b'i'])
                .await
                .unwrap();
            reply(&mut peer, &req["id"], json!({"channel":42})).await;
        };
        let (result, ()) = tokio::join!(rpc.open("terminal.attach", json!({})), serve);
        let (_, stream) = result.unwrap();
        let (input, rx) = mpsc::channel(4);
        let (tx, mut output) = mpsc::channel(4);
        tokio::spawn(relay(stream, rx, tx, false));
        assert_eq!(
            output.recv().await,
            Some(Output::OutputData(b"hi".to_vec()))
        );
        let mut credit = [0; 13];
        peer.read_exact(&mut credit).await.unwrap();
        assert_eq!(credit, [42, 0, 0, 0, 1, 4, 0, 0, 0, 2, 0, 0, 0]);
        for (frame, kind, bytes) in [
            (Input::Focus(true), FOCUS, vec![1]),
            (
                Input::Resize(pb::TerminalResize {
                    cols: 300,
                    rows: 30,
                }),
                RESIZE,
                vec![44, 1, 30, 0],
            ),
            (Input::InputData(vec![255]), DATA, vec![255]),
        ] {
            input.send(frame).await.unwrap();
            let f = Frame::read(&mut peer).await.unwrap();
            assert_eq!((f.kind, f.bytes), (kind, bytes));
        }
        Frame {
            channel: 42,
            kind: SIZE_CONTROL,
            bytes: vec![80, 0, 24, 0],
        }
        .write(&mut peer)
        .await
        .unwrap();
        assert_eq!(
            output.recv().await,
            Some(Output::Resized(pb::TerminalResize { cols: 80, rows: 24 }))
        );
        Frame {
            channel: 42,
            kind: CLOSE,
            bytes: br#""done""#.to_vec(),
        }
        .write(&mut peer)
        .await
        .unwrap();
        assert_eq!(output.recv().await, Some(closed("done")));
    }

    #[tokio::test]
    async fn herdr_snapshots_and_fragmented_facts() {
        let (rpc, mut peer) = pair().await;
        let bus = EventBus::new();
        let serve = async {
            let req = request(&mut peer).await;
            assert_eq!(req["method"], "events.subscribe");
            reply(
                &mut peer,
                &req["id"],
                json!({"channel":3,"terminals":[{"address":"remote/t1","agent":"agy"}]}),
            )
            .await;
            let data=br#"{"method":"event","params":{"type":"status","terminal":"remote/t1","data":{"status":{"state":"working","msg":"abc"}}}}
{"method":"event","params":{"type":"turn","terminal":"remote/t1","data":{"turn":5,"state":"done"}}}
{"method":"event","params":{"type":"labels","terminal":"remote/t1","data":{"labels":{"wuwei_group":"g"}}}}
{"method":"missed","params":{"terminals":[]}}
"#;
            for chunk in [&data[..20], &data[20..]] {
                Frame {
                    channel: 3,
                    kind: DATA,
                    bytes: chunk.to_vec(),
                }
                .write(&mut peer)
                .await
                .unwrap();
                assert_eq!(Frame::read(&mut peer).await.unwrap().kind, CREDIT);
            }
            Frame {
                channel: 3,
                kind: CLOSE,
                bytes: vec![],
            }
            .write(&mut peer)
            .await
            .unwrap();
        };
        let (result, ()) = tokio::join!(watch(&rpc, &bus), serve);
        result.unwrap();
        let events = bus.recent("remote", "remote/t1", 0, 0);
        assert_eq!(events.len(), 5);
        assert!(matches!(&events[2].payload,Some(Payload::StatusChanged(s)) if s.turn==5));
        assert!(
            matches!(&events[3].payload,Some(Payload::Lifecycle(l)) if l.agent.as_ref().unwrap().group_id=="g")
        );
        assert!(matches!(&events[4].payload,Some(Payload::Lifecycle(l)) if l.action=="removed"));
    }

    #[tokio::test]
    async fn mock_lifecycle_and_observe_only() {
        let mock = MockHerdrBackend::new(EventBus::new());
        mock.add_machine(pb::AddMachineRequest {
            name: "other".into(),
            ..Default::default()
        })
        .await
        .unwrap();
        let a = mock
            .spawn_terminal(
                pb::SpawnAgentRequest {
                    machine: "other".into(),
                    kind: "shell".into(),
                    ..Default::default()
                },
                PathBuf::new(),
            )
            .await
            .unwrap();
        assert_eq!(a.agent_id, "other/t1");
        let mut stream = mock
            .attach_terminal(pb::TerminalAttachInit {
                agent_id: a.agent_id.clone(),
                observe_only: true,
                ..Default::default()
            })
            .await
            .unwrap();
        assert!(!stream.ready.can_control);
        stream.input.send(Input::InputData(vec![1])).await.unwrap();
        drop(stream.input);
        assert_eq!(stream.output.recv().await, Some(closed("client_close")));
        mock.kill_terminal(a.agent_id.clone()).await.unwrap();
        assert!(
            mock.send_terminal(a.agent_id, "x".into(), true, false, 0)
                .await
                .is_err()
        );
    }
}
