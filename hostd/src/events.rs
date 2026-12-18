use crate::proto::pb::{self, host_event::Payload};
use axum::{
    Json, Router,
    http::StatusCode,
    routing::{get, post},
};
use serde::Deserialize;
use serde_json::{Value, json};
use std::{
    collections::{HashMap, VecDeque},
    net::SocketAddr,
    sync::{
        Arc, Mutex,
        atomic::{AtomicU64, Ordering},
    },
    time::{SystemTime, UNIX_EPOCH},
};
use tokio::{net::TcpListener, sync::broadcast, task::JoinHandle};

const CAPACITY: usize = 2048;

pub(crate) fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64
}

#[derive(Clone)]
pub struct EventBus(Arc<Inner>);

struct Inner {
    seq: AtomicU64,
    ring: Mutex<VecDeque<pb::HostEvent>>,
    tx: broadcast::Sender<pb::HostEvent>,
}

impl Default for EventBus {
    fn default() -> Self {
        Self::new()
    }
}

impl EventBus {
    pub fn new() -> Self {
        Self(Arc::new(Inner {
            seq: AtomicU64::new(1),
            ring: Mutex::new(VecDeque::with_capacity(CAPACITY)),
            tx: broadcast::channel(512).0,
        }))
    }

    pub fn publish(&self, mut ev: pb::HostEvent) -> pb::HostEvent {
        // Keep allocation, insertion and broadcast in the same order across producers.
        let mut ring = self.0.ring.lock().unwrap();
        ev.seq = ev.seq.max(self.0.seq.load(Ordering::Relaxed));
        self.0
            .seq
            .store(ev.seq.saturating_add(1), Ordering::Relaxed);
        if ev.timestamp_ms == 0 {
            ev.timestamp_ms = now_ms();
        }
        if ring.len() == CAPACITY {
            ring.pop_front();
        }
        ring.push_back(ev.clone());
        let _ = self.0.tx.send(ev.clone());
        ev
    }

    /// Most recent matching events, oldest first. Zero requests the whole retained range.
    pub fn recent(
        &self,
        machine: &str,
        agent_id: &str,
        after_seq: u64,
        limit: usize,
    ) -> Vec<pb::HostEvent> {
        let ring = self.0.ring.lock().unwrap();
        let mut out: Vec<_> = ring
            .iter()
            .rev()
            .take_while(|ev| ev.seq > after_seq)
            .filter(|ev| {
                (machine.is_empty() || machine == ev.machine)
                    && (agent_id.is_empty() || agent_id == ev.agent_id)
            })
            .take(if limit == 0 { CAPACITY } else { limit })
            .cloned()
            .collect();
        out.reverse();
        out
    }

    pub fn subscribe(&self) -> broadcast::Receiver<pb::HostEvent> {
        self.0.tx.subscribe()
    }

    pub fn matches_filter(ev: &pb::HostEvent, req: &pb::SubscribeEventsRequest) -> bool {
        if (req.after_seq != 0 && ev.seq <= req.after_seq)
            || (!req.machine.is_empty() && ev.machine != req.machine)
            || (!req.agent_id.is_empty() && ev.agent_id != req.agent_id)
            || (!req.include_unmanaged && ev.layer() == pb::EventSourceLayer::Process)
        {
            return false;
        }
        if let Some(Payload::Lifecycle(life)) = &ev.payload
            && let Some(agent) = &life.agent
        {
            return (req.include_unmanaged || agent.source() != pb::AgentSource::UnmanagedProcess)
                && req
                    .labels
                    .iter()
                    .all(|(k, v)| agent.labels.get(k) == Some(v));
        }
        req.labels.is_empty()
    }

