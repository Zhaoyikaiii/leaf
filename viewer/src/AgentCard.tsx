import {useEffect, useMemo, useRef, useState, type PointerEvent} from 'react'
import DOMPurify from 'dompurify'
import {marked} from 'marked'
import {Icon} from './Icon'
import {CodeBlock} from './Rich'
import {errorText} from './api'
import {useDesk} from './desk'
import type {GlobalNode} from './globalTypes'
import type {PermissionPolicy, ToolEvent} from './mygo'
import type {AgentCardState, AgentController, AgentMessage} from './useAgentCards'
import './agentCard.css'

export const POLICY_LABELS: Record<PermissionPolicy, {short: string; label: string; hint: string}> = {
  mcp: {
    short: 'MCP 自动',
    label: 'Leaf MCP 自动放行',
    hint: '自动同意已识别的 Leaf MCP 单次请求，其他请求需确认',
  },
  yolo: {
    short: 'YOLO',
    label: 'YOLO 自动同意单次请求',
    hint: '自动同意所有工具的单次权限请求，包括外部操作',
  },
  mcp_read: {
    short: '仅只读自动',
    label: '仅 Leaf MCP 只读自动',
    hint: '仅自动同意已识别的 Leaf 查询和阅读请求',
  },
  ask: {
    short: '逐次确认',
    label: '全部逐次确认',
    hint: '每次权限请求都在卡片内询问确认',
  },
}

const STARTER_PROMPTS = [
  '先用 describe_schema 了解当前知识库结构，再帮我概览核心主题和孤立笔记',
  '帮我检查当前打开的笔记，补充合理的双链和 frontmatter 属性',
  '基于知识库里的现有笔记，整理一份结构化的导航大纲（MOC）建议',
]

