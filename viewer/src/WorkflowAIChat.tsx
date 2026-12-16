import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {policyLabels, providerDisplayName} from './AgentCard'
import {providerDetail, providerName} from './agentLabels'
import {applyAgentEvent, beginAgentTurn, type AgentCardState, type AgentMessage} from './agentState'
import {agentApi, copyText, errorText, onAgentEvent, onHerdrEvent, type AgentProvider, type HerdrInfo, type HerdrTerminal} from './api'
import {useDesk} from './desk'
import {HerdrScreen} from './HerdrScreen'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {Reading} from './Reading'
import {buildWorkflowAIPrompt, type Flow} from './workflows'
import type {Config, PermissionPolicy, ToolEvent} from './mygo'

const uid = (prefix: string) => `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`
const isHerdrProvider = (id: string, list: AgentProvider[]) => id.startsWith('herdr:') || list.find(p => p.id === id)?.runtime === 'herdr'
const fallbackProviders: AgentProvider[] = [
  {id: 'gemini', name: 'Gemini CLI', available: true, command: 'gemini', args: ['--acp'], runtime: 'acp'},
  {id: 'codex', name: 'Codex', available: true, command: 'codex-acp', args: [], runtime: 'acp'},
]

function makeWorkflowCard(provider: string, policy: PermissionPolicy, providers: AgentProvider[]): AgentCardState {
  const id = uid('wf-ai')
  return {
    id, tabId: id, provider,
    runtime: isHerdrProvider(provider, providers) ? 'herdr' : 'acp',
    agentName: '', policy, sendContext: true, status: 'idle', error: '', messages: [], permissions: [],
  }
}

function WorkflowToolRow({tool}: {tool: ToolEvent}) {
  const [open, setOpen] = useState(false)
  const done = tool.status === 'completed', failed = tool.status === 'failed' || tool.status === 'error'
  return <div className="agent-tool" data-leaf={tool.is_leaf_mcp} data-status={tool.status || 'in_progress'}>
    <button type="button" className="agent-tool-head" onClick={() => setOpen(v => !v)} aria-expanded={open}>
      <span className="agent-tool-badge">{tool.is_leaf_mcp ? 'Leaf MCP' : tr('外部工具')}</span>
      <span className="agent-tool-title" title={tool.name || tool.title}>{tool.title || tool.name || tool.id}</span>
      <span className="agent-tool-state">{tool.status === 'cancelled' ? tr('已停止') : failed ? tr('失败') : done ? tr('完成') : tr('执行中…')}</span>
    </button>
    {open && (tool.input || tool.output) && <div className="agent-tool-detail">
      {tool.input && <div><small>{tr('输入')}</small><pre>{tool.input}</pre></div>}
      {tool.output && <div><small>{tr('输出')}</small><pre>{tool.output}</pre></div>}
    </div>}
  </div>
}

function WorkflowMsg({msg, providerLabel}: {msg: AgentMessage; providerLabel: string}) {
  const [copied, setCopied] = useState(false)
  const doc = useMemo(() => (
    msg.role === 'assistant' && msg.text
      ? {path: 'WorkflowAI.md', title: '', content: /^\uFEFF?---[ \t]*\r?\n/.test(msg.text) ? '\n' + msg.text : msg.text, content_hash: '', links: [], headings: []}
      : null
  ), [msg.role, msg.text])
  if (msg.role === 'user') return <div className="agent-msg user"><div className="agent-bubble">{msg.text}</div></div>
  return <div className="agent-msg assistant">
    {msg.thought && <details className="agent-thought"><summary>{tr('思考过程')}</summary><pre>{msg.thought}</pre></details>}
    {!!msg.tools?.length && <div className="agent-tools">{msg.tools.map(t => <WorkflowToolRow key={t.id} tool={t} />)}</div>}
    {doc ? <div className="agent-markdown"><Reading doc={doc} open={() => {}} /></div> : !msg.done && !msg.error ? <div className="agent-typing">{tr('正在处理…')}</div> : null}
    {msg.cancelled && <div className="agent-typing">{tr('已停止生成')}</div>}
    {msg.error && <div className="agent-inline-error" role="alert">{msg.error}</div>}
    {msg.done && msg.text.trim() && <div className="agent-msg-actions">
      <button type="button" className="agent-msg-btn" title={tr('复制 {0} 回复原文', providerLabel)}
        onClick={() => { void copyText(msg.text); setCopied(true); setTimeout(() => setCopied(false), 1500) }}>
        <Icon name={copied ? 'check' : 'copy'} /><span>{copied ? tr('已复制') : tr('复制')}</span>
      </button>
    </div>}
  </div>
}

