import {useQuery, useQueryClient} from '@tanstack/react-query'
import {useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode} from 'react'
import {errorText, workflowApi} from './api'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {ScheduledJob, WorkflowRecord, WorkflowView} from './mygo'
import {liveRun, setScheduleEnabled} from './workflows'
import {WorkflowRunDialog} from './WorkflowRunDialog'
import {useDesk} from './desk'
import {approvalKey} from './workflowApprovals'

// A keyed vault switch unmounts the old owner. Invalidate its callbacks during
// commit, including requests that finish after switching away and back.
export function useWorkflowRoot(root: string) {
  const rootRef = useRef<string | null>(root)
  useLayoutEffect(() => {
    rootRef.current = root
    return () => { rootRef.current = null }
  }, [root])
  return rootRef
}

// The launcher polls for new runs even when the designer is closed. Both
// surfaces subscribe to the same snapshot, independently of unsaved edits.
export function useWorkflowSnapshot(root: string, monitor?: 'open' | 'closed') {
  const client = useQueryClient()
  const {data: view, error, refetch} = useQuery({
    queryKey: ['workflows', root],
    queryFn: ({signal}) => workflowApi.load(root, signal),
    enabled: !!root,
    gcTime: 0,
    refetchInterval: monitor ? query => {
      if (query.state.data?.recent?.some(liveRun)) return 2000
      return monitor === 'open' || query.state.error ? 4000 : 12000
    } : false,
  })
  const refresh = useCallback(async (afterMutation = false) => {
    if (root) await refetch({cancelRefetch: afterMutation})
  }, [root, refetch])

  function setView(next: WorkflowView) {
    const queryKey = ['workflows', root]
    void client.cancelQueries({queryKey})
    client.setQueryData(queryKey, next)
  }
  return {view, setView, refresh, loadError: error ? errorText(error) : ''}
}

export function useWorkflowJobs(root: string, open: boolean) {
  const rootRef = useWorkflowRoot(root)
  const snapshot = useWorkflowSnapshot(root, open ? 'open' : 'closed')
  const [error, setError] = useState('')
  const [runningId, setRunningId] = useState<string | null>(null)
  const [pendingRunJob, setPendingRunJob] = useState<{root: string; job: ScheduledJob} | null>(null)
  async function executeJob(job: ScheduledJob, skipNext: boolean, origin: string) {
    const targetRoot = root
    if (!targetRoot || runningId || origin !== targetRoot || rootRef.current !== targetRoot) return
    setPendingRunJob(null)
    setRunningId(job.workflow_id)
    setError('')
    try {
      await workflowApi.run({root: targetRoot, workflow_id: job.workflow_id, skip_next: skipNext})
      if (rootRef.current !== targetRoot) return
      await snapshot.refresh(true)
    } catch (e) {
      if (rootRef.current === targetRoot) setError(errorText(e))
    } finally {
      if (rootRef.current === targetRoot) setRunningId(null)
    }
  }

  function requestRun(job: ScheduledJob) {
    if (runningId || rootRef.current !== root) return
    if (job.enabled && job.next_run) setPendingRunJob({root, job})
    else void executeJob(job, false, root)
  }

  const runDialog = pendingRunJob?.root === root && (
    <WorkflowRunDialog job={pendingRunJob.job} busy={!!runningId}
      onConfirm={skipNext => void executeJob(pendingRunJob.job, skipNext, pendingRunJob.root)}
      onClose={() => setPendingRunJob(null)} />
  )
  return {...snapshot, error, setError, runningId, requestRun, runDialog}
}

export function useWorkflowApprovalRecords(source: 'menu' | 'designer', records?: WorkflowRecord[]) {
  const {approvals} = useDesk()
  useLayoutEffect(() => { approvals.observe(source, records) }, [approvals, source, records])
  // Replacing a snapshot must not briefly unregister every pending prompt.
  useLayoutEffect(() => () => approvals.observe(source, []), [approvals, source])
}