function extractNotePaths(tool: ToolEvent, cards: Map<string, GlobalNode>): string[] {
  const found = new Set<string>()
  const addIfKnown = (raw: string) => {
    const clean = raw.trim().replace(/^\/+/, '')
    if (cards.has(clean)) found.add(clean)
    else if (!clean.endsWith('.md') && cards.has(clean + '.md')) found.add(clean + '.md')
  }
  for (const loc of tool.locations || []) {
    addIfKnown(loc)
    for (const key of cards.keys()) {
      if (loc.endsWith('/' + key) || loc === key) found.add(key)
    }
  }
  const text = (tool.input || '') + '\n' + (tool.output || '')
  const mdMatches = text.match(/[^\s"'`<>|]+\.md/g)
  if (mdMatches) {
    for (const m of mdMatches) addIfKnown(m)
  }
  return [...found].slice(0, 4)
}

function resolveVaultNote(
  rawHref: string,
  labelText: string,
  vaultRoot: string,
  cards: Map<string, GlobalNode>
): string | null {
  const tryCandidate = (raw: string): string | null => {
    if (!raw) return null
    let s = raw.trim()
    if (s.startsWith('leaf-note:')) {
      try {
        s = decodeURIComponent(s.slice('leaf-note:'.length))
      } catch {
        s = s.slice('leaf-note:'.length)
      }
    } else if (/^file:\/\//i.test(s)) {
      s = s.replace(/^file:\/\//i, '')
      try {
        s = decodeURIComponent(s)
      } catch {
        /* keep raw */
      }
    }
    // Strip URL fragment (#L10-L20, #heading) and query string.
    s = s.split('#')[0].split('?')[0].trim()
    // Strip trailing :line or :line:col (e.g. README.md:12).
    s = s.replace(/:\d+(?::\d+)?$/, '')
    if (!s) return null

    // Strip vaultRoot prefix if this is an absolute filesystem path.
    const rootNorm = vaultRoot.replace(/\\/g, '/').replace(/\/+$/, '')
    const norm = s.replace(/\\/g, '/')
    if (rootNorm && norm.startsWith(rootNorm + '/')) {
      const rel = norm.slice(rootNorm.length + 1)
      if (cards.has(rel)) return rel
      if (!rel.endsWith('.md') && cards.has(rel + '.md')) return rel + '.md'
    }

    const clean = norm.replace(/^\.?\//, '')
    if (cards.has(clean)) return clean
    if (!clean.endsWith('.md') && cards.has(clean + '.md')) return clean + '.md'

    // Match by suffix if absolute path had symlinks or different mount prefix.
    if (norm.startsWith('/')) {
      for (const key of cards.keys()) {
        if (norm.endsWith('/' + key)) return key
      }
    }
    return null
  }

  return tryCandidate(rawHref) || tryCandidate(labelText)
}

function renderMarkdownHTML(source: string, vaultRoot: string, cards: Map<string, GlobalNode>) {
  // 1. Rewrite [[/Path.md]] or [[Title]] into clickable leaf-note links.
  let linked = source.replace(/\[\[([^\]|\n]+)(?:\|([^\]\n]+))?\]\]/g, (whole, rawTarget: string, alias?: string) => {
    const clean = rawTarget.trim().replace(/^\/+/, '').split('#')[0]
    let resolved = cards.has(clean) ? clean : cards.has(clean + '.md') ? clean + '.md' : ''
    if (!resolved) {
      const lower = clean.toLowerCase()
      for (const n of cards.values()) {
        if (n.title.toLowerCase() === lower || n.path.toLowerCase().endsWith('/' + lower + '.md')) {
          resolved = n.path
          break
        }
      }
    }
    if (!resolved) return whole
    const label = (alias || clean.replace(/\.md$/i, '')).replace(/[\[\]]/g, '')
    return `[${label}](leaf-note:${encodeURIComponent(resolved)})`
  })

  // 2. Rewrite Markdown links pointing at local vault notes (file://, absolute, or vault-relative)
  //    into leaf-note: links before sanitization so DOMPurify never strips file:// hrefs.
  linked = linked.replace(/\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)/g, (whole, text: string, href: string) => {
    if (/^https?:\/\//i.test(href) || /^mailto:/i.test(href) || href.startsWith('leaf-note:')) return whole
    const resolved = resolveVaultNote(href, text, vaultRoot, cards)
    if (!resolved) return whole
    return `[${text}](leaf-note:${encodeURIComponent(resolved)})`
  })

  // 3. Turn inline code references like `projects/kanban.md` matching a vault note into clickable links.
  linked = linked.replace(/`([^`\n]+\.md(?:#[^`\n]*)?)`/g, (whole, codeText: string) => {
    const resolved = resolveVaultNote(codeText, codeText, vaultRoot, cards)
    if (!resolved) return whole
    return `[${codeText}](leaf-note:${encodeURIComponent(resolved)})`
  })

  const rawHtml = marked.parse(linked, {gfm: true, breaks: true, async: false})
  return DOMPurify.sanitize(typeof rawHtml === 'string' ? rawHtml : '', {
    // Rendering a reply should never load a remote resource on its own.
    ALLOWED_TAGS: ['p', 'br', 'hr', 'strong', 'em', 'del', 'a', 'blockquote', 'pre', 'code', 'ul', 'ol', 'li',
      'table', 'thead', 'tbody', 'tr', 'th', 'td', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'sup', 'sub'],
    ALLOWED_ATTR: ['href', 'title', 'start', 'class'],
    ALLOWED_URI_REGEXP: /^(?:(?:https?|mailto|leaf-note):|[^a-z]|[a-z+.-]+(?:[^a-z+.:-]|$))/i,
  })
}

function ToolCallRow({
  tool,
  cards,
  openNote,
}: {
  tool: ToolEvent
  cards: Map<string, GlobalNode>
  openNote: (path: string) => void
}) {
  const [open, setOpen] = useState(false)
  const paths = useMemo(() => extractNotePaths(tool, cards), [tool, cards])
  const done = tool.status === 'completed'
  const failed = tool.status === 'failed' || tool.status === 'error'
  return (
    <div className="agent-tool" data-leaf={tool.is_leaf_mcp} data-status={tool.status || 'in_progress'}>
      <button type="button" className="agent-tool-head" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
        <span className="agent-tool-badge">{tool.is_leaf_mcp ? 'Leaf MCP' : '外部工具'}</span>
        <span className="agent-tool-title" title={tool.name || tool.title}>
          {tool.title || tool.name || tool.id}
        </span>
        <span className="agent-tool-state">
          {tool.status === 'cancelled' ? '已停止' : failed ? '失败' : done ? '完成' : '执行中…'}
        </span>
      </button>
      {paths.length > 0 && (
        <div className="agent-tool-notes">
          {paths.map((p) => (
            <button key={p} type="button" className="agent-note-chip" onClick={() => openNote(p)} title={'在画布打开 ' + p}>
              <Icon name="file" />
              <span>{cards.get(p)?.title || p}</span>
            </button>
          ))}
        </div>
      )}
      {open && (tool.input || tool.output) && (
        <div className="agent-tool-detail">
          {tool.input && (
            <div>
              <small>输入</small>
              <pre>{tool.input}</pre>
            </div>
          )}
          {tool.output && (
            <div>
              <small>输出</small>
              <pre>{tool.output}</pre>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

type MarkdownSegment = {type: 'markdown'; content: string} | {type: 'mermaid'; code: string}

function splitMermaidSegments(source: string): MarkdownSegment[] {
  const segments: MarkdownSegment[] = []
  const pattern = /```mermaid[ \t]*\r?\n([\s\S]*?)```/gi
  let lastIndex = 0
  let match: RegExpExecArray | null
  while ((match = pattern.exec(source)) !== null) {
    if (match.index > lastIndex) {
      const text = source.slice(lastIndex, match.index)
      if (text.trim()) segments.push({type: 'markdown', content: text})
    }
    const code = match[1].trim()
    if (code) segments.push({type: 'mermaid', code})
    lastIndex = match.index + match[0].length
  }
  if (lastIndex < source.length) {
    const tail = source.slice(lastIndex)
    if (tail.trim()) segments.push({type: 'markdown', content: tail})
  }
  return segments
}

function MermaidBlock({code}: {code: string}) {
  const [showSource, setShowSource] = useState(false)
  const [copied, setCopied] = useState(false)
  return (
    <div className="agent-mermaid">
      <div className="agent-mermaid-bar">
        <span>Mermaid 图表</span>
        <div className="agent-mermaid-actions">
          <button type="button" onClick={() => setShowSource((v) => !v)}>
            {showSource ? '查看图表' : '查看源码'}
          </button>
          <button
            type="button"
            onClick={() => {
              void navigator.clipboard?.writeText('```mermaid\n' + code + '\n```')
              setCopied(true)
              setTimeout(() => setCopied(false), 1500)
            }}
          >
            {copied ? '已复制' : '复制'}
          </button>
        </div>
      </div>
      {showSource ? (
        <pre className="agent-mermaid-src">
          <code>{code}</code>
        </pre>
      ) : (
        <div className="agent-mermaid-stage">
          <CodeBlock language="mermaid" code={code} />
        </div>
      )}
    </div>
  )
}

function MessageItem({
  msg,
  vaultRoot,
  cards,
  sourcePath,
  provider,
  openNote,
  onSaveNote,
}: {
  msg: AgentMessage
  vaultRoot: string
  cards: Map<string, GlobalNode>
  sourcePath: string | null
  provider: string
  openNote: (path: string) => void
  onSaveNote: (msg: AgentMessage) => void
}) {
  const [copied, setCopied] = useState(false)
  const segments = useMemo(
    () => (msg.role === 'assistant' && msg.text ? splitMermaidSegments(msg.text) : []),
    [msg.role, msg.text]
  )
  const rendered = useMemo(
    () =>
      segments.map((seg) =>
        seg.type === 'markdown'
          ? {type: 'markdown' as const, html: renderMarkdownHTML(seg.content, vaultRoot, cards)}
          : seg
      ),
    [segments, vaultRoot, cards]
  )
  if (msg.role === 'user') {
    return (
      <div className="agent-msg user">
        <div className="agent-bubble">{msg.text}</div>
      </div>
    )
  }
  return (
    <div className="agent-msg assistant">
      {msg.thought && (
        <details className="agent-thought">
          <summary>思考过程</summary>
          <pre>{msg.thought}</pre>
        </details>
      )}
      {msg.tools && msg.tools.length > 0 && (
        <div className="agent-tools">
          {msg.tools.map((t) => (
            <ToolCallRow key={t.id} tool={t} cards={cards} openNote={openNote} />
          ))}
        </div>
      )}
      {rendered.length > 0 ? (
        <div
          className="agent-markdown"
          onClick={(e) => {
            const anchor = (e.target as HTMLElement).closest('a')
            if (!anchor) return
            const href = anchor.getAttribute('href') || ''
            const resolved = resolveVaultNote(href, anchor.textContent || '', vaultRoot, cards)
            if (resolved) {
              e.preventDefault()
              e.stopPropagation()
              openNote(resolved)
            }
          }}
        >
          {rendered.map((part, idx) =>
            part.type === 'mermaid' ? (
              <MermaidBlock key={'m-' + idx} code={part.code} />
            ) : (
              <div key={'t-' + idx} dangerouslySetInnerHTML={{__html: part.html}} />
            )
          )}
        </div>
      ) : !msg.done && !msg.error ? (
        <div className="agent-typing">正在处理…</div>
      ) : null}
      {msg.cancelled && <div className="agent-typing">已停止生成</div>}
      {msg.error && (
        <div className="agent-inline-error" role="alert">
          {msg.error}
        </div>
      )}
      {msg.done && msg.text.trim() && (
        <div className="agent-msg-actions">
          {msg.savedPath ? (
            <button
              type="button"
              className="agent-msg-btn saved"
              title={'在画布打开 ' + msg.savedPath}
              onClick={() => openNote(msg.savedPath!)}
            >
              <Icon name="check" />
              <span>已存为笔记 · {cards.get(msg.savedPath)?.title || msg.savedPath.split('/').pop()}</span>
            </button>
          ) : (
            <button
              type="button"
              className="agent-msg-btn primary"
              title={
                sourcePath
                  ? `保存为知识库笔记，可选与「${cards.get(sourcePath)?.title || sourcePath}」建立关联`
                  : '保存为知识库笔记（可选关联到已有笔记）'
              }
              onClick={() => onSaveNote(msg)}
            >
              <Icon name="sparkles" />
              <span>{sourcePath ? '存为关联笔记' : '存为知识库笔记'}</span>
            </button>
          )}
          <button
            type="button"
            className="agent-msg-btn"
            title={'复制 ' + provider + ' 回复原文'}
            onClick={() => {
              void navigator.clipboard?.writeText(msg.text)
              setCopied(true)
              setTimeout(() => setCopied(false), 1500)
            }}
          >
            <Icon name={copied ? 'check' : 'copy'} />
            <span>{copied ? '已复制' : '复制'}</span>
          </button>
        </div>
      )}
    </div>
  )
}

export function AgentCard({
  card,
  active,
  vaultRoot,
  controller,
  cards,
  activeNote,
  openNotes,
  openNote,
  readingHeight,
  openSettings,
}: {
  card: AgentCardState
  active: boolean
  vaultRoot: string
  controller: AgentController
  cards: Map<string, GlobalNode>
  activeNote: string | null
  openNotes: string[]
  openNote: (path: string) => void
  readingHeight: (el: HTMLElement, width: number) => number
  openSettings: () => void
}) {
  const desk = useDesk()
  const [input, setInput] = useState('')
  const [saveError, setSaveError] = useState('')
  const feedRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  const drag = useRef<{x: number; y: number; scale: number; card: AgentCardState; resize: boolean} | null>(null)

  const providerInfo = controller.providers.find((p) => p.id === card.provider)
  const defaultPolicy = controller.config.default_policy || 'mcp'
  const policyDiffers = card.policy !== defaultPolicy
  const busy = !!card.turnId

  useEffect(() => {
    const el = feedRef.current
    if (!el) return
    el.scrollTop = el.scrollHeight
  }, [card.messages, card.permissions.length])

  useEffect(() => {
    if (card.focusNonce) inputRef.current?.focus()
  }, [card.focusNonce])

  function down(e: PointerEvent<HTMLDivElement>, resize = false) {
    if (e.button !== 0 || (e.target as HTMLElement).closest('button,select,option,input')) return
    e.preventDefault()
    const target = e.currentTarget
    target.setPointerCapture(e.pointerId)
    drag.current = {
      x: e.clientX,
      y: e.clientY,
      card,
      scale: target.getBoundingClientRect().width / target.offsetWidth,
      resize,
    }
  }

  function move(e: PointerEvent<HTMLDivElement>) {
    const d = drag.current
    if (!d || !e.currentTarget.hasPointerCapture(e.pointerId)) return
    const dx = (e.clientX - d.x) / d.scale
    const dy = (e.clientY - d.y) / d.scale
    const c = d.card
    controller.change(
      card.id,
      d.resize
        ? {w: Math.max(330, Math.min(1200, c.w + dx)), h: Math.max(320, Math.min(1400, c.h + dy))}
        : {x: c.x + dx, y: c.y + dy}
    )
  }

  const handle = {
    onPointerMove: move,
    onLostPointerCapture: () => {
      drag.current = null
    },
  }

  function toggleSize(element: HTMLElement) {
    const viewport = element.closest('.global-plot') as HTMLElement | null
    if (!viewport) return
    const width = Math.min(820, Math.max(360, viewport.clientWidth - 64))
    controller.toggleSize(card.id, width, Math.max(340, readingHeight(viewport, width)))
  }

  const contextPath = card.sourcePath || activeNote

  async function submitPrompt(text = input) {
    const trimmed = text.trim()
    if (!trimmed || busy || card.policyPending) return
    setInput('')
    await controller.send(card.id, trimmed, contextPath, openNotes)
  }

  async function makePolicyDefault() {
    setSaveError('')
    try {
      await controller.saveDefaultPolicy(card.policy)
    } catch (e) {
      setSaveError('默认权限保存失败 · ' + errorText(e))
    }
  }

  const focusNote = (path: string) => {
    controller.activate('')
    openNote(path)
  }

  const caps = card.capabilities
  const advertised = caps && [
    caps.load_session && '会话加载', caps.image && '图片', caps.audio && '音频', caps.embedded_context && '内嵌上下文',
  ].filter(Boolean).join('、')
  const statusLabel = card.permissions.length ? '等待确认' : {
    connecting: '正在连接 ACP…',
    running: '生成中…',
    cancelling: '正在停止…',
    ready: card.mcpVerified ? 'Leaf MCP 已调用' : 'ACP 已连接 · 已发送 MCP 配置',
    error: '请求失败',
    disconnected: '会话已断开',
    idle: '发送后连接 ACP',
  }[card.status]
  const statusHint = [card.agentName, statusLabel, advertised && 'Agent 声明支持' + advertised].filter(Boolean).join(' · ')

  return (
    <article
      className="walk-card agent-card"
      aria-label={'AI 助手 · ' + (providerInfo?.name || card.provider)}
      data-active={active}
      data-yolo={card.policy === 'yolo'}
      hidden={!!card.minimized}
      style={{width: card.w, height: card.h, transform: 'translate(' + card.x + 'px,' + card.y + 'px)'}}
      onPointerDownCapture={(e) => {
        if ((e.target as Element).closest('.agent-markdown a, .agent-note-chip, .agent-msg-btn.saved')) return
        if (!active) controller.activate(card.id)
      }}
      onFocusCapture={(e) => {
        if ((e.target as Element).closest('.agent-markdown a, .agent-note-chip, .agent-msg-btn.saved')) return
        if (!active) controller.activate(card.id)
      }}
    >
      <div
        className="card-handle agent-handle"
        onPointerDown={(e) => down(e)}
        {...handle}
        onDoubleClick={(e) => {
          if (!(e.target as Element).closest('button,select')) toggleSize(e.currentTarget)
        }}
      >
        <span className="agent-spark">
          <Icon name="sparkles" />
        </span>
        <select
          className="agent-select provider"
          aria-label="选择 ACP Agent"
          disabled={busy}
          value={card.provider}
          onChange={(e) => controller.switchProvider(card.id, e.target.value)}
        >
          <option value="gemini">Gemini</option>
          <option value="codex">Codex</option>
        </select>
        <select
          className="agent-select policy"
          data-yolo={card.policy === 'yolo'}
          aria-label="权限策略"
          disabled={card.policyPending || card.status === 'cancelling'}
          title={POLICY_LABELS[card.policy].hint}
          value={card.policy}
          onChange={(e) => controller.setPolicy(card.id, e.target.value as PermissionPolicy)}
        >
          {(Object.entries(POLICY_LABELS) as [PermissionPolicy, {short: string; label: string}][]).map(
            ([value, meta]) => (
              <option key={value} value={value}>
                {meta.short}
              </option>
            )
          )}
        </select>
        {policyDiffers && (
          <button
            type="button"
            className="agent-default-btn"
            title={'将「' + POLICY_LABELS[card.policy].label + '」设为新卡片默认策略'}
            disabled={card.policyPending}
            onClick={() => void makePolicyDefault()}
          >
            设为默认
          </button>
        )}
        <div className="agent-head-spacer" />
        <button
          type="button"
          className="icon-button"
          title="再开一张 AI 卡片（可并排对比 Gemini / Codex）"
          aria-label="新建 AI 卡片"
          onClick={() =>
            controller.openOrCreate(
              {x: card.x + card.w / 2 + 44, y: card.y + card.h / 2 + 28},
              true,
              card.provider === 'gemini' ? 'codex' : 'gemini'
            )
          }
        >
          <Icon name="plus" />
        </button>
        <button
          type="button"
          className="icon-button"
          title="重置当前会话"
          aria-label="重置当前会话"
          onClick={() => controller.resetSession(card.id)}
        >
          <Icon name="refresh" />
        </button>
        <button
          type="button"
          className="icon-button"
          title="收起 AI 卡片"
          aria-label="收起 AI 卡片"
          onClick={() => controller.minimize(card.id, true)}
        >
          <Icon name="minus" />
        </button>
        <button
          type="button"
          className="icon-button"
          title={card.originalSize ? '还原大小' : '展开尺寸'}
          aria-label={card.originalSize ? '还原大小' : '展开尺寸'}
          onClick={(e) => toggleSize(e.currentTarget)}
        >
          <Icon name={card.originalSize ? 'shrink' : 'expand'} />
        </button>
        <button
          type="button"
          className="icon-button close-card"
          title="关闭 AI 卡片并结束进程"
          aria-label="关闭 AI 卡片"
          onClick={() => controller.close(card.id)}
        >
          <Icon name="close" />
        </button>
      </div>

      <div className="agent-subbar">
        <div className="agent-status" title={card.error || statusHint}>
          <i data-state={card.status} />
          <span>{statusLabel}</span>
        </div>
        <label className="agent-context-toggle" title="发送消息时附带当前画布激活笔记与打开的卡片路径">
          <input
            type="checkbox"
            checked={card.sendContext}
            onChange={(e) => controller.change(card.id, {sendContext: e.target.checked})}
          />
          <span>
            {contextPath
              ? (card.sourcePath ? '伴读 · ' : '上下文 · ') + (cards.get(contextPath)?.title || contextPath.split('/').pop())
              : openNotes.length
                ? `上下文 · ${openNotes.length} 篇`
                : '附带画布上下文'}
          </span>
        </label>
      </div>

      <div className="agent-feed" ref={feedRef}>
        {card.messages.length === 0 ? (
          <div className="agent-empty">
            <div className="agent-empty-head">
              <strong>{providerInfo?.name || (card.provider === 'codex' ? 'Codex' : 'Gemini CLI')} · ACP</strong>
              <p>
                启动时会向 Agent 提供当前库的 <code>leaf mcp</code> 配置。权限策略仅处理 Agent 发给 Leaf 的确认请求。Agent 自带工具的访问范围由其自身设置决定。
              </p>
              {providerInfo && (
                <div className="agent-provider-note" data-ok={providerInfo.available}>
                  <span>{providerInfo.detail}</span>
                  {controller.proxy && <span>· {controller.proxy.summary}</span>}
                  {!providerInfo.available && providerInfo.install_hint && (
                    <code>{providerInfo.install_hint}</code>
                  )}
                  <button type="button" className="text-button" onClick={openSettings}>
                    ACP 设置
                  </button>
                </div>
              )}
            </div>
            <div className="agent-starters">
              {STARTER_PROMPTS.map((p) => (
                <button key={p} type="button" className="agent-starter" onClick={() => void submitPrompt(p)}>
                  {p}
                </button>
              ))}
            </div>
          </div>
        ) : (
          card.messages.map((m) => (
            <MessageItem
              key={m.id}
              msg={m}
              vaultRoot={vaultRoot}
              cards={cards}
              sourcePath={m.sourcePath || null}
              provider={card.provider === 'codex' ? 'Codex' : 'Gemini'}
              openNote={focusNote}
              onSaveNote={(targetMsg) =>
                desk.saveAINote({
                  body: targetMsg.text,
                  sourcePath: targetMsg.sourcePath,
                  provider: card.agentName || (card.provider === 'codex' ? 'Codex' : 'Gemini'),
                  onSaved: (savedPath) => {
                    controller.markSaved(card.id, targetMsg.id, savedPath)
                    controller.activate('')
                  },
                })
              }
            />
          ))
        )}

        {controller.configError && <div className="agent-inline-error" role="alert">{controller.configError}</div>}
        {saveError && <div className="agent-inline-error" role="alert">{saveError}</div>}
        {card.error && card.error !== card.messages.at(-1)?.error && (
          <div className="agent-inline-error" role="alert">{card.error}</div>
        )}
        {card.permissions.map((perm) => (
          <div className="agent-permission" key={perm.request_id} data-leaf={perm.is_leaf_mcp}>
            <div className="agent-perm-head">
              <span className="agent-tool-badge">{perm.is_leaf_mcp ? 'Leaf MCP 权限' : '非 MCP 操作确认'}</span>
              <strong>{perm.title || perm.tool_name}</strong>
            </div>
            {perm.input && <pre className="agent-perm-input">{perm.input}</pre>}
            <div className="agent-perm-actions">
              {perm.options.map((opt) => (
                <button
                  key={opt.optionId}
                  type="button"
                  className={opt.kind.startsWith('allow') ? 'primary-button' : 'plain-button'}
                  onClick={() => controller.respondPermission(card.id, perm.request_id, opt.optionId)}
                >
                  {opt.name}
                </button>
              ))}
              <button
                type="button"
                className="agent-yolo-quick"
                disabled={card.policyPending || card.policy === 'yolo'}
                title="自动同意本卡片所有工具的单次权限请求，包括外部操作"
                onClick={() => controller.setPolicy(card.id, 'yolo')}
              >
                本卡片开启 YOLO
              </button>
            </div>
          </div>
        ))}
      </div>

      <form
        className="agent-composer"
        onSubmit={(e) => {
          e.preventDefault()
          void submitPrompt()
        }}
      >
        <textarea
          ref={inputRef}
          rows={2}
          placeholder="问 AI 检索、整理或修改当前知识库… (Enter 发送，Shift+Enter 换行)"
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault()
              void submitPrompt()
            }
          }}
        />
        <div className="agent-composer-actions">
          {busy ? (
            <button
              type="button"
              className="agent-stop-btn"
              title="停止生成"
              disabled={card.status === 'cancelling'}
              onClick={() => controller.cancel(card.id)}
            >
              <Icon name="stop" />
              <span>停止</span>
            </button>
          ) : (
            <button type="submit" className="primary-button agent-send-btn" disabled={!input.trim() || card.policyPending}>
              发送
            </button>
          )}
        </div>
      </form>

      <div
        className="card-resize"
        aria-hidden="true"
        title="拖动调整大小"
        onPointerDown={(e) => down(e, true)}
        {...handle}
      >
        <Icon name="resize" />
      </div>
    </article>
  )
}

export function MinimizedAgentPills({controller}: {controller: AgentController}) {
  const minimized = controller.cards.filter((c) => c.minimized)
  if (!minimized.length) return null
  return (
    <div className="agent-minimized-bar" aria-label="已收起的 AI 卡片">
      {minimized.map((c) => (
        <button
          key={c.id}
          type="button"
          className="agent-pill"
          data-running={!!c.turnId}
          onClick={() => controller.minimize(c.id, false)}
        >
          <Icon name="sparkles" />
          <span>{c.provider === 'codex' ? 'Codex' : 'Gemini'}</span>
          {c.policy === 'yolo' && <em className="agent-pill-yolo">YOLO</em>}
        </button>
      ))}
    </div>
  )
}
