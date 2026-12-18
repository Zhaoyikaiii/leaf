"""Wuwei's per-shell MCP launchers. Requires Python 3.8+, standard library only."""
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
URL = os.environ.get("WUWEI_MCP_URL", "")
NAME = "wuwei_workspace"
INSTRUCTIONS = ("Use only wuwei_workspace for Wuwei notes. Call inspect_workspace before "
                "each turn and read_note by exact path for current bodies. If unavailable, "
                "report it. Never use vault-wide tools as a fallback.")


def endpoint():
    match = re.fullmatch(r"http://127\.0\.0\.1:(\d+)/mcp/workspace", URL)
    if not match or not os.getenv("WUWEI_MCP_TOKEN") or not os.getenv("WUWEI_WORKSPACE_ID"):
        sys.exit("Wuwei workspace unavailable. Open a new workspace shell.")
    return int(match[1])


def rpc_bridge():
    """Forward stdio JSON-RPC to one authenticated local Streamable HTTP session."""
    port = endpoint()
    headers = {"Authorization": "Bearer " + os.environ["WUWEI_MCP_TOKEN"],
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
                    sys.exit("Wuwei workspace refused MCP connection (HTTP %s)." % res.status)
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


def codex_config(strict=False):
    path = Path(os.getenv("CODEX_HOME") or Path.home() / ".codex") / "config.toml"
    if not path.is_file():
        return {}
    raw = path.read_text(encoding="utf-8-sig")
    try:
        import tomllib
    except ImportError:
        if strict:
            sys.exit("Wuwei: custom Codex filters require Python 3.11+.")
        return {"mcp_servers": dict.fromkeys(re.findall(r"(?m)^\s*\[mcp_servers\.([\w-]+)\]", raw), {})}
    return tomllib.loads(raw)


def user_servers(name):
    if name == "codex":
        return codex_config().get("mcp_servers", {})
    if name == "claude":
        path = Path(os.getenv("CLAUDE_CONFIG_DIR") or Path.home()) / ".claude.json"
    else:
        path = Path.home() / ".gemini/config/mcp_config.json"
    if not path.is_file():
        return {}
    return json.loads(path.read_text(encoding="utf-8-sig")).get("mcpServers", {})


def vault_server(key, cfg):
    url = cfg.get("url") or cfg.get("serverUrl") or ""
    return (key.lower() in ("wuwei", "theforest", NAME) or
            Path(cfg.get("command") or "").stem.lower() == "wuwei" or
            (URL.endswith("/workspace") and url.rstrip("/") == URL[:-len("/workspace")]))


def local_skills(name):
    if name == "agy":
        return set()
    cwd = Path.cwd()
    if name == "codex":
        roots = [Path(os.getenv("CODEX_HOME") or Path.home() / ".codex") / "skills",
                 Path.home() / ".agents/skills"]
        # Without a repository boundary, only the working directory is a project root.
        bases = (cwd, *cwd.parents)
        depth = next((i for i, base in enumerate(bases) if (base / ".git").exists()), 0)
        roots.extend(base / ".agents/skills" for base in bases[:depth + 1])
    else:
        roots = [Path(os.getenv("CLAUDE_CONFIG_DIR") or Path.home() / ".claude") / "skills",
                 cwd / ".claude/skills"]
    result = set()
    for root in set(roots):
        for file in root.glob("*/SKILL.md"):
            if not file.is_file() or file.parent.name.startswith("."):
                continue
            key = file.parent.name
            if name == "codex":
                with file.open(encoding="utf-8-sig", errors="replace") as f:
                    head = f.read(4096).split("---", 2)
                if len(head) == 3:
                    match = re.search(r"(?m)^name:[ \t]*['\"]?([\w.:-]+)", head[1])
                    if match:
                        key = match[1]
            if re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.:-]{0,127}", key):
                result.add(key)
    return result


