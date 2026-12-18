use crate::{
    events::EventBus,
    proto::pb::{self, host_event::Payload},
};
use serde_json::{Value, json};
use std::{process::Stdio, time::Duration};
use tokio::{
    io::{AsyncBufRead, AsyncBufReadExt, AsyncWriteExt, BufReader},
    process::Command,
};

/// Match Wuwei's StripTerminalANSI, including the last nonempty CR overwrite.
pub fn strip_ansi(raw: &str) -> String {
    let mut chars = raw.chars().peekable();
    let mut clean = String::with_capacity(raw.len());
    while let Some(c) = chars.next() {
        match c {
            '\x1b' => match chars.next() {
                Some('[') => {
                    chars.find(|c| ('@'..='~').contains(c));
                }
                Some(']') => {
                    while let Some(c) = chars.next() {
                        if c == '\x07' || (c == '\x1b' && chars.next_if_eq(&'\\').is_some()) {
                            break;
                        }
                    }
                }
                Some('(' | ')' | '*' | '+') => {
                    chars.next();
                }
                _ => {}
            },
            '\r' if chars.peek() == Some(&'\n') => {}
            '\r' | '\n' | '\t' | ' '.. => clean.push(c),
            _ => {}
        }
    }
    clean
        .split('\n')
        .map(|l| l.rsplit('\r').find(|s| !s.is_empty()).unwrap_or_default())
        .collect::<Vec<_>>()
        .join("\n")
        .trim_end_matches([' ', '\n', '\t'])
        .into()
}

fn protocol(machine: &str, agent_id: &str, kind: &str, payload: Payload) -> pb::HostEvent {
    pb::HostEvent {
        machine: machine.into(),
        agent_id: agent_id.into(),
        agent_kind: kind.into(),
        layer: pb::EventSourceLayer::Protocol as i32,
        payload: Some(payload),
        ..Default::default()
    }
}

fn text(v: &Value) -> &str {
    v.as_str().unwrap_or_default()
}
fn encoded(v: &Value) -> String {
    if v.is_null() {
        String::new()
    } else {
        v.to_string()
    }
}

fn codex_event(v: &Value, machine: &str, agent_id: &str) -> Option<pb::HostEvent> {
    let ty = text(&v["type"]);
    let item = &v["item"];
    let kind = text(&item["type"]);
    let payload = match ty {
        "item.started" | "item.updated" | "item.completed" => match kind {
            "agent_message" | "reasoning" | "user_message" => {
                let body = text(&item["text"]);
                if body.is_empty() {
                    return None;
                }
                Payload::Message(pb::MessageEvent {
                    role: match kind {
                        "reasoning" => "thinking",
                        "user_message" => "user",
                        _ => "assistant",
                    }
                    .into(),
                    text: body.into(),
                    r#final: ty == "item.completed",
                    turn_id: text(&v["turn_id"]).into(),
                    ..Default::default()
                })
            }
            "command_execution" | "mcp_tool_call" | "file_change" | "web_search" | "tool_call"
            | "dynamic_tool_call" | "collab_tool_call" => {
                let failed = matches!(text(&item["status"]), "failed" | "error" | "declined")
                    || item["exit_code"].as_i64().is_some_and(|n| n != 0)
                    || !item["error"].is_null();
                let phase = if failed {
                    "failed"
                } else if ty == "item.completed" {
                    "completed"
                } else if ty == "item.started" {
                    "started"
                } else {
                    return None;
                };
                let input = match kind {
                    "command_execution" => json!({"command":item["command"]}),
                    "file_change" => item["changes"].clone(),
                    "web_search" => json!({"query":item["query"]}),
                    _ => item["arguments"].clone(),
                };
                let output = if !item["error"].is_null() {
                    &item["error"]
                } else if kind == "command_execution" {
                    &item["aggregated_output"]
                } else {
                    &item["result"]
                };
                Payload::Tool(pb::ToolActivityEvent {
                    phase: phase.into(),
                    tool_call_id: text(&item["id"]).into(),
                    tool_name: item["tool"]
                        .as_str()
                        .or_else(|| item["name"].as_str())
                        .unwrap_or(kind)
                        .into(),
                    input_json: encoded(&input),
                    output_json: encoded(output),
                    is_error: failed,
                    ..Default::default()
                })
            }
            _ => return None,
        },
        "error" | "turn.failed" => Payload::Message(pb::MessageEvent {
            role: "system".into(),
            text: v["error"]["message"]
                .as_str()
                .unwrap_or(text(&v["message"]))
                .into(),
            r#final: true,
            ..Default::default()
        }),
        _ => return None,
    };
    Some(protocol(machine, agent_id, "codex", payload))
}

