import {useEffect} from 'react'
import {createPortal} from 'react-dom'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import type {ScheduledJob} from './mygo'
import {describeCron, formatUpcomingRun} from './workflows'

export function WorkflowRunDialog({job, busy, onConfirm, onClose}: {
  job: ScheduledJob
  busy?: boolean
  onConfirm: (skipNext: boolean) => void
  onClose: () => void
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onClose() }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [onClose])

  const upcoming = formatUpcomingRun(job.next_run)

  return createPortal(
    <div className="wf-prompt-scrim" role="dialog" aria-modal="true" aria-label={tr('确认立即执行')}
      onMouseDown={e => { if (e.target === e.currentTarget && !busy) onClose() }}>
      <div className="wf-run-dialog">
        <header className="wf-run-dialog-head">
          <span className="wf-node-badge"><Icon name="play" /></span>
          <div>
            <strong>{tr('立即执行工作流')}</strong>
            <small>{job.name || job.workflow_id}</small>
          </div>
          <button type="button" className="icon-button" disabled={busy} aria-label={tr('关闭')} onClick={onClose}>
            <Icon name="close" />
          </button>
        </header>

        <div className="wf-run-dialog-body">
          {upcoming && (
            <div className="wf-run-dialog-slot">
              <Icon name="clock" />
              <div>
                <span>{tr('下次计划执行')} · {describeCron(job.cron)}</span>
                <strong>{upcoming.clock}{upcoming.relative ? `（${upcoming.relative}）` : ''}</strong>
              </div>
            </div>
          )}
          <p>{tr('手动立即执行后，是否顺带跳过最近一次定时计划，避免短时间内重复触发？')}</p>
        </div>

        <footer className="wf-run-dialog-actions">
          <button type="button" className="primary-button" disabled={busy} onClick={() => onConfirm(true)}>
            <Icon name="play" /><span>{tr('执行并跳过下次')}</span>
          </button>
          <button type="button" className="plain-button" disabled={busy} onClick={() => onConfirm(false)}>
            <span>{tr('仅立即执行')}</span>
          </button>
          <button type="button" className="text-button" disabled={busy} onClick={onClose}>
            {tr('取消')}
          </button>
        </footer>
      </div>
    </div>,
    document.body,
  )
}
