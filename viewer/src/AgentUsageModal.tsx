import {useEffect, useMemo} from 'react'
import {useQuery} from '@tanstack/react-query'
import {Modal} from './Search'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {agentApi, errorText, type ProviderUsage, type UsageBucket} from './api'
import {format} from './globalTypes'

function formatResetCountdown(iso?: string): string {
  if (!iso) return ''
  const target = Date.parse(iso)
  if (!Number.isFinite(target)) return ''
  const diffSec = Math.round((target - Date.now()) / 1000)
  if (diffSec <= 0) return tr('即将重置')
  const mins = Math.round(diffSec / 60)
  if (mins < 60) return tr('{0} 分钟后重置', mins)
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  if (hours < 24) return remMins > 0 ? tr('{0} 小时 {1} 分后重置', hours, remMins) : tr('{0} 小时后重置', hours)
  const days = Math.floor(hours / 24)
  const remHours = hours % 24
  return remHours > 0 ? tr('{0} 天 {1} 小时后重置', days, remHours) : tr('{0} 天后重置', days)
}

function formatCompactTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return format(n)
}

function formatWindowLabel(bucket: UsageBucket): string {
  switch (bucket.window) {
    case 'weekly': return tr('每周额度')
    case '5h': return tr('5 小时额度')
    case '24h': return tr('24 小时额度')
    default: return bucket.name || bucket.window || tr('剩余额度')
  }
}

function quotaTone(remaining?: number): 'ok' | 'warn' | 'danger' {
  if (remaining === undefined) return 'ok'
  if (remaining <= 10) return 'danger'
  if (remaining <= 25) return 'warn'
  return 'ok'
}

function formatClock(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleTimeString([], {hour: '2-digit', minute: '2-digit', second: '2-digit'})
}

function statusLabel(p: ProviderUsage): {text: string; tone: 'ok' | 'muted' | 'warn' | 'danger'} {
  if (p.status === 'ok') return {text: p.provider === 'codex' ? tr('会话快照') : tr('实时额度'), tone: 'ok'}
  if (p.status === 'local_only') return {text: tr('本地统计'), tone: 'muted'}
  if (p.status === 'error') return {text: tr('读取失败'), tone: 'danger'}
  return {text: p.installed ? tr('暂无数据') : tr('未安装'), tone: 'muted'}
}

function groupBuckets(buckets: UsageBucket[]): {group: string; description?: string; items: UsageBucket[]}[] {
  const out: {group: string; description?: string; items: UsageBucket[]}[] = []
  const byName = new Map<string, {group: string; description?: string; items: UsageBucket[]}>()
  for (const b of buckets) {
    const key = b.group || ''
    let entry = byName.get(key)
    if (!entry) {
      entry = {group: key, description: b.group_description, items: []}
      byName.set(key, entry)
      out.push(entry)
    }
    entry.items.push(b)
  }
  return out
}

