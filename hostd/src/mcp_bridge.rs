use reqwest::header::{ACCEPT, AUTHORIZATION, CONTENT_TYPE, HeaderMap, HeaderValue};
use reqwest::{Client, RequestBuilder, StatusCode};
use serde_json::{Value, json};
use std::env;
use std::sync::Arc;
use std::time::Duration;
use tokio::io::{AsyncBufRead, AsyncBufReadExt, AsyncWrite, AsyncWriteExt, BufReader};
use tokio::sync::Mutex;
use tokio::task::JoinSet;

const SESSION: &str = "mcp-session-id";
const VERSION: &str = "mcp-protocol-version";
const UNAVAILABLE: &str = "Wuwei workspace unavailable. Open a new workspace shell.";

pub fn validate_workspace_endpoint(
    url: &str,
    token: Option<&str>,
    workspace_id: Option<&str>,
) -> Result<String, String> {
    // Check the literal address before URL parsing can normalize it.
    let port = url
        .strip_prefix("http://127.0.0.1:")
        .and_then(|s| s.strip_suffix("/mcp/workspace"))
        .filter(|s| s.bytes().all(|b| b.is_ascii_digit()))
        .and_then(|s| s.parse::<u16>().ok());
    if port.is_none_or(|p| p == 0)
        || token.is_none_or(|s| s.trim().is_empty() || HeaderValue::from_str(s).is_err())
        || workspace_id.is_none_or(|s| s.trim().is_empty())
    {
        return Err(UNAVAILABLE.into());
    }
    Ok(url.into())
}

fn describe(error: impl std::fmt::Display) -> String {
    format!("Wuwei MCP bridge: {error}")
}

async fn send<W: AsyncWrite + Unpin>(writer: &Mutex<W>, msg: &Value) -> Result<(), String> {
    let mut bytes = serde_json::to_vec(msg).map_err(describe)?;
    bytes.push(b'\n');
    // Responses and asynchronous notifications share one JSON-lines sink.
    let mut output = writer.lock().await;
    output.write_all(&bytes).await.map_err(describe)?;
    output.flush().await.map_err(describe)
}

async fn notifications<W: AsyncWrite + Unpin>(
    request: RequestBuilder,
    writer: Arc<Mutex<W>>,
) -> Result<(), String> {
    let mut response = request
        .header(ACCEPT, "text/event-stream")
        .send()
        .await
        .map_err(describe)?;
    if response.status() != StatusCode::OK {
        return Ok(());
    }

    // HTTP chunks may split lines or even UTF-8 code points. Wuwei emits one
    // complete JSON-RPC notification per data line, plus SSE keepalives.
    let mut line = Vec::new();
    loop {
        let chunk = response.chunk().await.map_err(describe)?;
        let bytes = chunk.as_deref().unwrap_or(b"\n");
        for part in bytes.split_inclusive(|b| *b == b'\n') {
            line.extend_from_slice(part);
            if line.last() != Some(&b'\n') {
                continue;
            }
            if let Some(data) = line.strip_prefix(b"data:")
                && !data.iter().all(u8::is_ascii_whitespace)
            {
                let msg = serde_json::from_slice(data).map_err(describe)?;
                send(&writer, &msg).await?;
            }
            line.clear();
        }
        if chunk.is_none() {
            return Ok(());
        }
    }
}

