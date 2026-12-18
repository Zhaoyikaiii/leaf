#![allow(clippy::result_large_err)]

use crate::{
    adapters, capabilities, discovery,
    events::{EventBus, start_hook_http_server},
    herdr_bridge::{FramedHerdrBackend, HerdrBackend},
    proto::pb::{
        self,
        attach_terminal_request::Frame as Input,
        attach_terminal_response::Frame as Output,
        host_event::Payload,
        host_service_server::{HostService, HostServiceServer},
    },
    remote::{RemoteManager, provision_remote, validate_ssh_target},
};
use std::{
    collections::HashSet,
    io::Write,
    net::SocketAddr,
    path::{Path, PathBuf},
    sync::Arc,
    time::Duration,
};
use tokio::{
    net::TcpListener,
    sync::{broadcast, mpsc},
    task::{JoinHandle, spawn_blocking},
};
use tokio_stream::wrappers::{ReceiverStream, TcpListenerStream};
use tonic::{Request, Response, Status, Streaming, transport::Server};

pub struct HostServiceImpl {
    pub machine_id: String,
    pub hostname: String,
    pub hook_endpoint: String,
    pub bus: EventBus,
    pub herdr: Arc<dyn HerdrBackend>,
    pub remote: RemoteManager,
    pub launcher_exe: PathBuf,
}

type Reply<T> = Result<Response<T>, Status>;
fn backend_error(e: String) -> Status {
    if e.contains("not found") || e.contains("not_found") {
        Status::not_found(e)
    } else if e.contains("timed out") {
        Status::deadline_exceeded(e)
    } else if e.contains("invalid_params") || e.contains("requires") {
        Status::invalid_argument(e)
    } else {
        Status::unavailable(e)
    }
}

fn root(path: &str) -> Option<&Path> {
    (!path.is_empty()).then(|| Path::new(path))
}

async fn blocking<T: Send + 'static>(f: impl FnOnce() -> T + Send + 'static) -> Result<T, Status> {
    spawn_blocking(f)
        .await
        .map_err(|e| Status::internal(e.to_string()))
}

fn deduplicate_agents(agents: &mut Vec<pb::AgentInstance>) {
    let mut ids = HashSet::new();
    let mut live = HashSet::new();
    agents.retain(|a| {
        if ids.contains(&a.agent_id) {
            return false;
        }
        if a.pid != 0 && a.state != "finished" && !live.insert((a.machine.clone(), a.pid)) {
            return false;
        }
        ids.insert(a.agent_id.clone());
        true
    });
}

impl HostServiceImpl {
    fn local(&self) -> String {
        let (name, _, _) = self.herdr.core_meta();
        if name.is_empty() {
            self.hostname.clone()
        } else {
            name
        }
    }
    fn is_local(&self, name: &str) -> bool {
        matches!(name, "" | "local" | "本机")
            || name == self.machine_id
            || name == self.hostname
            || name == self.local()
    }

    async fn provision(&self, target: &str, via: bool) -> Result<(), String> {
        if target.is_empty() {
            return Ok(());
        }
        if !via {
            validate_ssh_target(target)?;
        }
        let warning = match provision_remote(target, via, &self.launcher_exe).await {
            Ok(outcome) => outcome.warning,
            Err(e) => Some(e),
        };
        if let Some(warning) = warning {
            eprintln!("leaf-hostd: remote provisioning: {warning}");
        }
        Ok(())
    }

    async fn federate(&self, machine: &pb::MachineInfo) {
        if !machine.local
            && !machine.via
            && !machine.target.is_empty()
            && let Err(e) = self
                .remote
                .connect_peer(machine.clone(), self.bus.clone())
                .await
        {
            eprintln!("leaf-hostd: federation for {}: {e}", machine.name);
        }
    }

    async fn agents(&self, req: pb::ListAgentsRequest) -> Result<pb::ListAgentsResponse, Status> {
        let scan = req.include_unmanaged && self.is_local(&req.machine);
        let remote = if req.machine.is_empty() {
            req.include_unmanaged
        } else {
            !self.is_local(&req.machine) && self.remote.get_client(&req.machine).is_some()
        };
        let (mut agents, machines) = match self.herdr.list_terminals().await {
            Ok(list) => list,
            Err(_) if scan || remote => (Vec::new(), Vec::new()),
            Err(e) => return Err(backend_error(e)),
        };
        if req.machine != "local" {
            self.remote
                .reconcile_machines(machines.clone(), self.bus.clone());
        }
        if scan {
            let local = self.local();
            let mut pids: HashSet<_> = agents
                .iter()
                .filter(|a| a.pid != 0 && a.state != "finished" && self.is_local(&a.machine))
                .map(|a| a.pid)
                .collect();
            agents.extend(
                blocking(move || {
                    let mut found = discovery::scan_unmanaged_agents(&local, &pids);
                    found.retain(|a| a.pid == 0 || pids.insert(a.pid));
                    found
                })
                .await?,
            );
        }
        agents.retain(|a| {
            let vault =
                if a.vault_root.is_empty() && a.source() == pb::AgentSource::UnmanagedProcess {
                    !a.cwd.is_empty() && Path::new(&a.cwd).starts_with(&req.vault_root)
                } else {
                    Path::new(&a.vault_root) == Path::new(&req.vault_root)
                };
            (req.machine.is_empty()
                || a.machine == req.machine
                || (self.is_local(&req.machine) && self.is_local(&a.machine)))
                && (req.vault_root.is_empty() || vault)
                && (req.group_id.is_empty() || req.group_id == a.group_id)
                && (req.include_finished || a.state != "finished")
        });
        if remote {
            // The peer applies its own path semantics to vault_root. Keep
            // Herdr's addresses first when it already knows the same process.
            agents.extend(
                self.remote
                    .list_remote_agents(&req.machine, req.clone())
                    .await,
            );
            deduplicate_agents(&mut agents);
        }
        Ok(pb::ListAgentsResponse { agents, machines })
    }
}

