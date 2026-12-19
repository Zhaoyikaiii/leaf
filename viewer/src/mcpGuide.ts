const verifySession = '新开会话，发送验证提示词，确认 `describe_schema` 返回了当前知识库的规则。'

export const mcpClients = [
  {
    id: 'claude-code', label: 'Claude Code',
    steps: ['在终端运行上方命令注册当前知识库，或将 JSON 配置合并到 `~/.claude.json` 或项目的 `.mcp.json`。', verifySession],
  },
  {
    id: 'codex', label: 'Codex',
    steps: ['在终端运行上方命令注册当前知识库，或将 TOML 配置粘贴到 `~/.codex/config.toml`。', verifySession],
  },
  {
    id: 'cursor', label: 'Cursor',
    steps: [
      '将上方配置粘贴到 `~/.cursor/mcp.json` 或项目的 `.cursor/mcp.json`。',
      '在 Cursor 的 Settings → MCP 中刷新，确认 `wuwei` 已就绪。',
    ],
  },
  {
    id: 'claude-desktop', label: 'Claude Desktop',
    steps: [
      '在 Claude Desktop 的设置 → 开发者中选择「编辑配置」，将上方 JSON 合并到 `claude_desktop_config.json`。',
      '完全退出并重新打开 Claude Desktop，发送验证提示词确认连接成功。',
    ],
  },
  {
    id: 'generic', label: '通用 JSON',
    steps: [
      '复制上方配置，将 `wuwei` 加到客户端配置文件（如 `claude_desktop_config.json`）的 `mcpServers` 中。',
      '重启客户端，发送验证提示词确认连接成功。',
    ],
  },
] as const

export type McpPreset = typeof mcpClients[number]
export const mcpVerificationPrompt = '请先调用 Wuwei 的 describe_schema 概述当前知识库的规则，再调用 query_vault（{"mode":"graph_only","limit":5}）列出笔记的标题和路径。'

export function mcpArgs(root: string, model?: string) {
  return ['mcp', '-root', root, ...(model ? ['-model', model] : [])]
}

export function formatShellCommand(parts: readonly string[]) {
  return parts.map(part => {
    if (/^[A-Za-z0-9_./:@=-]+$/.test(part)) return part
    if (part.includes('\\')) {
      // Windows 保留路径分隔符，只在引号前（包括末尾的闭引号）加倍反斜杠。
      const escaped = part.replace(/(\\*)"/g, '$1$1\\"').replace(/\\+$/, '$&$&')
      return `"${escaped}"`
    }
    return `'${part.replaceAll("'", "'\\''")}'`
  }).join(' ')
}

type McpGuide =
  | {primaryKind: 'command'; primaryCode: string; altCode: string; altFormat: 'JSON' | 'TOML'}
  | {primaryKind: 'json'; primaryCode: string}

export function buildMcpGuide(client: McpPreset['id'], {cli, root, model}: {cli: string; root: string; model?: string}): McpGuide {
  const args = mcpArgs(root, model)
  const json = JSON.stringify({mcpServers: {wuwei: {command: cli, args}}}, null, 2)
  if (client === 'cursor' || client === 'claude-desktop' || client === 'generic') return {primaryKind: 'json', primaryCode: json}

  const codex = client === 'codex'
  return {
    primaryKind: 'command',
    primaryCode: formatShellCommand([codex ? 'codex' : 'claude', 'mcp', 'add', 'wuwei', '--', cli, ...args]),
    altCode: codex ? `[mcp_servers.wuwei]\ncommand = ${JSON.stringify(cli)}\nargs = ${JSON.stringify(args)}` : json,
    altFormat: codex ? 'TOML' : 'JSON',
  }
}