pub async fn run_stdio_bridge_with_io<R, W>(
    url: String,
    token: String,
    workspace_id: String,
    reader: R,
    writer: W,
) -> Result<(), String>
where
    R: AsyncBufRead + Unpin,
    W: AsyncWrite + Unpin + Send + 'static,
{
    validate_workspace_endpoint(&url, Some(&token), Some(&workspace_id))?;
    // Keep all requests, including redirects, confined to the granted endpoint.
    let client = Client::builder()
        .no_proxy()
        .redirect(reqwest::redirect::Policy::none())
        .build()
        .map_err(describe)?;
    let mut auth = HeaderValue::from_str(&format!("Bearer {token}")).map_err(|_| UNAVAILABLE)?;
    auth.set_sensitive(true);
    let mut headers = HeaderMap::new();
    headers.insert(AUTHORIZATION, auth);
    headers.insert(CONTENT_TYPE, HeaderValue::from_static("application/json"));
    let writer = Arc::new(Mutex::new(writer));
    let mut streams = JoinSet::new();
    let mut lines = reader.lines();

    // Keep cleanup outside the fallible loop so it runs on protocol and I/O
    // errors as well as normal EOF.
    let result = async {
        while let Some(line) = lines.next_line().await.map_err(describe)? {
            let msg: Value = serde_json::from_str(&line).map_err(describe)?;
            let method = msg.get("method").and_then(Value::as_str);
            if method == Some("server/discover") {
                send(
                    &writer,
                    &json!({
                        "jsonrpc": "2.0", "id": msg["id"],
                        "error": {"code": -32601, "message": "Use initialize"}
                    }),
                )
                .await?;
                continue;
            }

            let response = client
                .post(&url)
                .headers(headers.clone())
                .header(ACCEPT, "application/json, text/event-stream")
                .timeout(Duration::from_secs(30))
                .body(line.trim().to_owned())
                .send()
                .await
                .map_err(describe)?;
            if !matches!(response.status(), StatusCode::OK | StatusCode::ACCEPTED) {
                return Err(format!(
                    "Wuwei workspace refused MCP connection (HTTP {}).",
                    response.status().as_u16()
                ));
            }
            if method == Some("initialize")
                && let Some(id) = response.headers().get(SESSION).filter(|id| !id.is_empty())
            {
                headers.insert(SESSION, id.clone());
            }
            let body = response.bytes().await.map_err(describe)?;
            if !body.is_empty() || method == Some("initialize") {
                let reply: Value = serde_json::from_slice(&body).map_err(describe)?;
                if method == Some("initialize") {
                    let version = reply
                        .pointer("/result/protocolVersion")
                        .and_then(Value::as_str)
                        .ok_or("Wuwei MCP bridge: missing protocol version")?;
                    headers.insert(VERSION, HeaderValue::from_str(version).map_err(describe)?);
                }
                send(&writer, &reply).await?;
            }

            if method == Some("notifications/initialized") && streams.is_empty() {
                let get = client.get(&url).headers(headers.clone());
                streams.spawn(notifications(get, writer.clone()));
            }
        }
        Ok(())
    }
    .await;

    // Notifications are best effort. Closing their connection must never
    // leave a task retaining stdout or prevent session teardown.
    streams.shutdown().await;
    if headers.contains_key(SESSION) {
        let _ = client
            .delete(&url)
            .headers(headers)
            .header(ACCEPT, "application/json, text/event-stream")
            .timeout(Duration::from_secs(2))
            .send()
            .await;
    }
    result
}

pub async fn run_stdio_bridge_from_env() -> Result<(), String> {
    run_stdio_bridge_with_io(
        env::var("WUWEI_MCP_URL").unwrap_or_default(),
        env::var("WUWEI_MCP_TOKEN").unwrap_or_default(),
        env::var("WUWEI_WORKSPACE_ID").unwrap_or_default(),
        BufReader::new(tokio::io::stdin()),
        tokio::io::stdout(),
    )
    .await
}

#[cfg(test)]
mod tests {
    use super::*;
    use axum::body::Body;
    use axum::http::{Method, Response};
    use axum::{Router, routing::any};
    use tokio::io::duplex;
    use tokio::net::TcpListener;
    use tokio::sync::mpsc;
    use tokio::time::timeout;

    const URL: &str = "http://127.0.0.1:12345/mcp/workspace";

    #[test]
    fn only_literal_local_endpoints_with_a_grant() {
        let valid = |s| validate_workspace_endpoint(s, Some("token"), Some("group"));
        assert_eq!(valid(URL).unwrap(), URL);
        for invalid in [
            "https://127.0.0.1:1/mcp/workspace",
            "http://localhost:1/mcp/workspace",
            "http://127.1:1/mcp/workspace",
            "http://127.0.0.1/mcp/workspace",
            "http://127.0.0.1:0/mcp/workspace",
            "http://127.0.0.1:65536/mcp/workspace",
            "http://127.0.0.1:+1/mcp/workspace",
            "http://127.0.0.1:1@localhost/mcp/workspace",
            "http://127.0.0.1:1/mcp/workspace/",
            "http://127.0.0.1:1/mcp/workspace?x",
            "http://127.0.0.1:1/mcp/workspace#x",
            "http://127.0.0.1:1/mcp/workspace\n",
        ] {
            assert!(valid(invalid).is_err(), "{invalid}");
        }
        for missing in [None, Some(""), Some(" ")] {
            assert!(validate_workspace_endpoint(URL, missing, Some("id")).is_err());
            assert!(validate_workspace_endpoint(URL, Some("token"), missing).is_err());
        }
        assert!(validate_workspace_endpoint(URL, Some("token\r\nx: y"), Some("id")).is_err());
    }

    type Request = (Method, HeaderMap, String);

