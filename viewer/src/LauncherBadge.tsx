type Props = {
  summary: string
  running: number
  pending: boolean
  failed?: boolean
}

export function LauncherBadge({summary, running, pending, failed}: Props) {
  return (
    <>
      <span className="launcher-summary" aria-live="polite" aria-atomic="true">{summary}</span>
      {running > 0 && <span className="launcher-count" aria-hidden="true">{running > 99 ? '99+' : running}</span>}
      {(pending || failed) && (
        <span className="launcher-alerts" aria-hidden="true">
          {pending && <i data-status="blocked" />}
          {failed && <i data-status="error" />}
        </span>
      )}
    </>
  )
}