pub fn parse_codex_jsonl_line(line: &str, machine: &str, agent_id: &str) -> Vec<pb::HostEvent> {
    serde_json::from_str(line)
        .ok()
        .and_then(|v| codex_event(&v, machine, agent_id))
        .into_iter()
        .collect()
}

async fn collect_codex(
    reader: impl AsyncBufRead + Unpin,
    bus: &EventBus,
    machine: &str,
    agent_id: &str,
) -> Result<pb::SendPromptResponse, String> {
    let mut lines = reader.lines();
    let mut reply = pb::SendPromptResponse::default();
    while let Some(line) = lines
        .next_line()
        .await
        .map_err(|e| format!("codex stdout: {e}"))?
    {
        let Ok(v) = serde_json::from_str::<Value>(&line) else {
            continue;
        };
        match text(&v["type"]) {
            "thread.started" => reply.conversation_id = text(&v["thread_id"]).into(),
            "turn.completed" => reply.turn += 1,
            _ => {}
        }
        if let Some(ev) = codex_event(&v, machine, agent_id) {
            if let Some(Payload::Message(m)) = &ev.payload
                && m.role == "assistant"
                && m.r#final
            {
                reply.reply_text = m.text.clone();
            }
            bus.publish(ev);
        }
        if v["type"] == "turn.failed" {
            return Err(format!(
                "codex turn failed: {}",
                text(&v["error"]["message"])
            ));
        }
    }
    if reply.turn == 0 && reply.reply_text.is_empty() {
        return Err("codex returned no completed turn or message".into());
    }
    reply.accepted = true;
    Ok(reply)
}

pub async fn send_codex_structured(
    prompt: &str,
    cwd: Option<&str>,
    model: Option<&str>,
    bus: &EventBus,
    machine: &str,
    agent_id: &str,
) -> Result<pb::SendPromptResponse, String> {
    let bin = which::which("codex").map_err(|e| format!("codex unavailable: {e}"))?;
    let mut cmd = Command::new(bin);
    cmd.args(["exec", "--json"]);
    if let Some(cwd) = cwd.filter(|s| !s.is_empty()) {
        cmd.args(["-C", cwd]);
    }
    if let Some(model) = model.filter(|s| !s.is_empty()) {
        cmd.args(["-m", model]);
    }
    // Keep multiline prompts off the process command line. Drain output while writing stdin.
    let mut child = cmd
        .arg("-")
        .kill_on_drop(true)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .map_err(|e| format!("start codex: {e}"))?;
    let mut input = child.stdin.take().ok_or("codex stdin unavailable")?;
    let output = child.stdout.take().ok_or("codex stdout unavailable")?;
    let write = async move {
        input
            .write_all(prompt.as_bytes())
            .await
            .map_err(|e| format!("codex stdin: {e}"))
    };
    let (_, reply) = tokio::try_join!(
        write,
        collect_codex(BufReader::new(output), bus, machine, agent_id)
    )?;
    let status = child.wait().await.map_err(|e| e.to_string())?;
    if !status.success() {
        return Err(format!("codex exited with {status}"));
    }
    Ok(reply)
}

