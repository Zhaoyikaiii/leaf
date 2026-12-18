import {useCallback, useEffect, useEffectEvent, useMemo, useRef, useState} from 'react'
import {createPortal} from 'react-dom'
import {defaultHerdrAgent, herdrAgentId, herdrAgents} from './agentModels'
import {providerDisplayName} from './AgentCard'
import {providerDetail, providerName} from './agentLabels'
import {applyAgentEvent, beginAgentTurn, canFailOver, type AgentCardState, type AgentMessage} from './agentState'
import {agentApi, copyText, errorText, onAgentEvent, onHerdrEvent, type AgentProvider, type HerdrInfo, type HerdrTerminal} from './api'
import {useDesk} from './desk'
import {HerdrScreen} from './HerdrScreen'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {Reading} from './Reading'
import {buildWorkflowAIPrompt, type Flow} from './workflows'
import {WorkflowFollowUpMap} from './WorkflowFollowUpMap'
import {AgentModelPicker} from './AgentModelPicker'
import {followUpPlans, planRequest} from './followUpPlans'
import {resumeFollowUpPrompt, retryRequest} from './followUpHistory'
import {buildDirectFollowUpPrompt, buildFollowUpPrompt, combineFollowUpDrafts, followUpDirections, followUpDraftKey, followUpSpan, type FollowUpIdea, type FollowUpSpan} from './workflowFollowUp'
import type {ToolEvent} from './mygo'

const uid = (prefix: string) => `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`
function makeWorkflowCard(provider: string): AgentCardState {
  const id = uid('wf-ai')
  return {
    id, tabId: id, provider,
    runtime: 'herdr',
    agentName: '', policy: 'ask', sendContext: true, status: 'idle', error: '', messages: [], permissions: [],
  }
}

function WorkflowToolRow({tool}: {tool: ToolEvent}) {
  const [open, setOpen] = useState(false)
  const done = tool.status === 'completed', failed = tool.status === 'failed' || tool.status === 'error'
  return <div className="agent-tool" data-wuwei={tool.is_wuwei_mcp} data-status={tool.status || 'in_progress'}>
    <button type="button" className="agent-tool-head" onClick={() => setOpen(v => !v)} aria-expanded={open}>
      <span className="agent-tool-badge">{tool.is_wuwei_mcp ? 'Wuwei MCP' : tr('外部工具')}</span>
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
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 1500)
    return () => clearTimeout(timer)
  }, [copied])
  async function copy() {
    try {
      await copyText(msg.text)
      setCopied(true)
    } catch { setCopied(false) }
  }
  const doc = useMemo(() => (
    msg.role === 'assistant' && msg.text
      ? {path: 'WorkflowAI.md', title: '', content: /^\uFEFF?---[ \t]*\r?\n/.test(msg.text) ? '\n' + msg.text : msg.text, content_hash: '', links: [], headings: []}
      : null
  ), [msg.role, msg.text])
  if (msg.role === 'user') return <div className="agent-msg user"><div className="agent-bubble">{msg.text}</div></div>
  return <div className="agent-msg assistant">
    {msg.thought && <details className="agent-thought"><summary>{tr('思考过程')}</summary><pre>{msg.thought}</pre></details>}
    {!!msg.tools?.length && <div className="agent-tools">{msg.tools.map(t => <WorkflowToolRow key={t.id} tool={t} />)}</div>}
    {doc ? <div className="agent-markdown"><Reading doc={doc} open={() => {}} messageLink={() => undefined} /></div> : !msg.done && !msg.error ? <div className="agent-typing">{tr('正在处理…')}</div> : null}
    {msg.cancelled && <div className="agent-typing">{tr('已停止生成')}</div>}
    {msg.error && <div className="agent-inline-error" role="alert">{msg.error}</div>}
    {msg.done && msg.text.trim() && <div className="agent-msg-actions">
      <button type="button" className="agent-msg-btn" title={tr('复制 {0} 回复原文', providerLabel)}
        onClick={() => void copy()}>
        <Icon name={copied ? 'check' : 'copy'} /><span>{copied ? tr('已复制') : tr('复制')}</span>
      </button>
    </div>}
  </div>
}

