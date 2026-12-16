import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {errorText, onIndexEvent, workflowApi} from './api'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {ScheduledJob, WorkflowRecord, WorkflowRule, WorkflowView} from './mygo'
import {describeCron, extractTraceOutcome, formatUpcomingRun, parseAgentTrace} from './workflows'
import {WorkflowRunDialog} from './WorkflowRunDialog'

type OpenDesignerTarget = {workflowId?: string; panel?: 'inspect' | 'activity'}

function compactTime(iso: string | undefined, now: number): string {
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
  return `${d.getMonth() + 1}/${d.getDate()} ${hm}`
}

export function SidebarWorkflows({
  root,
  revision,
  onOpenDesigner,
}: {
  root: string
  revision: number
  onOpenDesigner: (target?: OpenDesignerTarget) => void
}) {
  const [view, setView] = useState<WorkflowView | null>(null)
  const [expanded, setExpanded] = useState(true)
  const [now, setNow] = useState(() => Date.now())
  const [pendingRunJob, setPendingRunJob] = useState<ScheduledJob | null>(null)
  const [runningId, setRunningId] = useState<string | null>(null)
  const [error, setError] = useState('')
  const reqRef = useRef<AbortController | null>(null)

  const refresh = useCallback(async () => {
    if (!root) { setView(null); return }
    reqRef.current?.abort()
    const ctl = (reqRef.current = new AbortController())
    try {
      const data = await workflowApi.load(root, ctl.signal)
      if (!ctl.signal.aborted) {
        setView(data)
        setError('')
      }
    } catch {
      // Quietly ignore transient sidebar refresh errors.
    } finally {
      if (reqRef.current === ctl) reqRef.current = null
    }
  }, [root])

  useEffect(() => {
    void refresh()
    return () => { reqRef.current?.abort() }
  }, [refresh, revision])

  useEffect(() => onIndexEvent(() => { void refresh() }), [refresh])

  const recent = view?.recent ?? []
  const scheduled = view?.scheduled ?? []
  const workflows = view?.workflows ?? []

  const latestByWorkflow = useMemo(() => {
    const map = new Map<string, WorkflowRecord>()
    for (const r of recent) {
      const prev = map.get(r.workflow_id)
      const rLive = r.status === 'running' || (r.status === 'blocked' && !!r.terminal && !r.finished_at)
      const prevLive = prev && (prev.status === 'running' || (prev.status === 'blocked' && !!prev.terminal && !prev.finished_at))
      if (!prev || (rLive && !prevLive) || (rLive === !!prevLive && new Date(r.time).getTime() >= new Date(prev.time).getTime())) {
        map.set(r.workflow_id, r)
      }
    }
    return map
  }, [recent])

  const hasLive = useMemo(() => recent.some(r => r.status === 'running' || (r.status === 'blocked' && !!r.terminal && !r.finished_at)), [recent])
  const hasBlocked = useMemo(() => recent.some(r => r.status === 'blocked' && !!r.terminal && !r.finished_at), [recent])

  useEffect(() => {
    if (!hasLive) return
    const timer = window.setInterval(() => { void refresh() }, 2500)
    return () => window.clearInterval(timer)
  }, [hasLive, refresh])

  useEffect(() => {
    if (!scheduled.length) return
    const timer = window.setInterval(() => { setNow(Date.now()) }, 30000)
    return () => window.clearInterval(timer)
  }, [scheduled.length])

  const orderedScheduled = useMemo(() => {
    const rank = (j: ScheduledJob) => {
      const rec = latestByWorkflow.get(j.workflow_id)
      if ((j.last_status === 'blocked' || rec?.status === 'blocked') && !!rec?.terminal && !rec?.finished_at) return 3
      if (j.last_status === 'running' || rec?.status === 'running') return 2
      if (j.enabled) return 1
      return 0
    }
    return [...scheduled].sort((a, b) => {
      const dr = rank(b) - rank(a)
      if (dr !== 0) return dr
      const ta = a.next_run ? new Date(a.next_run).getTime() : Number.MAX_SAFE_INTEGER
      const tb = b.next_run ? new Date(b.next_run).getTime() : Number.MAX_SAFE_INTEGER
      return ta - tb
    })
  }, [scheduled, latestByWorkflow])

  const eventWorkflows = useMemo(() => {
    const scheduledIds = new Set(scheduled.map(j => j.workflow_id))
    return workflows.filter((w: WorkflowRule) => !scheduledIds.has(w.id))
  }, [workflows, scheduled])

  async function executeJob(job: ScheduledJob, skipNext: boolean) {
    if (runningId) return
    setPendingRunJob(null)
    setRunningId(job.workflow_id)
    setError('')
    try {
      await workflowApi.run({root, workflow_id: job.workflow_id, skip_next: skipNext})
      await refresh()
      onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'})
    } catch (e) {
      setError(errorText(e))
    } finally {
      setRunningId(null)
    }
  }

  function requestRun(job: ScheduledJob) {
    if (runningId) return
    if (job.enabled && job.next_run) {
      setPendingRunJob(job)
      return
    }
    void executeJob(job, false)
  }

  if (!root || (!orderedScheduled.length && !eventWorkflows.length)) return null

  const nowDate = new Date(now)
  const armedCount = orderedScheduled.filter(j => j.enabled).length
  const totalCount = orderedScheduled.length + eventWorkflows.length

  return (
    <section className="sidebar-workflows" aria-label={tr('工作流')}>
      <h2>
        <button className="sidebar-disclosure" aria-expanded={expanded} onClick={() => setExpanded(prev => !prev)}>
          <Icon name={expanded ? 'down' : 'right'} />
          <span>{tr('工作流')}</span>
          {(hasBlocked || hasLive) && <i className="wf-live-dot" data-status={hasBlocked ? 'blocked' : 'running'} />}
          <small className="sidebar-wf-count">{armedCount || totalCount}</small>
        </button>
        <button
          type="button"
          className="sidebar-wf-open"
          title={tr('打开工作流运行视图')}
          aria-label={tr('打开工作流运行视图')}
          onClick={() => onOpenDesigner({panel: orderedScheduled.length || recent.length ? 'activity' : 'inspect'})}
        >
          <Icon name="workflow" />
        </button>
      </h2>

      {expanded && (
        <div className="sidebar-wf-body">
          {error && <p className="inline-error sidebar-wf-err" role="alert">{error}</p>}

          {orderedScheduled.length > 0 && (
            <ul className="sidebar-wf-list">
              {orderedScheduled.map(job => {
                const rec = latestByWorkflow.get(job.workflow_id)
                const isBlocked = (job.last_status === 'blocked' || rec?.status === 'blocked') && !!rec?.terminal && !rec?.finished_at
                const isRunning = runningId === job.workflow_id || job.last_status === 'running' || rec?.status === 'running'
                const next = job.enabled ? formatUpcomingRun(job.next_run, nowDate) : null
                const clock = job.enabled ? compactTime(job.next_run, now) : ''
                const outcome = rec && !isRunning && !isBlocked ? extractTraceOutcome(rec) : null
                const liveStep = (isRunning || isBlocked) && rec
                  ? (parseAgentTrace(rec.output, rec.action?.prompt).at(-1)?.title || (isBlocked ? tr('等待人工审批确认…') : tr('正在执行工作流…')))
                  : ''
                const statusKind = isBlocked ? 'blocked' : isRunning ? 'running' : job.enabled ? 'armed' : 'paused'
                const subText = liveStep
                  ? liveStep
                  : job.enabled && next
                    ? [describeCron(job.cron), next.relative].filter(Boolean).join(' · ')
                    : tr('定时已停用')
                const titleTip = [
                  job.name || job.workflow_id,
                  describeCron(job.cron),
                  next ? `${tr('下次执行')} ${next.clock}${next.relative ? ` (${next.relative})` : ''}` : tr('已停用'),
                  job.target || '',
                ].filter(Boolean).join(' · ')

                return (
                  <li key={job.workflow_id} className="sidebar-wf-row" data-status={statusKind}>
                    <button
                      type="button"
                      className="sidebar-wf-item"
                      title={titleTip}
                      onClick={() => onOpenDesigner({workflowId: job.workflow_id, panel: 'activity'})}
                    >
                      <span className="sidebar-wf-top">
                        {isRunning || isBlocked ? (
                          <i className="wf-live-dot" data-status={isBlocked ? 'blocked' : 'running'} />
                        ) : (
                          <i className="sidebar-wf-dot" data-state={statusKind} />
                        )}
                        <span className="sidebar-wf-name">{job.name || job.workflow_id}</span>
                        <span className="sidebar-wf-pill" data-state={statusKind}>
                          {isBlocked ? tr('待审批') : isRunning ? tr('执行中') : clock || tr('已停用')}
                        </span>
                      </span>
                      <span className="sidebar-wf-sub">
                        <span className="sidebar-wf-meta">{subText}</span>
                        {outcome && (
                          <span className="sidebar-wf-verdict" data-verdict={outcome.verdict} title={outcome.headline}>
                            {outcome.badge}
                          </span>
                        )}
                      </span>
                    </button>
                    {!isRunning && !isBlocked && (
                      <button
                        type="button"
                        className="sidebar-wf-run"
                        disabled={!!runningId}
                        title={tr('立即执行')}
                        aria-label={tr('立即执行 {0}', job.name || job.workflow_id)}
                        onClick={e => { e.stopPropagation(); requestRun(job) }}
                      >
                        <Icon name="play" />
                      </button>
                    )}
                  </li>
                )
              })}
            </ul>
          )}

          {eventWorkflows.length > 0 && (
            <ul className="sidebar-wf-events">
              {eventWorkflows.map(w => (
                <li key={w.id}>
                  <button
                    type="button"
                    className="sidebar-wf-event"
                    data-enabled={w.enabled}
                    title={w.description || w.name || w.id}
                    onClick={() => onOpenDesigner({workflowId: w.id, panel: 'inspect'})}
                  >
                    <Icon name="bolt" />
                    <span>{w.name || w.id}</span>
                    <small>{w.enabled ? (w.trigger.type === 'created' ? tr('新建时') : tr('事件')) : tr('已停用')}</small>
                  </button>
                </li>
              ))}
            </ul>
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
    </section>
  )
}
