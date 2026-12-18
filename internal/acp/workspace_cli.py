"""Leaf's per-shell MCP launchers. Requires Python 3.8+, standard library only."""
import contextlib
import http.client
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import threading

HERE = Path(__file__).resolve().parent
URL = os.environ.get("LEAF_MCP_URL", "")
NAME = "leaf_workspace"
INSTRUCTIONS = ("Use only leaf_workspace for Leaf notes. Call inspect_workspace before "
                "each turn and read_note by exact path for current bodies. If unavailable, "
                "report it. Never use vault-wide tools as a fallback.")


def endpoint():
    match = re.fullmatch(r"http://127\.0\.0\.1:(\d+)/mcp/workspace", URL)
    if not match or not os.getenv("LEAF_MCP_TOKEN") or not os.getenv("LEAF_WORKSPACE_ID"):
        sys.exit("Leaf workspace unavailable. Open a new workspace shell.")
    return int(match[1])


def rpc_bridge():
    """Forward stdio JSON-RPC to one authenticated local Streamable HTTP session."""
    port = endpoint()
    headers = {"Authorization": "Bearer " + os.environ["LEAF_MCP_TOKEN"],
               "Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
    lock = threading.Lock()

    def send(msg):
        with lock:
            print(json.dumps(msg, separators=(",", ":")), flush=True)

    def notifications():
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=None)
        try:
            conn.request("GET", "/mcp/workspace", headers={**headers, "Accept": "text/event-stream"})
            res = conn.getresponse()
            if res.status == 200:
                for line in res:
                    if line.startswith(b"data:") and line[5:].strip():
                        send(json.loads(line[5:]))
        except (OSError, ValueError, http.client.HTTPException):
            pass
        finally:
            conn.close()

    try:
        for line in sys.stdin.buffer:
            msg = json.loads(line)
            # This bridge uses the stateful MCP handshake and a dedicated
            # notification stream. Negotiate that mode with newer clients.
            if msg.get("method") == "server/discover":
                send({"jsonrpc": "2.0", "id": msg["id"],
                      "error": {"code": -32601, "message": "Use initialize"}})
                continue
            conn = http.client.HTTPConnection("127.0.0.1", port, timeout=30)
            try:
                conn.request("POST", "/mcp/workspace", line.strip(), headers)
                res = conn.getresponse()
                if res.status not in (200, 202):
                    sys.exit("Leaf workspace refused MCP connection (HTTP %s)." % res.status)
                body = res.read()
                if msg.get("method") == "initialize":
                    headers["Mcp-Session-Id"] = res.getheader("Mcp-Session-Id")
                    headers["MCP-Protocol-Version"] = json.loads(body)["result"]["protocolVersion"]
                if body:
                    send(json.loads(body))
                if msg.get("method") == "notifications/initialized":
                    threading.Thread(target=notifications, daemon=True).start()
            finally:
                conn.close()
    finally:
        if headers.get("Mcp-Session-Id"):
            with contextlib.suppress(OSError, http.client.HTTPException):
                conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
                conn.request("DELETE", "/mcp/workspace", headers=headers)
                conn.close()


def codex_args():
    # Codex merges overrides into named servers. Disable only existing full-vault
    # Leaf entries. Setting enabled=false for an absent server is invalid TOML config.
    opts = []
    config = Path(os.getenv("CODEX_HOME") or Path.home() / ".codex") / "config.toml"
    if config.is_file():
        raw = config.read_text(encoding="utf-8-sig")
        try:
            import tomllib
            servers = tomllib.loads(raw).get("mcp_servers", {})
        except ImportError:  # Python 3.8 through 3.10
            servers = dict.fromkeys(re.findall(r"(?m)^\s*\[mcp_servers\.([\w-]+)\]", raw), {})
        for key, cfg in servers.items():
            if key == NAME:
                sys.exit("Leaf: reserved Codex MCP name leaf_workspace is already configured.")
            if (key.lower() in ("leaf", "theforest") or
                    Path(cfg.get("command", "")).stem.lower() == "leaf" or
                    cfg.get("url", "").rstrip("/") == URL[:-len("/workspace")]):
                if not re.fullmatch(r"[\w-]+", key):
                    sys.exit("Leaf: unsupported global MCP server name.")
                opts.extend(["-c", "mcp_servers." + key + ".enabled=false"])
    entry = '{url="' + URL + '",bearer_token_env_var="LEAF_MCP_TOKEN",required=true}'
    return opts + ["-c", "mcp_servers." + NAME + "=" + entry]


