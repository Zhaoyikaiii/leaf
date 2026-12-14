import {providerDetail, providerName} from './agentLabels'
import {tr} from './i18n.ts'
import {useEffect, useMemo, useRef, useState} from 'react'
import {Icon} from './Icon'
import {Reading} from './Reading'
import {copyText, errorText, type AgentProvider, type Document, type NoteLink} from './api'
import {useDesk} from './desk'
import type {GlobalNode} from './globalTypes'
import type {PermissionPolicy, ToolEvent} from './mygo'
import type {AgentCardState, AgentController, AgentMessage} from './useAgentCards'
import {HerdrScreen} from './HerdrScreen'

export const policyLabels = (): Record<PermissionPolicy, {short: string; label: string; hint: string}> => ({
  mcp: {short: tr('MCP 自动'), label: tr('Leaf MCP 自动放行'), hint: tr('自动同意已识别的 Leaf MCP 单次请求，其他请求需确认')},
  yolo: {short: 'YOLO', label: tr('YOLO 自动同意单次请求'), hint: tr('自动同意所有工具的单次权限请求，包括外部操作')},
  mcp_read: {short: tr('仅只读自动'), label: tr('仅 Leaf MCP 只读自动'), hint: tr('仅自动同意已识别的 Leaf 查询和阅读请求')},
  ask: {short: tr('逐次确认'), label: tr('全部逐次确认'), hint: tr('每次权限请求都在面板中询问确认')},
})
const notePrompts = () => [
  ['help', tr('通俗解释'), tr('用通俗的语言解释这篇笔记的背景、核心观点和关键结论，并说明其中的专业术语。')],
  ['layers', tr('分步讲解'), tr('从直觉和类比开始，分步骤讲解这篇笔记的关键机制。最后出两道小题帮我检验理解。')],
  ['network', tr('梳理关联'), tr('请用 inspect_graph 查看前置和关联笔记，梳理这篇笔记在知识库中的位置。')],
  ['list', tr('提炼待办'), tr('请提炼这篇笔记的核心结论、关键决策和待跟进事项。')],
]
const vaultPrompts = () => [
  ['search', tr('概览主题'), tr('先用 describe_schema 了解知识库结构，再帮我概览核心主题和孤立笔记。')],
  ['link', tr('检查双链'), tr('请检查当前打开的笔记，列出可以补充的双链和属性。')],
  ['list', tr('整理大纲'), tr('基于知识库里的现有笔记，整理一份导航大纲建议。')],
]

function resolveVaultNote(rawHref: string, labelText: string, vaultRoot: string, cards: Map<string, GlobalNode>): string | null {
  const rootNorm = vaultRoot.replace(/\\/g, '/').replace(/\/+$/, '')
  const check = (raw: string): string | null => {
    if (!raw) return null
    let s = raw.trim()
    if (/^file:\/\//i.test(s)) { s = s.replace(/^file:\/\//i, ''); try { s = decodeURIComponent(s) } catch {} }
    s = s.split('#')[0].split('?')[0].trim().replace(/:\d+(?::\d+)?$/, '')
    if (!s) return null
    const norm = s.replace(/\\/g, '/')
    if (rootNorm && norm.startsWith(rootNorm + '/')) {
      const rel = norm.slice(rootNorm.length + 1)
      if (cards.has(rel)) return rel
      if (!rel.endsWith('.md') && cards.has(rel + '.md')) return rel + '.md'
    }
    const clean = norm.replace(/^\.?\//, '').replace(/^\/+/, '')
    if (cards.has(clean)) return clean
    if (!clean.endsWith('.md') && cards.has(clean + '.md')) return clean + '.md'
    if (norm.startsWith('/')) for (const key of cards.keys()) if (norm.endsWith('/' + key)) return key
    return null
  }
  return check(rawHref) || check(labelText)
}

function agentMessageDoc(source: string, vaultRoot: string, cards: Map<string, GlobalNode>, sourcePath: string | null): Document {
  const links: NoteLink[] = [], addLink = (kind: string, raw: string, target: string) => links.push({kind, raw: raw.trim(), status: 'resolved', target})
  const transformed = source.split(/(`{3,}[\s\S]*?`{3,})/g).map((chunk, idx) => {
    if (idx % 2 === 1) return chunk
    for (const m of chunk.matchAll(/\[\[([^\]|\n]+)(?:\|[^\]\n]+)?\]\]/g)) {
      const raw = m[1].trim(), clean = raw.replace(/^\/+/, '').split('#')[0]
      let resolved = resolveVaultNote(clean, clean, vaultRoot, cards)
      if (!resolved) { const low = clean.toLowerCase(); for (const n of cards.values()) if (n.title.toLowerCase() === low || n.path.toLowerCase().endsWith('/' + low + '.md')) { resolved = n.path; break } }
      if (resolved) addLink('wikilink', raw, resolved)
    }
    for (const m of chunk.matchAll(/\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)/g)) {
      if (!/^(?:https?|mailto):/i.test(m[2])) { const resolved = resolveVaultNote(m[2], m[1], vaultRoot, cards); if (resolved) addLink('markdown', m[2], resolved) }
    }
    return chunk.replace(/`([^`\n]+\.md(?::\d+(?::\d+)?)?(?:#[^`\n]*)?)`/g, (whole, codeText: string) => {
      const resolved = resolveVaultNote(codeText, codeText, vaultRoot, cards)
      if (!resolved) return whole
      addLink('wikilink', '/' + resolved, resolved)
      return `[[/${resolved}|${codeText.replace(/[|\]]/g, '')}]]`
    })
  }).join('')
  return {path: sourcePath || 'AI.md', title: '', content: /^\uFEFF?---[ \t]*\r?\n/.test(transformed) ? '\n' + transformed : transformed, content_hash: '', links, headings: []}
}