    async fn mock() -> (String, mpsc::UnboundedReceiver<Request>) {
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let url = format!("http://{}/mcp/workspace", listener.local_addr().unwrap());
        let (tx, rx) = mpsc::unbounded_channel();
        let route = any(move |method: Method, headers: HeaderMap, body: String| {
            let tx = tx.clone();
            async move {
                let response = Response::builder();
                let result = if method == Method::GET {
                    let pieces = [
                        ":ping\r\nevent: message\r\ndata:   \r\nda",
                        "ta: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/",
                        "changed\"}\r\n\r\n",
                    ];
                    let stream = tokio_stream::iter(pieces.map(Ok::<_, std::io::Error>));
                    response
                        .header(CONTENT_TYPE, "text/event-stream")
                        .body(Body::from_stream(stream))
                } else if method == Method::DELETE {
                    response.status(204).body(Body::empty())
                } else {
                    let msg: Value = serde_json::from_str(&body).unwrap();
                    match msg["method"].as_str().unwrap() {
                        "initialize" => response.header(SESSION, "session").body(Body::from(
                            r#"{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}"#,
                        )),
                        "notifications/initialized" => response.status(202).body(Body::empty()),
                        "redirect" => response
                            .status(307)
                            .header("location", "/mcp/workspace")
                            .body(Body::empty()),
                        "refuse" => response.status(403).body(Body::from("private details")),
                        _ => response.body(Body::from(r#"{"id":2,"result":{}}"#)),
                    }
                };
                tx.send((method, headers, body)).unwrap();
                result.unwrap()
            }
        });
        let app = Router::new().route("/mcp/workspace", route);
        tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
        (url, rx)
    }

    #[tokio::test]
    async fn stateful_handshake_notifications_and_cleanup() {
        timeout(Duration::from_secs(5), async {
            let (url, mut requests) = mock().await;
            let (mut stdin, reader) = duplex(1024);
            let (writer, stdout) = duplex(1024);
            let mut lines = BufReader::new(stdout).lines();
            let bridge = tokio::spawn(run_stdio_bridge_with_io(
                url,
                "token".into(),
                "group".into(),
                BufReader::new(reader),
                writer,
            ));
            stdin
                .write_all(
                    br#"{"id":"test","method":"server/discover"}
{"id":1,"method":"initialize"}
{"method":"notifications/initialized"}
"#,
                )
                .await
                .unwrap();
            let parse = |s: String| serde_json::from_str::<Value>(&s).unwrap();
            assert_eq!(
                parse(lines.next_line().await.unwrap().unwrap()),
                json!({
                    "jsonrpc":"2.0", "id":"test", "error":{"code":-32601,"message":"Use initialize"}
                })
            );
            assert_eq!(parse(lines.next_line().await.unwrap().unwrap())["id"], 1);
            assert_eq!(
                parse(lines.next_line().await.unwrap().unwrap())["method"],
                "notifications/changed"
            );
            stdin
                .write_all(b"{\"id\":2,\"method\":\"tools/list\"}\n")
                .await
                .unwrap();
            assert_eq!(parse(lines.next_line().await.unwrap().unwrap())["id"], 2);
            drop(stdin);
            bridge.await.unwrap().unwrap();
            assert!(lines.next_line().await.unwrap().is_none());

            for (i, expected) in ["POST", "POST", "GET", "POST", "DELETE"].iter().enumerate() {
                let (method, headers, body) = requests.recv().await.unwrap();
                assert_eq!(method.as_str(), *expected);
                assert_eq!(headers[AUTHORIZATION], "Bearer token");
                assert_eq!(headers[CONTENT_TYPE], "application/json");
                if method == Method::GET {
                    assert_eq!(headers[ACCEPT], "text/event-stream");
                } else {
                    assert_eq!(headers[ACCEPT], "application/json, text/event-stream");
                }
                if i == 0 {
                    assert_eq!(parse(body)["method"], "initialize");
                    assert!(!headers.contains_key(SESSION));
                } else {
                    assert_eq!(headers[SESSION], "session");
                    assert_eq!(headers[VERSION], "2025-03-26");
                }
            }
            assert!(requests.try_recv().is_err());
        })
        .await
        .unwrap();
    }

    #[tokio::test]
    async fn session_is_deleted_even_on_errors_and_redirects_are_refused() {
        for (input, error) in [
            (r#"{"method":"refuse"}"#, "HTTP 403"),
            (r#"{"method":"redirect"}"#, "HTTP 307"),
            ("bad json", "Wuwei MCP bridge"),
        ] {
            let (url, mut requests) = mock().await;
            let messages = format!("{{\"method\":\"initialize\"}}\n{input}\n");
            let err = run_stdio_bridge_with_io(
                url,
                "token".into(),
                "id".into(),
                messages.as_bytes(),
                tokio::io::sink(),
            )
            .await
            .unwrap_err();
            assert!(err.contains(error), "{err}");
            assert!(!err.contains("private details"));
            assert_eq!(requests.try_recv().unwrap().0, Method::POST);
            if input.starts_with('{') {
                assert_eq!(requests.try_recv().unwrap().0, Method::POST);
            }
            let (method, headers, _) = requests.try_recv().unwrap();
            assert_eq!(method, Method::DELETE);
            assert_eq!(headers[SESSION], "session");
        }
    }

    #[tokio::test]
    async fn rejects_invalid_endpoint_before_reading_input() {
        let err = run_stdio_bridge_with_io(
            "http://localhost/".into(),
            "token".into(),
            "id".into(),
            &b"bad json"[..],
            tokio::io::sink(),
        )
        .await
        .unwrap_err();
        assert_eq!(err, UNAVAILABLE);
    }
}