export function WorkflowApprovalButtons({terminal, signature, compact, onSent}: {
  terminal: string
  signature: string
  compact?: boolean
  onSent?: () => void
}) {
  const {approvals} = useDesk()
  const key = approvalKey(terminal, signature)
  const state = useSyncExternalStore(approvals.subscribe, () => approvals.state(key))
  if (state === 'sent') {
    const waiting = tr('已发送，等待终端更新…')
    return <button type="button" className={compact ? 'plain-button wf-sched-run' : 'plain-button'}
      disabled title={waiting}>{compact ? tr('已发送') : waiting}</button>
  }
  async function decide(kind: 'approve' | 'reject') {
    if (await approvals.submit(terminal, signature, kind)) onSent?.()
  }
  return <>
    <button type="button" className={compact ? 'primary-button wf-sched-run' : 'primary-button'}
      disabled={!!state} onClick={() => void decide('approve')}>
      <Icon name="check" /><span>{state === 'approve' ? tr('放行中…') : compact ? tr('批准') : tr('批准放行')}</span>
    </button>
    {!compact && <button type="button" className="plain-button"
      disabled={!!state} onClick={() => void decide('reject')}>
      <Icon name="close" /><span>{state === 'reject' ? tr('取消中…') : tr('拒绝')}</span>
    </button>}
  </>
}

export function WorkflowScheduleButton({root, view, job, disabled, dirty, onSaved, onError}: {
  root: string
  view: WorkflowView
  job: ScheduledJob
  disabled?: boolean
  dirty?: boolean
  onSaved: (view: WorkflowView) => void
  onError: (error: string) => void
}) {
  const rootRef = useWorkflowRoot(root)
  const [saving, setSaving] = useState(false)
  const label = job.enabled ? tr('暂停计划') : tr('启动计划')
  const hint = job.enabled ? tr('暂停自动触发，当前执行会继续') : tr('按计划自动触发')
  async function toggle() {
    const targetRoot = root
    if (!targetRoot || rootRef.current !== targetRoot || disabled || dirty || saving) return
    setSaving(true)
    onError('')
    try {
      const yaml = setScheduleEnabled(view.yaml, job.workflow_id, !job.enabled)
      const result = await workflowApi.save({root: targetRoot, expected_hash: view.content_hash, yaml})
      if (rootRef.current === targetRoot) onSaved(result)
    } catch (e) {
      if (rootRef.current === targetRoot) onError(errorText(e))
    } finally {
      if (rootRef.current === targetRoot) setSaving(false)
    }
  }
  return <button type="button" className="plain-button wf-sched-run wf-schedule-toggle"
    disabled={disabled || dirty || saving} title={dirty ? tr('请先保存工作流再切换计划') : label + ' · ' + hint}
    aria-label={label}
    onClick={() => void toggle()}>
    <Icon name={job.enabled ? 'clockPause' : 'clockStart'} /><span>{label}</span>
  </button>
}

export function WorkflowPauseButton({root, record, onSaved, onError, fallback = null}: {
  root: string
  record: WorkflowRecord
  fallback?: ReactNode
  onSaved: (view: WorkflowView) => void
  onError: (error: string) => void
}) {
  const rootRef = useWorkflowRoot(root)
  const [busy, setBusy] = useState(false)
  const paused = record.status === 'paused'
  const label = paused ? tr('继续执行') : tr('暂停执行')
  async function toggle() {
    const targetRoot = root
    if (!targetRoot || rootRef.current !== targetRoot || !record.id || busy) return
    setBusy(true)
    onError('')
    try {
      const result = await workflowApi.setPaused({
        root: targetRoot, workflow_id: record.workflow_id, causation_id: record.causation_id,
        record_id: record.id, paused: !paused,
      })
      if (rootRef.current === targetRoot) onSaved(result)
    } catch (e) {
      if (rootRef.current === targetRoot) onError(errorText(e))
    } finally {
      if (rootRef.current === targetRoot) setBusy(false)
    }
  }
  if (!record.terminal || !record.id || !record.causation_id || record.finished_at || (!paused && record.status !== 'running')) return fallback
  return <button type="button" className="plain-button wf-sched-run wf-execution-toggle"
    disabled={busy} title={label + ' · ' + tr('只影响本次执行')} aria-label={label} onClick={() => void toggle()}>
    <Icon name={paused ? 'play' : 'pause'} /><span>{label}</span>
  </button>
}