def catalog(kind):
    result = {}
    for name in ("codex", "claude", "agy"):
        servers = user_servers(name) if kind == "mcp" else {}
        result[name] = {
            "servers": sorted(key for key, cfg in servers.items() if not vault_server(key, cfg)
                              and re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_-]{0,127}", key)),
            "skills": sorted(local_skills(name)) if kind == "skill" else [],
        }
    print(json.dumps(result))


def denied_skills(name, rule):
    mode = rule.get("skills")
    names = set(rule.get("skill_names", []))
    if mode == "except":
        return sorted(names)
    if mode in ("only", "off"):
        return sorted(local_skills(name) - (names if mode == "only" else set()))
    return []


def codex_args(rule, workspace):
    opts = []
    config = codex_config(bool(rule.get("mcp") or rule.get("skills")))
    for key, cfg in config.get("mcp_servers", {}).items():
        if workspace and key == NAME:
            sys.exit("Wuwei: reserved Codex MCP name wuwei_workspace is already configured.")
        blocked = workspace and vault_server(key, cfg)
        if rule.get("mcp") == "only" and key not in rule.get("servers", []):
            blocked = True
        tools = rule.get("tools", {}).get(key)
        if tools and "enabled_tools" in cfg:
            tools = [t for t in tools if t in cfg["enabled_tools"]]
            blocked = blocked or not tools
        if blocked or tools:
            if not re.fullmatch(r"[\w-]+", key):
                sys.exit("Wuwei: unsupported global MCP server name.")
            value = "enabled=false" if blocked else "enabled_tools=" + json.dumps(tools)
            opts.extend(["-c", "mcp_servers." + key + "." + value])
    if workspace and rule.get("workspace") != "off":
        entry = '{url="' + URL + '",bearer_token_env_var="WUWEI_MCP_TOKEN",required=true}'
        opts.extend(["-c", "mcp_servers." + NAME + "=" + entry])
    deny = denied_skills("codex", rule)
    if deny:
        # CLI array overrides replace the entire value. Retain existing selectors.
        entries = []
        for cfg in config.get("skills", {}).get("config", []):
            selector = "path" if "path" in cfg else "name"
            entries.append("{" + selector + "=" + json.dumps(cfg[selector], ensure_ascii=False) +
                           ",enabled=" + json.dumps(cfg.get("enabled", True)) + "}")
        entries.extend('{name="' + key + '",enabled=false}' for key in deny)
        opts.extend(["-c", "skills.config=[" + ",".join(entries) + "]"])
    return opts


def selected_servers(name, rule, workspace):
    if rule.get("mcp") != "only" or not rule.get("servers"):
        return {}
    return {key: cfg for key, cfg in user_servers(name).items()
            if key in rule["servers"] and not (workspace and vault_server(key, cfg))}


def claude_args(rule, workspace, temp):
    extra = []
    if workspace or rule.get("mcp") == "only":
        servers = selected_servers("claude", rule, workspace)
        if workspace and rule.get("workspace") != "off":
            servers[NAME] = {"type": "http", "url": URL, "headers": {"Authorization": "Bearer ${WUWEI_MCP_TOKEN}"}}
            hint = INSTRUCTIONS
            if rule.get("workspace") == "metadata":
                hint = "Use inspect_workspace for metadata only. Do not read notes or use vault-wide tools."
            extra.extend(["--append-system-prompt", hint])
        extra.append("--strict-mcp-config")
        if servers:
            # Keep user-defined server settings out of the CLI argument list.
            config = Path(temp) / "mcp.json"
            config.write_text(json.dumps({"mcpServers": servers}), encoding="utf-8")
            extra.append("--mcp-config=" + str(config))
    if rule.get("skills") == "off":
        extra.append("--disable-slash-commands")
    else:
        deny = [f"Skill({key}{suffix})" for key in denied_skills("claude", rule) for suffix in ("", " *")]
        if deny:
            extra.extend(["--settings", json.dumps({"permissions": {"deny": deny}})])
    return extra