#[tonic::async_trait]
impl HostService for HostServiceImpl {
    async fn get_host_info(
        &self,
        _: Request<pb::GetHostInfoRequest>,
    ) -> Reply<pb::GetHostInfoResponse> {
        let (name, version, embedded) = self.herdr.core_meta();
        let (id, hook) = (self.machine_id.clone(), self.hook_endpoint.clone());
        let mut host =
            blocking(move || discovery::collect_host_info(&id, &name, &version, embedded, &hook))
                .await?;
        if host.hostname.is_empty() {
            host.hostname = self.hostname.clone();
        }
        Ok(Response::new(pb::GetHostInfoResponse { host: Some(host) }))
    }
    async fn list_machines(
        &self,
        _: Request<pb::ListMachinesRequest>,
    ) -> Reply<pb::ListMachinesResponse> {
        let machines = self.herdr.list_machines().await.map_err(backend_error)?;
        Ok(Response::new(pb::ListMachinesResponse { machines }))
    }
    async fn add_machine(
        &self,
        req: Request<pb::AddMachineRequest>,
    ) -> Reply<pb::AddMachineResponse> {
        let req = req.into_inner();
        if !req.via.is_empty() && !req.target.is_empty() {
            return Err(Status::invalid_argument("give either target or via"));
        }
        let via = !req.via.is_empty();
        self.provision(if via { &req.via } else { &req.target }, via)
            .await
            .map_err(Status::invalid_argument)?;
        let machine = self.herdr.add_machine(req).await.map_err(backend_error)?;
        self.federate(&machine).await;
        Ok(Response::new(pb::AddMachineResponse {
            machine: Some(machine),
        }))
    }
    async fn connect_machine(
        &self,
        req: Request<pb::ConnectMachineRequest>,
    ) -> Reply<pb::ConnectMachineResponse> {
        let name = req.into_inner().name;
        if let Ok(machines) = self.herdr.list_machines().await
            && let Some(machine) = machines.iter().find(|m| m.name == name && !m.local)
        {
            self.provision(&machine.target, machine.via)
                .await
                .map_err(Status::invalid_argument)?;
        }
        let machine = self
            .herdr
            .connect_machine(name)
            .await
            .map_err(backend_error)?;
        self.federate(&machine).await;
        Ok(Response::new(pb::ConnectMachineResponse {
            machine: Some(machine),
        }))
    }
    async fn remove_machine(
        &self,
        req: Request<pb::RemoveMachineRequest>,
    ) -> Reply<pb::RemoveMachineResponse> {
        let name = req.into_inner().name;
        self.remote.disconnect(&name);
        self.herdr
            .remove_machine(name)
            .await
            .map_err(backend_error)?;
        Ok(Response::new(pb::RemoveMachineResponse {}))
    }
    async fn list_agents(
        &self,
        req: Request<pb::ListAgentsRequest>,
    ) -> Reply<pb::ListAgentsResponse> {
        self.agents(req.into_inner()).await.map(Response::new)
    }
    async fn get_agent(&self, req: Request<pb::GetAgentRequest>) -> Reply<pb::GetAgentResponse> {
        let id = req.into_inner().agent_id;
        let agent = if id.starts_with("proc:") {
            self.agents(pb::ListAgentsRequest {
                include_unmanaged: true,
                ..Default::default()
            })
            .await?
            .agents
            .into_iter()
            .find(|a| a.agent_id == id)
            .ok_or_else(|| Status::not_found("process not found"))?
        } else {
            self.herdr.get_terminal(id).await.map_err(backend_error)?
        };
        Ok(Response::new(pb::GetAgentResponse { agent: Some(agent) }))
    }
    async fn spawn_agent(
        &self,
        req: Request<pb::SpawnAgentRequest>,
    ) -> Reply<pb::SpawnAgentResponse> {
        let mut req = req.into_inner();
        let hook = if self.is_local(&req.machine) {
            req.machine.clear();
            Some(self.hook_endpoint.clone())
        } else {
            self.remote.hook_url(&req.machine)
        };
        if let Some(url) = hook {
            req.env.insert("LEAF_HOSTD_HOOK_URL".into(), url);
        }
        let agent = self
            .herdr
            .spawn_terminal(req, self.launcher_exe.clone())
            .await
            .map_err(backend_error)?;
        Ok(Response::new(pb::SpawnAgentResponse { agent: Some(agent) }))
    }
    async fn kill_agent(&self, req: Request<pb::KillAgentRequest>) -> Reply<pb::KillAgentResponse> {
        let mut req = req.into_inner();
        if let Some(mut client) = self.remote.route_agent(&mut req.agent_id) {
            return client.kill_agent(req).await;
        }
        self.herdr
            .kill_terminal(req.agent_id)
            .await
            .map_err(backend_error)?;
        Ok(Response::new(pb::KillAgentResponse {}))
    }
    async fn label_agent(
        &self,
        req: Request<pb::LabelAgentRequest>,
    ) -> Reply<pb::LabelAgentResponse> {
        let req = req.into_inner();
        let agent = self
            .herdr
            .label_terminal(req.agent_id, req.labels)
            .await
            .map_err(backend_error)?;
        Ok(Response::new(pb::LabelAgentResponse { agent: Some(agent) }))
    }
    async fn send_prompt(
        &self,
        req: Request<pb::SendPromptRequest>,
    ) -> Reply<pb::SendPromptResponse> {
        let mut r = req.into_inner();
        if r.agent_id.is_empty() {
            return Err(Status::invalid_argument("agent_id is required"));
        }
        if let Some(mut client) = self.remote.route_agent(&mut r.agent_id) {
            return client.send_prompt(r).await;
        }
        let local = self.local();
        let native =
            r.agent_id.starts_with("codex-structured:") || r.agent_id.starts_with("agy-conv:");
        let send = async {
            if let Some(cwd) = r.agent_id.strip_prefix("codex-structured:") {
                adapters::send_codex_structured(
                    &r.text,
                    Some(cwd),
                    Some(&r.model),
                    &self.bus,
                    &local,
                    &r.agent_id,
                )
                .await
            } else if let Some(id) = r.agent_id.strip_prefix("agy-conv:") {
                let base = std::env::var("LEAF_AGY_API_BASE")
                    .or_else(|_| std::env::var("AGY_API_BASE"))
                    .map_err(|_| "set LEAF_AGY_API_BASE to the local agy URL")?;
                adapters::send_agy_conversation(
                    &base,
                    Some(id),
                    &r.text,
                    &self.bus,
                    &local,
                    &r.agent_id,
                )
                .await
            } else {
                self.herdr
                    .send_terminal(r.agent_id, r.text, r.wait, r.force, r.timeout_seconds)
                    .await
            }
        };
        let response = if r.timeout_seconds > 0 && native {
            tokio::time::timeout(Duration::from_secs(r.timeout_seconds.into()), send)
                .await
                .map_err(|_| Status::deadline_exceeded("prompt timed out"))?
        } else {
            send.await
        };
        response.map(Response::new).map_err(backend_error)
    }
    async fn send_keys(&self, req: Request<pb::SendKeysRequest>) -> Reply<pb::SendKeysResponse> {
        let r = req.into_inner();
        self.herdr
            .send_keys(r.agent_id, r.keys)
            .await
            .map_err(backend_error)?;
        Ok(Response::new(pb::SendKeysResponse {}))
    }
    async fn interrupt_agent(
        &self,
        req: Request<pb::InterruptAgentRequest>,
    ) -> Reply<pb::InterruptAgentResponse> {
        self.herdr
            .interrupt_terminal(req.into_inner().agent_id)
            .await
            .map_err(backend_error)?;
        Ok(Response::new(pb::InterruptAgentResponse {}))
    }
    async fn read_output(
        &self,
        req: Request<pb::ReadOutputRequest>,
    ) -> Reply<pb::ReadOutputResponse> {
        let r = req.into_inner();
        let mut output = self
            .herdr
            .read_terminal(r.agent_id, r.lines)
            .await
            .map_err(backend_error)?;
        if r.strip_ansi {
            output.text = adapters::strip_ansi(&output.text);
        }
        Ok(Response::new(output))
    }
    async fn respond_permission(
        &self,
        req: Request<pb::RespondPermissionRequest>,
    ) -> Reply<pb::RespondPermissionResponse> {
        let mut r = req.into_inner();
        if let Some(mut client) = self.remote.route_agent(&mut r.agent_id) {
            return client.respond_permission(r).await;
        }
        // The PTY transport only has keys, not a structured permission reply RPC.
        let key = match r.option_id.as_str() {
            "allow" | "yes" => "y",
            "deny" | "no" => "n",
            "" => {
                if r.allow {
                    "y"
                } else {
                    "n"
                }
            }
            _ => return Err(Status::invalid_argument("unknown permission option")),
        };
        self.herdr
            .send_keys(r.agent_id, vec![key.into(), "enter".into()])
            .await
            .map_err(backend_error)?;
        Ok(Response::new(pb::RespondPermissionResponse {}))
    }
    type AttachTerminalStream = ReceiverStream<Result<pb::AttachTerminalResponse, Status>>;
    async fn attach_terminal(
        &self,
        req: Request<Streaming<pb::AttachTerminalRequest>>,
    ) -> Reply<Self::AttachTerminalStream> {
        let mut stream = req.into_inner();
        let Some(Input::Init(init)) = stream.message().await?.and_then(|r| r.frame) else {
            return Err(Status::invalid_argument(
                "first terminal frame must be init",
            ));
        };
        if init.agent_id.is_empty() {
            return Err(Status::invalid_argument("agent_id is required"));
        }
        let attached = self
            .herdr
            .attach_terminal(init)
            .await
            .map_err(backend_error)?;
        let (tx, rx) = mpsc::channel(32);
        tokio::spawn(async move {
            let response = |frame| Ok(pb::AttachTerminalResponse { frame: Some(frame) });
            if tx
                .send(response(Output::Ready(attached.ready)))
                .await
                .is_err()
            {
                return;
            }
            let mut output = attached.output;
            let forward = async move {
                let input = attached.input;
                while let Some(r) = stream.message().await? {
                    match r.frame {
                        None | Some(Input::Init(_)) => {
                            return Err(Status::invalid_argument("expected data, resize or focus"));
                        }
                        Some(frame) => {
                            if input.send(frame).await.is_err() {
                                break;
                            }
                        }
                    }
                }
                Ok(())
            };
            tokio::pin!(forward);
            let mut reading = true;
            loop {
                tokio::select! {
                    _=tx.closed()=>break,
                    result=&mut forward,if reading=>{
                        reading=false;
                        if let Err(e)=result{let _=tx.send(Err(e)).await;break}
                    },
                    frame=output.recv()=>{
                        let frame=frame.unwrap_or_else(||Output::Closed(pb::TerminalClosed{reason:"terminal disconnected".into()}));
                        let end=matches!(frame,Output::Closed(_));
                        if tx.send(response(frame)).await.is_err() || end{break}
                    }
                }
            }
        });
        Ok(Response::new(ReceiverStream::new(rx)))
    }

