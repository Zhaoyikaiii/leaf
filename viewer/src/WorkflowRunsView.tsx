import {defaultHerdrAgent, herdrAgentId, herdrAgents} from './agentModels'
import {useEffect, useMemo, useRef, useState, type ReactNode} from 'react'
import {WorkflowAIChat} from './WorkflowAIChat'
import {AgentModelPicker} from './AgentModelPicker'
import {SuggestionRequest, WorkflowSuggestions, type FollowUpThread, type RunSuggestions} from './WorkflowSuggestions'
import type {FollowUpIdea} from './workflowFollowUp'
import {useFollowUpHistory} from './useFollowUpHistory'
import {agentApi, copyText, workflowApi, errorText, type AgentProvider} from './api'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {WorkflowView, WorkflowRecord} from './mygo'
import {WorkflowApprovalButtons, WorkflowPauseButton, WorkflowScheduleButton} from './WorkflowControls'
import {blockIcon, blockLabel} from './WorkflowCanvas'
import {
  describeCron, describeRun, runFollowUpContext, extractTraceOutcome, formatDuration, formatUpcomingRun, latestRuns, liveRun, parseAgentTrace, parseApprovalPrompt,
  levelLabel, runLevels, type RunLevel, type AgentTraceNode, type Block, type TraceOutcome, type WorkflowFocusRequest,
} from './workflows'

const traceNodeIcon: Record<AgentTraceNode['kind'], string> = {
  thought: 'sparkles',
  command: 'terminal',
  file: 'file',
  mcp: 'network',
  tool: 'bolt',
  approval: 'alert',
  result: 'check',
}

