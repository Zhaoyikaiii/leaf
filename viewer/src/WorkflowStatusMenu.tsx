import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {ScheduledJob, WorkflowRecord} from './mygo'
import {buildTraces, describeCron, describeRun, extractTraceOutcome, formatDuration, formatUpcomingRun, latestRuns, liveRun, parseAgentTrace, parseApprovalPrompt, type OpenDesignerTarget} from './workflows'
import {WorkflowApprovalToast, WorkflowCompletionToast} from './WorkflowApprovalToast'
import {useWorkflowApprovalRecords, useWorkflowJobs, WorkflowApprovalButtons, WorkflowPauseButton, WorkflowScheduleButton} from './WorkflowControls'

type Props = {
  root: string
  revision: number
  open: boolean
  setOpen: (open: boolean) => void
  onOpenDesigner: (target?: OpenDesignerTarget) => void
}

function compactClock(iso: string | undefined, now: number): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const hm = d.toLocaleTimeString([], {hour: '2-digit', minute: '2-digit', hour12: false})
  const cur = new Date(now)
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
  if (sameDay(d, cur)) return hm
  const tomorrow = new Date(cur); tomorrow.setDate(cur.getDate() + 1)
  if (sameDay(d, tomorrow)) return tr('明天 {0}', hm)
  const md = `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  return `${md} ${hm}`
}

function formatRunTime(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString([], {month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false})
}

export function WorkflowStatusMenu({root, revision, open, setOpen, onOpenDesigner}: Props) {
  const {view, setView, refresh, error, setError, runningId, requestRun, runDialog} = useWorkflowJobs(root, revision)
  useWorkflowApprovalRecords('menu', view?.recent)
  const [now, setNow] = useState(() => Date.now())
  const [doneToasts, setDoneToasts] = useState<WorkflowRecord[]>([])
  const seenLiveRef = useRef<Set<string>>(new Set())

  useEffect(() => {
    if (open) { setError(''); void refresh() }
  }, [open, refresh])

  const scheduled: ScheduledJob[] = view?.scheduled || []
  const recent: WorkflowRecord[] = view?.recent || []
  const workflowsCount = view?.workflows?.length || 0
  const workflowNames = useMemo(() => new Map((view?.workflows || []).map(w => [w.id, w.name || w.id])), [view?.workflows])
  const armed = useMemo(() => scheduled.filter(j => j.enabled && j.next_run), [scheduled])
  const liveRecords = useMemo(() => recent.filter(liveRun), [recent])
  const blockedRecords = useMemo(() => liveRecords.filter(r => r.status === 'blocked'), [liveRecords])
  const runningCount = liveRecords.filter(r => r.status === 'running').length
  const blockedCount = blockedRecords.length
  const pausedCount = liveRecords.filter(r => r.status === 'paused').length
  const latestRecordByWorkflow = useMemo(() => latestRuns(recent), [recent])
  const nextJob = armed[0]
  const nextRunMs = nextJob?.next_run ? new Date(nextJob.next_run).getTime() : 0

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
    if (runningCount === 0 && blockedCount === 0 && pausedCount === 0) return
    const timer = setInterval(() => { void refresh() }, 2500)
    return () => clearInterval(timer)
  }, [runningCount, blockedCount, pausedCount, refresh])

  useEffect(() => {
    if (!scheduled.length && !open) return
    const timer = setInterval(() => {
      const t = Date.now()
      setNow(t)
      // Once the soonest scheduled run passes, reload to pick up the new run trace and next slot.
      if (nextRunMs > 0 && t >= nextRunMs + 2000) void refresh()
    }, 30000)
    return () => clearInterval(timer)
  }, [scheduled.length, open, nextRunMs, refresh])

  const hasError = scheduled.some(job => {
    const latest = latestRecordByWorkflow.get(job.workflow_id)
    if (!job.enabled || !latest || latest.acknowledged) return false
    const verdict = extractTraceOutcome(latest).verdict
    return verdict === 'error' || verdict === 'blocked'
  })

  if (!root || (!scheduled.length && !recent.length && !workflowsCount)) return null

  const nowDate = new Date(now)
  const nextClock = nextJob ? compactClock(nextJob.next_run, now) : ''
  const nextUpcoming = nextJob ? formatUpcomingRun(nextJob.next_run, nowDate) : null
  const pillState = blockedCount > 0 ? 'blocked' : runningCount > 0 ? 'running' : pausedCount > 0 ? 'paused'
    : hasError ? 'error' : armed.length > 0 ? 'armed' : 'idle'
  const pillTitle = blockedCount > 0
    ? tr('工作流正在等待人工审批（点击查看或批准）')
    : runningCount > 0
      ? tr('工作流正在执行中（点击查看实时 Trace）')
      : pausedCount > 0 ? tr('执行已暂停') : nextJob
        ? `${tr('定时工作流')} · ${nextJob.name || nextJob.workflow_id} · ${nextUpcoming?.clock || ''}${nextUpcoming?.relative ? ` (${nextUpcoming.relative})` : ''}${nextJob.target ? ` · ${nextJob.target}` : ''}`
        : scheduled.length > 0
          ? tr('定时工作流已暂停')
          : tr('工作流状态与记录')

  const recentPreview = open ? buildTraces(recent).slice(0, 4).map(describeRun) : []

  return (
    <>
      <button
        className="plain-button wf-status-trigger"
        aria-label={tr('工作流计划与状态')}
        aria-expanded={open}
        data-state={pillState}
        title={pillTitle}
        onClick={() => setOpen(!open)}
      >
        {blockedCount > 0 ? (
          <>
            <i className="wf-live-dot" data-status="blocked" />
            <span>{tr('待审批')}</span>
            <small className="herdr-count">{blockedCount}</small>
          </>
        ) : runningCount > 0 ? (
          <>
            <i className="wf-live-dot" data-status="running" />
            <span>{tr('执行中')}</span>
            <small className="herdr-count">{runningCount}</small>
          </>
        ) : pausedCount > 0 ? (
          <><Icon name="pause" /><span>{tr('执行已暂停')}</span><small className="herdr-count">{pausedCount}</small></>
        ) : scheduled.length > 0 ? (
          <>
            <i className="wf-status-dot" data-state={pillState} />
            <Icon name="clock" />
            <span>{nextClock ? tr('定时 {0}', nextClock) : tr('定时已暂停')}</span>
            <small className="herdr-count">{armed.length}</small>
          </>
        ) : (
          <>
            <Icon name="workflow" />
            <span>{tr('工作流')}</span>
            <small className="herdr-count">{workflowsCount}</small>
          </>
        )}
      </button>

      {open && (
        <div className="popover wf-status-popover" role="group" aria-label={tr('工作流计划与状态')}>
          <header className="wf-status-head">
            <div>
              <strong>{tr('工作流计划')}</strong>
              <small>{tr('{0} 项定时 · {1} 次追踪', armed.length, recent.length)}</small>
            </div>
            <button className="text-button" onClick={() => { setOpen(false); onOpenDesigner() }}>
              <Icon name="workflow" />{tr('设计器')}
            </button>
          </header>

          {error && <div role="alert" className="inline-error wf-status-error"><Icon name="alert" /><span>{error}</span></div>}

          <div className="wf-status-section">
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
                          onClick={() => { setOpen(false); onOpenDesigner({workflowId: job.workflow_id, panel: 'inspect'}) }}>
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
                          onClick={() => { setOpen(false); onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'}) }}>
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
                              onClick={() => { setOpen(false); onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'}) }}>
                              <Icon name="eye" />{tr('详情')}
                            </button>
                          </div>
                        ) : isLiveRunning || paused ? (
                          <button type="button" className="plain-button wf-sched-run"
                            onClick={() => { setOpen(false); onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'}) }}>
                            <Icon name="eye" />{tr('查看实时 Trace')}
                          </button>
                        ) : (
                          <div className="wf-sched-foot-btns">
                            <button type="button" className="plain-button wf-sched-run"
                              title={job.last_run ? tr('查看执行记录与配置') : tr('查看工作流配置')}
                              onClick={() => { setOpen(false); onOpenDesigner({workflowId: job.workflow_id, panel: job.last_run ? 'activity' : 'inspect'}) }}>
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
                        onClick={() => { setOpen(false); onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'}) }}>{liveLine}</button>}
                      {job.last_error && <p className="inline-error wf-sched-err">{job.last_error}</p>}
                    </article>
                  )
                })}
              </div>
            ) : (
              <p className="wf-status-empty">{tr('暂无定时工作流，可在设计器中添加定时触发。')}</p>
            )}
          </div>

          {recentPreview.length > 0 && (
            <div className="wf-status-section">
              <div className="wf-status-sub">
                <span>{tr('最近执行')}</span>
                <button className="text-button" onClick={() => { setOpen(false); onOpenDesigner({panel: 'activity'}) }}>
                  {tr('全部记录')}
                </button>
              </div>
              <ul className="wf-status-recent">
                {recentPreview.map(({trace, main: r, outcome}) => {
                  return (
                    <li key={trace.causation_id}>
                      <button type="button" onClick={() => { setOpen(false); onOpenDesigner({workflowId: r.workflow_id, runId: trace.causation_id, panel: 'activity'}) }}>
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
      )}
      {runDialog}
      {blockedCount > 0 && (
        <WorkflowApprovalToast
          records={blockedRecords}
          workflowNames={workflowNames}
          onInspect={(workflowId, runId) => { setOpen(false); onOpenDesigner({workflowId, runId, panel: 'activity'}) }}
          onRefresh={() => void refresh()}
        />
      )}
      {doneToasts.length > 0 && (
        <WorkflowCompletionToast
          records={doneToasts}
          workflowNames={workflowNames}
          onInspect={(workflowId, runId) => { setOpen(false); onOpenDesigner({workflowId, runId, panel: 'activity'}) }}
          onDismiss={dismissDoneToast}
        />
      )}
    </>
  )
}
