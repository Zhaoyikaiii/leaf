import {useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent} from 'react'
import {nodeColor, nodeTypeLabel, format, type GlobalData} from './globalTypes'
import {Icon} from './Icon'
import {native} from './api'
import type {ViewGroup} from './viewGroups'

const pageSize = 150
const names = new Intl.Collator('zh-CN', {numeric: true})
const statusLabels = new Map([['todo', '待处理'], ['in_progress', '进行中'], ['blocked', '已阻塞'], ['done', '已完成']])
const orders = [
  {key: 'links', label: '关联数', direction: -1},
  {key: 'links', label: '关联数', direction: 1},
  {key: 'title', label: '标题', direction: 1},
  {key: 'title', label: '标题', direction: -1},
  {key: 'type', label: '类型', direction: 1},
  {key: 'type', label: '类型', direction: -1},
] as const

function navigateNotes(e: KeyboardEvent<HTMLLIElement>) {
  if (e.nativeEvent.isComposing || e.altKey || e.metaKey || e.ctrlKey || e.shiftKey) return
  const row = e.currentTarget
  let next: Element | null
  switch (e.key) {
    case 'ArrowDown':
      next = row.nextElementSibling
      break
    case 'ArrowUp':
      next = row.previousElementSibling
      break
    case 'Home':
      next = row.parentElement!.firstElementChild
      break
    case 'End':
      next = row.parentElement!.lastElementChild
      break
    case 'ArrowLeft':
    case 'ArrowRight':
      next = row
      break
    default:
      return
  }
  e.preventDefault()
  next?.querySelector<HTMLButtonElement>(e.key === 'ArrowRight' ? '.sidebar-note-focus' : '.sidebar-note-open')?.focus()
}