    type SubscribeEventsStream = ReceiverStream<Result<pb::SubscribeEventsResponse, Status>>;
    async fn subscribe_events(
        &self,
        req: Request<pb::SubscribeEventsRequest>,
    ) -> Reply<Self::SubscribeEventsStream> {
        let bus = self.bus.clone();
        let mut req = req.into_inner();
        if req.machine == "local" {
            req.machine = self.local();
        }
        let (tx, rx) = mpsc::channel(64);
        // Register first. The cursor suppresses the overlap with the replay snapshot.
        let live = bus.subscribe();
        tokio::spawn(subscribe(bus, req, live, tx));
        Ok(Response::new(ReceiverStream::new(rx)))
    }
    async fn list_recent_events(
        &self,
        req: Request<pb::ListRecentEventsRequest>,
    ) -> Reply<pb::ListRecentEventsResponse> {
        let r = req.into_inner();
        let events = self
            .bus
            .recent(&r.machine, &r.agent_id, r.after_seq, r.limit as usize);
        Ok(Response::new(pb::ListRecentEventsResponse { events }))
    }
    async fn report_hook_event(
        &self,
        req: Request<pb::ReportHookEventRequest>,
    ) -> Reply<pb::ReportHookEventResponse> {
        let r = req.into_inner();
        if r.hook_name.trim().is_empty() {
            return Err(Status::invalid_argument("hook_name is required"));
        }
        self.bus.publish_hook(&self.local(), r);
        Ok(Response::new(pb::ReportHookEventResponse {}))
    }
    async fn discover_capabilities(
        &self,
        req: Request<pb::DiscoverCapabilitiesRequest>,
    ) -> Reply<pb::DiscoverCapabilitiesResponse> {
        let mut r = req.into_inner();
        if !r.machine.is_empty() && !self.is_local(&r.machine) {
            let machine = std::mem::take(&mut r.machine);
            return self
                .remote
                .discover_remote_capabilities(&machine, r)
                .await
                .map(Response::new)
                .map_err(backend_error);
        }
        let catalogs =
            blocking(move || capabilities::discover_capabilities(r.kind(), root(&r.root)))
                .await?
                .map_err(Status::invalid_argument)?;
        Ok(Response::new(pb::DiscoverCapabilitiesResponse { catalogs }))
    }
    async fn preview_launch_plan(
        &self,
        req: Request<pb::PreviewLaunchPlanRequest>,
    ) -> Reply<pb::PreviewLaunchPlanResponse> {
        let r = req.into_inner();
        let plan = blocking(move || {
            capabilities::preview_launch_plan(
                &r.agent,
                root(&r.root),
                r.workspace_scoped,
                r.rule.as_ref(),
                r.grant.as_ref(),
            )
        })
        .await?
        .map_err(Status::invalid_argument)?;
        Ok(Response::new(pb::PreviewLaunchPlanResponse {
            plan: Some(plan),
        }))
    }
}