    pub fn publish_hook(&self, machine: &str, req: pb::ReportHookEventRequest) -> pb::HostEvent {
        let payload = match req.hook_name.as_str() {
            "PreToolUse" | "PostToolUse" | "PostToolUseFailure" => {
                let failed = req.is_error || req.hook_name == "PostToolUseFailure";
                let phase = if req.hook_name == "PreToolUse" {
                    "started"
                } else if failed {
                    "failed"
                } else {
                    "completed"
                };
                Payload::Tool(pb::ToolActivityEvent {
                    phase: phase.into(),
                    tool_name: req.tool_name,
                    tool_call_id: req.tool_call_id,
                    input_json: req.input_json,
                    output_json: req.output_json,
                    is_error: failed,
                    hook_name: req.hook_name,
                })
            }
            "PermissionRequest" => Payload::Permission(pb::PermissionPromptEvent {
                request_id: [req.tool_call_id, req.session_id]
                    .into_iter()
                    .find(|s| !s.is_empty())
                    .unwrap_or_else(|| uuid::Uuid::new_v4().to_string()),
                tool_name: req.tool_name,
                title: req.message,
                input_json: req.input_json,
                options: vec!["allow".into(), "deny".into()],
            }),
            "Stop" if req.message.is_empty() => Payload::StatusChanged(pb::AgentStatusEvent {
                status: Some(pb::AgentStatus {
                    state: if req.is_error { "error" } else { "done" }.into(),
                    ..Default::default()
                }),
                ..Default::default()
            }),
            _ => Payload::Message(pb::MessageEvent {
                role: if req.hook_name == "Stop" {
                    "assistant"
                } else {
                    "system"
                }
                .into(),
                text: req.message,
                r#final: true,
                turn_id: req.session_id,
                ..Default::default()
            }),
        };
        self.publish(pb::HostEvent {
            machine: machine.into(),
            agent_id: req.agent_id,
            agent_kind: req.agent_kind,
            layer: pb::EventSourceLayer::Hook as i32,
            payload: Some(payload),
            ..Default::default()
        })
    }
}

// Accept both the protobuf field names and native CLI hook payloads.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Hook {
    agent_id: String,
    session_id: String,
    agent_kind: String,
    #[serde(alias = "hook_event_name")]
    hook_name: String,
    tool_name: String,
    #[serde(alias = "tool_use_id")]
    tool_call_id: String,
    #[serde(alias = "tool_input")]
    input_json: Value,
    #[serde(alias = "tool_response", alias = "tool_output")]
    output_json: Value,
    #[serde(alias = "last_assistant_message")]
    message: String,
    cwd: String,
    is_error: bool,
    metadata: HashMap<String, String>,
}

fn json_text(value: Value) -> String {
    match value {
        Value::String(s) => s,
        Value::Null => String::new(),
        v => v.to_string(),
    }
}

impl From<Hook> for pb::ReportHookEventRequest {
    fn from(h: Hook) -> Self {
        Self {
            agent_id: h.agent_id,
            session_id: h.session_id,
            agent_kind: h.agent_kind,
            hook_name: h.hook_name,
            tool_name: h.tool_name,
            tool_call_id: h.tool_call_id,
            input_json: json_text(h.input_json),
            output_json: json_text(h.output_json),
            message: h.message,
            cwd: h.cwd,
            is_error: h.is_error,
            metadata: h.metadata,
        }
    }
}