export function NoteList({
  nodes,
  edges,
  groups,
  active,
  openNote,
  focus,
  filtered,
  context,
  view,
  loading,
  error,
}: GlobalData & {
  groups?: ViewGroup[]
  view?: {name: string; days: number; setDays: (days: number) => void; clear: () => void}
  loading: boolean
  error?: string
  active: string | null
  openNote: (path: string) => void
  focus: (path: string) => void
  filtered: boolean
  context: (e: React.MouseEvent, p: string) => void
}) {
  const [order, setOrder] = useState(0)
  const [page, setPage] = useState(0)
  const [selection, setSelection] = useState<{view: string; path: string}>()
  const selected = groups?.find(g => selection?.view === view?.name && selection?.path === g.path)
  const scroll = useRef<HTMLDivElement>(null)
  const sort = orders[order]
  const counts = useMemo(() => {
    const totals = new Map<string, number>()
    for (const {source, target} of edges) {
      totals.set(source, (totals.get(source) || 0) + 1)
      totals.set(target, (totals.get(target) || 0) + 1)
    }
    return totals
  }, [edges])
  const items = useMemo(() => {
    const parents = new Map<string, ViewGroup>()
    for (const group of groups || []) {
      for (const path of group.members) {
        if (!parents.has(path) || group === selected) parents.set(path, group)
      }
    }
    const visible = selected ? nodes.filter(n => selected.members.has(n.path)) : nodes
    const rows = visible.map((node) => ({
      node,
      group: parents.get(node.path),
      title: node.title || node.path,
      type: nodeTypeLabel(node.node_type || 'note'),
      links: counts.get(node.path) || 0,
    }))
    return rows.sort((a, b) => {
      if (a.group !== b.group) return names.compare(b.group?.path || '', a.group?.path || '')
      const delta = sort.key === 'links' ? a.links - b.links : names.compare(a[sort.key], b[sort.key])
      return delta * sort.direction || names.compare(a.node.path, b.node.path)
    })
  }, [nodes, counts, sort, groups, selected])
  const index = useMemo(() => (active ? items.findIndex(({node}) => node.path === active) : -1), [items, active])
  const pages = Math.ceil(items.length / pageSize)
  const start = page * pageSize

  useLayoutEffect(() => {
    setPage(Math.max(0, Math.floor(index / pageSize)))
  }, [items, index])
  useLayoutEffect(() => {
    const list = scroll.current!
    const current = list.querySelector('[aria-current=true]')
    if (current) current.scrollIntoView({block: 'nearest'})
    else list.scrollTop = 0
  }, [items, index, page])

  return (
    <section className="sidebar-notes" aria-label="笔记列表">
      <header className="sidebar-note-heading">
        <h2 aria-live="polite">
          <span title={view?.name}>{view?.name || '笔记'}</span>
          {!loading && !error && <small data-filtered={filtered}>{format(items.length)}</small>}
          {view && (
            <button type="button" className="sidebar-view-clear" onClick={view.clear} title="退出快捷视图" aria-label="退出快捷视图">
              <Icon name="close" />
            </button>
          )}
        </h2>
        <label className="sidebar-sort" title="笔记排序">
          {sort.label} {sort.direction < 0 ? '↓' : '↑'}
          <Icon name="chevrons" />
          <select aria-label="笔记排序" value={order} onChange={(e) => setOrder(Number(e.target.value))}>
            {orders.map(({label, direction}, i) => (
              <option key={i} value={i}>
                {label} · {direction < 0 ? '降序' : '升序'}
              </option>
            ))}
          </select>
        </label>
      </header>
      {view && (
        <div className="sidebar-view-time" role="group" aria-label="更新时间">
          <span>更新</span>
          {[3, 7, 0].map((days) => (
            <button
              key={days}
              type="button"
              aria-pressed={view.days === days}
              title={days ? `今天和前 ${days - 1} 天更新的笔记` : '不限更新时间'}
              onClick={() => view.setDays(days)}
            >
              {days ? `近 ${days} 天` : '全部'}
            </button>
          ))}
        </div>
      )}
      {view && !!groups?.length && (
        <select className="sidebar-view-group" aria-label="按归属筛选" value={selected?.path || ''}
          onChange={e => setSelection({view: view.name, path: e.target.value})}>
          <option value="">全部分组（{format(groups.length)}）</option>
          {groups.map(g => (
            <option key={g.path} value={g.path} title={g.path}>{g.title} · {format(g.members.size)}</option>
          ))}
        </select>
      )}
      <div className="sidebar-note-scroll" ref={scroll} aria-busy={loading}>
        {loading && <p role="status">正在读取视图…</p>}
        {error && <p className="inline-error" role="alert">{error}</p>}
        {!loading && !error && !items.length && (
          <p>{view?.days ? `近 ${view.days} 天没有更新` : filtered ? '没有匹配的笔记' : '暂无笔记'}</p>
        )}
        <ul>
          {items.slice(start, start + pageSize).map(({node, title, type, links, group}, i) => {
            const current = node.path === active
            const linkCount = format(links)
            const tabIndex = current || (i === 0 && (index < start || index >= start + pageSize)) ? 0 : -1
            return (
              <li
                key={node.path}
                draggable={native}
                onDragStart={(e) => {
                  e.dataTransfer.setData('application/x-leaf-note', node.path)
                  e.dataTransfer.effectAllowed = 'move'
                }}
                onContextMenu={(e) => context(e, node.path)}
                data-active={current}
                onKeyDown={navigateNotes}
              >
                {group && !selected && (i === 0 || items[start + i - 1].group !== group) && (
                  <div className="sidebar-group-title" title={group.path}>
                    <span>{group.title}</span>
                    <b>{format(group.members.size)}</b>
                  </div>
                )}
                <button
                  className="sidebar-note-open"
                  title={node.path + ' · ' + type + ' · ' + linkCount + ' 条关联'}
                  aria-current={current || undefined}
                  aria-label={title + '，' + type + '，' + linkCount + ' 条关联'}
                  tabIndex={tabIndex}
                  onClick={() => openNote(node.path)}
                >
                  <i className="note-dot" style={{background: nodeColor(node)}} />
                  <span>{title}</span>
                  {group && node.status && <em>{statusLabels.get(node.status) || node.status}</em>}
                  <small>{linkCount}</small>
                </button>
                <button
                  className="sidebar-note-focus"
                  title="查看局部关系"
                  aria-label={'查看「' + title + '」的局部关系'}
                  tabIndex={tabIndex}
                  onClick={() => focus(node.path)}
                >
                  <Icon name="focus" />
                </button>
              </li>
            )
          })}
        </ul>
      </div>
      {pages > 1 && (
        <div className="sidebar-paging">
          <button aria-label="上一页" disabled={page === 0} onClick={() => setPage(page - 1)}>
            <Icon name="left" />
          </button>
          <span aria-live="polite">
            {format(page + 1)} / {format(pages)}
          </span>
          <button aria-label="下一页" disabled={page >= pages - 1} onClick={() => setPage(page + 1)}>
            <Icon name="right" />
          </button>
        </div>
      )}
    </section>
  )
}
