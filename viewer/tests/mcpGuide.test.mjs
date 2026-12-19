import assert from 'node:assert/strict'
import test from 'node:test'
import {setLanguage, tr} from '../src/i18n.ts'
import {buildMcpGuide, formatShellCommand, mcpArgs, mcpClients, mcpVerificationPrompt} from '../src/mcpGuide.ts'

test('mcpArgs keeps raw paths and only includes a configured model', () => {
  // 配置文件使用原始路径，空模型不应留下孤立的 -model。
  const root = '/notes/My Vault'
  for (const [model, expected] of [
    [undefined, ['mcp', '-root', root]],
    ['', ['mcp', '-root', root]],
    ['/models/BGE small', ['mcp', '-root', root, '-model', '/models/BGE small']],
  ]) {
    assert.deepEqual(mcpArgs(root, model), expected)
  }
})

test('formatShellCommand quotes each argument for the terminal', () => {
  const cases = [
    // POSIX 安全字符原样保留。空格和单引号不能把同一路径拆成多个参数。
    [['./bin/wuwei', 'mcp', '-root', '/a_B-1.2/:@='], './bin/wuwei mcp -root /a_B-1.2/:@='],
    [['/My Apps/wuwei', '-root', "/Users/O'Brien/My Notes"], String.raw`'/My Apps/wuwei' -root '/Users/O'\''Brien/My Notes'`],
    [['wuwei', '', '$HOME/笔记'], "wuwei '' '$HOME/笔记'"],
    // Windows 盘符和共享目录用双引号包裹，保留路径分隔符并转义内嵌引号和末尾反斜杠。
    [[String.raw`C:\Program Files\Wuwei.exe`, '-root', String.raw`D:\My Notes`], String.raw`"C:\Program Files\Wuwei.exe" -root "D:\My Notes"`],
    [[String.raw`\\server\Shared Notes`], String.raw`"\\server\Shared Notes"`],
    [[String.raw`C:\My "Notes"`, 'D:\\'], String.raw`"C:\My \"Notes\"" "D:\\"`],
  ]
  for (const [parts, expected] of cases) assert.equal(formatShellCommand(parts), expected)
})

test('buildMcpGuide supplies the matching command and configuration for each client', () => {
  // 命令需要终端转义，JSON 和 TOML 则必须还原为相同的可执行文件和参数。
  const input = {cli: '/My Apps/wuwei', root: '/notes/CS329Z', model: '/models/BGE small'}
  const args = ['mcp', '-root', input.root, '-model', input.model]
  const json = JSON.stringify({mcpServers: {wuwei: {command: input.cli, args}}}, null, 2)
  const toml = '[mcp_servers.wuwei]\ncommand = "/My Apps/wuwei"\nargs = ["mcp","-root","/notes/CS329Z","-model","/models/BGE small"]'
  const command = "mcp add wuwei -- '/My Apps/wuwei' mcp -root /notes/CS329Z -model '/models/BGE small'"
  const cases = [
    ['claude-code', {primaryKind: 'command', primaryCode: 'claude ' + command, altCode: json, altFormat: 'JSON'}],
    ['codex', {primaryKind: 'command', primaryCode: 'codex ' + command, altCode: toml, altFormat: 'TOML'}],
    // 仅使用 JSON 的客户端不提供重复的备用配置。
    ['cursor', {primaryKind: 'json', primaryCode: json}],
    ['claude-desktop', {primaryKind: 'json', primaryCode: json}],
    ['generic', {primaryKind: 'json', primaryCode: json}],
  ]
  assert.deepEqual(mcpClients.map(c => c.id), cases.map(([id]) => id))
  const desktop = mcpClients.find(c => c.id === 'claude-desktop')
  assert.equal(desktop.label, 'Claude Desktop')
  assert.match(desktop.steps[0], /claude_desktop_config\.json/)
  for (const [id, expected] of cases) assert.deepEqual(buildMcpGuide(id, input), expected, id)
})

test('MCP instructions and verification prompt follow the current language', () => {
  // 切换语言后再生成提示词，工具调用顺序和查询参数保持不变。
  for (const locale of ['en', 'zh-CN']) {
    setLanguage(locale)
    const prompt = tr(mcpVerificationPrompt)
    assert.match(prompt, /describe_schema.*query_vault.*"mode":"graph_only","limit":5/)
    assert.equal(/\p{Script=Han}/u.test(prompt), locale === 'zh-CN')
    for (const client of mcpClients) {
      assert.equal(client.steps.length, 2)
      for (const step of client.steps) assert.equal(/\p{Script=Han}/u.test(tr(step)), locale === 'zh-CN', step)
    }
  }
})