pub async fn start_hook_http_server(
    addr: SocketAddr,
    machine: String,
    bus: EventBus,
) -> Result<(SocketAddr, JoinHandle<()>), String> {
    let listener = TcpListener::bind(addr)
        .await
        .map_err(|e| format!("hook bind: {e}"))?;
    let addr = listener.local_addr().map_err(|e| e.to_string())?;
    let app = Router::new()
        .route("/health", get(|| async { Json(json!({"ok":true})) }))
        .route(
            "/hook",
            post(move |Json(h): Json<Hook>| async move {
                if h.hook_name.trim().is_empty() {
                    return Err(StatusCode::BAD_REQUEST);
                }
                let ev = bus.publish_hook(&machine, h.into());
                Ok(Json(json!({"ok":true,"seq":ev.seq})))
            }),
        );
    let task = tokio::spawn(async move {
        if let Err(e) = axum::serve(listener, app).await {
            eprintln!("hook server: {e}");
        }
    });
    Ok((addr, task))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn replay_and_broadcast_have_one_order() {
        let bus = EventBus::new();
        let mut live = bus.subscribe();
        std::thread::scope(|s| {
            for i in 0..4 {
                let bus = bus.clone();
                s.spawn(move || {
                    for _ in 0..600 {
                        bus.publish(pb::HostEvent {
                            machine: "m".into(),
                            agent_id: i.to_string(),
                            ..Default::default()
                        });
                    }
                });
            }
        });
        let all = bus.recent("", "", 0, 0);
        assert_eq!(all.len(), 2048);
        assert_eq!(all[0].seq, 353);
        assert!(all.iter().all(|ev| ev.timestamp_ms > 0));
        assert!(all.windows(2).all(|w| w[1].seq == w[0].seq + 1));
        assert!(matches!(
            live.try_recv(),
            Err(broadcast::error::TryRecvError::Lagged(1888))
        ));
        for ev in &all[1536..] {
            assert_eq!(live.try_recv().unwrap(), *ev);
        }
        assert_eq!(bus.recent("m", "", 2398, 0), all[2046..]);
        assert_eq!(bus.recent("", "1", 0, 3).len(), 3);
        assert!(bus.recent("x", "", 0, 0).is_empty());
    }

    #[test]
    fn hook_phases_and_filters() {
        let bus = EventBus::new();
        for (hook, phase) in [
            ("PreToolUse", "started"),
            ("PostToolUse", "completed"),
            ("PostToolUseFailure", "failed"),
        ] {
            let ev = bus.publish_hook(
                "m",
                pb::ReportHookEventRequest {
                    hook_name: hook.into(),
                    ..Default::default()
                },
            );
            assert!(
                matches!(ev.payload,Some(Payload::Tool(t)) if t.phase==phase && t.is_error==(phase=="failed"))
            );
        }
        for hook in ["PermissionRequest", "Stop", "Notification"] {
            let ev = bus.publish_hook(
                "m",
                pb::ReportHookEventRequest {
                    hook_name: hook.into(),
                    ..Default::default()
                },
            );
            assert!(matches!(
                (hook, ev.payload),
                ("PermissionRequest", Some(Payload::Permission(_)))
                    | ("Stop", Some(Payload::StatusChanged(_)))
                    | ("Notification", Some(Payload::Message(_)))
            ));
        }
        let labels = HashMap::from([("key".into(), "value".into())]);
        let mut ev = bus.publish(pb::HostEvent {
            payload: Some(Payload::Lifecycle(pb::AgentLifecycleEvent {
                agent: Some(pb::AgentInstance {
                    labels: labels.clone(),
                    ..Default::default()
                }),
                ..Default::default()
            })),
            ..Default::default()
        });
        let req = pb::SubscribeEventsRequest {
            labels,
            ..Default::default()
        };
        assert!(EventBus::matches_filter(&ev, &req));
        ev.layer = pb::EventSourceLayer::Process as i32;
        assert!(!EventBus::matches_filter(&ev, &req));
    }

    #[tokio::test]
    async fn local_hooks() {
        let bus = EventBus::new();
        let (addr, server) =
            start_hook_http_server("127.0.0.1:0".parse().unwrap(), "m".into(), bus.clone())
                .await
                .unwrap();
        let client = reqwest::Client::builder().no_proxy().build().unwrap();
        let health = client
            .get(format!("http://{addr}/health"))
            .send()
            .await
            .unwrap()
            .json::<Value>()
            .await
            .unwrap();
        assert_eq!(health, json!({"ok":true}));
        let url = format!("http://{addr}/hook");
        assert!(
            client
                .post(&url)
                .json(&json!({}))
                .send()
                .await
                .unwrap()
                .status()
                .is_client_error()
        );
        let response = client
            .post(url)
            .json(&json!({"agent_id":"a","hook_event_name":"PreToolUse","tool_input":{"x":1}}))
            .send()
            .await
            .unwrap();
        assert!(response.status().is_success());
        let events = bus.recent("m", "a", 0, 1);
        assert!(matches!(&events[0].payload,Some(Payload::Tool(t)) if t.input_json==r#"{"x":1}"#));
        server.abort();
    }
}