def link_directory(src, dst):
    if not src.is_dir():
        return
    if os.name != "nt":
        dst.symlink_to(src, target_is_directory=True)
    else:
        # A junction works without Developer Mode. No profile data is copied.
        subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
                        "$ErrorActionPreference='Stop'; New-Item -ItemType Junction "
                        "-Path $env:LEAF_LINK_DST -Target $env:LEAF_LINK_SRC | Out-Null"],
                       env={**os.environ, "LEAF_LINK_DST": str(dst), "LEAF_LINK_SRC": str(src)},
                       check=True)


def run(cmd, env):
    child = subprocess.Popen(cmd, env=env)
    # The terminal sends Ctrl+C to the child as well. Let its interactive UI
    # handle it without destroying the temporary config on the first interrupt.
    while True:
        try:
            return child.wait()
        except KeyboardInterrupt:
            continue


def antigravity(cmd, args, env):
    # agy reads ~/.gemini/config/mcp_config.json, and its shared server
    # otherwise retains the environment of the first terminal to launch it.
    with tempfile.TemporaryDirectory(prefix="leaf-agy-") as temp:
        base = Path(temp) / ".gemini"
        config = base / "config"
        config.mkdir(parents=True)
        original = Path.home() / ".gemini"
        for name in ("antigravity-cli", "antigravity"):
            link_directory(original / name, base / name)
        mcp = {"mcpServers": {NAME: {"command": sys.executable,
                                     "args": ["-I", str(Path(__file__).resolve()), "--stdio"]}}}
        (config / "mcp_config.json").write_text(json.dumps(mcp), encoding="utf-8")
        env.update(HOME=temp, USERPROFILE=temp)
        if "--server" in args:
            sys.exit("Leaf: agy shared servers cannot isolate workspace sessions.")
        if "--no-server" not in args:
            args = ["--no-server", *args]
        return run([*cmd, *args], env)


def launch(name, target, args):
    endpoint()
    env = os.environ.copy()
    # Resolve the real program after the shell has loaded its own PATH.
    path = os.pathsep.join(p for p in os.get_exec_path() if p and Path(p).resolve() != HERE)
    binary = shutil.which(target or name, path=path)
    if not binary:
        sys.exit("Leaf: " + name + " not found on PATH.")
    cmd = [binary]
    if os.name == "nt" and binary.lower().endswith((".cmd", ".bat", ".ps1")):
        # Bypass npm's cmd.exe re-parsing of quotes in JSON, TOML and prompts.
        package = {"codex": "@openai/codex/bin/codex.js",
                   "claude": "@anthropic-ai/claude-code/cli.js"}.get(name)
        script = Path(binary).parent / "node_modules" / (package or "")
        if not package or not script.is_file():
            sys.exit("Leaf: unsupported CLI batch shim: " + binary)
        cmd = [shutil.which("node.exe", path=path) or "node.exe", str(script)]
    if name == "codex":
        extra = codex_args()
    elif name == "claude":
        server = {"type": "http", "url": URL, "headers": {"Authorization": "Bearer ${LEAF_MCP_TOKEN}"}}
        extra = ["--strict-mcp-config", "--mcp-config=" + json.dumps({"mcpServers": {NAME: server}}),
                 "--append-system-prompt", INSTRUCTIONS]
    else:
        return antigravity(cmd, args, env)
    if os.name != "nt":
        os.execve(cmd[0], [*cmd, *extra, *args], env)
    return run([*cmd, *extra, *args], env)


if __name__ == "__main__":
    if sys.argv[1] == "--stdio":
        rpc_bridge()
    else:
        sys.exit(launch(sys.argv[1], sys.argv[2], sys.argv[3:]))
