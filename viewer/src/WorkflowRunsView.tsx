import {useEffect, useMemo, useRef, useState} from 'react'
import {agentApi, copyText} from './api'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {ScheduledJob, WorkflowRecord} from './mygo'
import {blockIcon, blockLabel} from './WorkflowCanvas'
import {
  describeCron, extractTraceOutcome, formatDuration, formatUpcomingRun, parseAgentTrace, parseApprovalPrompt,
  type AgentTraceNode, type Block, type TraceOutcome, type TraceSpan, type WorkflowTrace,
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
          if (/^(?:结论|总结|结果|Summary|Conclusion)[:：]/i.test(clean)) return null
          return <p key={i} className="wf-result-para">{renderRichLine(clean)}</p>
        })}
      </div>
    )}
  </div>
}

function AgentTraceTree({nodes, outcome, running, hideResultBanner}: {nodes: AgentTraceNode[]; outcome: TraceOutcome; running: boolean; hideResultBanner?: boolean}) {
  if (!nodes.length) {
    return <div className="wf-atree-empty">
      {running ? tr('正在启动智能体，等待执行步骤…') : tr('本次执行未捕获到步骤 Trace')}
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
    {running && (
      <li className="wf-atree-item" data-kind="running">
        <span className="wf-atree-rail" aria-hidden="true">
          <span className="wf-atree-node"><i className="wf-live-dot" data-status="running" /></span>
        </span>
        <div className="wf-atree-leaf wf-atree-pending">{tr('正在执行下一步…')}</div>
      </li>
    )}
  </ol>
}

function flattenSpans(spans: TraceSpan[]): WorkflowRecord[] {
  const out: WorkflowRecord[] = []
  const walk = (items: TraceSpan[]) => {
    for (const s of items) {
      out.push(s.record)
      if (s.children.length) walk(s.children)
    }
  }
  walk(spans)
  return out
}

function AgentSpanStage({record, viewMode}: {record: WorkflowRecord; viewMode: 'tree' | 'raw'}) {
  const isBlockedLive = record.status === 'blocked' && !!record.terminal && !record.finished_at
  const isRunning = record.status === 'running' || isBlockedLive
  const logRef = useRef<HTMLPreElement>(null)
  const [approving, setApproving] = useState<'approve' | 'reject' | null>(null)
  const traceNodes = useMemo(() => parseAgentTrace(record.output, record.action.prompt), [record.output, record.action.prompt])
  const outcome = useMemo(() => extractTraceOutcome(record), [record])
  const approvalInfo = useMemo(() => (isBlockedLive ? parseApprovalPrompt(record.output) : null), [isBlockedLive, record.output])

  useEffect(() => {
    const el = logRef.current
    if (el && isRunning && viewMode === 'raw') el.scrollTop = el.scrollHeight
  }, [record.output, isRunning, viewMode])

  const sendApproval = async (kind: 'approve' | 'reject') => {
    if (!record.terminal || approving) return
    setApproving(kind)
    try { await agentApi.sendHerdrKeys(record.terminal, [kind === 'approve' ? 'enter' : 'esc']) } catch {}
    finally { setApproving(null) }
  }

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
          <button type="button" className="primary-button" disabled={!!approving} onClick={() => void sendApproval('approve')}>
            <Icon name="check" /><span>{approving === 'approve' ? tr('发送中…') : tr('批准放行')}</span>
          </button>
          <button type="button" className="plain-button" disabled={!!approving} onClick={() => void sendApproval('reject')}>
            <Icon name="close" /><span>{tr('拒绝')}</span>
          </button>
          <button type="button" className="plain-button" onClick={() => void agentApi.focusHerdr(record.terminal!, 'focus').catch(() => {})}>
            <Icon name="terminal" /><span>{tr('打开终端')}</span>
          </button>
        </div>
      </div>
    )}

    {!isRunning && !isBlockedLive && !record.error && (
      <div className="wf-stage-summary" data-verdict={outcome.verdict}>
        <div className="wf-stage-summary-head">
          <span className="wf-outcome-badge" data-verdict={outcome.verdict}>
            <Icon name={outcome.verdict === 'ok' ? 'check' : 'alert'} />
            <span>{outcome.badge}</span>
          </span>
          {outcome.stepsCount > 0 && <small>{tr('共执行 {0} 步', outcome.stepsCount)}</small>}
        </div>
        <p>{outcome.headline}</p>
      </div>
    )}

    {record.error && <div role="alert" className="inline-error wf-stage-error"><Icon name="alert" /><span>{record.error}</span></div>}

    <div className="wf-stage-trace-box" data-running={isRunning}>
      {viewMode === 'tree' ? (
        <AgentTraceTree nodes={traceNodes} outcome={outcome} running={isRunning} hideResultBanner={!isRunning && !isBlockedLive && !record.error} />
      ) : (
        <pre ref={logRef} className="wf-stage-raw-log">
          {record.output || (isRunning ? tr('正在启动智能体，等待实时输出…') : tr('本次执行未捕获到终端输出'))}
        </pre>
      )}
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
  traces,
  scheduled,
  recentRecords,
  workflowNames,
  workflowRecords,
  preferredWorkflowId,
  dirty,
  busy,
  onRunJob,
  onEditWorkflow,
  onOpenNote,
}: {
  traces: WorkflowTrace[]
  scheduled: ScheduledJob[]
  recentRecords: WorkflowRecord[]
  workflowNames: Map<string, string>
  workflowRecords?: Map<string, string>
  preferredWorkflowId?: string
  dirty: boolean
  busy: boolean
  onRunJob: (id: string) => void
  onEditWorkflow: (id: string) => void
  onOpenNote?: (path: string) => void
}) {
  const [selectedId, setSelectedId] = useState<string>('')
  const [viewMode, setViewMode] = useState<'tree' | 'raw'>('tree')
  const [copied, setCopied] = useState(false)
  const [stopping, setStopping] = useState(false)
  const [now, setNow] = useState(() => new Date())

  useEffect(() => {
    const id = window.setInterval(() => setNow(new Date()), 1000)
    return () => window.clearInterval(id)
  }, [])

  // Order runs with active (blocked / running) first, then newest timestamp descending.
  const orderedTraces = useMemo(() => {
    const rank = (t: WorkflowTrace) => {
      const recs = flattenSpans(t.roots)
      const main = recs.find(r => r.action.type === 'agent_prompt') || recs[0]
      if (main?.status === 'blocked' && main.terminal && !main.finished_at) return 2
      if (main?.status === 'running') return 1
      return 0
    }
    return [...traces].sort((a, b) => {
      const dr = rank(b) - rank(a)
      if (dr !== 0) return dr
      return new Date(b.time).getTime() - new Date(a.time).getTime()
    })
  }, [traces])

  // Auto-select preferred workflow's latest trace or the newest/live trace when list changes.
  const activeTrace = useMemo(() => {
    if (selectedId) {
      const found = orderedTraces.find(t => t.causation_id === selectedId)
      if (found) return found
    }
    if (preferredWorkflowId) {
      const byWf = orderedTraces.find(t => flattenSpans(t.roots).some(r => r.workflow_id === preferredWorkflowId))
      if (byWf) return byWf
    }
    return orderedTraces[0] || null
  }, [orderedTraces, selectedId, preferredWorkflowId])

  const activeRecords = useMemo(() => (activeTrace ? flattenSpans(activeTrace.roots) : []), [activeTrace])
  const primaryRecord = useMemo(
    () => activeRecords.find(r => r.action.type === 'agent_prompt') || activeRecords[0] || null,
    [activeRecords],
  )
  const latestByWorkflow = useMemo(() => {
    const map = new Map<string, WorkflowRecord>()
    for (const r of recentRecords) {
      const prev = map.get(r.workflow_id)
      const rLive = r.status === 'running' || (r.status === 'blocked' && !!r.terminal && !r.finished_at)
      const prevLive = prev && (prev.status === 'running' || (prev.status === 'blocked' && !!prev.terminal && !prev.finished_at))
      if (!prev || (rLive && !prevLive) || (rLive === !!prevLive && new Date(r.time).getTime() >= new Date(prev.time).getTime())) {
        map.set(r.workflow_id, r)
      }
    }
    return map
  }, [recentRecords])

  const isPrimaryBlocked = primaryRecord?.status === 'blocked' && !!primaryRecord.terminal && !primaryRecord.finished_at
  const isPrimaryRunning = primaryRecord?.status === 'running' || isPrimaryBlocked
  const elapsedMs = primaryRecord
    ? (isPrimaryRunning ? Math.max(0, now.getTime() - new Date(primaryRecord.time).getTime()) : primaryRecord.duration_ms)
    : 0
  const durLabel = formatDuration(elapsedMs)
  const primaryOutcome = useMemo(() => (primaryRecord ? extractTraceOutcome(primaryRecord) : null), [primaryRecord])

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

  return <div className="wf-runs-layout">
    <aside className="wf-runs-rail">
      {scheduled.length > 0 && (
        <section className="wf-runs-rail-section">
          <div className="wf-section-head">
            <h4>{tr('定时计划')}</h4>
            <span className="wf-sched-count">{tr('{0} 项', scheduled.filter(j => j.enabled).length)}</span>
          </div>
          <div className="wf-sched-list">
            {scheduled.map(job => {
              const next = job.enabled ? formatUpcomingRun(job.next_run, now) : null
              const latestRec = latestByWorkflow.get(job.workflow_id)
              const outcome = latestRec ? extractTraceOutcome(latestRec) : null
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
                    <span className="wf-sched-muted">{tr('已停用')}</span>
                  )}
                </div>
                {job.skipped_run && (
                  <div className="wf-sched-row">
                    <span className="wf-sched-label">{tr('本次已跳过')}</span>
                    <span className="wf-sched-skipped">{formatUpcomingRun(job.skipped_run, now)?.clock || job.skipped_run}</span>
                  </div>
                )}
                <div className="wf-sched-foot">
                  <span className="wf-sched-last">
                    {outcome ? (
                      <span className="wf-outcome-badge" data-verdict={outcome.verdict}>{outcome.badge}</span>
                    ) : tr('尚未执行')}
                  </span>
                  <button type="button" className="plain-button wf-sched-run" disabled={busy || dirty}
                    title={dirty ? tr('请先保存后再立即执行') : tr('立即派发执行该定时工作流')}
                    onClick={() => onRunJob(job.workflow_id)}>
                    <Icon name="play" />{tr('立即执行')}
                  </button>
                </div>
              </div>
            })}
          </div>
        </section>
      )}

      <section className="wf-runs-rail-section wf-runs-history">
        <div className="wf-section-head">
          <h4>{tr('执行记录')}</h4>
          <span className="wf-runs-count">{orderedTraces.length}</span>
        </div>
        {orderedTraces.length ? (
          <ul className="wf-runs-list">
            {orderedTraces.map(trace => {
              const recs = flattenSpans(trace.roots)
              const main = recs.find(r => r.action.type === 'agent_prompt') || recs[0]
              const outcome = main ? extractTraceOutcome(main) : null
              const wfId = main?.workflow_id || ''
              const wfName = (wfId && workflowNames.get(wfId)) || wfId || trace.path
              const isSelected = activeTrace?.causation_id === trace.causation_id
              const live = main?.status === 'running' || (main?.status === 'blocked' && !!main.terminal && !main.finished_at)
              const dur = main ? formatDuration(live ? Math.max(0, now.getTime() - new Date(main.time).getTime()) : main.duration_ms) : ''
              return <li key={trace.causation_id}>
                <button type="button" className="wf-run-item" data-active={isSelected} data-verdict={outcome?.verdict || 'ok'}
                  onClick={() => setSelectedId(trace.causation_id)}>
                  <div className="wf-run-item-top">
                    <i className="wf-live-dot" data-status={main?.status || 'applied'} />
                    <b>{wfName}</b>
                    <time>{new Date(trace.time).toTimeString().slice(0, 8)}</time>
                  </div>
                  <div className="wf-run-item-mid">
                    {outcome && <span className="wf-outcome-badge" data-verdict={outcome.verdict}>{outcome.badge}</span>}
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
          <p className="wf-hint">{tr('暂无执行记录')}</p>
        )}
      </section>
    </aside>

    <main className="wf-runs-stage">
      {activeTrace && primaryRecord ? <>
        <header className="wf-runs-stage-head">
          <div className="wf-runs-stage-title">
            <div className="wf-runs-stage-row">
              <i className="wf-live-dot" data-status={primaryRecord.status} />
              <h3>{workflowNames.get(primaryRecord.workflow_id) || primaryRecord.workflow_id}</h3>
              {primaryOutcome && (
                <span className="wf-outcome-badge" data-verdict={primaryOutcome.verdict}>{primaryOutcome.badge}</span>
              )}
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
            {isPrimaryRunning && primaryRecord.terminal && (
              <button type="button" className="plain-button wf-trace-stop" disabled={stopping} onClick={() => void stopTerminal()}>
                <Icon name="stop" /><span>{tr('停止')}</span>
              </button>
            )}
          </div>
        </header>

        <div className="wf-runs-stage-body">
          {activeRecords.map((rec, idx) => {
            if (rec.action.type === 'agent_prompt') {
              return <AgentSpanStage key={(rec.id || idx) + ':' + rec.time} record={rec} viewMode={viewMode} />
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
        </div>
      </> : (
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
  </div>
}
