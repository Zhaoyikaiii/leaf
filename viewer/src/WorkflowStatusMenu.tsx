import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {agentApi, errorText, onIndexEvent, workflowApi} from './api'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {ScheduledJob, WorkflowRecord, WorkflowView} from './mygo'
import {describeCron, extractTraceOutcome, formatDuration, formatUpcomingRun, parseAgentTrace} from './workflows'
import {WorkflowApprovalToast, WorkflowCompletionToast} from './WorkflowApprovalToast'
import {WorkflowRunDialog} from './WorkflowRunDialog'

type OpenDesignerTarget = {workflowId?: string; panel?: 'inspect' | 'activity'}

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
  const [view, setView] = useState<WorkflowView | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const [runningId, setRunningId] = useState<string | null>(null)
  const [pendingRunJob, setPendingRunJob] = useState<ScheduledJob | null>(null)
  const [doneToasts, setDoneToasts] = useState<WorkflowRecord[]>([])
  const [error, setError] = useState('')
  const reqRef = useRef<AbortController | null>(null)
  const seenLiveRef = useRef<Set<string>>(new Set())

  const refresh = useCallback(async () => {
    if (!root) { setView(null); return }
    reqRef.current?.abort()
    const ctl = (reqRef.current = new AbortController())
    try {
      const next = await workflowApi.load(root, ctl.signal)
      if (!ctl.signal.aborted) setView(next)
    } catch {
      // Topbar indicator stays silent on transient background fetch failures.
    } finally {
      if (reqRef.current === ctl) reqRef.current = null
    }
  }, [root])

  useEffect(() => {
    void refresh()
    return () => { reqRef.current?.abort() }
  }, [refresh, revision])

  useEffect(() => onIndexEvent(() => { void refresh() }), [refresh])

  useEffect(() => {
    if (open) { setError(''); void refresh() }
  }, [open, refresh])

  const scheduled: ScheduledJob[] = view?.scheduled || []
  const recent: WorkflowRecord[] = view?.recent || []
  const workflowsCount = view?.workflows?.length || 0
  const workflowNames = useMemo(() => new Map((view?.workflows || []).map(w => [w.id, w.name || w.id])), [view?.workflows])
  const armed = useMemo(() => scheduled.filter(j => j.enabled && j.next_run), [scheduled])
  const runningRecords = useMemo(() => recent.filter(r => r.status === 'running'), [recent])
  const blockedRecords = useMemo(() => recent.filter(r => r.status === 'blocked' && !!r.terminal && !r.finished_at), [recent])
  const runningCount = runningRecords.length
  const blockedCount = blockedRecords.length
  const latestRecordByWorkflow = useMemo(() => {
    const m = new Map<string, WorkflowRecord>()
    for (const r of recent) m.set(r.workflow_id, r)
    return m
  }, [recent])
  const nextJob = armed[0]
  const nextRunMs = nextJob?.next_run ? new Date(nextJob.next_run).getTime() : 0

  useEffect(() => {
    const live = seenLiveRef.current
    const newlyFinished: WorkflowRecord[] = []
    for (const r of recent) {
      const key = `${r.causation_id}:${r.id || r.workflow_id}`
      const isLive = r.status === 'running' || (r.status === 'blocked' && !!r.terminal && !r.finished_at)
      if (isLive) {
        live.add(key)
      } else if (live.has(key)) {
        live.delete(key)
        newlyFinished.push(r)
      }
    }
    if (newlyFinished.length) {
      setDoneToasts(prev => {
        const existing = new Set(prev.map(r => `${r.causation_id}:${r.id || r.workflow_id}`))
        return [...prev, ...newlyFinished.filter(r => !existing.has(`${r.causation_id}:${r.id || r.workflow_id}`))].slice(-3)
      })
    }
  }, [recent])

  const dismissDoneToast = useCallback((key: string) => {
    setDoneToasts(prev => prev.filter(r => `${r.causation_id}:${r.id || r.workflow_id}` !== key))
  }, [])

  useEffect(() => {
    if (runningCount === 0 && blockedCount === 0) return
    const timer = setInterval(() => { void refresh() }, 2500)
    return () => clearInterval(timer)
  }, [runningCount, blockedCount, refresh])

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

  const hasError = useMemo(() => scheduled.some(j => j.enabled && (j.last_status === 'failed' || j.last_status === 'blocked' || j.last_status === 'error')), [scheduled])

  async function executeJob(job: ScheduledJob, skipNext: boolean) {
    if (runningId) return
    setPendingRunJob(null)
    setRunningId(job.workflow_id)
    setError('')
    try {
      await workflowApi.run({root, workflow_id: job.workflow_id, skip_next: skipNext})
      await refresh()
    } catch (e) {
      setError(errorText(e))
    } finally {
      setRunningId(null)
    }
  }

  function requestRunJob(job: ScheduledJob) {
    if (runningId) return
    if (job.enabled && job.next_run) {
      setPendingRunJob(job)
      return
    }
    void executeJob(job, false)
  }

  if (!root || (!scheduled.length && !recent.length && !workflowsCount)) return null

  const nowDate = new Date(now)
  const nextClock = nextJob ? compactClock(nextJob.next_run, now) : ''
  const nextUpcoming = nextJob ? formatUpcomingRun(nextJob.next_run, nowDate) : null
  const pillState = blockedCount > 0 ? 'blocked' : runningCount > 0 ? 'running' : hasError ? 'error' : armed.length > 0 ? 'armed' : 'idle'
  const pillTitle = blockedCount > 0
    ? tr('工作流正在等待人工审批（点击查看或批准）')
    : runningCount > 0
      ? tr('工作流正在执行中（点击查看实时 Trace）')
      : nextJob
        ? `${tr('定时工作流')} · ${nextJob.name || nextJob.workflow_id} · ${nextUpcoming?.clock || ''}${nextUpcoming?.relative ? ` (${nextUpcoming.relative})` : ''}${nextJob.target ? ` · ${nextJob.target}` : ''}`
        : scheduled.length > 0
          ? tr('定时工作流已暂停')
          : tr('工作流状态与记录')

  const recentPreview = [...recent].reverse().slice(0, 4)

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
                  const isLiveBlocked = (job.last_status === 'blocked' || latestRec?.status === 'blocked') && !!latestRec?.terminal && !latestRec?.finished_at
                  const isLiveRunning = job.last_status === 'running' || latestRec?.status === 'running'
                  const isRunning = runningId === job.workflow_id || isLiveRunning
                  const outcome = latestRec ? extractTraceOutcome(latestRec) : null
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
                          <span className="wf-sched-muted">{job.enabled ? tr('表达式无效') : tr('已停用')}</span>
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
                      {outcome && !isLiveRunning && !isLiveBlocked && (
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
                              <span data-status={job.last_status || 'applied'}>
                                {(isLiveRunning || isLiveBlocked) && <i className="wf-live-dot" data-status={isLiveBlocked ? 'blocked' : 'running'} />}
                                {isLiveBlocked ? tr('等待确认') : isLiveRunning ? tr('执行中') : (job.last_status === 'failed' || job.last_status === 'error' ? tr('上次失败') : tr('上次执行'))}
                              </span>
                              <time>{formatRunTime(job.last_run)}</time>
                            </>
                          ) : (
                            <span>{tr('尚未执行')}</span>
                          )}
                        </span>
                        {isLiveBlocked && latestRec?.terminal ? (
                          <div className="wf-sched-foot-btns">
                            <button type="button" className="primary-button wf-sched-run"
                              onClick={() => void agentApi.sendHerdrKeys(latestRec.terminal!, ['enter']).then(() => refresh()).catch(() => {})}>
                              <Icon name="check" />{tr('批准')}
                            </button>
                            <button type="button" className="plain-button wf-sched-run"
                              onClick={() => { setOpen(false); onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'}) }}>
                              <Icon name="eye" />{tr('详情')}
                            </button>
                          </div>
                        ) : isLiveRunning ? (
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
                              onClick={() => requestRunJob(job)}>
                              <Icon name="play" />{isRunning ? tr('执行中…') : tr('立即执行')}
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
                {recentPreview.map((r, i) => {
                  const isRun = r.status === 'running'
                  const hasErr = r.status === 'failed' || r.status === 'blocked' || r.status === 'error' || !!r.error
                  return (
                    <li key={(r.id || r.workflow_id || '') + ':' + (r.time || i)}>
                      <button type="button" onClick={() => { setOpen(false); onOpenDesigner({workflowId: r.workflow_id, panel: 'activity'}) }}>
                        {isRun ? <i className="wf-live-dot" data-status="running" /> : <i className="wf-status-dot" data-state={hasErr ? 'error' : 'armed'} />}
                        <span className="wf-status-recent-name">{workflowNames.get(r.workflow_id) || r.workflow_id}</span>
                        <small>{isRun ? tr('执行中') : formatRunTime(r.time)}</small>
                      </button>
                    </li>
                  )
                })}
              </ul>
            </div>
          )}
        </div>
      )}
      {pendingRunJob && (
        <WorkflowRunDialog
          job={pendingRunJob}
          busy={!!runningId}
          onConfirm={skipNext => void executeJob(pendingRunJob, skipNext)}
          onClose={() => setPendingRunJob(null)}
        />
      )}
      {blockedCount > 0 && (
        <WorkflowApprovalToast
          records={blockedRecords}
          workflowNames={workflowNames}
          onInspect={workflowId => { setOpen(false); onOpenDesigner({workflowId, panel: 'activity'}) }}
          onRefresh={() => void refresh()}
        />
      )}
      {doneToasts.length > 0 && (
        <WorkflowCompletionToast
          records={doneToasts}
          workflowNames={workflowNames}
          onInspect={workflowId => { setOpen(false); onOpenDesigner({workflowId, panel: 'activity'}) }}
          onDismiss={dismissDoneToast}
        />
      )}
    </>
  )
}
