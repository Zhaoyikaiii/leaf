import {useEffect, useState} from 'react'
import {createPortal} from 'react-dom'
import {WorkflowApprovalButtons} from './WorkflowControls'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {WorkflowRecord} from './mygo'
import {extractTraceOutcome, formatDuration, parseApprovalPrompt} from './workflows'

export function WorkflowCompletionToast({records, workflowNames, onInspect, onDismiss}: {
  records: WorkflowRecord[]
  workflowNames: Map<string, string>
  onInspect: (workflowId: string, runId: string) => void
  onDismiss: (key: string) => void
}) {
  useEffect(() => {
    if (!records.length) return
    const timers = records.map(r => {
      const key = `${r.causation_id}:${r.id || r.workflow_id}`
      return window.setTimeout(() => onDismiss(key), 12000)
    })
    return () => { for (const t of timers) window.clearTimeout(t) }
  }, [records, onDismiss])

  if (!records.length) return null

  return createPortal(
    <div className="wf-toast-stack wf-toast-done-stack" role="region" aria-label={tr('工作流执行完成通知')}>
      {records.map(record => {
        const key = `${record.causation_id}:${record.id || record.workflow_id}`
        const outcome = extractTraceOutcome(record)
        const wfName = workflowNames.get(record.workflow_id) || record.workflow_id
        const dur = formatDuration(record.duration_ms)
        return (
          <article key={key} className="wf-done-toast" data-verdict={outcome.verdict} role="status">
            <header className="wf-toast-head">
              <div className="wf-done-toast-badge" data-verdict={outcome.verdict}>
                <Icon name={outcome.verdict === 'ok' ? 'check' : 'alert'} />
                <span>{outcome.badge}</span>
                {(dur || outcome.stepsCount > 0) && (
                  <small>{[dur, outcome.stepsCount > 0 ? tr('{0} 步', outcome.stepsCount) : ''].filter(Boolean).join(' · ')}</small>
                )}
              </div>
              <button type="button" className="icon-button" aria-label={tr('关闭')} onClick={() => onDismiss(key)}>
                <Icon name="close" />
              </button>
            </header>
            <div className="wf-toast-meta">
              <strong>{wfName}</strong>
              {record.target && <code>{record.target}</code>}
            </div>
            <p className="wf-done-toast-headline">{outcome.headline}</p>
            {outcome.highlights.length > 0 && (
              <ul className="wf-done-toast-list">
                {outcome.highlights.slice(0, 2).map((h, i) => <li key={i}>{h}</li>)}
              </ul>
            )}
            <footer className="wf-toast-actions">
              <button type="button" className="plain-button"
                onClick={() => { onDismiss(key); onInspect(record.workflow_id, record.causation_id) }}>
                <Icon name="eye" /><span>{tr('查看执行 Trace')}</span>
              </button>
            </footer>
          </article>
        )
      })}
    </div>,
    document.body,
  )
}

export function WorkflowApprovalToast({records, workflowNames, onInspect, onRefresh}: {
  records: WorkflowRecord[]
  workflowNames: Map<string, string>
  onInspect: (workflowId: string, runId: string) => void
  onRefresh: () => void
}) {
  const [dismissed, setDismissed] = useState<Record<string, string>>({})

  const items = records
    .filter(r => r.status === 'blocked' && !!r.terminal && !r.finished_at)
    .map(record => {
      const info = parseApprovalPrompt(record.output)
      const key = `${record.causation_id}:${record.id || record.workflow_id}`
      return {record, info, key}
    })
    .filter(({key, info}) => dismissed[key] !== info.signature)

  if (!items.length) return null

  return createPortal(
    <div className="wf-toast-stack" role="region" aria-label={tr('工作流待审批提醒')}>
      {items.map(({record, info, key}) => {
        const wfName = workflowNames.get(record.workflow_id) || record.workflow_id
        return (
          <article key={key} className="wf-approval-toast" role="alert">
            <header className="wf-toast-head">
              <div className="wf-toast-badge">
                <i className="wf-live-dot" data-status="blocked" />
                <span>{tr('工作流待审批')}</span>
                <small>{info.title}</small>
              </div>
              <button type="button" className="icon-button" aria-label={tr('暂时收起')} title={tr('暂时收起')}
                onClick={() => setDismissed(prev => ({...prev, [key]: info.signature}))}>
                <Icon name="close" />
              </button>
            </header>

            <div className="wf-toast-meta">
              <strong>{wfName}</strong>
              {record.target && <code>{record.target}</code>}
            </div>

            {info.subject && <pre className="wf-toast-code">{info.subject}</pre>}

            <p className="wf-toast-desc">
              {info.selected ? tr('批准后将确认：{0}', info.selected) : info.question}
            </p>

            <footer className="wf-toast-actions">
              <WorkflowApprovalButtons terminal={record.terminal!} signature={info.signature}
                onSent={() => window.setTimeout(onRefresh, 450)} />
              <button type="button" className="plain-button"
                onClick={() => { setDismissed(prev => ({...prev, [key]: info.signature})); onInspect(record.workflow_id, record.causation_id) }}>
                <Icon name="eye" /><span>{tr('查看详情')}</span>
              </button>
            </footer>
          </article>
        )
      })}
    </div>,
    document.body,
  )
}