async fn subscribe(
    bus: EventBus,
    mut req: pb::SubscribeEventsRequest,
    mut live: broadcast::Receiver<pb::HostEvent>,
    tx: mpsc::Sender<Result<pb::SubscribeEventsResponse, Status>>,
) {
    // Only lifecycle records carry labels. Reconstruct membership before after_seq too,
    // so status, message and hook events follow the last matching label change.
    let labels = std::mem::take(&mut req.labels);
    let mut members = HashSet::new();
    let mut cursor = if labels.is_empty() { req.after_seq } else { 0 };
    let mut replay = bus
        .recent(&req.machine, &req.agent_id, cursor, 0)
        .into_iter();
    loop {
        let ev = if let Some(ev) = replay.next() {
            ev
        } else {
            tokio::select! {
                _=tx.closed()=>break,
                event=live.recv()=>match event{
                    Ok(ev)=>ev,
                    Err(broadcast::error::RecvError::Lagged(_))=>{
                        replay=bus.recent(&req.machine,&req.agent_id,cursor,0).into_iter();
                        continue
                    }
                    Err(broadcast::error::RecvError::Closed)=>break,
                }
            }
        };
        if ev.seq <= cursor {
            continue;
        }
        cursor = ev.seq;
        let heartbeat = matches!(ev.payload, Some(Payload::Heartbeat(_)));
        if !labels.is_empty() && !heartbeat {
            let key = (ev.machine.clone(), ev.agent_id.clone());
            if let Some(Payload::Lifecycle(l)) = &ev.payload {
                if l.agent
                    .as_ref()
                    .is_some_and(|a| labels.iter().all(|(k, v)| a.labels.get(k) == Some(v)))
                {
                    members.insert(key.clone());
                } else {
                    members.remove(&key);
                }
            }
            if !members.contains(&key) {
                continue;
            }
            if matches!(&ev.payload,Some(Payload::Lifecycle(l)) if l.action=="removed") {
                members.remove(&key);
            }
        }
        if ((heartbeat && ev.seq > req.after_seq) || EventBus::matches_filter(&ev, &req))
            && tx
                .send(Ok(pb::SubscribeEventsResponse { event: Some(ev) }))
                .await
                .is_err()
        {
            break;
        }
    }
}