function renderRichLine(text: string) {
  const parts = text.split(/(https?:\/\/[^\s)）\]】]+)/g)
  return parts.map((part, i) => {
    if (!/^https?:\/\//.test(part)) return part
    const pr = /^https?:\/\/github\.com\/[^/]+\/([^/]+)\/pull\/(\d+)/.exec(part)
    const label = pr ? `${pr[1]}#${pr[2]} ↗` : part.replace(/^https?:\/\//, '').slice(0, 44) + ' ↗'
    return <a key={i} className="wf-result-link" href={part} target="_blank" rel="noreferrer">{label}</a>
  })
}

function ReadableResultCard({text, outcome, hideBanner}: {text: string; outcome: TraceOutcome; hideBanner?: boolean}) {
  const lines = text.split(/\r?\n/)
    .map(l => l.trim())
    .filter(l => l && !/^[─━═\-│├┼]+$/.test(l) && !/^\[\d+\]:\s/.test(l))
  const readableLines = lines.filter(l => !l.includes('│'))

  return <div className="wf-result-card" data-verdict={outcome.verdict}>
    {!hideBanner && (
      <div className="wf-result-banner" data-verdict={outcome.verdict}>
        <span className="wf-result-badge" data-verdict={outcome.verdict}>
          <Icon name={outcome.verdict === 'ok' ? 'check' : 'alert'} />
          <span>{outcome.badge}</span>
        </span>
        <p className="wf-result-headline">{outcome.headline}</p>
      </div>
    )}
    {readableLines.length > 0 && (
      <div className="wf-result-lines">
        {readableLines.map((line, i) => {
          const clean = line.replace(/\*\*(.+?)\*\*/g, '$1')
          if (/^\d+\.\s+/.test(clean) && !clean.includes('http')) {
            return <h5 key={i} className="wf-result-heading">{clean}</h5>
          }
          if (/^[•\-*]\s+/.test(clean)) {
            return <div key={i} className="wf-result-bullet"><i /><span>{renderRichLine(clean.replace(/^[•\-*]\s+/, ''))}</span></div>
          }
          if (!hideBanner && /^(?:结论|总结|结果|Summary|Conclusion)[:：]/i.test(clean)) return null
          return <p key={i} className="wf-result-para">{renderRichLine(clean)}</p>
        })}
      </div>
    )}
  </div>
}

function AgentTraceTree({nodes, outcome, running, hideResultBanner}: {nodes: AgentTraceNode[]; outcome: TraceOutcome; running: boolean; hideResultBanner?: boolean}) {
  if (!nodes.length) {
    return <div className="wf-atree-empty">
      {outcome.verdict === 'paused' ? tr('执行已暂停') : running ? tr('正在启动智能体，等待执行步骤…') : tr('本次执行未捕获到步骤 Trace')}
    </div>
  }
  return <ol className="wf-atree wf-atree-stage">
    {nodes.map((node, i) => {
      const hasBody = !!(node.detail || node.children?.length)
      const defaultOpen = node.kind === 'result' || node.kind === 'approval' || node.kind === 'command' || i === nodes.length - 1
      return <li key={node.id} className="wf-atree-item" data-kind={node.kind}>
        <span className="wf-atree-rail" aria-hidden="true">
          <span className="wf-atree-node"><Icon name={traceNodeIcon[node.kind]} /></span>
          {(i < nodes.length - 1 || running) && <i className="wf-atree-stem" />}
        </span>
        {hasBody ? (
          <details className="wf-atree-branch" open={defaultOpen}>
            <summary>
              <Icon name="right" />
              <b>{node.title}</b>
              {node.meta && <span className="wf-atree-meta">{node.meta}</span>}
            </summary>
            {node.children && node.children.length > 0 && (
              <ul className="wf-atree-children">
                {node.children.map((child, ci) => <li key={ci}><code>{child}</code></li>)}
              </ul>
            )}
            {node.detail && (
              node.kind === 'result'
                ? <ReadableResultCard text={node.detail} outcome={outcome} hideBanner={hideResultBanner} />
                : <pre className="wf-atree-detail">{node.detail}</pre>
            )}
          </details>
        ) : (
          <div className="wf-atree-leaf">
            <b>{node.title}</b>
            {node.meta && <span className="wf-atree-meta">{node.meta}</span>}
          </div>
        )}
      </li>
    })}
    {running && outcome.verdict === 'running' && (
      <li className="wf-atree-item" data-kind="running">
        <span className="wf-atree-rail" aria-hidden="true">
          <span className="wf-atree-node"><i className="wf-live-dot" data-status="running" /></span>
        </span>
        <div className="wf-atree-leaf wf-atree-pending">{tr('正在执行下一步…')}</div>
      </li>
    )}
  </ol>
}

function AgentSpanStage({record, viewMode, children}: {record: WorkflowRecord; viewMode: 'tree' | 'raw'; children?: ReactNode}) {
  const live = liveRun(record)
  const isBlockedLive = live && record.status === 'blocked'
  const paused = live && record.status === 'paused'
  const isRunning = live && !paused
  const logRef = useRef<HTMLPreElement>(null)
  const traceNodes = useMemo(() => parseAgentTrace(record.output, record.action.prompt), [record.output, record.action.prompt])
  const outcome = useMemo(() => extractTraceOutcome(record), [record])
  const approvalInfo = useMemo(() => (isBlockedLive ? parseApprovalPrompt(record.output) : null), [isBlockedLive, record.output])

  useEffect(() => {
    const el = logRef.current
    if (el && isRunning && viewMode === 'raw') el.scrollTop = el.scrollHeight
  }, [record.output, isRunning, viewMode])

  return <div className="wf-stage-agent">
    {isBlockedLive && record.terminal && approvalInfo && (
      <div className="wf-trace-approve wf-stage-approve" role="alert">
        <div className="wf-trace-approve-msg">
          <Icon name="alert" />
          <div>
            <strong>{approvalInfo.title}</strong>
            <span>{approvalInfo.selected ? tr('批准后将确认：{0}', approvalInfo.selected) : approvalInfo.question}</span>
          </div>
        </div>
        {approvalInfo.subject && <pre className="wf-trace-approve-code">{approvalInfo.subject}</pre>}
        <div className="wf-trace-approve-actions">
          <WorkflowApprovalButtons terminal={record.terminal} signature={approvalInfo.signature} />
          <button type="button" className="plain-button" onClick={() => void agentApi.focusHerdr(record.terminal!, 'focus').catch(() => {})}>
            <Icon name="terminal" /><span>{tr('打开终端')}</span>
          </button>
        </div>
      </div>
    )}

    {record.error && <div role="alert" className="inline-error wf-stage-error"><Icon name="alert" /><span>{record.error}</span></div>}

    <div className="wf-stage-trace-box" data-running={live && record.status === 'running'}>
      {viewMode === 'tree' ? (
        <AgentTraceTree nodes={traceNodes} outcome={outcome} running={isRunning} hideResultBanner={!isRunning} />
      ) : (
        <pre ref={logRef} className="wf-stage-raw-log">
          {record.output || (paused ? tr('执行已暂停') : isRunning ? tr('正在启动智能体，等待实时输出…') : tr('本次执行未捕获到终端输出'))}
        </pre>
      )}
      {children}
    </div>

    {record.action.prompt && (
      <details className="wf-span-prompt">
        <summary>
          <Icon name="right" />
          <span>{tr('查看提示词')}</span>
          <small>{tr('{0} 字', record.action.prompt.length)}</small>
        </summary>
        <pre>{record.action.prompt}</pre>
      </details>
    )}
  </div>
}

export function WorkflowRunsView({
  visible = true,
  runs,
  root,
  view,
  onScheduleSaved,
  onRunUpdated,
  onError,
  workflowNames,
  workflowRecords,
  preferredWorkflowId,
  focusRequest,
  launchedRunId,
  dirty,
  busy,
  onRunJob,
  onEditWorkflow,
  onOpenNote,
}: {
  visible?: boolean
  runs: ReturnType<typeof describeRun>[]
  root: string
  view: WorkflowView
  onScheduleSaved: (view: WorkflowView) => void
  onRunUpdated: (view: WorkflowView) => void
  onError: (message: string) => void
  workflowNames: Map<string, string>
  workflowRecords?: Map<string, string>
  preferredWorkflowId?: string
  focusRequest?: WorkflowFocusRequest
  launchedRunId?: string
  dirty: boolean
  busy: boolean
  onRunJob: (id: string) => void
  onEditWorkflow: (id: string) => void
  onOpenNote?: (path: string) => void
}) {
  const scheduled = view.scheduled ?? []
  const recentRecords = view.recent ?? []
  const [selectedId, setSelectedId] = useState(focusRequest?.runId || '')
  const [viewMode, setViewMode] = useState<'tree' | 'raw'>('tree')
  const [copied, setCopied] = useState(false)
  const [stopping, setStopping] = useState(false)
  const [now, setNow] = useState(() => new Date())

  useEffect(() => {
    if (!visible) return
    setNow(new Date())
    const id = window.setInterval(() => setNow(new Date()), 1000)
    return () => window.clearInterval(id)
  }, [visible])

  const [filter, setFilter] = useState<'all' | RunLevel>('all')
  const [savingResolution, setSavingResolution] = useState(false)
  const [checked, setChecked] = useState<Set<string>>(() => new Set())
  const [lastBatch, setLastBatch] = useState<string[]>([])
  const selectAllRef = useRef<HTMLInputElement>(null)
  const [chats, setChats] = useState(new Map<string, FollowUpThread>())
  const [slots, setSlots] = useState(new Map<string, HTMLDivElement>())
  const followRef = useRef<HTMLDivElement>(null)
  const [suggestions, setSuggestions] = useState(new Map<string, RunSuggestions>())
  const [openChat, setOpenChat] = useState('')
  const backupKey = 'leaf.workflow.followUp.backup:' + root
  const [backup, setBackup] = useState('')
  const [choices, setChoices] = useState<AgentProvider[]>([])
  const [primary, setPrimary] = useState('')
  useEffect(() => {
    if (!visible || !root) return
    let live = true
    Promise.all([agentApi.providers(), agentApi.config().catch(() => undefined)]).then(([list, cfg]) => {
      if (!live) return
      const available = herdrAgents(list)
      setChoices(available)
      setPrimary(prev => available.some(p => p.id === prev) ? prev : defaultHerdrAgent(available, cfg?.default_provider))
      try { setBackup(localStorage.getItem(backupKey) || '') } catch { /* Keep the session choice. */ }
    }).catch(() => { if (live) { setChoices([]); setPrimary('') } })
    return () => { live = false }
  }, [visible, root, backupKey])
  function chooseBackup(provider: string) {
    setBackup(provider)
    try { localStorage.setItem(backupKey, provider) } catch { /* Session only. */ }
  }

  function showFilter(next: typeof filter, runId = '') {
    setFilter(next)
    setSelectedId(runId)
    setOpenChat('')
    setChecked(new Set())
    setLastBatch([])
  }

  useEffect(() => {
    if (focusRequest?.panel !== 'activity') return
    showFilter('all', focusRequest.runId)
  }, [focusRequest])
  useEffect(() => {
    if (launchedRunId) showFilter('all', launchedRunId)
  }, [launchedRunId])
  const filters = ['all', ...runLevels] as const
  const visibleRuns = useMemo(() => filter === 'all' ? runs : runs.filter(r => r.outcome.verdict === filter), [runs, filter])
  const selectable = useMemo(() => new Set(visibleRuns
    .filter(r => r.alert && r.main.causation_id)
    .map(r => r.trace.causation_id)), [visibleRuns])
  // Snapshot the selection. A new alert arriving after "select all" stays unchecked.
  const selected = [...selectable].filter(id => checked.has(id))
  const allChecked = selected.length > 0 && selected.length === selectable.size
  const undoIds = runs.filter(r => r.main.acknowledged && lastBatch.includes(r.trace.causation_id))
    .map(r => r.trace.causation_id)

  useEffect(() => {
    setChecked(prev => {
      const keep = [...prev].filter(id => selectable.has(id))
      return keep.length === prev.size ? prev : new Set(keep)
    })
  }, [selectable])
  useEffect(() => {
    if (selectAllRef.current) selectAllRef.current.indeterminate = selected.length > 0 && !allChecked
  }, [selected.length, allChecked, visible])

  function toggleChecked(id: string) {
    setChecked(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }
  const active = visibleRuns.find(r => r.trace.causation_id === selectedId)
    ?? visibleRuns.find(r => r.records.some(rec => rec.workflow_id === preferredWorkflowId))
    ?? visibleRuns[0]
  const activeTrace = active?.trace
  const activeRecords = active?.records ?? []
  const primaryRecord = active?.main
  const primaryOutcome = active?.outcome
  const resolved = !!primaryRecord?.acknowledged
  const threads = [...chats].filter(([, chat]) => chat.runId === activeTrace?.causation_id)

  function setResolved(run: typeof active, value: boolean) {
    if (run.rank || !run.main.causation_id || (value ? !run.alert : !run.main.acknowledged)) return
    return saveResolution([run.trace.causation_id], value, false)
  }

  async function saveResolution(ids: string[], value: boolean, batch: boolean) {
    if (savingResolution || !ids.length) return
    setSavingResolution(true)
    onError('')
    try {
      const target = batch ? {causation_ids: ids} : {causation_id: ids[0]}
      const updated = await workflowApi.setAcknowledged({root, ...target, acknowledged: value})
      onRunUpdated(updated)
      if (batch) {
        setChecked(new Set())
        setLastBatch(value ? ids : [])
      } else {
        setLastBatch(prev => prev.filter(id => id !== ids[0]))
      }
    } catch (e) { onError(errorText(e)) }
    finally { setSavingResolution(false) }
  }

  const suggested = suggestions.get(activeTrace?.causation_id)
  function reportForRun() {
    const name = workflowNames.get(primaryRecord.workflow_id) || primaryRecord.workflow_id
    return suggested?.report ?? threads[0]?.[1].report ?? runFollowUpContext(name, activeRecords)
  }

  function showSuggestions(show: boolean) {
    const id = activeTrace.causation_id
    if (show) {
      requestAnimationFrame(() => followRef.current?.scrollIntoView({block: 'nearest'}))
      if (suggested && !suggested.error) return
    }
    const request = show ? {report: reportForRun(), started: Date.now(), initialProvider: primary} : undefined
    setSuggestions(prev => {
      const next = new Map(prev)
      if (request) next.set(id, request)
      else next.delete(id)
      return next
    })
  }

  function attachThread(key: string) {
    return (node: HTMLDivElement | null) => setSlots(prev => {
      const next = new Map(prev)
      if (node) next.set(key, node)
      else next.delete(key)
      return next
    })
  }

  const history = useFollowUpHistory(root, visible && active && !active.rank && primaryRecord?.causation_id ? activeTrace.causation_id : '', suggestions, chats, data => {
    const id = activeTrace.causation_id
    const report = reportForRun()
    if (data.ideas.length) setSuggestions(prev => new Map(prev).set(id, {
      report, started: Date.now(), provider: data.provider, model: data.model, ideas: data.ideas,
    }))
    if (!data.threads.length) return
    const restored = data.threads.map(({pick, turns}) => {
      const key = JSON.stringify([id, pick?.id])
      return {key, thread: {runId: id, report, pick, turns, provider: pick ? turns.at(-1)?.provider || data.provider : undefined,
        attach: attachThread(key), restored: true}}
    })
    setChats(prev => {
      const next = new Map(prev)
      for (const {key, thread} of restored) next.set(key, thread)
      return next
    })
    setOpenChat(restored.sort((a,b) => b.thread.turns.at(-1)!.started - a.thread.turns.at(-1)!.started)[0].key)
  })

  function openThread(pick?: FollowUpIdea, resume?: string) {
    const id = activeTrace.causation_id
    const key = resume ?? JSON.stringify([id, pick?.id])
    setSelectedId(id)
    if (!chats.has(key)) {
      const report = reportForRun()
      // Keep each session alive when its trace is hidden or another run is selected.
      const attach = attachThread(key)
      const provider = pick ? suggested?.provider : undefined
      setChats(prev => prev.has(key) ? prev : new Map(prev).set(key, {runId: id, report, pick, provider, attach, turns: []}))
    }
    setOpenChat(key)
    requestAnimationFrame(() => followRef.current?.querySelector('[data-current=true]')?.scrollIntoView({block: 'nearest'}))
  }

  const followTrace = primaryRecord?.causation_id && !active.rank && (suggested || threads.length) ? <div ref={followRef}>
    <WorkflowSuggestions result={suggested} threads={threads} current={openChat} now={now.getTime()} onOpenNote={onOpenNote}
      choices={choices} backup={backup} chooseBackup={chooseBackup}
      run={{name: workflowNames.get(primaryRecord.workflow_id) || primaryRecord.workflow_id,
        time: activeTrace.time, status: resolved ? tr('已解决') : primaryOutcome.badge,
        sourcePath: primaryRecord.note_path || workflowRecords?.get(primaryRecord.workflow_id)}}
      choose={openThread} dismiss={() => showSuggestions(false)} retry={() => showSuggestions(true)} />
  </div> : null
  const traceHost = activeRecords.filter(r => r.action.type === 'agent_prompt').at(-1)

  const latestByWorkflow = useMemo(() => latestRuns(recentRecords), [recentRecords])

  const isPrimaryLive = !!primaryRecord && liveRun(primaryRecord)
  const elapsedMs = primaryRecord
    ? (isPrimaryLive ? Math.max(0, now.getTime() - new Date(primaryRecord.time).getTime()) : primaryRecord.duration_ms)
    : 0
  const durLabel = formatDuration(elapsedMs)

  const copyTrace = async () => {
    const text = primaryRecord?.output || ''
    if (!text) return
    try {
      await copyText(text)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1500)
    } catch {}
  }

  const stopTerminal = async () => {
    if (!primaryRecord?.terminal || stopping) return
    setStopping(true)
    try { await agentApi.killHerdr(primaryRecord.terminal) } catch {}
    finally { setStopping(false) }
  }

  const triggerLabel = (trigger: string) => (
    trigger === 'created' ? tr('新建时')
      : trigger.startsWith('manual:') ? tr('手动立即执行')
        : trigger.startsWith('schedule: ') ? describeCron(trigger.slice('schedule: '.length))
          : trigger
  )

  return <div className="wf-runs-layout" hidden={!visible}>
    {visible && <>
    <aside className="wf-runs-rail">
      {scheduled.length > 0 && (
        <section className="wf-runs-rail-section">
          <div className="wf-section-head">
            <h4>{tr('定时计划')}</h4>
            <span className="wf-sched-count">{tr('{0} 项', scheduled.length)}</span>
          </div>
          <div className="wf-sched-list">
            {scheduled.map(job => {
              const next = job.enabled ? formatUpcomingRun(job.next_run, now) : null
              const latestRec = latestByWorkflow.get(job.workflow_id)
              return <div className="wf-sched-card" key={job.workflow_id} data-enabled={job.enabled}>
                <div className="wf-sched-top">
                  <button type="button" className="wf-sched-name" title={tr('编辑工作流')} onClick={() => onEditWorkflow(job.workflow_id)}>
                    <i data-enabled={job.enabled} />
                    <b>{job.name || job.workflow_id}</b>
                  </button>
                  <span className="wf-sched-cron" title={job.cron}>{describeCron(job.cron)}</span>
                </div>
                <div className="wf-sched-row">
                  <span className="wf-sched-label">{tr('下次执行')}</span>
                  {next ? (
                    <span className="wf-sched-next"><strong>{next.clock}</strong>{next.relative && <em>{next.relative}</em>}</span>
                  ) : (
                    <span className="wf-sched-muted">{job.enabled ? tr('表达式无效') : tr('计划已暂停')}</span>
                  )}
                </div>
                {job.skipped_run && (
                  <div className="wf-sched-row">
                    <span className="wf-sched-label">{tr('本次已跳过')}</span>
                    <span className="wf-sched-skipped">{formatUpcomingRun(job.skipped_run, now)?.clock || job.skipped_run}</span>
                  </div>
                )}
                <div className="wf-sched-foot">
                  <WorkflowScheduleButton root={root} view={view} job={job} disabled={busy} dirty={dirty}
                    onSaved={onScheduleSaved} onError={onError} />
                  {latestRec && liveRun(latestRec) ? (
                    <WorkflowPauseButton root={root} record={latestRec} onSaved={onRunUpdated} onError={onError}
                      fallback={<button type="button" className="plain-button wf-sched-run"
                        onClick={() => showFilter('all', latestRec.causation_id || runs.find(r => r.records.includes(latestRec))?.trace.causation_id)}>
                        <Icon name="eye" />{tr('查看详情')}
                      </button>} />
                  ) : (
                    <button type="button" className="plain-button wf-sched-run" disabled={busy || dirty}
                      title={dirty ? tr('请先保存后再立即执行') : tr('立即派发执行该定时工作流')}
                      onClick={() => onRunJob(job.workflow_id)}>
                      <Icon name="play" />{tr('开始执行')}
                    </button>
                  )}
                </div>
              </div>
            })}
          </div>
        </section>
      )}

      <section className="wf-runs-rail-section wf-runs-history">
        <div className="wf-section-head">
          <h4>{tr('执行记录')}</h4>
        </div>
        <div className="wf-review-filters" role="group" aria-label={tr('执行记录')}>
          {filters.map(key =>
            <button key={key} type="button" aria-pressed={filter === key} data-verdict={key}
              onClick={() => { if (filter !== key) showFilter(key) }}>
              {key === 'all' ? tr('全部') : levelLabel(key)}
              <small>{key === 'all' ? runs.length : runs.filter(r => r.outcome.verdict === key).length}</small>
            </button>)}
        </div>
        {(selectable.size > 0 || undoIds.length > 0) && <div className="wf-bulk-bar">
          {selectable.size > 0 && <div className="wf-bulk-row">
            <label title={tr('仅选择当前分类中未解决的告警')}>
              <input type="checkbox" ref={selectAllRef} checked={allChecked} disabled={savingResolution}
                aria-label={tr('全选当前告警')} onChange={() => setChecked(allChecked ? new Set() : new Set(selectable))} />
              {tr('全选')}<span>{selected.length} / {selectable.size}</span>
            </label>
            {selected.length > 0 && !allChecked && <button type="button" className="text-button"
              disabled={savingResolution} onClick={() => setChecked(new Set())}>{tr('清空选择')}</button>}
            <button type="button" className="primary-button" disabled={!selected.length || savingResolution}
              onClick={() => void saveResolution(selected, true, true)}>
              <Icon name="check" />{tr('批量解决')}
            </button>
          </div>}
          {undoIds.length > 0 && !selected.length && <div className="wf-bulk-row wf-bulk-result" role="status">
            <span>{tr('已解决 {0} 条告警', undoIds.length)}</span>
            <button type="button" className="text-button" disabled={savingResolution}
              onClick={() => void saveResolution(undoIds, false, true)}>{tr('撤销')}</button>
          </div>}
        </div>}
        {visibleRuns.length ? (
          <ul className="wf-runs-list">
            {visibleRuns.map(({trace, main, outcome}) => {
              const wfId = main?.workflow_id || ''
              const wfName = (wfId && workflowNames.get(wfId)) || wfId || trace.path
              const isSelected = activeTrace?.causation_id === trace.causation_id
              const live = liveRun(main)
              const dur = main ? formatDuration(live ? Math.max(0, now.getTime() - new Date(main.time).getTime()) : main.duration_ms) : ''
              const canSelect = selectable.has(trace.causation_id)
              const time = new Date(trace.time)
              return <li key={trace.causation_id} className="wf-run-row" data-checked={canSelect && checked.has(trace.causation_id)}>
                {canSelect && <label className="wf-run-check">
                  <input type="checkbox" disabled={savingResolution} checked={checked.has(trace.causation_id)}
                    aria-label={tr('选择 {0} · {1}', wfName, time.toLocaleString())}
                    onChange={() => toggleChecked(trace.causation_id)} />
                </label>}
                <button type="button" className="wf-run-item" data-verdict={outcome.verdict} data-active={isSelected} aria-current={isSelected}
                  onClick={() => { setSelectedId(trace.causation_id); if (!isSelected) setOpenChat('') }}>
                  <div className="wf-run-item-top">
                    <i className="wf-live-dot" data-status={outcome.verdict} />
                    <b>{wfName}</b>
                    <time>{time.toLocaleString([], {month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', hour12:false})}</time>
                  </div>
                  <div className="wf-run-item-mid">
                    <span className="wf-outcome-badge" data-verdict={outcome.verdict}>{outcome.badge}</span>
                    {dur && <small>{dur}</small>}
                    {trace.trigger && <small>{triggerLabel(trace.trigger)}</small>}
                    {main?.note_path && <span className="wf-run-note-tag" title={main.note_path}><Icon name="file" />{tr('已归档')}</span>}
                  </div>
                  {outcome?.headline && <p className="wf-run-item-headline">{outcome.headline}</p>}
                </button>
              </li>
            })}
          </ul>
        ) : (
          <p className="wf-hint">{filter === 'all' ? tr('暂无执行记录') : tr('此分类暂无记录')}</p>
        )}
      </section>
    </aside>

    <main className="wf-runs-stage">
      {activeTrace && primaryRecord ? <>
        <header className="wf-runs-stage-head">
          <div className="wf-runs-stage-title">
            <div className="wf-runs-stage-row">
              <i className="wf-live-dot" data-status={primaryOutcome.verdict} />
              <h3>{workflowNames.get(primaryRecord.workflow_id) || primaryRecord.workflow_id}</h3>
              {active.rank > 0 && <span className="wf-outcome-badge" data-verdict={primaryOutcome.verdict}>{primaryOutcome.badge}</span>}
              {durLabel && <span className="wf-runs-stage-dur">{durLabel}</span>}
            </div>
            <div className="wf-runs-stage-meta">
              <span>{new Date(activeTrace.time).toLocaleString([], {month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false})}</span>
              {activeTrace.trigger && <><i>·</i><span>{triggerLabel(activeTrace.trigger)}</span></>}
              {primaryRecord.target && <><i>·</i><code>{[primaryRecord.target, primaryRecord.action.model, primaryRecord.action.permission === 'yolo' ? 'YOLO' : ''].filter(Boolean).join(' · ')}</code></>}
              {workflowRecords?.get(primaryRecord.workflow_id) && onOpenNote && (
                <><i>·</i>
                <button type="button" className="text-button" title={workflowRecords.get(primaryRecord.workflow_id)}
                  onClick={() => onOpenNote(workflowRecords.get(primaryRecord.workflow_id)!)}>
                  <Icon name="link" />{tr('关联实体')}
                </button></>
              )}
              <button type="button" className="text-button" onClick={() => onEditWorkflow(primaryRecord.workflow_id)}>
                {tr('编辑工作流')}
              </button>
            </div>
          </div>

          <div className="wf-runs-stage-tools">
            {primaryRecord.note_path && onOpenNote && (
              <button type="button" className="plain-button wf-note-link-btn" title={primaryRecord.note_path}
                onClick={() => onOpenNote(primaryRecord.note_path!)}>
                <Icon name="file" /><span>{tr('打开记录笔记')}</span>
              </button>
            )}
            {primaryRecord.action.type === 'agent_prompt' && (
              <div className="wf-trace-mode" role="tablist" aria-label={tr('Trace 视图')}>
                <button type="button" role="tab" aria-selected={viewMode === 'tree'} onClick={() => setViewMode('tree')}>{tr('树状')}</button>
                <button type="button" role="tab" aria-selected={viewMode === 'raw'} onClick={() => setViewMode('raw')}>{tr('原文')}</button>
              </div>
            )}
            {primaryRecord.output && (
              <button type="button" className="plain-button" onClick={() => void copyTrace()}>
                <Icon name={copied ? 'check' : 'copy'} /><span>{copied ? tr('已复制') : tr('复制')}</span>
              </button>
            )}
            {primaryRecord.terminal && (
              <button type="button" className="plain-button"
                onClick={() => void agentApi.focusHerdr(primaryRecord.terminal!, 'focus').catch(() => {})}>
                <Icon name="terminal" /><span>{tr('打开终端')}</span>
              </button>
            )}
            <WorkflowPauseButton root={root} record={primaryRecord} onSaved={onRunUpdated} onError={onError} />
            {isPrimaryLive && primaryRecord.terminal && (
              <button type="button" className="plain-button wf-trace-stop" disabled={stopping} onClick={() => void stopTerminal()}>
                <Icon name="stop" /><span>{tr('停止')}</span>
              </button>
            )}
          </div>
        </header>

        <div className="wf-runs-stage-body" key={activeTrace.causation_id}>
          {!active.rank && <section className="wf-stage-summary" data-verdict={primaryOutcome.verdict}>
            <div className="wf-stage-summary-text">
              <div className="wf-stage-summary-head">
                <span className="wf-outcome-badge" data-verdict={primaryOutcome.verdict}>
                  <Icon name={active.alert ? 'alert' : 'check'} />
                  {primaryOutcome.badge}
                </span>
                {primaryOutcome.stepsCount > 0 && <small>{tr('共执行 {0} 步', primaryOutcome.stepsCount)}</small>}
              </div>
              <p>{primaryOutcome.headline}</p>
            </div>
            {primaryRecord.causation_id && <div className="wf-review-actions">
              {history.error ? <span className="wf-history-error" role="alert">
                {history.ready ? tr('跟进保存失败') : tr('跟进读取失败')} · {history.error}
                <button type="button" className="text-button" onClick={history.retry}>{tr('重试')}</button>
              </span> : (suggested?.ideas || threads.length > 0) &&
                <small className="wf-history-status">{history.saving ? tr('保存中…') : tr('跟进已保存')}</small>}
              {primary && (!suggested || suggested.error) && <div className="wf-model-pair">
                <select className="agent-select" aria-label={tr('建议智能体')} value={primary} onChange={e => setPrimary(e.target.value)}>
                  {choices.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
                </select>
                <AgentModelPicker root={root} provider={primary} />
              </div>}
              <button disabled={!history.ready} type="button" className="plain-button wf-suggest-btn" aria-expanded={!!suggested}
                onClick={() => showSuggestions(true)}>
                <Icon name="workflow" />{tr('AI 建议方向')}
              </button>
              <button disabled={!history.ready} type="button" className="plain-button wf-ai-btn" onClick={() => openThread()}>
                <Icon name="sparkles" />{tr('自定义跟进')}
              </button>
              {(active.alert || resolved) && <button type="button" disabled={savingResolution}
                className={resolved ? 'plain-button' : 'primary-button'} onClick={() => void setResolved(active, !resolved)}>
                {!resolved && <Icon name="check" />}{resolved ? tr('撤销解决') : tr('已解决')}
              </button>}
            </div>}
          </section>}
          {activeRecords.map((rec, idx) => {
            if (rec.action.type === 'agent_prompt') {
              return <div key={(rec.id || idx) + ':' + rec.time}>
                {rec !== primaryRecord && liveRun(rec) && <div className="wf-stage-step-head">
                  <strong>{rec.target || rec.action.id}</strong>
                  <WorkflowPauseButton root={root} record={rec} onSaved={onRunUpdated} onError={onError} />
                </div>}
                <AgentSpanStage record={rec} viewMode={viewMode}>{rec === traceHost && followTrace}</AgentSpanStage>
              </div>
            }
            const kind = rec.action.type as Block
            const detail = rec.action.type === 'scaffold' ? rec.target || rec.action.title
              : rec.action.field ? `${rec.action.field} = ${rec.action.value}` : rec.action.command
            return <div key={(rec.id || idx) + ':' + rec.time} className="wf-stage-step-card">
              <div className="wf-stage-step-head">
                <strong data-kind={kind}><Icon name={blockIcon[kind]} />{blockLabel(kind) || rec.action.type}</strong>
                {rec.target && <code>{rec.target}</code>}
                {!!rec.duration_ms && <small>{formatDuration(rec.duration_ms)}</small>}
              </div>
              {detail && <p>{detail}</p>}
              {rec.error && <span className="inline-error">{rec.error}</span>}
            </div>
          })}
          {!traceHost && followTrace && <div className="wf-stage-trace-box">{followTrace}</div>}
        </div>
      </> : filter !== 'all' ? (
        <div className="wf-empty">
          <div className="wf-empty-icon"><Icon name="list" /></div>
          <b>{tr('此分类暂无记录')}</b>
          <button type="button" className="plain-button" onClick={() => showFilter('all')}>{tr('全部记录')}</button>
        </div>
      ) : (
        <div className="wf-empty">
          <div className="wf-empty-icon"><Icon name="list" /></div>
          <b>{tr('暂无运行记录')}</b>
          <p>{tr('触发工作流或点击左侧「立即执行」，此处将大屏实时展示树状执行 Trace 与结论摘要。')}</p>
          {scheduled[0] && (
            <button type="button" className="primary-button" disabled={busy || dirty} onClick={() => onRunJob(scheduled[0].workflow_id)}>
              <Icon name="play" />{tr('立即执行')} {scheduled[0].name || scheduled[0].workflow_id}
            </button>
          )}
        </div>
      )}
    </main>
    </>}
    {Array.from(suggestions, ([id, result]) => !result.ideas && !result.error &&
      <SuggestionRequest key={id} report={result.report} initialProvider={result.initialProvider} backup={backup} update={value => setSuggestions(prev => {
        const current = prev.get(id)
        return current?.started === result.started ? new Map(prev).set(id, {...current, ...value}) : prev
      })} />)}
    {Array.from(chats, ([id, context]) => {
      const run = runs.find(r => r.trace.causation_id === context.runId)
      const show = visible && slots.has(id) && (id === openChat || !context.turns.at(-1)?.finished)
      return <WorkflowAIChat key={id} active={show} slot={slots.get(id)} dirty={false}
          followUp={context.report} pick={context.pick} initialProvider={context.pick ? herdrAgentId(choices, context.provider) || primary : undefined}
          restoredTurns={context.restored ? context.turns : undefined} turns={context.turns}
          choices={choices} backup={backup}
          ideas={!context.pick ? suggestions.get(context.runId)?.ideas : undefined}
          onSpan={span => setChats(prev => {
            const thread = prev.get(id)
            if (!thread) return prev
            const turns = [...thread.turns]
            const last = turns.at(-1)
            if (last?.id === span.id) turns[turns.length - 1] = {...span, finished: last.finished ?? span.finished}
            else turns.push(span)
            return new Map(prev).set(id, {...thread, turns})
          })}
          onResolve={show && run?.alert && run.main.causation_id ? () => void setResolved(run, true) : undefined}
          resolving={savingResolution} />
    })}
  </div>
}