pub async fn send_agy_conversation(
    api_base: &str,
    conversation_id: Option<&str>,
    prompt: &str,
    bus: &EventBus,
    machine: &str,
    agent_id: &str,
) -> Result<pb::SendPromptResponse, String> {
    let mut url = reqwest::Url::parse(api_base).map_err(|e| format!("agy base URL: {e}"))?;
    let id = conversation_id.filter(|s| !s.is_empty());
    {
        let mut path = url
            .path_segments_mut()
            .map_err(|_| "invalid agy base URL")?;
        path.pop_if_empty().extend(["v1", "conversations"]);
        if let Some(id) = id {
            path.extend([id, "messages"]);
        }
    }
    let client = reqwest::Client::builder()
        .no_proxy()
        .timeout(Duration::from_secs(180))
        .build()
        .map_err(|e| e.to_string())?;
    let v = client
        .post(url)
        .json(&json!({"message":prompt}))
        .send()
        .await
        .and_then(|r| r.error_for_status())
        .map_err(|e| format!("agy request: {e}"))?
        .json::<Value>()
        .await
        .map_err(|e| format!("agy response: {e}"))?;
    if !v["error"].is_null() {
        return Err(format!("agy error: {}", v["error"]));
    }
    let conv = v["conversation_id"]
        .as_str()
        .or_else(|| v["conversation"]["id"].as_str())
        .or(id)
        .or_else(|| v["id"].as_str())
        .unwrap_or_default();
    let last = v["messages"]
        .as_array()
        .and_then(|items| items.iter().rev().find(|m| m["role"] == "assistant"));
    let reply = [
        &v["reply_text"],
        &v["reply"],
        &v["message"],
        &v["response"],
        &v["text"],
        &v["content"],
    ]
    .into_iter()
    .chain(last)
    .find_map(|r| {
        r.as_str()
            .or_else(|| r["content"].as_str())
            .or_else(|| r["text"].as_str())
    });
    if let Some(reply) = reply {
        bus.publish(protocol(
            machine,
            agent_id,
            "agy",
            Payload::Message(pb::MessageEvent {
                role: "assistant".into(),
                text: reply.into(),
                r#final: true,
                turn_id: text(&v["turn_id"]).into(),
                ..Default::default()
            }),
        ));
    } else if conv.is_empty() || id.is_some() {
        return Err("agy response missing reply".into());
    } else {
        bus.publish(protocol(
            machine,
            agent_id,
            "agy",
            Payload::Message(pb::MessageEvent {
                role: "user".into(),
                text: prompt.into(),
                r#final: true,
                ..Default::default()
            }),
        ));
    }
    Ok(pb::SendPromptResponse {
        accepted: true,
        reply_text: reply.unwrap_or_default().into(),
        conversation_id: conv.into(),
        turn: v["turn"].as_u64().unwrap_or_default(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn terminal_controls() {
        assert_eq!(
            strip_ansi("\x1b[32m✓\x1b[0m\x1b]0;title\x07\r\nold\rnew\r\x1b]x\x1b\\\n  "),
            "✓\nnew"
        );
        assert_eq!(strip_ansi("\x1b(Bone\t二\u{0}\x1b[4"), "one\t二");
    }

    #[test]
    fn codex_tools() {
        for junk in ["", "bad", "{}", r#"{"type":"thread.started"}"#] {
            assert!(parse_codex_jsonl_line(junk, "m", "a").is_empty());
        }
        let events = parse_codex_jsonl_line(
            r#"{"type":"item.completed","item":{"id":"t","type":"command_execution","command":"ls","exit_code":1,"aggregated_output":"err"}}"#,
            "m",
            "a",
        );
        assert!(
            matches!(&events[0].payload, Some(Payload::Tool(t)) if t.is_error && t.phase=="failed" && t.tool_call_id=="t")
        );
    }

    #[tokio::test]
    async fn codex_streams_before_eof() {
        let bus = EventBus::new();
        let mut live = bus.subscribe();
        let (mut writer, reader) = tokio::io::duplex(1024);
        let produce = async {
            writer
                .write_all(
                    br#"{"type":"thread.started","thread_id":"c"}
{"type":"item.started","item":{"type":"mcp_tool_call","tool":"read"}}
"#,
                )
                .await
                .unwrap();
            assert!(
                matches!(live.recv().await.unwrap().payload,Some(Payload::Tool(t)) if t.phase=="started" && t.tool_name=="read")
            );
            writer
                .write_all(
                    br#"{"type":"item.completed","item":{"type":"agent_message","text":"done"}}
{"type":"turn.completed"}
"#,
                )
                .await
                .unwrap();
            writer.shutdown().await.unwrap();
        };
        let (_, reply) = tokio::time::timeout(Duration::from_secs(3), async {
            tokio::join!(
                produce,
                collect_codex(BufReader::new(reader), &bus, "m", "a")
            )
        })
        .await
        .unwrap();
        let reply = reply.unwrap();
        assert_eq!(
            (reply.reply_text, reply.conversation_id, reply.turn),
            ("done".into(), "c".into(), 1)
        );
    }

    #[tokio::test]
    async fn agy_new_and_existing() {
        use axum::{Json, Router, routing::post};
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let app =
            Router::new()
                .route(
                    "/v1/conversations",
                    post(|Json(v): Json<Value>| async move {
                        Json(json!({"id":"c","reply":v["message"]}))
                    }),
                )
                .route(
                    "/v1/conversations/c/messages",
                    post(|| async { Json(json!({"id":"msg","message":{"content":"again"}})) }),
                );
        let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
        let bus = EventBus::new();
        for (id, expected) in [(None, "hi"), (Some("c"), "again")] {
            let res = send_agy_conversation(&base, id, "hi", &bus, "m", "a")
                .await
                .unwrap();
            assert_eq!(res.reply_text, expected);
            assert_eq!(res.conversation_id, "c");
        }
        assert_eq!(bus.recent("m", "a", 0, 0).len(), 2);
        assert!(
            send_agy_conversation(&base, Some("other"), "hi", &bus, "m", "a")
                .await
                .is_err()
        );
        server.abort();
    }
}