def link_directory(src, dst):
    if not src.is_dir():
        return
    if os.name != "nt":
        dst.symlink_to(src, target_is_directory=True)
    else:
        # A junction works without Developer Mode. No profile data is copied.
        subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
                        "$ErrorActionPreference='Stop'; New-Item -ItemType Junction "
                        "-Path $env:WUWEI_LINK_DST -Target $env:WUWEI_LINK_SRC | Out-Null"],
                       env={**os.environ, "WUWEI_LINK_DST": str(dst), "WUWEI_LINK_SRC": str(src)},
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


def antigravity(cmd, args, env, rule, workspace):
    # agy reads ~/.gemini/config/mcp_config.json, and its shared server
    # otherwise retains the environment of the first terminal to launch it.
    with tempfile.TemporaryDirectory(prefix="wuwei-agy-") as temp:
        base = Path(temp) / ".gemini"
        config = base / "config"
        config.mkdir(parents=True)
        original = Path.home() / ".gemini"
        for name in ("antigravity-cli", "antigravity"):
            link_directory(original / name, base / name)
        servers = selected_servers("agy", rule, workspace)
        if workspace and rule.get("workspace") != "off":
            servers[NAME] = {"command": sys.executable, "args": ["-I", str(Path(__file__).resolve()), "--stdio"]}
        mcp = {"mcpServers": servers}
        (config / "mcp_config.json").write_text(json.dumps(mcp), encoding="utf-8")
        env.update(HOME=temp, USERPROFILE=temp)
        if "--server" in args:
            sys.exit("Wuwei: agy shared servers cannot isolate workspace sessions.")
        if "--no-server" not in args:
            args = ["--no-server", *args]
        return run([*cmd, *args], env)


def launch(name, target, args):
    env = os.environ.copy()
    workspace = env.pop("WUWEI_CLI_MODE", "") != "standalone"
    rule = json.loads(env.pop("WUWEI_CLI_RULES", "{}")).get(name, {})
    if workspace and rule.get("workspace") != "off":
        endpoint()
    elif workspace:
        for key in ("WUWEI_MCP_URL", "WUWEI_MCP_TOKEN", "WUWEI_CONTEXT_URL"):
            env.pop(key, None)
    # Resolve the real program after the shell has loaded its own PATH.
    path = os.pathsep.join(p for p in os.get_exec_path() if p and Path(p).resolve() != HERE)
    binary = shutil.which(target or name, path=path)
    if not binary:
        sys.exit("Wuwei: " + name + " not found on PATH.")
    cmd = [binary]
    if os.name == "nt" and binary.lower().endswith((".cmd", ".bat", ".ps1")):
        # Bypass npm's cmd.exe re-parsing of quotes in JSON, TOML and prompts.
        package = {"codex": "@openai/codex/bin/codex.js",
                   "claude": "@anthropic-ai/claude-code/cli.js"}.get(name)
        script = Path(binary).parent / "node_modules" / (package or "")
        if not package or not script.is_file():
            sys.exit("Wuwei: unsupported CLI batch shim: " + binary)
        cmd = [shutil.which("node.exe", path=path) or "node.exe", str(script)]
    if name == "codex":
        extra = codex_args(rule, workspace)
    elif name == "claude":
        with tempfile.TemporaryDirectory(prefix="wuwei-claude-") as temp:
            extra = claude_args(rule, workspace, temp)
            return run([*cmd, *extra, *args], env)
    else:
        return antigravity(cmd, args, env, rule, workspace)
    if os.name != "nt":
        os.execve(cmd[0], [*cmd, *extra, *args], env)
    return run([*cmd, *extra, *args], env)


if __name__ == "__main__":
    if sys.argv[1] == "--catalog":
        catalog(sys.argv[2])
    elif sys.argv[1] == "--stdio":
        rpc_bridge()
    else:
        sys.exit(launch(sys.argv[1], sys.argv[2], sys.argv[3:]))