function extractNotePaths(tool: ToolEvent, cards: Map<string, GlobalNode>): string[] {
  const found = new Set<string>(), add = (raw: string) => { const c = raw.trim().replace(/^\/+/, ''); cards.has(c) ? found.add(c) : !c.endsWith('.md') && cards.has(c + '.md') && found.add(c + '.md') }
  for (const loc of tool.locations || []) { add(loc); for (const key of cards.keys()) if (loc.endsWith('/' + key) || loc === key) found.add(key) }
  for (const m of ((tool.input || '') + '\n' + (tool.output || '')).match(/[^\s"'`<>|]+\.md/g) || []) add(m)
  return [...found].slice(0, 4)
}

function ToolCallRow({tool, cards, openNote}: {tool: ToolEvent; cards: Map<string, GlobalNode>; openNote: (path: string) => void}) {
  const [open, setOpen] = useState(false), paths = useMemo(() => extractNotePaths(tool, cards), [tool, cards])
  const done = tool.status === 'completed', failed = tool.status === 'failed' || tool.status === 'error'
  return (
    <div className="agent-tool" data-leaf={tool.is_leaf_mcp} data-status={tool.status || 'in_progress'}>
      <button type="button" className="agent-tool-head" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
        <span className="agent-tool-badge">{tool.is_leaf_mcp ? 'Leaf MCP' : tr('外部工具')}</span>
        <span className="agent-tool-title" title={tool.name || tool.title}>{tool.title || tool.name || tool.id}</span>
        <span className="agent-tool-state">{tool.status === 'cancelled' ? tr('已停止') : failed ? tr('失败') : done ? tr('完成') : tr('执行中…')}</span>
      </button>
      {paths.length > 0 && <div className="agent-tool-notes">{paths.map((p) => <button key={p} type="button" className="agent-note-chip" onClick={() => openNote(p)} title={tr('在画布打开 {0}', p)}><Icon name="file" /><span>{cards.get(p)?.title || p}</span></button>)}</div>}
      {open && (tool.input || tool.output) && <div className="agent-tool-detail">{tool.input && <div><small>{tr('输入')}</small><pre>{tool.input}</pre></div>}{tool.output && <div><small>{tr('输出')}</small><pre>{tool.output}</pre></div>}</div>}
    </div>
  )
}

function MessageItem({msg, vaultRoot, cards, sourcePath, providerLabel, openNote, onSaveNote}: {
  msg: AgentMessage; vaultRoot: string; cards: Map<string, GlobalNode>; sourcePath: string | null; providerLabel: string; openNote: (path: string) => void; onSaveNote: (msg: AgentMessage) => void
}) {
  const [copied, setCopied] = useState(false)
  const doc = useMemo(() => (msg.role === 'assistant' && msg.text ? agentMessageDoc(msg.text, vaultRoot, cards, sourcePath) : null), [msg.role, msg.text, vaultRoot, cards, sourcePath])
  if (msg.role === 'user') return <div className="agent-msg user"><div className="agent-bubble">{msg.text}</div></div>
  return (
    <div className="agent-msg assistant">
      {msg.thought && <details className="agent-thought"><summary>{tr('思考过程')}</summary><pre>{msg.thought}</pre></details>}
      {!!msg.tools?.length && <div className="agent-tools">{msg.tools.map((t) => <ToolCallRow key={t.id} tool={t} cards={cards} openNote={openNote} />)}</div>}
      {doc ? <div className="agent-markdown"><Reading doc={doc} open={openNote} /></div> : !msg.done && !msg.error ? <div className="agent-typing">{tr('正在处理…')}</div> : null}
      {msg.cancelled && <div className="agent-typing">{tr('已停止生成')}</div>}
      {msg.error && <div className="agent-inline-error" role="alert">{msg.error}</div>}
      {msg.done && msg.text.trim() && (
        <div className="agent-msg-actions">
          {msg.savedPath ? (
            <button type="button" className="agent-msg-btn saved" title={tr('在画布打开 {0}', msg.savedPath)} onClick={() => openNote(msg.savedPath!)}>
              <Icon name="check" /><span>{tr('已存为笔记 · {0}', cards.get(msg.savedPath)?.title || msg.savedPath.split('/').pop())}</span>
            </button>
          ) : (
            <button type="button" className="agent-msg-btn primary" title={sourcePath ? tr('保存为知识库笔记，可选与「{0}」建立关联', cards.get(sourcePath)?.title || sourcePath) : tr('保存为知识库笔记')} onClick={() => onSaveNote(msg)}>
              <Icon name="sparkles" /><span>{sourcePath ? tr('存为关联笔记') : tr('存为知识库笔记')}</span>
            </button>
          )}
          <button type="button" className="agent-msg-btn" title={tr('复制 {0} 回复原文', providerLabel)} onClick={() => { void copyText(msg.text); setCopied(true); setTimeout(() => setCopied(false), 1500) }}>
            <Icon name={copied ? 'check' : 'copy'} /><span>{copied ? tr('已复制') : tr('复制')}</span>
          </button>
        </div>
      )}
    </div>
  )
}

const fallbackProviders: AgentProvider[] = [
  {id: 'gemini', name: 'Gemini CLI', available: true, command: 'gemini', args: ['--acp'], runtime: 'acp'},
  {id: 'codex', name: 'Codex', available: true, command: 'codex-acp', args: [], runtime: 'acp'},
]
export function providerDisplayName(id: string, list: AgentProvider[]) {
  const provider = list.find((p) => p.id === id)
  if (provider) return providerName(provider)
  if (id === 'herdr:terminal') return tr('Herdr · 终端')
  if (id.startsWith('herdr:')) return providerName({id, name: 'Herdr · ' + id.slice(6)})
  return id === 'codex' ? 'Codex' : 'Gemini'
}

export function AgentCard({card, active, vaultRoot, controller, cards, activeNote, openNotes, openNote, openSettings}: {
  card: AgentCardState; active: boolean; vaultRoot: string; controller: AgentController; cards: Map<string, GlobalNode>; activeNote: string | null
  openNotes: string[]; openNote: (path: string) => void; openSettings: () => void
}) {
  const desk = useDesk(), [input, setInput] = useState(''), [saveError, setSaveError] = useState('')
  const feedRef = useRef<HTMLDivElement>(null), inputRef = useRef<HTMLTextAreaElement>(null)
  const list = controller.providers.length ? controller.providers : fallbackProviders
  const herdrProviders = list.filter((p) => p.runtime === 'herdr' || p.id.startsWith('herdr:')), acpProviders = list.filter((p) => p.runtime !== 'herdr' && !p.id.startsWith('herdr:'))
  const providerInfo = list.find((p) => p.id === card.provider), providerLabel = providerDisplayName(card.provider, list)
  const isHerdr = !!(card.terminal || card.runtime === 'herdr' || card.provider.startsWith('herdr:'))
  const terminals = useMemo(() => [...(controller.herdr?.terminals || [])].sort((a, b) => Number(!!b.in_vault) - Number(!!a.in_vault)), [controller.herdr?.terminals])
  const liveTerm = card.terminal ? terminals.find((t) => t.address === card.terminal) : undefined
  const isBlocked = isHerdr && !!card.terminal && (card.status === 'blocked' || liveTerm?.status === 'blocked')
  const policyDiffers = card.policy !== (controller.config.default_policy || 'mcp'), busy = !!card.turnId, contextPath = card.sourcePath || activeNote

  const viewing = isHerdr && !!card.terminal && !!card.sessionId && !!card.generation
  const source = card.sendContext && contextPath ? (cards.get(contextPath)?.title || contextPath) : ''
  const prompts = source ? notePrompts() : vaultPrompts()
  const policies = policyLabels()
  const locked = busy || card.policyPending || card.status === 'connecting'
  useEffect(() => {
    if (active && feedRef.current) feedRef.current.scrollTop = feedRef.current.scrollHeight
  }, [active, card.messages, card.permissions.length, isBlocked])
  useEffect(() => { if (active) inputRef.current?.focus({preventScroll: true}) }, [active, card.focusNonce])

  const submitPrompt = () => {
    if (!input.trim() || locked) return
    void controller.send(card.id, input, activeNote, openNotes)
    setInput('')
    inputRef.current?.focus()
  }
  const suggest = (text: string) => {
    setInput((draft) => draft ? draft + '\n' + text : text)
    inputRef.current?.focus()
  }
  const statusLabel = isBlocked ? tr('等待终端确认') : card.permissions.length ? tr('等待确认') : {
    connecting: isHerdr ? tr('正在连接 Herdr…') : tr('正在连接 ACP…'), running: tr('生成中…'), blocked: tr('等待终端确认'), cancelling: tr('正在停止…'),
    ready: card.mcpVerified ? tr('Leaf MCP 已调用') : isHerdr ? tr('Herdr 会话就绪') : tr('ACP 已连接'),
    error: tr('请求失败'), disconnected: tr('会话已断开'), idle: isHerdr ? tr('发送后接入 Herdr') : tr('发送后连接 ACP'),
  }[card.status]
  return (
    <section className="agent-session" aria-label={tr('AI 助手 · {0}', providerLabel)} hidden={!active}>
      <div className="agent-subbar">
        <div className="agent-status" title={card.error || statusLabel}><i data-state={isBlocked ? 'blocked' : card.status} /><span>{statusLabel}</span></div>
        {card.terminal ? (
          <div className="herdr-live-bar">
            <span className="herdr-badge" data-status={liveTerm?.status || card.status} title={liveTerm?.cwd || card.terminal}>{card.terminal}{liveTerm?.status ? ' · ' + liveTerm.status : ''}</span>
            {controller.herdr?.app_available !== false && (
              <>
                <button type="button" className="herdr-action-chip" title={tr('在 Herdr 中悬停预览该终端 (Peek)')} onClick={() => void controller.focusHerdr(card.id, card.terminal!, 'peek')}><Icon name="eye" /><span>{tr('预览')}</span></button>
                <button type="button" className="herdr-action-chip" title={tr('切换到 Herdr 打开该终端')} onClick={() => void controller.focusHerdr(card.id, card.terminal!, 'focus')}><Icon name="outgoing" /><span>{tr('打开 Herdr')}</span></button>
              </>
            )}
          </div>
        ) : controller.herdr?.available && terminals.length > 0 ? (
          <select className="herdr-attach-select" aria-label={tr('接入 Herdr 终端')} disabled={locked} value="" onFocus={() => void controller.refreshHerdr()}
            onChange={(e) => { const t = terminals.find((x) => x.address === e.target.value); if (t) void controller.attachTerminal(card.id, t) }}>
            <option value="">{tr('接入 Herdr 终端 ({0})…', terminals.length)}</option>
            {terminals.map((t) => <option key={t.address} value={t.address}>{t.in_vault ? '★ ' : ''}{[t.address, t.title || t.agent, t.cwd].filter(Boolean).join(' · ')}</option>)}
          </select>
        ) : null}
      </div>
      {viewing && active && (
        <HerdrScreen key={card.generation} id={card.id} generation={card.generation!} live={liveTerm}
          save={(body) => desk.saveAINote({body, sourcePath: card.messages.at(-1)?.sourcePath || card.sourcePath, provider: card.agentName || providerLabel})} />
      )}
      <div className={viewing ? 'agent-notices' : 'agent-feed'} ref={feedRef}>
        {viewing ? null : !card.messages.length ? (
          <div className="agent-empty">
            <div className="agent-empty-head">
              <Icon name={isHerdr ? 'terminal' : 'sparkles'} />
              <strong>{card.sendContext && card.selection ? tr('聊聊这段选文') : source ? tr('一起读这篇笔记') : tr('从知识库开始')}</strong>
              <p>{source || tr('搜索笔记、梳理关系，或直接提问。')}</p>
            </div>
            <div className="agent-starters">
              {prompts.map(([icon, label, text]) => <button key={label} type="button" className="agent-starter" onClick={() => suggest(text)}><Icon name={icon} />{label}</button>)}
            </div>
            {providerInfo && !providerInfo.available && (
              <div className="agent-provider-note" data-ok="false">
                <span>{providerDetail(providerInfo) || tr('当前 Agent 不可用')}</span>
                {providerInfo.install_hint && <code>{providerInfo.id === 'herdr:agy' ? tr('安装 Antigravity CLI (agy)') : providerInfo.install_hint}</code>}
                <button type="button" className="text-button" onClick={openSettings}>{tr('AI 设置')}</button>
              </div>
            )}
          </div>
        ) : card.messages.map((m) => (
          <MessageItem key={m.id} msg={m} vaultRoot={vaultRoot} cards={cards} sourcePath={m.sourcePath || null} providerLabel={providerLabel} openNote={openNote}
            onSaveNote={(targetMsg) => desk.saveAINote({body: targetMsg.text, sourcePath: targetMsg.sourcePath, provider: card.agentName || providerLabel, onSaved: (savedPath) => { controller.markSaved(card.id, targetMsg.id, savedPath) }})} />
        ))}
        {controller.configError && <div className="agent-inline-error" role="alert">{controller.configError}</div>}
        {saveError && <div className="agent-inline-error" role="alert">{saveError}</div>}
        {card.error && (viewing || card.error !== card.messages.at(-1)?.error) && <div className="agent-inline-error" role="alert">{card.error}</div>}
        {isBlocked && card.terminal && (
          <div className="agent-permission herdr-blocked" role="alert">
            <div className="agent-perm-head"><span className="agent-tool-badge">{tr('Herdr 终端等待输入 · {0}', card.terminal)}</span><strong>{tr('终端正在等待交互确认')}</strong></div>
            <div className="agent-perm-actions">
              <button type="button" className="plain-button" onClick={() => void controller.sendHerdrKeys(card.id, card.terminal!, ['up'])}>{tr('上一项 ↑')}</button>
              <button type="button" className="plain-button" onClick={() => void controller.sendHerdrKeys(card.id, card.terminal!, ['down'])}>{tr('下一项 ↓')}</button>
              <button type="button" className="primary-button" onClick={() => void controller.sendHerdrKeys(card.id, card.terminal!, ['enter'])}>{tr('确认 Enter')}</button>
              <button type="button" className="plain-button" onClick={() => void controller.sendHerdrKeys(card.id, card.terminal!, ['y', 'enter'])}>{tr('确认 y')}</button>
              <button type="button" className="plain-button" onClick={() => void controller.sendHerdrKeys(card.id, card.terminal!, ['esc'])}>{tr('取消 Esc')}</button>
              <button type="button" className="agent-yolo-quick" onClick={() => void controller.focusHerdr(card.id, card.terminal!, 'focus')}>{tr('切到 Herdr 处理')}</button>
            </div>
          </div>
        )}
        {card.permissions.map((perm) => (
          <div className="agent-permission" key={perm.request_id} data-leaf={perm.is_leaf_mcp}>
            <div className="agent-perm-head"><span className="agent-tool-badge">{perm.is_leaf_mcp ? tr('Leaf MCP 权限') : tr('外部操作确认')}</span><strong>{perm.title || perm.tool_name}</strong></div>
            {perm.input && <pre className="agent-perm-input">{perm.input}</pre>}
            <div className="agent-perm-actions">
              {perm.options.map((opt) => <button key={opt.optionId} type="button" className={opt.kind.startsWith('allow') ? 'primary-button' : 'plain-button'} onClick={() => controller.respondPermission(card.id, perm.request_id, opt.optionId)}>{opt.name}</button>)}
              <button type="button" className="agent-yolo-quick" disabled={card.policyPending || card.policy === 'yolo'} onClick={() => controller.setPolicy(card.id, 'yolo')}>{tr('本会话开启 YOLO')}</button>
            </div>
          </div>
        ))}
      </div>

      <form className="agent-composer" onSubmit={(e) => { e.preventDefault(); submitPrompt() }}>
        {card.sendContext && card.selection && <div className="agent-quote">
          <span title={card.selection}>{card.selection}</span>
          <button type="button" className="text-button" onClick={() => suggest(tr('请结合笔记上下文解释这段选文。'))}>{tr('解释选文')}</button>
          <button type="button" className="icon-button" aria-label={tr('移除选文')} onClick={() => controller.change(card.id, {selection: undefined})}><Icon name="close" /></button>
        </div>}
        <div className="agent-composer-box">
          <div className="agent-context">
            <label className="agent-context-toggle" title={card.sourcePath ? tr('随提问附加这篇笔记的路径和已选文字') : tr('随提问附加当前画布中的笔记路径')}>
              <input type="checkbox" checked={card.sendContext} onChange={(e) => controller.change(card.id, {sendContext: e.target.checked})} />
              <span>{card.sourcePath ? tr('引用笔记') : tr('画布上下文')}</span>
            </label>
            {source && contextPath && <button type="button" className="agent-source" title={contextPath} onClick={() => openNote(contextPath)}><Icon name="file" /><span>{source}</span></button>}
            {card.sendContext && !card.sourcePath && openNotes.length > 1 && <span>{tr('{0} 篇', Math.min(openNotes.length, 12))}</span>}
          </div>
          <textarea ref={inputRef} rows={2} aria-label={tr('提问')} placeholder={viewing ? tr('发送到 {0}…', card.terminal) : source ? tr('问问这篇笔记…') : tr('有什么想问的？')}
            value={input} onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && e.keyCode !== 229) { e.preventDefault(); submitPrompt() } }} />
          <div className="agent-toolbar">
            <select className="agent-select provider" aria-label={tr('选择 AI Agent')} disabled={locked} value={card.provider} onChange={(e) => controller.switchProvider(card.id, e.target.value)}>
              {!list.some((p) => p.id === card.provider) && <option value={card.provider}>{providerLabel}</option>}
              {herdrProviders.length > 0 && <optgroup label={tr('Herdr 持久终端')}>{herdrProviders.map((p) => <option key={p.id} value={p.id}>{providerName(p)}{!p.available ? tr(' (未安装)') : ''}</option>)}</optgroup>}
              <optgroup label={herdrProviders.length ? tr('ACP 直连') : 'AI Agent'}>{acpProviders.map((p) => <option key={p.id} value={p.id}>{providerName(p)}{!p.available ? tr(' (未安装)') : ''}</option>)}</optgroup>
            </select>
            {!isHerdr && (
              <select className="agent-select policy" data-yolo={card.policy === 'yolo'} aria-label={tr('权限策略')} disabled={card.policyPending || card.status === 'cancelling'}
                title={policies[card.policy].hint} value={card.policy} onChange={(e) => controller.setPolicy(card.id, e.target.value as PermissionPolicy)}>
                {(Object.entries(policies) as [PermissionPolicy, {short: string}][]).map(([v, m]) => <option key={v} value={v}>{m.short}</option>)}
              </select>
            )}
            {!isHerdr && policyDiffers && (
              <button type="button" className="agent-default-btn" title={tr('将「{0}」设为默认', policies[card.policy].label)} disabled={card.policyPending}
                onClick={async () => { setSaveError(''); try { await controller.saveDefaultPolicy(card.policy) } catch (e) { setSaveError(tr('默认权限保存失败 · {0}', errorText(e))) } }}>{tr('设为默认')}</button>
            )}
            {busy ? <button type="button" className="agent-stop-btn" title={tr('停止生成')} aria-label={tr('停止生成')} disabled={card.status === 'cancelling'} onClick={() => controller.cancel(card.id)}><Icon name="stop" /></button>
              : <button type="submit" className="primary-button agent-send-btn" disabled={!input.trim() || locked} title={tr('Enter 发送，Shift + Enter 换行')} aria-label={tr('发送')}><Icon name="arrowUp" /></button>}
          </div>
        </div>
      </form>
    </section>
  )
}