export function WorkflowAIChat({active, flow, error, dirty, followUp, pick, ideas, slot, initialProvider, restoredTurns, turns, choices, backup, onSpan, onResolve, resolving}: {
  active: boolean
  flow?: Flow
  error?: string
  dirty: boolean
  followUp?: string
  pick?: FollowUpIdea
  ideas?: FollowUpIdea[]
  slot?: HTMLDivElement
  initialProvider?: string
  restoredTurns?: FollowUpSpan[]
  turns?: FollowUpSpan[]
  choices?: AgentProvider[]
  backup?: string
  onSpan?: (span: FollowUpSpan) => void
  onResolve?: () => void
  resolving?: boolean
}) {
  const reviewing = followUp !== undefined
  const {root, groupId, schema, openSettings} = useDesk()
  const [providers, setProviders] = useState<AgentProvider[]>([])
  const [herdr, setHerdr] = useState<HerdrInfo | null>(null)
  const [history] = useState(() => restoredTurns ?? [])
  const restoredScope = history.at(-1)?.scope
  const [card, setCard] = useState<AgentCardState>(() => ({
    ...makeWorkflowCard(initialProvider || ''), sendContext: restoredScope !== null,
  }))
  const [mapOpen, setMapOpen] = useState(reviewing && !pick && !history.length)
  const [targets, setTargets] = useState<string[]>(restoredScope ?? pick?.targets ?? [])
  const [autoScope, setAutoScope] = useState(restoredScope === undefined)
  const [selected, setSelected] = useState<string[]>(reviewing && !pick && !ideas && !history.length ? ['assess'] : [])
  const [drafts, setDrafts] = useState(new Map<string, string>())
  const [input, setInput] = useState('')
  const [choice, setChoice] = useState<{turn: string; id: string; details: string}>()
  // Suggestions may finish while a built-in draft is being edited.
  const options = ideas ? [...ideas, ...followUpDirections().filter(d =>
    d.id === 'custom' || drafts.has(followUpDraftKey(targets, d.id)))] : followUpDirections()
  const parts = options.filter(d => selected.includes(d.id)).map(d => {
    // A generated draft belongs to its suggestion even when combined with others.
    const idea = ideas?.find(item => item.id === d.id)
    const key = followUpDraftKey(idea?.targets ?? targets, d.id)
    return {...d, key, text: drafts.get(key) ?? d.draft}
  })
  const hasDraft = !!parts.length
  const request = hasDraft ? combineFollowUpDrafts(parts.map(p => p.text)) : input
  const cardRef = useRef(card); cardRef.current = card
  const pendingRef = useRef<Promise<unknown> | null>(null)
  const feedRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  const submitted = useRef<Pick<FollowUpSpan, 'id' | 'directions' | 'started' | 'scope'> | undefined>(undefined)
  const alternate = useRef('')

  function chooseDirections(directions: string[]) {
    // Only infer scope until the user explicitly chooses their own targets.
    if (autoScope && ideas && card.sendContext) {
      const chosen = ideas.filter(d => directions.includes(d.id))
      if (chosen.length) setTargets([...new Set(chosen.flatMap(d => d.targets))])
    }
    setSelected(directions)
  }

  const refreshHerdr = useCallback(async () => {
    if (!root) return
    try { setHerdr(await agentApi.herdr(root, groupId)) } catch {}
  }, [root, groupId])

  useEffect(() => {
    if (pick) {
      setCard(prev => prev.provider || !initialProvider ? prev : {...prev, provider: initialProvider})
      return
    }
    let alive = true
    Promise.all([agentApi.providers(), agentApi.config()]).then(([list, cfg]) => {
      if (!alive) return
      const restored = herdrAgentId(list, history.at(-1)?.provider)
      const provider = restored || defaultHerdrAgent(list, cfg?.default_provider)
      setProviders(herdrAgents(list))
      setCard(cur => !cur.provider && !cur.messages.length && !cur.sessionId ? {...cur, provider} : cur)
    }).catch(e => { if (alive) setCard(cur => ({...cur, error: errorText(e)})) })
    if (!reviewing) void refreshHerdr()
    return () => { alive = false }
  }, [root, refreshHerdr, reviewing, pick, history, initialProvider])

  useEffect(() => reviewing ? undefined : onHerdrEvent(() => { void refreshHerdr() }), [refreshHerdr, reviewing])
  useEffect(() => onAgentEvent(ev => {
    if (ev.card_id !== cardRef.current.id) return
    const disconnected = ev.type === 'status' && ev.status === 'disconnected'
    const incomplete = ev.type === 'turn_done' && ev.stop_reason && !['end_turn', 'cancelled'].includes(ev.stop_reason)
    const failure = disconnected ? tr('会话已断开') : incomplete ? tr('回复未完成，请重试') : ''
    setCard(cur => applyAgentEvent(cur, reviewing && failure && !ev.error ? {...ev, error: failure} : ev))
    if (ev.terminal && (ev.type === 'turn_done' || ev.status === 'blocked' || ev.status === 'ready')) {
      void refreshHerdr()
    }
  }), [refreshHerdr, reviewing])

  useEffect(() => () => {
    const id = cardRef.current.id
    if (cardRef.current.messages.length || cardRef.current.sessionId || pendingRef.current) {
      void Promise.resolve(pendingRef.current).catch(() => {}).then(() => agentApi.close(id).catch(() => {}))
    }
  }, [])

  const list = pick ? choices ?? [] : providers
  const providerInfo = list.find(p => p.id === card.provider)
  const providerLabel = providerDisplayName(card.provider, list)
  const terminals = useMemo(() => [...(herdr?.terminals || [])].sort((a, b) => Number(!!b.in_vault) - Number(!!a.in_vault)), [herdr?.terminals])
  const liveTerm = card.terminal ? terminals.find(t => t.address === card.terminal) : undefined
  const isBlocked = !!card.terminal && (card.status === 'blocked' || liveTerm?.status === 'blocked')
  const viewing = !!card.terminal && !!card.sessionId && !!card.generation
  const busy = !!card.turnId
  const locked = busy || card.policyPending || card.status === 'connecting'
  const branchTurns = turns?.length ? turns : history
  const prior = branchTurns.at(-1)
  const reply: AgentMessage | undefined = card.messages.at(-1) ?? (prior ? {
    id: prior.id, role: 'assistant', text: prior.reply, done: prior.status !== 'running' && prior.status !== 'blocked',
    cancelled: prior.status === 'stopped', error: prior.status === 'error' ? prior.reply || tr('AI 请求失败') : '',
  } : undefined)
  useEffect(() => { setChoice(undefined) }, [reply?.id])
  const publishSpan = useEffectEvent((span: FollowUpSpan) => onSpan?.(span))
  useEffect(() => {
    if (!submitted.current) return
    const span = followUpSpan(card, submitted.current, isBlocked, Date.now())
    if (span) publishSpan(span)
  }, [card, isBlocked])
  const canContinue = reviewing && !locked && !isBlocked && !card.permissions.length &&
    (card.status === 'ready' || card.status === 'idle') && reply?.role === 'assistant' && reply.done &&
    !reply.cancelled && !reply.error && (viewing || !!reply.text.trim())
  const offerResolution = canContinue && onResolve
  const planSource = canContinue && !viewing ? reply.text : ''
  const plans = useMemo(() => planSource ? followUpPlans(planSource) : [], [planSource])
  const chosen = choice && choice.turn === reply?.id ? plans.find(plan => plan.id === choice.id) : undefined

  useEffect(() => {
    if (active && feedRef.current) feedRef.current.scrollTop = mapOpen ? 0 : feedRef.current.scrollHeight
  }, [active, mapOpen, card.messages, card.permissions.length, isBlocked, offerResolution])
  useEffect(() => {
    if (active && !pick) inputRef.current?.focus({preventScroll: true})
  }, [active, pick])

  async function resetSession(nextProvider = cardRef.current.provider) {
    const prevId = cardRef.current.id
    const next = {...makeWorkflowCard(defaultHerdrAgent(list, nextProvider)), sendContext: cardRef.current.sendContext}
    cardRef.current = next
    setCard(next)
    setMapOpen(reviewing)
    try { await pendingRef.current?.catch(() => {}); await agentApi.close(prevId) } catch {}
  }

  async function attachTerminal(term: HerdrTerminal) {
    if (!root || locked) return
    const prevId = cardRef.current.id
    const prov = 'herdr:' + (term.agent || term.program || 'terminal')
    const next: AgentCardState = {
      ...makeWorkflowCard(prov),
      runtime: 'herdr',
      terminal: term.address,
      agentName: term.title || term.name || term.program || term.address,
      status: 'connecting',
    }
    cardRef.current = next
    setCard(next)
    void agentApi.close(prevId).catch(() => {})
    try {
      const starting = agentApi.start({vault_root: root, group_id: groupId, card_id: next.id, provider: prov, policy: next.policy, terminal: term.address})
      pendingRef.current = starting
      const info = await starting
      setCard(cur => cur.id === next.id && cur.status === 'connecting' ? {
        ...cur, sessionId: info.session_id, generation: info.generation, capabilities: info.capabilities,
        agentName: info.agent_name || cur.agentName, runtime: info.runtime || 'herdr', terminal: info.terminal || term.address, status: 'ready', error: '',
      } : cur)
      void refreshHerdr()
    } catch (e) {
      setCard(cur => cur.id === next.id ? {...cur, status: 'error', error: tr('接入 Herdr 终端失败 · {0}', errorText(e))} : cur)
    } finally { pendingRef.current = null }
  }

  async function sendText(rawText: string, direct?: FollowUpIdea, retry?: {provider: string; scope: string[] | null}) {
    const previous = cardRef.current, trimmed = rawText.trim()
    if (!trimmed || !root || locked || pendingRef.current) return
    const cur = retry ? {...makeWorkflowCard(retry.provider), sendContext: retry.scope !== null} : previous
    const turn = uid('turn')
    let payload = trimmed
    const focus = reviewing && cur.sendContext ? retry?.scope ?? targets : []
    if (reviewing) {
      payload = direct ? buildDirectFollowUpPrompt(direct, followUp)
        : buildFollowUpPrompt(trimmed, cur.sendContext ? followUp : undefined, focus)
      if (!cur.sessionId && !direct) {
        payload = resumeFollowUpPrompt(branchTurns.filter(t => t.status === 'ok'), payload)
      }
      submitted.current = {id: turn, started: Date.now(), directions: pick ? [pick.id] : [], scope: cur.sendContext ? focus : null}
      // Stateless CLI failures do not tell us whether a mutating request already ran.
      alternate.current = direct && !retry && backup && backup !== cur.provider ? backup : ''
      if (retry) {
        if (previous.sessionId || previous.messages.length) void agentApi.close(previous.id).catch(() => {})
        setTargets(focus)
        setMapOpen(false)
      }
    } else if (cur.sendContext) {
      payload = buildWorkflowAIPrompt({root, schema, flow, error}) + '\n' + trimmed
    }
    // A retry can emit events for its new card before React commits the state update.
    const next = beginAgentTurn(cur, turn, [...focus, trimmed].join('\n'))
    cardRef.current = next
    setCard(next)
    try {
      const req = agentApi.prompt({
        card_id: cur.id, vault_root: root, group_id: reviewing ? undefined : groupId, turn_id: turn, provider: cur.provider, policy: cur.policy,
        terminal: cur.terminal, herdr_text: reviewing, text: payload, send_context: false,
      })
      pendingRef.current = req
      await req
    } catch (e) {
      setCard(prev => applyAgentEvent(prev, {
        card_id: cur.id, turn_id: turn, generation: prev.generation || 0, session_id: prev.sessionId, type: 'error', error: errorText(e),
      }))
    } finally { pendingRef.current = null }
  }

  const failed = prior && prior.id === reply?.id && (prior.status === 'error' || prior.status === 'stopped') ? prior : undefined
  const retry = failed && retryRequest(failed, pick)
  function resend(provider: string) {
    if (retry) void sendText(retry.text, retry.direct, {provider, scope: retry.scope})
  }
  // Wait until the failed attempt is in the trace. Restored turns have no live submission.
  const tryBackup = useEffectEvent(() => {
    if (turns?.length !== 1 || !pick || !failed || !retry?.direct || !reply || !backup ||
        alternate.current !== backup || submitted.current?.id !== failed.id ||
        !choices?.some(p => p.id === backup) || !canFailOver(reply)) return
    alternate.current = ''
    resend(backup)
  })
  useEffect(() => {
    if (!failed) return
    let live = true
    void Promise.resolve(pendingRef.current).catch(() => {}).then(() => { if (live) tryBackup() })
    return () => { live = false }
  }, [failed, choices, backup])

  const startPick = useEffectEvent((idea: FollowUpIdea) => {
    if (!submitted.current) void sendText(idea.draft, idea)
  })
  useEffect(() => {
    if (!pick || !root || history.length || !card.provider) return
    // Wait for the event subscription to settle, including Strict Mode's test remount.
    const timer = setTimeout(() => startPick(pick), 0)
    return () => clearTimeout(timer)
  }, [pick, root, history, card.provider])

  function submit() {
    if (!card.provider || !request.trim() || locked || !root || pendingRef.current) return
    if (reviewing) {
      setMapOpen(false)
      setSelected([])
    }
    if (!hasDraft) setInput('')
    void sendText(request)
    inputRef.current?.focus()
  }

  async function cancelTurn() {
    alternate.current = ''
    const cur = cardRef.current
    if (!cur.turnId) return
    try { await pendingRef.current; await agentApi.cancel(cur.id, cur.turnId) }
    catch (e) { setCard(prev => prev.turnId === cur.turnId ? {...prev, error: errorText(e)} : prev) }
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
    starters.unshift(['alert', tr('帮我修复校验报错'), tr('当前 .wuwei/workflows.yaml 存在校验报错，请先 inspect_workflows 排查原因，修正后保存并用 simulate_workflow 验证。')])
  }

  const statusLabel = isBlocked ? tr('等待终端确认') : card.permissions.length ? tr('等待确认') : {
    connecting: tr('正在连接 Herdr…'),
    running: tr('生成中…'),
    blocked: tr('等待终端确认'),
    cancelling: tr('正在停止…'),
    ready: card.mcpVerified ? tr('Wuwei MCP 已调用') : tr('Herdr 会话就绪'),
    error: tr('请求失败'),
    disconnected: tr('会话已断开'),
    idle: tr('发送后接入 Herdr'),
  }[card.status]

  const panel = <section className="wf-ai-pane" aria-label={tr('工作流 AI 助手')} hidden={!active}>
    {!pick && <div className="wf-ai-subbar">
      <div className="agent-status" title={card.error || statusLabel}>
        <i data-state={isBlocked ? 'blocked' : card.status} /><span>{statusLabel}</span>
      </div>
      <div className="wf-ai-subbar-actions">
        {reviewing && (card.messages.length > 0 || branchTurns.length > 0) && <button type="button" className="plain-button wf-follow-toggle"
          disabled={locked || isBlocked} aria-pressed={mapOpen} onClick={() => setMapOpen(!mapOpen)}>
          <Icon name={mapOpen ? 'left' : 'workflow'} />{mapOpen ? tr('返回对话') : tr('跟进脑图')}
        </button>}
        {!reviewing && herdr?.available && terminals.length > 0 && !card.terminal && (
          <select className="herdr-attach-select" aria-label={tr('接入 Herdr 终端')} disabled={locked} value=""
            onFocus={() => void refreshHerdr()}
            onChange={e => { const t = terminals.find(x => x.address === e.target.value); if (t) void attachTerminal(t) }}>
            <option value="">{tr('接入 Herdr ({0})…', terminals.length)}</option>
            {terminals.map(t => <option key={t.address} value={t.address}>{t.in_vault ? '★ ' : ''}{[t.address, t.title || t.agent].filter(Boolean).join(' · ')}</option>)}
          </select>
        )}
        {card.terminal && <span className="herdr-badge" data-status={liveTerm?.status || card.status}>{card.terminal}</span>}
        {!reviewing && (card.messages.length > 0 || card.sessionId) && (
          <button type="button" className="icon-button" title={tr('新建对话')} aria-label={tr('新建对话')} disabled={locked}
            onClick={() => void resetSession()}><Icon name="refresh" /></button>
        )}
      </div>
    </div>}

    {!card.provider && <div className="agent-provider-note" role="status">
      {tr('未找到可用的 Herdr 智能体')}
      <button type="button" className="text-button" onClick={() => openSettings('machines')}>{tr('AI 设置')}</button>
    </div>}
    {dirty && <div className="wf-ai-dirty-tip">
      <Icon name="alert" /><span>{tr('画布有未保存更改，AI 保存后可点击顶部提示加载最新。')}</span>
    </div>}

    {viewing && active && !mapOpen && (
      <HerdrScreen key={card.generation} id={card.id} generation={card.generation!} live={liveTerm} save={() => {}} />
    )}

    <div className={viewing && !mapOpen ? 'agent-notices' : 'agent-feed wf-ai-feed'} ref={feedRef}>
      {reviewing && mapOpen && <WorkflowFollowUpMap report={followUp} focus={targets} selected={selected} options={options}
        includeContext={card.sendContext} chooseDirections={chooseDirections}
        chooseTargets={next => { setAutoScope(false); setTargets(next) }} />}
      {!viewing && !reviewing && !card.messages.length && (
        <div className="wf-ai-empty">
          <strong>{tr('用自然语言设计工作流')}</strong>
          <p>{tr('直接描述触发条件和动作，AI 会结合当前库 Schema 修改并校验工作流，左侧画布实时同步。')}</p>
          <div className="agent-starters">
            {starters.map(([icon, label, text]) => (
              <button key={label} type="button" className="agent-starter" onClick={() => { setInput(text); inputRef.current?.focus() }}>
                <Icon name={icon} /><span>{label}</span>
              </button>
            ))}
          </div>
        </div>
      )}
      {!viewing && !card.messages.length && providerInfo && !providerInfo.available && (
        <div className="agent-provider-note" data-ok="false">
          <span>{providerDetail(providerInfo) || tr('当前 Agent 不可用')}</span>
          {providerInfo.install_hint && <code>{providerInfo.id === 'herdr:agy' ? tr('安装 Antigravity CLI (agy)') : providerInfo.install_hint}</code>}
          <button type="button" className="text-button" onClick={() => openSettings('machines')}>{tr('AI 设置')}</button>
        </div>
      )}
      {!viewing && !reviewing && card.messages.map(m => <WorkflowMsg key={m.id} msg={m} providerLabel={providerLabel} />)}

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
    </div>

    {pick && !busy && reply?.done && <div className="wf-current-model">
      <span>{providerLabel}</span>
      <AgentModelPicker root={root} provider={card.provider} disabled={locked} />
    </div>}
    {failed && !mapOpen && <div className="wf-retry" role="group" aria-label={tr('重试')}>
      {card.provider === 'herdr:codex' && /^HTTP (?:400|404) · model_not_found · /.test(failed.reply) && <>
        <span>{tr('当前模型不可用，请选择其他模型后重试。')}</span>
        <button className="text-button" type="button" onClick={() => openSettings('machines')}>{tr('AI 设置')}</button>
      </>}
      {retry ? <>
        <button className="plain-button" type="button" disabled={locked || !card.provider} onClick={() => resend(card.provider)}>{tr('重试')}</button>
        {choices?.filter(p => p.id !== card.provider).map(p => <div className="wf-model-pair" key={p.id}>
          <button className="plain-button" type="button" disabled={locked} onClick={() => resend(p.id)}>
            {tr('用 {0} 重试', providerName(p))}
          </button>
          <AgentModelPicker root={root} provider={p.id} disabled={locked} />
        </div>)}
      </> : <span>{tr('请先核对本轮进度，再输入后续要求。')}</span>}
    </div>}
    {plans.length > 0 && reply && !mapOpen && <section className="wf-plans" aria-label={tr('选择执行方案')}>
      <strong>{tr('选择执行方案')}</strong>
      <div className="wf-plan-options">
        {plans.map(plan => <button type="button" key={plan.id} aria-pressed={chosen === plan}
          onClick={() => setChoice(chosen === plan ? undefined : {turn: reply.id, id: plan.id, details: ''})}>
          <b>{plan.id}</b><span>{plan.title}</span>{chosen === plan && <Icon name="check" />}
        </button>)}
      </div>
      {chosen && choice && <>
        <textarea rows={2} aria-label={tr('补充要求')} placeholder={tr('补充要求或回答上方的待确认问题…')}
          value={choice.details} onChange={e => setChoice({...choice, details: e.target.value})} />
        <div className="wf-review-actions">
          <small>{tr('仍有未确认的事项时，AI 会先询问。')}</small>
          <button type="button" className="plain-button" onClick={() => setChoice(undefined)}>{tr('取消')}</button>
          <button type="button" className="primary-button" disabled={!card.provider} onClick={() => void sendText(planRequest(chosen, choice.details))}>
            <Icon name="play" />{tr('执行方案 {0}', chosen.id)}
          </button>
        </div>
      </>}
    </section>}
    {offerResolution && !mapOpen && !chosen && <div className="wf-resolve-prompt" role="group" aria-label={tr('问题解决了吗？')}>
      <strong>{tr('问题解决了吗？')}</strong>
      <div className="wf-review-actions">
        <button type="button" className="plain-button" disabled={resolving} onClick={() => inputRef.current?.focus()}>
          {tr('继续跟进')}
        </button>
        <button type="button" className="primary-button" disabled={resolving} onClick={onResolve}>
          <Icon name="check" />{tr('已解决')}
        </button>
      </div>
    </div>}

    {chosen && !mapOpen ? null : pick ? busy ? <button type="button" className="plain-button wf-follow-stop" disabled={card.status === 'cancelling'}
      onClick={() => void cancelTurn()}><Icon name="stop" />{tr('停止生成')}</button>
    : reply?.done && <form className="wf-follow-continue" onSubmit={e => { e.preventDefault(); submit() }}>
      <textarea ref={inputRef} rows={1} value={input} aria-label={tr('跟进要求')} placeholder={tr('继续跟进')}
        onChange={e => setInput(e.target.value)}
        onKeyDown={e => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && e.keyCode !== 229) { e.preventDefault(); submit() } }} />
      <button type="submit" className="agent-send-btn primary-button" disabled={!card.provider || !request.trim() || locked} aria-label={tr('发送')}>
        <Icon name="arrowUp" />
      </button>
    </form> : <form className="agent-composer wf-ai-composer" onSubmit={e => { e.preventDefault(); submit() }}>
      <div className="agent-composer-box">
        <div className="agent-context">
          <label className="agent-context-toggle" title={reviewing ? tr('附带本次运行结果') : tr('发送时自动附带当前库 Schema、当前工作流和 MCP 规则')}>
            <input type="checkbox" checked={card.sendContext} onChange={e => setCard(prev => ({...prev, sendContext: e.target.checked}))} />
            <span>{reviewing ? tr('附带本次运行结果') : tr('附带工作流上下文')}</span>
          </label>
          {reviewing && card.sendContext && <span className="wf-follow-focus" title={targets.join('\n')}>
            {targets.length > 1 ? tr('已选 {0} 个对象', targets.length) : targets[0] || tr('本次运行')}
          </span>}
          {flow && <span className="wf-ai-ctx-pill">{flow.name || flow.id}</span>}
        </div>
        {reviewing && card.sendContext && <details className="wf-review-context">
          <summary>{tr('查看附带内容')}</summary><pre>{[targets.join('\n'), followUp].filter(Boolean).join('\n\n')}</pre>
        </details>}
        {(hasDraft ? parts : [null]).map((part, i) => <div key={part?.key ?? 'input'} className="wf-follow-field">
          {part && <strong className="wf-follow-caption">{tr('跟进草稿')} · {part.label}</strong>}
          <textarea ref={i === 0 ? inputRef : undefined} rows={part ? 3 : 2}
            aria-label={parts.length > 1 ? part?.label : reviewing ? tr('跟进要求') : tr('工作流设计需求')}
            placeholder={viewing ? tr('发送到 {0}…', card.terminal) : reviewing ? tr('跟进要求') : tr('描述你想要的工作流，例如：任务全部完成时自动归档项目…')}
            value={part?.text ?? input} onChange={e => {
              const text = e.target.value
              if (part) setDrafts(prev => new Map(prev).set(part.key, text))
              else setInput(text)
            }}
            onKeyDown={e => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && e.keyCode !== 229) { e.preventDefault(); submit() } }} />
        </div>)}
        <div className="agent-toolbar">
          <select className="agent-select provider" aria-label={tr('选择 AI Agent')} disabled={locked} value={card.provider}
            onChange={e => void resetSession(e.target.value)}>
            {!list.some(p => p.id === card.provider) && <option value={card.provider}>{providerLabel}</option>}
            {list.map(p => <option key={p.id} value={p.id}>{providerName(p)}</option>)}
          </select>
          {!card.terminal && <AgentModelPicker root={root} provider={card.provider} disabled={locked} />}
          {busy ? (
            <button type="button" className="agent-stop-btn" title={tr('停止生成')} aria-label={tr('停止生成')}
              disabled={card.status === 'cancelling'} onClick={() => void cancelTurn()}><Icon name="stop" /></button>
          ) : (
            <button type="submit" className={hasDraft ? 'primary-button wf-follow-send' : 'primary-button agent-send-btn'} disabled={!card.provider || !request.trim() || locked}
              title={tr('Enter 发送，Shift + Enter 换行')} aria-label={hasDraft ? tr('按草稿跟进') : tr('发送')}>
              <Icon name={hasDraft ? 'send' : 'arrowUp'} />{hasDraft && tr('按草稿跟进')}
            </button>
          )}
        </div>
      </div>
    </form>}
  </section>
  if (!reviewing) return panel
  return slot && active ? createPortal(panel, slot) : null
}