pub async fn start_grpc_server(
    addr: SocketAddr,
    svc: HostServiceImpl,
) -> Result<(SocketAddr, JoinHandle<()>), String> {
    let listener = TcpListener::bind(addr)
        .await
        .map_err(|e| format!("gRPC bind: {e}"))?;
    let addr = listener.local_addr().map_err(|e| e.to_string())?;
    let bus = svc.bus.clone();
    let herdr = svc.herdr.clone();
    let hostname = svc.local();
    let task = tokio::spawn(async move {
        let server = Server::builder()
            .add_service(HostServiceServer::new(svc))
            .serve_with_incoming(TcpListenerStream::new(listener));
        // One heartbeat per host, sharing the same sequence as all other events.
        let heartbeat = async move {
            let mut interval = tokio::time::interval(Duration::from_secs(15));
            interval.tick().await;
            loop {
                interval.tick().await;
                let live_agents =
                    tokio::time::timeout(Duration::from_secs(2), herdr.list_terminals())
                        .await
                        .ok()
                        .and_then(Result::ok)
                        .map(|(agents, _)| agents.iter().filter(|a| a.state == "live").count())
                        .unwrap_or_default() as u64;
                bus.publish(pb::HostEvent {
                    machine: hostname.clone(),
                    payload: Some(Payload::Heartbeat(pb::HeartbeatEvent { live_agents })),
                    ..Default::default()
                });
            }
        };
        tokio::select! {
            result=server=>if let Err(e)=result{eprintln!("gRPC server: {e}")},
            _=heartbeat=>{}
        }
    });
    Ok((addr, task))
}

pub async fn run_daemon(listen: SocketAddr, hook_listen: SocketAddr) -> Result<(), String> {
    let hostname = sysinfo::System::host_name().unwrap_or_else(|| "local".into());
    let machine_id = std::env::var("LEAF_MACHINE_ID").unwrap_or_else(|_| hostname.clone());
    let launcher_exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let bus = EventBus::new();
    // The service injects the appropriate hook URL into spawn requests. A
    // missing Herdr installation must not prevent discovery or hook ingestion.
    let herdr = Arc::new(FramedHerdrBackend::new(bus.clone(), String::new()));
    let local = herdr
        .initialize()
        .await
        .unwrap_or_else(|_| hostname.clone());
    let (hook_addr, mut hook) = start_hook_http_server(hook_listen, local, bus.clone()).await?;
    let hook_endpoint = format!("http://{hook_addr}/hook");
    let svc = HostServiceImpl {
        machine_id,
        hostname,
        hook_endpoint: hook_endpoint.clone(),
        bus,
        herdr: herdr.clone(),
        remote: RemoteManager::new(),
        launcher_exe,
    };
    let (addr, mut server) = start_grpc_server(listen, svc)
        .await
        .inspect_err(|_| hook.abort())?;
    let monitor = tokio::spawn(async move { herdr.maintain().await });
    let result=async{
        let ready=serde_json::json!({"addr":addr.to_string(),"hook_url":hook_endpoint,"pid":std::process::id()});
        {
            let mut out=std::io::stdout().lock();
            writeln!(out,"{ready}").and_then(|_|out.flush()).map_err(|e|e.to_string())?;
        }
        tokio::select!{
            r=tokio::signal::ctrl_c()=>r.map_err(|e|e.to_string()),
            _=ssh_session_closed(), if std::env::var_os("LEAF_HOSTD_EXIT_ON_EOF").is_some()=>Ok(()),
            _=&mut server=>Err("gRPC server stopped".into()),
            _=&mut hook=>Err("hook server stopped".into()),
        }
    }.await;
    monitor.abort();
    server.abort();
    hook.abort();
    result
}