export function AgentUsageModal({close, onOpenWorkspaceAgent}: {close: () => void; onOpenWorkspaceAgent?: () => void}) {
  const {data, error, isFetching, refetch} = useQuery({
    queryKey: ['agent-usage'],
    queryFn: ({signal}) => agentApi.usage(signal),
    staleTime: 15_000,
    gcTime: 60_000,
    refetchOnWindowFocus: false,
  })

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing || e.ctrlKey || e.metaKey || e.altKey) return
      if (e.key === 'r') {
        e.preventDefault()
        e.stopPropagation()
        void refetch()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [refetch])

  const ordered = useMemo(() => {
    const list = (data?.providers || []).filter(p => p.installed)
    return [...list].sort((a, b) => {
      const rank = (p: ProviderUsage) => (p.status === 'ok' ? 0 : p.status === 'local_only' ? 1 : 2)
      return rank(a) - rank(b)
    })
  }, [data?.providers])

  return (
    <Modal title={tr('Agent 用量与剩余额度')} close={close} className="agent-usage-modal">
      <header className="usage-head">
        <div className="usage-head-title">
          <h2>{tr('Agent 用量与剩余额度')}</h2>
          {data?.checked_at && <small>{tr('更新于 {0}', formatClock(data.checked_at))}</small>}
        </div>
        <div className="usage-head-actions">
          {onOpenWorkspaceAgent && (
            <button type="button" className="plain-button" onClick={() => { close(); onOpenWorkspaceAgent() }}>
              {tr('打开工作区 Agent')} <kbd>g a</kbd>
            </button>
          )}
          <button type="button" className="plain-button" disabled={isFetching} onClick={() => void refetch()} title={tr('刷新各 Agent 额度 (r)')}>
            <Icon name="refresh" />
            {isFetching ? tr('查询中…') : tr('刷新')}
          </button>
          <button type="button" className="icon-button" aria-label={tr('关闭用量面板')} onClick={close}>
            <Icon name="close" />
          </button>
        </div>
      </header>

      <div className="usage-body">
        {error ? (
          <p className="inline-error usage-empty" role="alert">{errorText(error)}</p>
        ) : !data && isFetching ? (
          <p className="usage-empty" role="status">{tr('正在读取各 Agent 剩余额度…')}</p>
        ) : ordered.length === 0 ? (
          <p className="usage-empty">{tr('未检测到可用的 Agent 配置。')}</p>
        ) : (
          <div className="usage-list">
            {ordered.map(p => {
              const st = statusLabel(p)
              const grouped = groupBuckets(p.buckets || [])
              const hasMetrics = !!(p.tokens_today || p.tokens_total || p.credits)
              return (
                <section className="usage-provider" key={p.provider} data-installed={p.installed || undefined}>
                  <div className="usage-provider-head">
                    <div className="usage-provider-name">
                      <strong>{p.name}</strong>
                      {p.plan && <span className="usage-pill">{p.plan}</span>}
                      <span className="usage-status" data-tone={st.tone}>{st.text}</span>
                    </div>
                    <div className="usage-provider-meta">
                      {p.updated_at && <span>{formatClock(p.updated_at)}</span>}
                      {p.source && <code>{p.source}</code>}
                    </div>
                  </div>

                  {p.error && <p className="usage-note usage-note-err" role="alert">{p.error}</p>}

                  {grouped.length > 0 && (
                    <div className="usage-groups">
                      {grouped.map(g => (
                        <div className="usage-group" key={g.group || 'default'}>
                          {g.group && (
                            <div className="usage-group-title" title={g.description || undefined}>
                              <span>{g.group}</span>
                            </div>
                          )}
                          <div className="usage-buckets">
                            {g.items.map(b => {
                              const rem = b.remaining_percent
                              const pct = rem !== undefined ? Math.max(0, Math.min(100, rem)) : 0
                              const tone = quotaTone(rem)
                              const resetText = formatResetCountdown(b.reset_time)
                              return (
                                <div className="usage-bucket" key={b.id} title={b.detail || undefined}>
                                  <div className="usage-bucket-top">
                                    <span className="usage-bucket-label">{formatWindowLabel(b)}</span>
                                    <span className="usage-bucket-right">
                                      {resetText && <small>{resetText}</small>}
                                      <strong data-tone={tone}>
                                        {rem !== undefined ? tr('{0}% 剩余', Math.round(rem)) : '—'}
                                      </strong>
                                    </span>
                                  </div>
                                  <div className="usage-bar" role="progressbar" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100}>
                                    <div className="usage-bar-fill" data-tone={tone} style={{width: `${pct}%`}} />
                                  </div>
                                </div>
                              )
                            })}
                          </div>
                        </div>
                      ))}
                    </div>
                  )}

                  {hasMetrics && (
                    <div className="usage-metrics">
                      {p.credits && <span>{tr('余额')} <strong>{p.credits}</strong></span>}
                      {!!p.tokens_today && <span>{tr('今日 Token')} <strong>{formatCompactTokens(p.tokens_today)}</strong></span>}
                      {!!p.tokens_total && (
                        <span>
                          {p.provider === 'codex' ? tr('最近会话') : tr('近 7 天')}
                          {' '}
                          <strong>{formatCompactTokens(p.tokens_total)}</strong>
                        </span>
                      )}
                      {!!p.context_window && <span>{tr('上下文窗口')} <strong>{formatCompactTokens(p.context_window)}</strong></span>}
                    </div>
                  )}

                  {!p.error && grouped.length === 0 && !hasMetrics && (
                    <p className="usage-note">
                      {p.installed
                        ? tr('已检测到本机 CLI，尚无本地会话或配额快照。')
                        : tr('本机未检测到该 CLI。')}
                    </p>
                  )}
                </section>
              )
            })}
          </div>
        )}
      </div>

      <footer className="usage-foot">
        <span><kbd>r</kbd>{tr(' 刷新')}</span>
        <span><kbd>g a</kbd>{tr(' 打开当前工作区 Agent')}</span>
        <span><kbd>Esc</kbd>{tr(' 关闭')}</span>
      </footer>
    </Modal>
  )
}
