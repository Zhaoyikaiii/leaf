import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {createPortal} from 'react-dom'
import {toAriaKeyShortcuts, withShortcutHint, type LeaderKey} from './commands'
import {Icon} from './Icon'
import {LauncherBadge} from './LauncherBadge'
import {useLanguage} from './Language'
import {onIndexEvent} from './api'
import {tr} from './i18n.ts'
import type {ScheduledJob, WorkflowRecord} from './mygo'
import {buildTraces, describeCron, describeRun, extractTraceOutcome, formatDuration, formatUpcomingRun, latestRuns, liveRun, liveWorkflowRuns, parseAgentTrace, parseApprovalPrompt, type OpenDesignerTarget} from './workflows'
import {WorkflowApprovalToast, WorkflowCompletionToast} from './WorkflowApprovalToast'
import {useWorkflowApprovalRecords, useWorkflowJobs, WorkflowApprovalButtons, WorkflowPauseButton, WorkflowScheduleButton} from './WorkflowControls'

export interface WorkflowLiveSnapshot {
  summary: string
  tone: 'neutral' | 'running' | 'warn' | 'danger'
  nextRun?: string
  workflows: {
    id: string
    name: string
    enabled: boolean
    cron?: string
    statusLabel: string
    statusTone: 'neutral' | 'accent' | 'running' | 'warn' | 'danger'
    canRunNow: boolean
  }[]
  runNow: (id: string) => void
}

type Props = {
  root: string
  revision: number
  panel: HTMLElement | null
  toggle: () => void
  onOpenDesigner: (target?: OpenDesignerTarget) => void
  shortcutCombo?: string
  leaderKey?: LeaderKey
  onSnapshot?: (snap: WorkflowLiveSnapshot) => void
}

function formatRunTime(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString([], {month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false})
}