// A non-PTY SSH session does not guarantee SIGHUP. The controller holds
// stdin open for this daemon's lifetime, including while the tunnel is idle.
async fn ssh_session_closed() {
    let (tx, rx) = tokio::sync::oneshot::channel();
    std::thread::spawn(move || {
        let _ = std::io::copy(&mut std::io::stdin().lock(), &mut std::io::sink());
        let _ = tx.send(());
    });
    let _ = rx.await;
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        herdr_bridge::MockHerdrBackend, proto::pb::host_service_client::HostServiceClient,
    };
    use std::collections::HashMap;
    use tokio::time::timeout;

    fn service(bus: EventBus) -> HostServiceImpl {
        HostServiceImpl {
            machine_id: "test-host".into(),
            hostname: "local".into(),
            hook_endpoint: "http://127.0.0.1:4567/hook".into(),
            herdr: Arc::new(MockHerdrBackend::new(bus.clone())),
            remote: RemoteManager::new(),
            launcher_exe: "leaf-hostd".into(),
            bus,
        }
    }

    #[test]
    fn merge_prefers_herdr_and_allows_pid_reuse() {
        let agent = |machine: &str, id: &str, pid, state: &str| pb::AgentInstance {
            machine: machine.into(),
            agent_id: id.into(),
            pid,
            state: state.into(),
            ..Default::default()
        };
        let mut agents = vec![
            agent("devbox", "devbox/t1", 42, "finished"),
            agent("devbox", "devbox/t2", 42, "live"),
            agent("devbox", "proc:devbox:42", 42, "live"),
            agent("devbox", "devbox/t2", 43, "live"),
            agent("devbox", "proc:devbox:43", 43, "live"),
            agent("local", "t1", 42, "live"),
            agent("devbox", "devbox/t3", 0, "live"),
            agent("devbox", "devbox/t4", 0, "live"),
        ];
        deduplicate_agents(&mut agents);
        assert_eq!(
            agents
                .iter()
                .map(|a| a.agent_id.as_str())
                .collect::<Vec<_>>(),
            [
                "devbox/t1",
                "devbox/t2",
                "proc:devbox:43",
                "t1",
                "devbox/t3",
                "devbox/t4"
            ]
        );
    }

    #[tokio::test]
    async fn tonic_federation() {
        if std::env::var_os("LEAF_TEST_IDLE_CLI").is_some() {
            // A real, idle process for both daemons' unmanaged scans.
            let _ = std::io::copy(&mut std::io::stdin(), &mut std::io::sink());
            return;
        }
        timeout(Duration::from_secs(25), exercise_federation())
            .await
            .unwrap();
    }

    async fn exercise_federation() {
        let temp = tempfile::tempdir().unwrap();
        let cli = temp
            .path()
            .join(format!("codex{}", std::env::consts::EXE_SUFFIX));
        std::fs::copy(std::env::current_exe().unwrap(), &cli).unwrap();
        let mut idle = tokio::process::Command::new(cli)
            .args(["--exact", "server::tests::tonic_federation"])
            .env("LEAF_TEST_IDLE_CLI", "1")
            .stdin(std::process::Stdio::piped())
            .stdout(std::process::Stdio::null())
            .kill_on_drop(true)
            .spawn()
            .unwrap();
        let pid = idle.id().unwrap();
        let local_bus = EventBus::new();
        let remote_bus = EventBus::new();
        let svc = service(local_bus.clone());
        let manager = svc.remote.clone();
        let bind = "127.0.0.1:0".parse().unwrap();
        let (local_addr, local_server) = start_grpc_server(bind, svc).await.unwrap();
        let mut peer = service(remote_bus.clone());
        let remote_hook = "http://127.0.0.1:4568/hook";
        peer.hook_endpoint = remote_hook.into();
        let (remote_addr, remote_server) = start_grpc_server(bind, peer).await.unwrap();
        let mut local = HostServiceClient::connect(format!("http://{local_addr}"))
            .await
            .unwrap();
        let endpoint = format!("http://{remote_addr}");
        let mut remote = HostServiceClient::connect(endpoint.clone()).await.unwrap();
        let machine = local
            .add_machine(pb::AddMachineRequest {
                name: "devbox".into(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner()
            .machine
            .unwrap();
        manager
            .attach_peer_endpoint(machine.clone(), endpoint.clone(), local_bus.clone())
            .await
            .unwrap();
        manager
            .attach_peer_endpoint(machine, endpoint, local_bus.clone())
            .await
            .unwrap();
        assert_eq!(manager.list_connected_names(), ["devbox"]);
        assert_eq!(manager.hook_url("devbox").as_deref(), Some(remote_hook));

        let spawn = pb::SpawnAgentRequest {
            kind: "codex".into(),
            ..Default::default()
        };
        let here = local
            .spawn_agent(spawn.clone())
            .await
            .unwrap()
            .into_inner()
            .agent
            .unwrap();
        let there = remote
            .spawn_agent(spawn)
            .await
            .unwrap()
            .into_inner()
            .agent
            .unwrap();
        assert_eq!(here.agent_id, there.agent_id);
        assert_eq!(here.pid, there.pid);
        let id = format!("devbox/{}", there.agent_id);
        let agents = local
            .list_agents(pb::ListAgentsRequest {
                include_unmanaged: true,
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner()
            .agents;
        assert!(
            agents
                .iter()
                .any(|a| a.agent_id == here.agent_id && a.machine == "local")
        );
        assert!(
            agents
                .iter()
                .any(|a| a.agent_id == id && a.machine == "devbox" && a.address == id)
        );
        for machine in ["local", "devbox"] {
            assert!(agents.iter().any(|a| a.machine == machine
                && a.source() == pb::AgentSource::UnmanagedProcess
                && a.agent_id == format!("proc:{machine}:{pid}")));
        }
        idle.wait().await.unwrap();
        let only_remote = local
            .list_agents(pb::ListAgentsRequest {
                machine: "devbox".into(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner()
            .agents;
        assert_eq!(only_remote.len(), 1);
        assert_eq!(only_remote[0].agent_id, id);

        let skill = temp.path().join(".claude/skills/peer-fixture");
        std::fs::create_dir_all(&skill).unwrap();
        std::fs::write(skill.join("SKILL.md"), "peer skill").unwrap();
        let caps = pb::DiscoverCapabilitiesRequest {
            root: temp.path().to_str().unwrap().into(),
            kind: pb::CapabilityKind::All as i32,
            machine: "devbox".into(),
        };
        let result = local
            .discover_capabilities(caps.clone())
            .await
            .unwrap()
            .into_inner();
        assert!(
            result.catalogs["claude"]
                .skills
                .iter()
                .any(|s| s == "peer-fixture")
        );
        assert_eq!(
            result,
            remote
                .discover_capabilities(pb::DiscoverCapabilitiesRequest {
                    machine: String::new(),
                    ..caps.clone()
                })
                .await
                .unwrap()
                .into_inner()
        );

        let mut events = local
            .subscribe_events(pb::SubscribeEventsRequest {
                machine: "devbox".into(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner();
        let created = events.message().await.unwrap().unwrap().event.unwrap();
        assert_eq!(created.agent_id, id);
        assert!(
            matches!(created.payload, Some(Payload::Lifecycle(l)) if l.agent.as_ref() == Some(&only_remote[0]))
        );
        remote_bus.publish(pb::HostEvent {
            machine: "local".into(),
            seq: 90_000,
            payload: Some(Payload::Heartbeat(pb::HeartbeatEvent::default())),
            ..Default::default()
        });
        remote
            .report_hook_event(pb::ReportHookEventRequest {
                agent_id: there.agent_id.clone(),
                hook_name: "PreToolUse".into(),
                tool_name: "read".into(),
                ..Default::default()
            })
            .await
            .unwrap();
        let hook = events.message().await.unwrap().unwrap().event.unwrap();
        assert_eq!(hook.machine, "devbox");
        assert_eq!(hook.agent_id, id);
        assert_eq!(hook.seq, created.seq + 1);
        assert!(matches!(hook.payload, Some(Payload::Tool(t)) if t.tool_name == "read"));

        for (external, internal) in [
            ("proc:devbox:123", "proc:local:123"),
            ("codex-structured:devbox:/a:b", "codex-structured:/a:b"),
            ("agy-conv:devbox:thread", "agy-conv:thread"),
        ] {
            let mut routed = external.to_string();
            assert!(manager.route_agent(&mut routed).is_some());
            assert_eq!(routed, internal);
        }
        let reply = local
            .send_prompt(pb::SendPromptRequest {
                agent_id: id.clone(),
                text: "proceed? ".into(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner();
        assert_eq!(reply.reply_text, "proceed? ");
        local
            .respond_permission(pb::RespondPermissionRequest {
                agent_id: id.clone(),
                allow: true,
                ..Default::default()
            })
            .await
            .unwrap();
        let output = remote
            .read_output(pb::ReadOutputRequest {
                agent_id: there.agent_id.clone(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner();
        assert_eq!(output.text, "proceed? yenter");
        local
            .kill_agent(pb::KillAgentRequest { agent_id: id })
            .await
            .unwrap();
        let get = pb::GetAgentRequest {
            agent_id: there.agent_id,
        };
        let killed = remote
            .get_agent(get.clone())
            .await
            .unwrap()
            .into_inner()
            .agent
            .unwrap();
        assert_eq!(killed.state, "finished");
        assert_eq!(killed.turn, 1);
        assert_eq!(
            local
                .get_agent(get)
                .await
                .unwrap()
                .into_inner()
                .agent
                .unwrap(),
            here
        );
        local
            .remove_machine(pb::RemoveMachineRequest {
                name: "devbox".into(),
            })
            .await
            .unwrap();
        assert!(manager.list_connected_names().is_empty());
        assert_eq!(
            local.discover_capabilities(caps).await.unwrap_err().code(),
            tonic::Code::Unavailable
        );
        local_server.abort();
        remote_server.abort();
    }

    #[tokio::test]
    async fn rejects_option_injection_before_herdr() {
        let svc = service(EventBus::new());
        let err = svc
            .add_machine(Request::new(pb::AddMachineRequest {
                target: "-oProxyCommand=bad".into(),
                ..Default::default()
            }))
            .await
            .unwrap_err();
        assert_eq!(err.code(), tonic::Code::InvalidArgument);
        assert_eq!(svc.herdr.list_machines().await.unwrap().len(), 1);
    }

    #[tokio::test]
    async fn tonic_end_to_end() {
        timeout(Duration::from_secs(20), exercise_host())
            .await
            .expect("timed out waiting for gRPC");
    }

    async fn exercise_host() {
        let (addr, server) =
            start_grpc_server("127.0.0.1:0".parse().unwrap(), service(EventBus::new()))
                .await
                .unwrap();
        let mut client = HostServiceClient::connect(format!("http://{addr}"))
            .await
            .unwrap();
        let info = client
            .get_host_info(pb::GetHostInfoRequest {})
            .await
            .unwrap()
            .into_inner()
            .host
            .unwrap();
        assert_eq!(info.machine_id, "test-host");
        assert_eq!(info.herdr_version, "mock");
        assert!(info.hook_endpoint.ends_with("/hook"));
        client
            .add_machine(pb::AddMachineRequest {
                name: "other".into(),
                ..Default::default()
            })
            .await
            .unwrap();
        client
            .connect_machine(pb::ConnectMachineRequest {
                name: "other".into(),
            })
            .await
            .unwrap();
        assert_eq!(
            client
                .list_machines(pb::ListMachinesRequest {})
                .await
                .unwrap()
                .into_inner()
                .machines
                .len(),
            2
        );
        client
            .remove_machine(pb::RemoveMachineRequest {
                name: "other".into(),
            })
            .await
            .unwrap();

        let list = pb::ListAgentsRequest {
            vault_root: "vault".into(),
            group_id: "g".into(),
            machine: "local".into(),
            ..Default::default()
        };
        assert!(
            client
                .list_agents(list.clone())
                .await
                .unwrap()
                .into_inner()
                .agents
                .is_empty()
        );
        let a = client
            .spawn_agent(pb::SpawnAgentRequest {
                kind: "codex".into(),
                vault_root: "vault".into(),
                group_id: "g".into(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner()
            .agent
            .unwrap();
        let id = a.agent_id.clone();
        assert_eq!(
            client
                .list_agents(list.clone())
                .await
                .unwrap()
                .into_inner()
                .agents,
            vec![a]
        );
        let wrong = pb::ListAgentsRequest {
            group_id: "wrong".into(),
            ..list.clone()
        };
        assert!(
            client
                .list_agents(wrong)
                .await
                .unwrap()
                .into_inner()
                .agents
                .is_empty()
        );
        let labels = HashMap::from([("color".into(), "green".into())]);
        client
            .label_agent(pb::LabelAgentRequest {
                agent_id: id.clone(),
                labels: labels.clone(),
            })
            .await
            .unwrap();
        let reply = client
            .send_prompt(pb::SendPromptRequest {
                agent_id: id.clone(),
                text: "\x1b[32mhi\x1b[0m".into(),
                wait: true,
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner();
        assert!(reply.accepted);
        assert_eq!(reply.turn, 1);
        assert_eq!(
            client
                .get_agent(pb::GetAgentRequest {
                    agent_id: id.clone()
                })
                .await
                .unwrap()
                .into_inner()
                .agent
                .unwrap()
                .turn,
            1
        );
        let output = client
            .read_output(pb::ReadOutputRequest {
                agent_id: id.clone(),
                strip_ansi: true,
                lines: 10,
            })
            .await
            .unwrap()
            .into_inner();
        assert_eq!(output.text, "hi");

        let recent = client
            .list_recent_events(pb::ListRecentEventsRequest {
                agent_id: id.clone(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner()
            .events;
        assert_eq!(recent.len(), 4);
        let mut events = client
            .subscribe_events(pb::SubscribeEventsRequest {
                agent_id: id.clone(),
                labels,
                after_seq: recent[1].seq,
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner();
        for ev in &recent[2..] {
            assert_eq!(
                events.message().await.unwrap().unwrap().event.as_ref(),
                Some(ev)
            );
        }
        for name in ["unrelated", &id] {
            client
                .report_hook_event(pb::ReportHookEventRequest {
                    agent_id: name.into(),
                    hook_name: "PreToolUse".into(),
                    tool_name: "read".into(),
                    ..Default::default()
                })
                .await
                .unwrap();
        }
        let event = events.message().await.unwrap().unwrap().event.unwrap();
        assert_eq!(event.agent_id, id);
        assert!(event.seq > recent.last().unwrap().seq);
        assert!(
            matches!(event.payload,Some(Payload::Tool(t)) if t.phase=="started" && t.tool_name=="read")
        );
        let catalogs = client
            .discover_capabilities(pb::DiscoverCapabilitiesRequest {
                kind: pb::CapabilityKind::All as i32,
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner()
            .catalogs;
        assert!(catalogs.contains_key("codex"));
        let plan = client
            .preview_launch_plan(pb::PreviewLaunchPlanRequest {
                agent: "codex".into(),
                ..Default::default()
            })
            .await
            .unwrap()
            .into_inner()
            .plan
            .unwrap();
        assert_eq!(plan.agent, "codex");

        let (tx, rx) = mpsc::channel(8);
        let req = |frame| pb::AttachTerminalRequest { frame: Some(frame) };
        tx.send(req(Input::Init(pb::TerminalAttachInit {
            agent_id: id.clone(),
            cols: 100,
            rows: 40,
            ..Default::default()
        })))
        .await
        .unwrap();
        let mut attached = client
            .attach_terminal(ReceiverStream::new(rx))
            .await
            .unwrap()
            .into_inner();
        assert!(
            matches!(attached.message().await.unwrap().unwrap().frame,Some(Output::Ready(r)) if r.cols==100 && r.can_control)
        );
        tx.send(req(Input::Focus(true))).await.unwrap();
        tx.send(req(Input::InputData(vec![0, 255]))).await.unwrap();
        let size = pb::TerminalResize { rows: 30, cols: 80 };
        tx.send(req(Input::Resize(size))).await.unwrap();
        assert_eq!(
            attached.message().await.unwrap().unwrap().frame,
            Some(Output::OutputData(vec![0, 255]))
        );
        assert_eq!(
            attached.message().await.unwrap().unwrap().frame,
            Some(Output::Resized(size))
        );
        drop(tx);
        assert!(matches!(
            attached.message().await.unwrap().unwrap().frame,
            Some(Output::Closed(_))
        ));
        assert!(attached.message().await.unwrap().is_none());

        client
            .send_keys(pb::SendKeysRequest {
                agent_id: id.clone(),
                keys: vec!["enter".into()],
            })
            .await
            .unwrap();
        client
            .respond_permission(pb::RespondPermissionRequest {
                agent_id: id.clone(),
                allow: false,
                ..Default::default()
            })
            .await
            .unwrap();
        client
            .interrupt_agent(pb::InterruptAgentRequest {
                agent_id: id.clone(),
            })
            .await
            .unwrap();
        client
            .kill_agent(pb::KillAgentRequest { agent_id: id })
            .await
            .unwrap();
        assert!(
            client
                .list_agents(list.clone())
                .await
                .unwrap()
                .into_inner()
                .agents
                .is_empty()
        );
        let finished = client
            .list_agents(pb::ListAgentsRequest {
                include_finished: true,
                ..list
            })
            .await
            .unwrap()
            .into_inner();
        assert_eq!(finished.agents[0].state, "finished");
        server.abort();
    }

    #[tokio::test]
    async fn attach_requires_init() {
        let (addr, server) =
            start_grpc_server("127.0.0.1:0".parse().unwrap(), service(EventBus::new()))
                .await
                .unwrap();
        let mut client = HostServiceClient::connect(format!("http://{addr}"))
            .await
            .unwrap();
        let err = client
            .attach_terminal(tokio_stream::iter([pb::AttachTerminalRequest {
                frame: Some(Input::Focus(true)),
            }]))
            .await
            .unwrap_err();
        assert_eq!(err.code(), tonic::Code::InvalidArgument);
        server.abort();
    }

    #[tokio::test]
    async fn replay_live_overlap_and_lag_recovery() {
        let bus = EventBus::new();
        let svc = service(bus.clone());
        for _ in 0..90 {
            bus.publish(pb::HostEvent::default());
        }
        let mut events = svc
            .subscribe_events(Request::new(pb::SubscribeEventsRequest {
                after_seq: 50,
                ..Default::default()
            }))
            .await
            .unwrap()
            .into_inner();
        for _ in 0..30 {
            bus.publish(pb::HostEvent::default());
        }
        tokio::task::yield_now().await;
        for _ in 0..650 {
            bus.publish(pb::HostEvent::default());
        }
        timeout(Duration::from_secs(3), async {
            for seq in 51..=770 {
                let ev = events
                    .as_mut()
                    .recv()
                    .await
                    .unwrap()
                    .unwrap()
                    .event
                    .unwrap();
                assert_eq!(ev.seq, seq);
            }
        })
        .await
        .unwrap();
    }
}
