import {useEffect, useMemo, useState} from 'react'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {ScheduledJob, WorkflowRule} from './mygo'
import {describeCron, extractTraceOutcome, formatUpcomingRun, latestRuns, liveRun, liveRunIndicator, parseAgentTrace, type OpenDesignerTarget} from './workflows'
import {useWorkflowJobs, WorkflowPauseButton, WorkflowScheduleButton} from './WorkflowControls'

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
  const {view, setView, refresh, error, setError, runningId, requestRun, runDialog} = useWorkflowJobs(root, revision,
    workflowId => onOpenDesigner({workflowId, panel: 'activity'}))
  const [expanded, setExpanded] = useState(true)
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => { setError('') }, [view, setError])

  const recent = view?.recent ?? []
  const scheduled = view?.scheduled ?? []
  const workflows = view?.workflows ?? []

  const latestByWorkflow = useMemo(() => latestRuns(recent), [recent])
  const liveStatus = useMemo(() => liveRunIndicator(recent), [recent])

  useEffect(() => {
    if (!liveStatus) return
    const timer = window.setInterval(() => { void refresh() }, 2500)
    return () => window.clearInterval(timer)
  }, [liveStatus, refresh])

  useEffect(() => {
    if (!scheduled.length) return
    const timer = window.setInterval(() => { setNow(Date.now()) }, 30000)
    return () => window.clearInterval(timer)
  }, [scheduled.length])

  const orderedScheduled = useMemo(() => {
    const rank = (j: ScheduledJob) => {
      const rec = latestByWorkflow.get(j.workflow_id)
      if (rec && liveRun(rec)) return rec.status === 'blocked' ? 3 : 2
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
          {liveStatus && <i className="wf-live-dot" data-status={liveStatus} />}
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
                const status = rec && liveRun(rec) ? rec.status : undefined
                const isBlocked = status === 'blocked'
                const isRunning = status === 'running' || (!status && runningId === job.workflow_id)
                const paused = status === 'paused'
                const next = job.enabled ? formatUpcomingRun(job.next_run, nowDate) : null
                const clock = job.enabled ? compactTime(job.next_run, now) : ''
                const outcome = rec && !rec.acknowledged && !isRunning && !isBlocked && !paused ? extractTraceOutcome(rec) : null
                const liveStep = (isRunning || isBlocked) && rec
                  ? (parseAgentTrace(rec.output, rec.action?.prompt).at(-1)?.title || (isBlocked ? tr('等待人工审批确认…') : tr('正在执行工作流…')))
                  : ''
                const statusKind = paused ? 'paused-run' : isBlocked ? 'blocked' : isRunning ? 'running' : job.enabled ? 'armed' : 'paused'
                const timing = job.enabled && next
                  ? [describeCron(job.cron), next.relative].filter(Boolean).join(' · ')
                  : describeCron(job.cron)
                const subText = paused ? tr('执行已暂停') : liveStep || timing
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
                          {paused ? tr('执行已暂停') : isBlocked ? tr('待审批') : isRunning ? tr('执行中') : clock || (job.enabled ? tr('表达式无效') : tr('计划已暂停'))}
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
                    <div className="sidebar-wf-actions">
                      {view && <WorkflowScheduleButton root={root} view={view} job={job} onSaved={setView} onError={setError} />}
                      {rec && <WorkflowPauseButton root={root} record={rec} onSaved={setView} onError={setError} />}
                      {!isRunning && !isBlocked && !paused && (
                        <button
                          type="button"
                          className="sidebar-wf-run"
                          disabled={!!runningId}
                          title={tr('开始执行')}
                          aria-label={tr('立即执行 {0}', job.name || job.workflow_id)}
                          onClick={e => { e.stopPropagation(); requestRun(job) }}
                        >
                          <Icon name="play" />
                        </button>
                      )}
                    </div>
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

      {runDialog}
    </section>
  )
}