export function WorkflowAIChat({active, flow, error, dirty}: {
  active: boolean
  flow?: Flow
  error?: string
  dirty: boolean
}) {
  const {root, schema, file} = useDesk()
  const [providers, setProviders] = useState<AgentProvider[]>([])
  const [config, setConfig] = useState<Config>({default_provider: 'gemini', default_policy: 'mcp'})
  const [herdr, setHerdr] = useState<HerdrInfo | null>(null)
  const [card, setCard] = useState<AgentCardState>(() => makeWorkflowCard('gemini', 'mcp', []))
  const [input, setInput] = useState('')
  const cardRef = useRef(card); cardRef.current = card
  const providersRef = useRef(providers); providersRef.current = providers
  const configRef = useRef(config); configRef.current = config
  const pendingRef = useRef<Promise<unknown> | null>(null)
  const feedRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)

  const refreshHerdr = useCallback(async () => {
    if (!root) return
    try { setHerdr(await agentApi.herdr(root)) } catch {}
  }, [root])

  useEffect(() => {
    let alive = true
    Promise.all([agentApi.providers(), agentApi.config()]).then(([list, cfg]) => {
      if (!alive) return
      const nextList = list || []
      const defaultProv = cfg?.default_provider || nextList.find(p => p.available)?.id || 'gemini'
      const defaultPolicy = cfg?.default_policy || 'mcp'
      setProviders(nextList)
      setConfig({default_provider: defaultProv, default_policy: defaultPolicy, proxy: cfg?.proxy || '', providers: cfg?.providers})
      setCard(cur => (!cur.messages.length && !cur.sessionId
        ? {...cur, provider: defaultProv, runtime: isHerdrProvider(defaultProv, nextList) ? 'herdr' : 'acp', policy: defaultPolicy}
        : cur))
    }).catch(() => {})
    void refreshHerdr()
    return () => { alive = false }
  }, [root, refreshHerdr])

  useEffect(() => onHerdrEvent(() => { void refreshHerdr() }), [refreshHerdr])
  useEffect(() => onAgentEvent(ev => {
    setCard(cur => applyAgentEvent(cur, ev))
    if (ev.card_id === cardRef.current.id && ev.terminal && (ev.type === 'turn_done' || ev.status === 'blocked' || ev.status === 'ready')) {
      void refreshHerdr()
    }
  }), [refreshHerdr])

  useEffect(() => () => {
    const id = cardRef.current.id
    void pendingRef.current?.catch(() => {}).finally(() => void agentApi.close(id).catch(() => {}))
  }, [])

  const list = providers.length ? providers : fallbackProviders
  const herdrProviders = list.filter(p => p.runtime === 'herdr' || p.id.startsWith('herdr:'))
  const acpProviders = list.filter(p => p.runtime !== 'herdr' && !p.id.startsWith('herdr:'))
  const providerInfo = list.find(p => p.id === card.provider)
  const providerLabel = providerDisplayName(card.provider, list)
  const isHerdr = !!(card.terminal || card.runtime === 'herdr' || card.provider.startsWith('herdr:'))
  const terminals = useMemo(() => [...(herdr?.terminals || [])].sort((a, b) => Number(!!b.in_vault) - Number(!!a.in_vault)), [herdr?.terminals])
  const liveTerm = card.terminal ? terminals.find(t => t.address === card.terminal) : undefined
  const isBlocked = isHerdr && !!card.terminal && (card.status === 'blocked' || liveTerm?.status === 'blocked')
  const viewing = isHerdr && !!card.terminal && !!card.sessionId && !!card.generation
  const busy = !!card.turnId
  const locked = busy || card.policyPending || card.status === 'connecting'
  const policies = policyLabels()

  useEffect(() => {
    if (active && feedRef.current) feedRef.current.scrollTop = feedRef.current.scrollHeight
  }, [active, card.messages, card.permissions.length, isBlocked])
  useEffect(() => {
    if (active) inputRef.current?.focus({preventScroll: true})
  }, [active])

  async function resetSession(nextProvider = cardRef.current.provider) {
    const prevId = cardRef.current.id
    const next = makeWorkflowCard(nextProvider, cardRef.current.policy || configRef.current.default_policy || 'mcp', providersRef.current)
    setCard(next)
    try { await pendingRef.current?.catch(() => {}); await agentApi.close(prevId) } catch {}
  }

  async function attachTerminal(term: HerdrTerminal) {
    if (!root || locked) return
    const prevId = cardRef.current.id
    const prov = 'herdr:' + (term.agent || term.program || 'terminal')
    const next: AgentCardState = {
      ...makeWorkflowCard(prov, cardRef.current.policy, providersRef.current),
      runtime: 'herdr',
      terminal: term.address,
      agentName: term.title || term.name || term.program || term.address,
      status: 'connecting',
    }
    setCard(next)
    void agentApi.close(prevId).catch(() => {})
    try {
      const starting = agentApi.start({vault_root: root, card_id: next.id, provider: prov, policy: next.policy, terminal: term.address})
      pendingRef.current = starting
      const info = await starting
      setCard(cur => cur.id === next.id ? {
        ...cur, sessionId: info.session_id, generation: info.generation, capabilities: info.capabilities,
        agentName: info.agent_name || cur.agentName, runtime: info.runtime || 'herdr', terminal: info.terminal || term.address, status: 'ready', error: '',
      } : cur)
      void refreshHerdr()
    } catch (e) {
      setCard(cur => cur.id === next.id ? {...cur, status: 'error', error: tr('接入 Herdr 终端失败 · {0}', errorText(e))} : cur)
    } finally { pendingRef.current = null }
  }

  async function sendText(rawText: string) {
    const cur = cardRef.current, trimmed = rawText.trim()
    if (!trimmed || !root || locked || pendingRef.current) return
    const turn = uid('turn')
    const payload = cur.sendContext
      ? buildWorkflowAIPrompt({root, schema, flow, error}) + '\n' + trimmed
      : trimmed
    setCard(prev => beginAgentTurn(prev, turn, trimmed))
    try {
      const req = agentApi.prompt({
        card_id: cur.id, vault_root: root, turn_id: turn, provider: cur.provider, policy: cur.policy,
        terminal: cur.terminal, text: payload, send_context: false,
      })
      pendingRef.current = req
      await req
    } catch (e) {
      setCard(prev => applyAgentEvent(prev, {
        card_id: cur.id, turn_id: turn, generation: prev.generation || 0, session_id: prev.sessionId, type: 'error', error: errorText(e),
      }))
    } finally { pendingRef.current = null }
  }

  function submit() {
    if (!input.trim() || locked) return
    const text = input
    setInput('')
    void sendText(text)
    inputRef.current?.focus()
  }

  async function cancelTurn() {
    const cur = cardRef.current
    if (!cur.turnId) return
    try { await pendingRef.current; await agentApi.cancel(cur.id, cur.turnId) } catch {}
  }

  async function updatePolicy(policy: PermissionPolicy) {
    const id = cardRef.current.id
    setCard(prev => ({...prev, policyPending: true}))
    try {
      await pendingRef.current?.catch(() => {})
      await agentApi.setPolicy(id, policy)
      setCard(prev => ({
        ...prev, policy, policyPending: false,
        permissions: policy === 'yolo' ? prev.permissions.filter(p => !p.options.some(o => o.kind === 'allow_once')) : prev.permissions,
      }))
    } catch (e) {
      setCard(prev => ({...prev, policyPending: false, error: tr('权限更新失败 · {0}', errorText(e))}))
    }
  }

  async function respondPerm(requestId: string, optionId: string) {
    try {
      await agentApi.respondPermission(requestId, optionId)
      setCard(prev => ({...prev, permissions: prev.permissions.filter(p => p.request_id !== requestId)}))
    } catch {}
  }

  async function sendKeys(keys: string[]) {
    if (!card.terminal) return
    try { await agentApi.sendHerdrKeys(card.terminal, keys); setTimeout(() => void refreshHerdr(), 300) }
    catch (e) { setCard(prev => ({...prev, error: errorText(e)})) }
  }

  const starters: [string, string, string][] = flow ? [
    ['sparkles', tr('按我的想法新建工作流'), tr('请先查看当前知识库 Schema 和现有工作流，再帮我设计一条新的工作流并保存、模拟验证：')],
    ['help', tr('解释当前工作流'), tr('请读取当前选中的工作流，用通俗语言解释它的触发时机、检查条件和执行动作，并指出可以改进的地方。')],
    ['play', tr('帮我模拟测试'), tr('请使用 simulate_workflow 对当前工作流跑一次干跑测试，并向我汇报命中的动作和结果。')],
  ] : [
    ['sparkles', tr('自动推荐工作流'), tr('请先调用 describe_schema 了解当前知识库的实体、属性和关系，为我设计 2 条最实用的自动化工作流，调用 save_workflows 保存并用 simulate_workflow 验证。')],
    ['bolt', tr('新建笔记自动初始化'), tr('当新建主要实体笔记时，帮我设计一条自动创建关联任务或提醒的工作流并保存验证。')],
  ]
  if (error) {
    starters.unshift(['alert', tr('帮我修复校验报错'), tr('当前 .leaf/workflows.yaml 存在校验报错，请先 inspect_workflows 排查原因，修正后保存并用 simulate_workflow 验证。')])
  }

  const statusLabel = isBlocked ? tr('等待终端确认') : card.permissions.length ? tr('等待确认') : {
    connecting: isHerdr ? tr('正在连接 Herdr…') : tr('正在连接 ACP…'),
    running: tr('生成中…'),
    blocked: tr('等待终端确认'),
    cancelling: tr('正在停止…'),
    ready: card.mcpVerified ? tr('Leaf MCP 已调用') : isHerdr ? tr('Herdr 会话就绪') : tr('ACP 已连接'),
    error: tr('请求失败'),
    disconnected: tr('会话已断开'),
    idle: isHerdr ? tr('发送后接入 Herdr') : tr('发送后连接 AI'),
  }[card.status]

  return <section className="wf-ai-pane" aria-label={tr('工作流 AI 助手')} hidden={!active}>
    <div className="wf-ai-subbar">
      <div className="agent-status" title={card.error || statusLabel}>
        <i data-state={isBlocked ? 'blocked' : card.status} /><span>{statusLabel}</span>
      </div>
      <div className="wf-ai-subbar-actions">
        {herdr?.available && terminals.length > 0 && !card.terminal && (
          <select className="herdr-attach-select" aria-label={tr('接入 Herdr 终端')} disabled={locked} value=""
            onFocus={() => void refreshHerdr()}
            onChange={e => { const t = terminals.find(x => x.address === e.target.value); if (t) void attachTerminal(t) }}>
            <option value="">{tr('接入 Herdr ({0})…', terminals.length)}</option>
            {terminals.map(t => <option key={t.address} value={t.address}>{t.in_vault ? '★ ' : ''}{[t.address, t.title || t.agent].filter(Boolean).join(' · ')}</option>)}
          </select>
        )}
        {card.terminal && <span className="herdr-badge" data-status={liveTerm?.status || card.status}>{card.terminal}</span>}
        {(card.messages.length > 0 || card.sessionId) && (
          <button type="button" className="icon-button" title={tr('新建对话')} aria-label={tr('新建对话')} disabled={busy}
            onClick={() => void resetSession()}><Icon name="refresh" /></button>
        )}
      </div>
    </div>

    {dirty && <div className="wf-ai-dirty-tip">
      <Icon name="alert" /><span>{tr('画布有未保存更改，AI 保存后可点击顶部提示加载最新。')}</span>
    </div>}

    {viewing && active && (
      <HerdrScreen key={card.generation} id={card.id} generation={card.generation!} live={liveTerm} save={() => {}} />
    )}

    <div className={viewing ? 'agent-notices' : 'agent-feed wf-ai-feed'} ref={feedRef}>
      {viewing ? null : !card.messages.length ? (
        <div className="wf-ai-empty">
          <div className="wf-ai-empty-icon"><Icon name={isHerdr ? 'terminal' : 'sparkles'} /></div>
          <strong>{tr('用自然语言设计工作流')}</strong>
          <p>{tr('直接描述触发条件和动作，AI 会结合当前库 Schema 修改并校验工作流，左侧画布实时同步。')}</p>
          <div className="agent-starters">
            {starters.map(([icon, label, text]) => (
              <button key={label} type="button" className="agent-starter" onClick={() => { setInput(text); inputRef.current?.focus() }}>
                <Icon name={icon} /><span>{label}</span>
              </button>
            ))}
          </div>
          {providerInfo && !providerInfo.available && (
            <div className="agent-provider-note" data-ok="false">
              <span>{providerDetail(providerInfo) || tr('当前 Agent 不可用')}</span>
              {providerInfo.install_hint && <code>{providerInfo.id === 'herdr:agy' ? tr('安装 Antigravity CLI (agy)') : providerInfo.install_hint}</code>}
              <button type="button" className="text-button" onClick={() => file('settings')}>{tr('AI 设置')}</button>
            </div>
          )}
        </div>
      ) : card.messages.map(m => <WorkflowMsg key={m.id} msg={m} providerLabel={providerLabel} />)}

      {card.error && (viewing || card.error !== card.messages.at(-1)?.error) && (
        <div className="agent-inline-error" role="alert">{card.error}</div>
      )}

      {isBlocked && card.terminal && (
        <div className="agent-permission herdr-blocked" role="alert">
          <div className="agent-perm-head"><span className="agent-tool-badge">{card.terminal}</span><strong>{tr('终端正在等待交互确认')}</strong></div>
          <div className="agent-perm-actions">
            <button type="button" className="plain-button" onClick={() => void sendKeys(['up'])}>{tr('上一项 ↑')}</button>
            <button type="button" className="plain-button" onClick={() => void sendKeys(['down'])}>{tr('下一项 ↓')}</button>
            <button type="button" className="primary-button" onClick={() => void sendKeys(['enter'])}>{tr('确认 Enter')}</button>
            <button type="button" className="plain-button" onClick={() => void sendKeys(['y', 'enter'])}>{tr('确认 y')}</button>
            <button type="button" className="plain-button" onClick={() => void sendKeys(['esc'])}>{tr('取消 Esc')}</button>
          </div>
        </div>
      )}

      {card.permissions.map(perm => (
        <div className="agent-permission" key={perm.request_id} data-leaf={perm.is_leaf_mcp}>
          <div className="agent-perm-head"><span className="agent-tool-badge">{perm.is_leaf_mcp ? tr('Leaf MCP 权限') : tr('外部操作确认')}</span><strong>{perm.title || perm.tool_name}</strong></div>
          {perm.input && <pre className="agent-perm-input">{perm.input}</pre>}
          <div className="agent-perm-actions">
            {perm.options.map(opt => (
              <button key={opt.optionId} type="button" className={opt.kind.startsWith('allow') ? 'primary-button' : 'plain-button'}
                onClick={() => void respondPerm(perm.request_id, opt.optionId)}>{opt.name}</button>
            ))}
            <button type="button" className="agent-yolo-quick" disabled={card.policyPending || card.policy === 'yolo'}
              onClick={() => void updatePolicy('yolo')}>{tr('本会话开启 YOLO')}</button>
          </div>
        </div>
      ))}
    </div>

    <form className="agent-composer wf-ai-composer" onSubmit={e => { e.preventDefault(); submit() }}>
      <div className="agent-composer-box">
        <div className="agent-context">
          <label className="agent-context-toggle" title={tr('发送时自动附带当前库 Schema、当前工作流和 MCP 规则')}>
            <input type="checkbox" checked={card.sendContext} onChange={e => setCard(prev => ({...prev, sendContext: e.target.checked}))} />
            <span>{tr('附带工作流上下文')}</span>
          </label>
          {flow && <span className="wf-ai-ctx-pill">{flow.name || flow.id}</span>}
        </div>
        <textarea ref={inputRef} rows={2} aria-label={tr('工作流设计需求')}
          placeholder={viewing ? tr('发送到 {0}…', card.terminal) : tr('描述你想要的工作流，例如：任务全部完成时自动归档项目…')}
          value={input} onChange={e => setInput(e.target.value)}
          onKeyDown={e => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && e.keyCode !== 229) { e.preventDefault(); submit() } }} />
        <div className="agent-toolbar">
          <select className="agent-select provider" aria-label={tr('选择 AI Agent')} disabled={locked} value={card.provider}
            onChange={e => void resetSession(e.target.value)}>
            {!list.some(p => p.id === card.provider) && <option value={card.provider}>{providerLabel}</option>}
            {herdrProviders.length > 0 && <optgroup label={tr('Herdr 持久终端')}>
              {herdrProviders.map(p => <option key={p.id} value={p.id}>{providerName(p)}{!p.available ? tr(' (未安装)') : ''}</option>)}
            </optgroup>}
            <optgroup label={herdrProviders.length ? tr('ACP 直连') : 'AI Agent'}>
              {acpProviders.map(p => <option key={p.id} value={p.id}>{providerName(p)}{!p.available ? tr(' (未安装)') : ''}</option>)}
            </optgroup>
          </select>
          {!isHerdr && (
            <select className="agent-select policy" data-yolo={card.policy === 'yolo'} aria-label={tr('权限策略')}
              disabled={card.policyPending || card.status === 'cancelling'} title={policies[card.policy].hint} value={card.policy}
              onChange={e => void updatePolicy(e.target.value as PermissionPolicy)}>
              {(Object.entries(policies) as [PermissionPolicy, {short: string}][]).map(([v, m]) => <option key={v} value={v}>{m.short}</option>)}
            </select>
          )}
          {busy ? (
            <button type="button" className="agent-stop-btn" title={tr('停止生成')} aria-label={tr('停止生成')}
              disabled={card.status === 'cancelling'} onClick={() => void cancelTurn()}><Icon name="stop" /></button>
          ) : (
            <button type="submit" className="primary-button agent-send-btn" disabled={!input.trim() || locked}
              title={tr('Enter 发送，Shift + Enter 换行')} aria-label={tr('发送')}><Icon name="arrowUp" /></button>
          )}
        </div>
      </div>
    </form>
  </section>
}