export function WorkflowStatusMenu({root, revision, panel, toggle, onOpenDesigner, shortcutCombo = '', leaderKey, onSnapshot}: Props) {
  const open = !!panel
  const {locale} = useLanguage()
  const {view, setView, refresh, error, setError, loadError, runningId, requestRun, runDialog} = useWorkflowJobs(root, open)
  useWorkflowApprovalRecords('menu', view?.recent)
  // The canvas launcher owns live updates even with the designer closed.
  const previousRevision = useRef(revision)
  useEffect(() => {
    if (previousRevision.current !== revision) void refresh()
    previousRevision.current = revision
  }, [refresh, revision])
  useEffect(() => onIndexEvent(() => { void refresh() }), [refresh])

  const [now, setNow] = useState(() => Date.now())
  const [doneToasts, setDoneToasts] = useState<WorkflowRecord[]>([])
  const seenLiveRef = useRef<Set<string>>(new Set())

  useEffect(() => {
    if (open) { setNow(Date.now()); setError(''); void refresh() }
  }, [open, refresh])

  const scheduled: ScheduledJob[] = view?.scheduled || []
  const recent: WorkflowRecord[] = view?.recent || []
  const workflowNames = useMemo(() => new Map((view?.workflows || []).map(w => [w.id, w.name || w.id])), [view?.workflows])
  const armed = useMemo(() => scheduled.filter(j => j.enabled && j.next_run), [scheduled])
  const liveRecords = useMemo(() => liveWorkflowRuns(recent), [recent])
  // Keep every actionable approval, even when the summary groups related steps.
  const blockedRecords = useMemo(() => recent.filter(r => liveRun(r) && r.status === 'blocked'), [recent])
  const latestRecordByWorkflow = useMemo(() => latestRuns(recent), [recent])
  const failures = useMemo(() => [...latestRecordByWorkflow.values()].filter(r =>
    !liveRun(r) && !r.acknowledged && extractTraceOutcome(r).verdict === 'error'), [latestRecordByWorkflow])

  useEffect(() => {
    const live = seenLiveRef.current
    const newlyFinished: WorkflowRecord[] = []
    for (const r of recent) {
      const key = `${r.causation_id}:${r.id || r.workflow_id}`
      const isLive = liveRun(r)
      if (isLive) {
        live.add(key)
      } else if (live.has(key)) {
        live.delete(key)
        if (!r.acknowledged) newlyFinished.push(r)
      }
    }
    const reviewed = new Set(recent.filter(r => r.acknowledged).map(r => r.causation_id))
    if (newlyFinished.length || reviewed.size) {
      setDoneToasts(prev => {
        const keep = prev.filter(r => !reviewed.has(r.causation_id))
        if (!newlyFinished.length) return keep.length === prev.length ? prev : keep
        const existing = new Set(prev.map(r => `${r.causation_id}:${r.id || r.workflow_id}`))
        return [...keep, ...newlyFinished.filter(r => !existing.has(`${r.causation_id}:${r.id || r.workflow_id}`))].slice(-3)
      })
    }
  }, [recent])

  const dismissDoneToast = useCallback((key: string) => {
    setDoneToasts(prev => prev.filter(r => `${r.causation_id}:${r.id || r.workflow_id}` !== key))
  }, [])

  useEffect(() => {
    if (!open) return
    const timer = setInterval(() => setNow(Date.now()), liveRecords.length ? 1000 : 30000)
    return () => clearInterval(timer)
  }, [open, liveRecords.length])

  const nowDate = new Date(now)
  const alert = loadError || error || view?.error
  const runningCount = liveRecords.filter(r => r.status === 'running').length
  const approvalCount = liveRecords.filter(r => r.status === 'blocked').length
  const counts = [
    {status: 'running', label: tr('运行中'), count: runningCount},
    {status: 'blocked', label: tr('待审批'), count: approvalCount},
    {status: 'paused', label: tr('已暂停'), count: liveRecords.filter(r => r.status === 'paused').length},
    {status: 'error', label: tr('失败'), count: failures.length},
  ].filter(item => item.count)
  const idle = loadError ? tr('状态未知') : !view ? tr('读取中…') : view.error ? tr('配置错误') : tr('空闲')
  const summary = !loadError && counts.length ? counts.map(c => c.count + ' ' + c.label).join(' · ') : idle
  const tone: WorkflowLiveSnapshot['tone'] = (loadError || failures.length || view?.error) ? 'danger'
    : approvalCount ? 'warn'
    : runningCount ? 'running'
    : 'neutral'
  const nextArmed = useMemo(() => [...armed].sort((a, b) => (a.next_run || '').localeCompare(b.next_run || ''))[0], [armed])
  const requestRunRef = useRef(requestRun)
  requestRunRef.current = requestRun

  useEffect(() => {
    if (!onSnapshot) return
    const schedById = new Map(scheduled.map(j => [j.workflow_id, j]))
    const list = (view?.workflows || []).map(w => {
      const live = liveRecords.find(r => r.workflow_id === w.id)
      const latest = latestRecordByWorkflow.get(w.id)
      const job = schedById.get(w.id)
      const upcoming = job?.next_run ? formatUpcomingRun(job.next_run, nowDate) : null
      let statusLabel = w.enabled === false ? tr('已暂停') : upcoming ? tr('定时 · {0}', upcoming.relative || upcoming.clock) : tr('空闲')
      let statusTone: WorkflowLiveSnapshot['workflows'][number]['statusTone'] = 'neutral'
      if (live) {
        statusLabel = live.status === 'blocked' ? tr('待审批') : live.status === 'paused' ? tr('已暂停') : tr('运行中')
        statusTone = live.status === 'blocked' ? 'warn' : live.status === 'running' ? 'running' : 'neutral'
      } else if (latest && !latest.acknowledged && extractTraceOutcome(latest).verdict === 'error') {
        statusLabel = tr('上次失败')
        statusTone = 'danger'
      } else if (job?.enabled) {
        statusTone = 'accent'
      }
      return {
        id: w.id,
        name: w.name || w.id,
        enabled: w.enabled !== false,
        cron: w.trigger?.cron || job?.cron,
        statusLabel,
        statusTone,
        canRunNow: !!job,
      }
    })
    const nextUpcoming = nextArmed?.next_run ? formatUpcomingRun(nextArmed.next_run, nowDate) : null
    onSnapshot({
      summary,
      tone,
      nextRun: nextUpcoming ? tr('下次定时：{0} · {1}', nextArmed!.name || nextArmed!.workflow_id, nextUpcoming.relative || nextUpcoming.clock) : undefined,
      workflows: list,
      runNow: (id: string) => {
        const job = schedById.get(id)
        if (job) void requestRunRef.current(job)
      },
    })
  }, [onSnapshot, view?.workflows, scheduled, liveRecords, latestRecordByWorkflow, summary, tone, nextArmed, nowDate])

  const title = withShortcutHint(tr('工作流状态与记录') + ' · ' + summary, shortcutCombo, leaderKey)
  const highlighted = useMemo(() => open && !loadError
    ? [...liveRecords, ...failures].map(record => ({record, outcome: extractTraceOutcome(record)}))
    : [], [open, loadError, liveRecords, failures, locale])
  const recentPreview = useMemo(() => {
    if (!open || loadError) return []
    const shown = new Set(highlighted.map(({record}) => record.causation_id))
    return buildTraces(recent).filter(t => !shown.has(t.causation_id)).slice(0, 4).map(describeRun)
  }, [open, loadError, recent, highlighted])

  return (
    <>
      <button type="button" className="icon-button wf-launch" disabled={!root} aria-label={tr('工作流')}
        aria-pressed={open} aria-description={summary} aria-controls={panel?.id}
        aria-keyshortcuts={toAriaKeyShortcuts(shortcutCombo, leaderKey)} title={title} onClick={toggle}>
        <Icon name="workflow" />
        <LauncherBadge summary={summary} running={loadError ? 0 : runningCount}
          pending={!loadError && approvalCount > 0} failed={!loadError && failures.length > 0} />
      </button>

      {/* The launcher keeps polling and delivering notifications when another sidebar is selected. */}
      {panel && createPortal(
        <>
          <header className="wf-status-head">
            <div>
              <strong>{tr('工作流状态与记录')}</strong>
              <small>{summary}{!loadError && !!armed.length && ' · ' + tr('{0} 项定时', armed.length)}</small>
            </div>
            <button className="plain-button wf-open-designer" onClick={() => onOpenDesigner()}>
              <Icon name="workflow" />{tr('工作流设计器')}
            </button>
          </header>

          <div className="wf-status-scroll">
            {alert && <div role="alert" className="inline-error wf-status-error"><Icon name="alert" /><span>{alert}</span></div>}

            {view && !loadError && (
              <section className="wf-status-section">
                <div className="wf-status-sub">
                  <span>{tr('执行记录')}</span>
                  <button type="button" className="text-button" onClick={() => onOpenDesigner({panel: 'activity'})}>
                    {tr('全部记录')}
                  </button>
                </div>
                {!liveRecords.length && <p className="wf-status-empty">{tr('当前没有正在执行的工作流')}</p>}
                <ul className="wf-active-runs">
                  {highlighted.map(({record: r, outcome}, i) => {
                    const {verdict} = outcome
                    const headline = verdict === 'paused' ? r.target || r.path || r.terminal : outcome.headline
                    const badge = counts.find(c => c.status === verdict)?.label || outcome.badge
                    const elapsed = liveRun(r) && r.status !== 'paused' ? formatDuration(now - Date.parse(r.time)) : formatDuration(r.duration_ms)
                    return (
                      <li key={JSON.stringify([r.causation_id || i, r.workflow_id])}>
                        <button type="button" onClick={() => onOpenDesigner({workflowId: r.workflow_id, runId: r.causation_id, panel: 'activity'})}>
                          <span className="wf-active-name">
                            <i className="wf-live-dot" data-status={verdict} />
                            <b>{workflowNames.get(r.workflow_id) || r.workflow_id}</b>
                            <span data-status={verdict}>{badge}</span>
                          </span>
                          <span className="wf-active-detail">
                            <span title={headline}>{headline}</span>
                            <time title={formatRunTime(r.time)}>{elapsed || formatRunTime(r.time)}</time>
                          </span>
                        </button>
                      </li>
                    )
                  })}
                </ul>
              </section>
            )}

            {!loadError && view && <div className="wf-status-section">
              <div className="wf-status-sub">
                <span>{tr('未来计划执行')}</span>
                {scheduled.length > 0 && <small>{tr('{0} 项', scheduled.length)}</small>}
              </div>
              {scheduled.length ? (
                <div className="wf-sched-list">
                  {scheduled.map(job => {
                    const next = formatUpcomingRun(job.next_run, nowDate)
                    const latestRec = latestRecordByWorkflow.get(job.workflow_id)
                    const liveStatus = latestRec && liveRun(latestRec) ? latestRec.status : 'idle'
                    const isLiveBlocked = liveStatus === 'blocked'
                    const paused = liveStatus === 'paused'
                    const isLiveRunning = liveStatus === 'running'
                    const isRunning = runningId === job.workflow_id
                    const outcome = latestRec && !latestRec.acknowledged ? extractTraceOutcome(latestRec) : null
                    const dur = latestRec?.duration_ms ? formatDuration(latestRec.duration_ms) : ''
                    const liveLine = (isLiveRunning || isLiveBlocked) && latestRec
                      ? (parseAgentTrace(latestRec.output, latestRec.action?.prompt).at(-1)?.title || (isLiveBlocked ? tr('等待人工审批确认…') : tr('正在启动智能体…')))
                      : ''
                    return (
                      <article className="wf-sched-card" key={job.workflow_id} data-enabled={job.enabled} data-status={job.last_status || 'idle'}>
                        <div className="wf-sched-top">
                          <button type="button" className="wf-sched-name"
                            title={tr('定位到此工作流')}
                            onClick={() => onOpenDesigner({workflowId: job.workflow_id, panel: 'inspect'})}>
                            <i data-enabled={job.enabled} />
                            <b>{job.name || job.workflow_id}</b>
                          </button>
                          <span className="wf-sched-cron" title={job.cron}>{describeCron(job.cron)}</span>
                        </div>
                        <div className="wf-sched-row">
                          <span className="wf-sched-label">{tr('下次执行')}</span>
                          {job.enabled && next ? (
                            <span className="wf-sched-next">
                              <strong>{next.clock}</strong>
                              {next.relative && <em>{next.relative}</em>}
                            </span>
                          ) : (
                            <span className="wf-sched-muted">{job.enabled ? tr('表达式无效') : tr('计划已暂停')}</span>
                          )}
                        </div>
                        {job.skipped_run && (
                          <div className="wf-sched-row">
                            <span className="wf-sched-label">{tr('本次已跳过')}</span>
                            <span className="wf-sched-skipped">{formatUpcomingRun(job.skipped_run, nowDate)?.clock || job.skipped_run}</span>
                          </div>
                        )}
                        {job.target && (
                          <div className="wf-sched-row">
                            <span className="wf-sched-label">{tr('派发目标')}</span>
                            <span className="wf-sched-val">{job.target}</span>
                          </div>
                        )}
                        {outcome && !isLiveRunning && !isLiveBlocked && !paused && (
                          <button type="button" className="wf-outcome-echo wf-outcome-echo-btn" data-verdict={outcome.verdict}
                            onClick={() => onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'})}>
                            <div className="wf-outcome-echo-top">
                              <span className="wf-outcome-badge" data-verdict={outcome.verdict}>
                                <Icon name={outcome.verdict === 'ok' ? 'check' : 'alert'} />
                                <span>{outcome.badge}</span>
                              </span>
                              {(dur || outcome.stepsCount > 0) && (
                                <small>{[dur, outcome.stepsCount > 0 ? tr('{0} 步', outcome.stepsCount) : ''].filter(Boolean).join(' · ')}</small>
                              )}
                            </div>
                            <p className="wf-outcome-echo-text">{outcome.headline}</p>
                          </button>
                        )}
                        <div className="wf-sched-foot">
                          <span className="wf-sched-last">
                            {job.last_run ? (
                              <>
                                <span data-status={liveStatus}>
                                  {(isLiveRunning || isLiveBlocked) && <i className="wf-live-dot" data-status={isLiveBlocked ? 'blocked' : 'running'} />}
                                  {paused ? tr('执行已暂停') : isLiveBlocked ? tr('待审批') : isLiveRunning ? tr('执行中') : tr('上次执行')}
                                </span>
                                <time>{formatRunTime(job.last_run)}</time>
                              </>
                            ) : (
                              <span>{tr('尚未执行')}</span>
                            )}
                          </span>
                          {view && <WorkflowScheduleButton root={root} view={view} job={job} onSaved={setView} onError={setError} />}
                          {latestRec && <WorkflowPauseButton root={root} record={latestRec} onSaved={setView} onError={setError} />}
                          {isLiveBlocked && latestRec?.terminal ? (
                            <div className="wf-sched-foot-btns">
                              <WorkflowApprovalButtons compact terminal={latestRec.terminal}
                                signature={parseApprovalPrompt(latestRec.output).signature} onSent={() => void refresh()} />
                              <button type="button" className="plain-button wf-sched-run"
                                onClick={() => onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'})}>
                                <Icon name="eye" />{tr('详情')}
                              </button>
                            </div>
                          ) : isLiveRunning || paused ? (
                            <button type="button" className="plain-button wf-sched-run"
                              onClick={() => onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'})}>
                              <Icon name="eye" />{tr('查看实时 Trace')}
                            </button>
                          ) : (
                            <div className="wf-sched-foot-btns">
                              <button type="button" className="plain-button wf-sched-run"
                                title={job.last_run ? tr('查看执行记录与配置') : tr('查看工作流配置')}
                                onClick={() => onOpenDesigner({workflowId: job.workflow_id, panel: job.last_run ? 'activity' : 'inspect'})}>
                                <Icon name="eye" />{tr('查看')}
                              </button>
                              <button type="button" className="plain-button wf-sched-run" disabled={!!runningId}
                                onClick={() => requestRun(job)}>
                                <Icon name="play" />{isRunning ? tr('执行中…') : tr('开始执行')}
                              </button>
                            </div>
                          )}
                        </div>
                        {liveLine && <button type="button" className="wf-status-live-line"
                          onClick={() => onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'})}>{liveLine}</button>}
                        {job.last_error && <p className="inline-error wf-sched-err">{job.last_error}</p>}
                      </article>
                    )
                  })}
                </div>
              ) : (
                <p className="wf-status-empty">{tr('暂无定时工作流，可在设计器中添加定时触发。')}</p>
              )}
            </div>}

            {recentPreview.length > 0 && (
              <div className="wf-status-section">
                <div className="wf-status-sub">
                  <span>{tr('最近执行')}</span>
                </div>
                <ul className="wf-status-recent">
                  {recentPreview.map(({trace, main: r, outcome}) => {
                    return (
                      <li key={trace.causation_id}>
                        <button type="button" onClick={() => onOpenDesigner({workflowId: r.workflow_id, runId: trace.causation_id, panel: 'activity'})}>
                          <i className="wf-live-dot" data-status={outcome.verdict} />
                          <span className="wf-status-recent-name">{workflowNames.get(r.workflow_id) || r.workflow_id}</span>
                          <span className="wf-outcome-badge" data-verdict={outcome.verdict}>{outcome.badge}</span>
                          <small>{formatRunTime(r.time)}</small>
                        </button>
                      </li>
                    )
                  })}
                </ul>
              </div>
            )}
          </div>
        </>, panel
      )}
      {runDialog}
      {blockedRecords.length > 0 && (
        <WorkflowApprovalToast
          records={blockedRecords}
          workflowNames={workflowNames}
          onInspect={(workflowId, runId) => onOpenDesigner({workflowId, runId, panel: 'activity'})}
          onRefresh={() => void refresh()}
        />
      )}
      {doneToasts.length > 0 && (
        <WorkflowCompletionToast
          records={doneToasts}
          workflowNames={workflowNames}
          onInspect={(workflowId, runId) => onOpenDesigner({workflowId, runId, panel: 'activity'})}
          onDismiss={dismissDoneToast}
        />
      )}
    </>
  )
}
