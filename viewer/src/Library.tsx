import {useLanguage} from './Language'
import {tr, type Message} from './i18n.ts'
import {useEffect, useLayoutEffect, memo, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent} from 'react'
import {beginSidebarResize} from './sidebarResize.ts'
import {type GlobalData, type GlobalNode, nodeColor, nodeTypeLabel, typeColor, format} from './globalTypes'
import {Icon} from './Icon'
import {viewGroups, type ViewGroup} from './viewGroups'
import {Desktop} from './mygo'
import {useDesk} from './desk'
import {useView} from './store'
import {errorText, native, viewPaths} from './api'

export function SidebarResize() {
  const setWidth = useView(state => state.setSidebarWidth)
  const handleRef = useRef<HTMLDivElement>(null)
  const drag = useRef<ReturnType<typeof beginSidebarResize> | null>(null)
  useLayoutEffect(() => {
    const handle = handleRef.current!, sidebar = handle.parentElement!, canvas = sidebar.parentElement!
    const observer = new ResizeObserver(() => {
      if (drag.current || !handle.offsetWidth) return
      handle.setAttribute('aria-valuenow', String(sidebar.offsetWidth))
      handle.setAttribute('aria-valuemax', String(canvas.clientWidth - 320))
    })
    observer.observe(sidebar)
    observer.observe(canvas)
    return () => { observer.disconnect(); drag.current?.cancel() }
  }, [])
  function resize(handle: HTMLElement, width: number, max: number) {
    const next = Math.max(320, Math.min(width, max))
    setWidth(next)
    handle.setAttribute('aria-valuenow', String(Math.round(next)))
  }
  function finish(e: PointerEvent) {
    if (drag.current?.pointerId !== e.pointerId) return
    drag.current.finish(e.type === 'pointerup' ? e : undefined)
    drag.current = null
  }
  return <div ref={handleRef} className="panel-resize" role="separator" aria-valuemin={320} aria-orientation="vertical" aria-label={tr('调整侧栏宽度')}
    tabIndex={0} onDoubleClick={() => setWidth()}
    onKeyDown={e => {
      if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return
      e.preventDefault()
      const sidebar = e.currentTarget.parentElement!
      resize(e.currentTarget, sidebar.offsetWidth + (e.key === 'ArrowRight' ? 24 : -24), sidebar.parentElement!.clientWidth - 320)
    }}
    onPointerDown={e => {
      if (drag.current || e.button !== 0) return
      const handle = e.currentTarget, sidebar = handle.parentElement!, max = sidebar.parentElement!.clientWidth - 320
      handle.setPointerCapture(e.pointerId)
      drag.current = beginSidebarResize(e, sidebar, width => resize(handle, width, max))
    }}
    onPointerMove={e => { if (drag.current?.pointerId === e.pointerId) drag.current.move(e) }}
    onPointerUp={finish} onPointerCancel={finish} onLostPointerCapture={finish} />
}

const pageSize = 150
function useNames() {
  const {locale} = useLanguage()
  return useMemo(() => new Intl.Collator(locale, {numeric: true}), [locale])
}
const statusLabels = new Map<string, Message>([['todo', '待处理'], ['in_progress', '进行中'], ['blocked', '已阻塞'], ['done', '已完成']] as const)
const orders = [
  {key: 'links', label: '关联数', direction: -1}, {key: 'links', label: '关联数', direction: 1},
  {key: 'title', label: '标题', direction: 1}, {key: 'title', label: '标题', direction: -1},
  {key: 'type', label: '类型', direction: 1}, {key: 'type', label: '类型', direction: -1},
] as const

interface FolderNode {
  name: string
  path: string
  count: number
  children: Map<string, FolderNode>
}

function buildDirectories(nodes: GlobalNode[], folders: string[]): FolderNode {
  const root: FolderNode = {name: '', path: '', count: nodes.length, children: new Map()}
  for (const node of [...nodes, ...folders.map((path) => ({path}))]) {
    let group = root
    for (const name of node.path.split('/').slice(0, -1)) {
      if (!name) continue
      const path = group.path + name + '/'
      let child = group.children.get(name)
      if (!child) group.children.set(name, (child = {name, path, count: 0, children: new Map()}))
      if (!node.path.endsWith('/')) child.count++
      group = child
    }
  }
  return root
}

function navigateNotes(e: KeyboardEvent<HTMLLIElement>) {
  if (e.nativeEvent.isComposing || e.altKey || e.metaKey || e.ctrlKey || e.shiftKey) return
  const r = e.currentTarget
  const next = e.key === 'ArrowDown' ? r.nextElementSibling : e.key === 'ArrowUp' ? r.previousElementSibling
    : e.key === 'Home' ? r.parentElement!.firstElementChild : e.key === 'End' ? r.parentElement!.lastElementChild
    : e.key === 'ArrowLeft' || e.key === 'ArrowRight' ? r : undefined
  if (next !== undefined) { e.preventDefault(); next?.querySelector<HTMLButtonElement>(e.key === 'ArrowRight' ? '.sidebar-note-focus' : '.sidebar-note-open')?.focus() }
}

function NoteList({nodes, edges, groups, active, openNote, focus, context, view, filtered, loading, error}: GlobalData & {
  groups?: ViewGroup[]; view?: {name: string; days: number; setDays: (days: number) => void}; filtered: boolean
  loading: boolean; error?: string; active: string | null; openNote: (path: string) => void; focus: (path: string) => void; context: (e: React.MouseEvent, p: string) => void
}) {
  const names = useNames()
  const [order, setOrder] = useState(0), [page, setPage] = useState(0), [selection, setSelection] = useState<{view: string; path: string}>()
  const selected = groups?.find((g) => selection?.view === view?.name && selection?.path === g.path), scroll = useRef<HTMLDivElement>(null), sort = orders[order]
  const counts = useMemo(() => {
    const totals = new Map<string, number>()
    for (const {source, target} of edges) { totals.set(source, (totals.get(source) || 0) + 1); totals.set(target, (totals.get(target) || 0) + 1) }
    return totals
  }, [edges])
  const items = useMemo(() => {
    const parents = new Map<string, ViewGroup>()
    for (const g of groups || []) for (const p of g.members) if (!parents.has(p) || g === selected) parents.set(p, g)
    return (selected ? nodes.filter((n) => selected.members.has(n.path)) : nodes)
      .map((node) => ({node, group: parents.get(node.path), title: node.title || node.path, type: nodeTypeLabel(node.node_type || 'note'), links: counts.get(node.path) || 0}))
      .sort((a, b) => a.group !== b.group ? names.compare(b.group?.path || '', a.group?.path || '')
        : ((sort.key === 'links' ? a.links - b.links : names.compare(a[sort.key], b[sort.key])) * sort.direction) || names.compare(a.node.path, b.node.path))
  }, [nodes, counts, sort, groups, selected, names])
  const index = useMemo(() => (active ? items.findIndex(({node}) => node.path === active) : -1), [items, active])
  const pages = Math.ceil(items.length / pageSize), start = page * pageSize

  useLayoutEffect(() => setPage(Math.max(0, Math.floor(index / pageSize))), [items, index])
  useLayoutEffect(() => { const list = scroll.current!, cur = list.querySelector('[aria-current=true]'); cur ? cur.scrollIntoView({block: 'nearest'}) : (list.scrollTop = 0) }, [items, index, page])

  return (
    <section className="sidebar-notes" aria-label={tr('查询结果')}>
      <header className="sidebar-note-heading">
        <h2 aria-live="polite">
          <span>{tr('查询结果')}</span>
          {!loading && !error && <small data-filtered={filtered}>{format(items.length)}</small>}
        </h2>
        <label className="sidebar-sort" title={tr('笔记排序')}>
          {tr(sort.label)} {sort.direction < 0 ? '↓' : '↑'}<Icon name="chevrons" />
          <select aria-label={tr('笔记排序')} value={order} onChange={(e) => setOrder(Number(e.target.value))}>{orders.map(({label, direction}, i) => <option key={i} value={i}>{tr(label)} · {direction < 0 ? tr('降序') : tr('升序')}</option>)}</select>
        </label>
      </header>
      {view && (
        <div className="sidebar-view-time" role="group" aria-label={tr('更新时间')}>
          <span>{tr('更新')}</span>
          {[3, 7, 0].map((d) => <button key={d} type="button" aria-pressed={view.days === d} title={d ? tr('今天和前 {0} 天更新的笔记', d - 1) : tr('不限更新时间')} onClick={() => view.setDays(d)}>{d ? tr('近 {0} 天', d) : tr('全部')}</button>)}
        </div>
      )}
      {view && !!groups?.length && (
        <select className="sidebar-view-group" aria-label={tr('按归属筛选')} value={selected?.path || ''} onChange={(e) => setSelection({view: view.name, path: e.target.value})}>
          <option value="">{tr('全部分组（{0}）', format(groups.length))}</option>
          {groups.map((g) => <option key={g.path} value={g.path} title={g.path}>{g.title} · {format(g.members.size)}</option>)}
        </select>
      )}
      <div className="sidebar-note-scroll" ref={scroll} aria-busy={loading}>
        {loading && <p role="status">{tr('正在读取视图…')}</p>}
        {error && <p className="inline-error" role="alert">{error}</p>}
        {!loading && !error && !items.length && <p>{view?.days ? tr('近 {0} 天没有更新', view.days) : filtered ? tr('没有匹配的笔记') : tr('暂无笔记')}</p>}
        <ul>
          {items.slice(start, start + pageSize).map(({node, title, type, links, group}, i) => {
            const current = node.path === active, linkCount = format(links), tabIndex = current || (i === 0 && (index < start || index >= start + pageSize)) ? 0 : -1
            return (
              <li key={node.path} onContextMenu={(e) => context(e, node.path)} data-active={current} onKeyDown={navigateNotes}>
                {group && !selected && (i === 0 || items[start + i - 1].group !== group) && <div className="sidebar-group-title" title={group.path}><span>{group.title}</span><b>{format(group.members.size)}</b></div>}
                <button className="sidebar-note-open" title={tr('{0} · {1} · {2} 条关联', node.path, type, linkCount)} aria-current={current || undefined} aria-label={tr('{0}，{1}，{2} 条关联', title, type, linkCount)} tabIndex={tabIndex} onClick={() => openNote(node.path)}>
                  <i className="note-dot" style={{background: nodeColor(node)}} /><span>{title}</span>
                  {group && node.status && <em>{statusLabels.has(node.status) ? tr(statusLabels.get(node.status)!) : node.status}</em>}<small>{linkCount}</small>
                </button>
                <button className="sidebar-note-focus" title={tr('查看局部关系')} aria-label={tr('查看「{0}」的局部关系', title)} tabIndex={tabIndex} onClick={() => focus(node.path)}><Icon name="focus" /></button>
              </li>
            )
          })}
        </ul>
      </div>
      {pages > 1 && (
        <div className="sidebar-paging">
          <button aria-label={tr('上一页')} disabled={page === 0} onClick={() => setPage(page - 1)}><Icon name="left" /></button>
          <span aria-live="polite">{format(page + 1)} / {format(pages)}</span>
          <button aria-label={tr('下一页')} disabled={page >= pages - 1} onClick={() => setPage(page + 1)}><Icon name="right" /></button>
        </div>
      )}
    </section>
  )
}

function navigateViews(e: KeyboardEvent<HTMLElement>) {
  if (e.nativeEvent.isComposing || e.altKey || e.metaKey || e.ctrlKey || e.shiftKey || !(e.target instanceof HTMLButtonElement)) return
  const row = e.target.closest('.folder-row')
  if (row && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) {
    const arrow = row.querySelector<HTMLButtonElement>('button.folder-arrow'), right = e.key === 'ArrowRight'
    if (arrow && right !== (arrow.getAttribute('aria-expanded') === 'true')) arrow.click()
    e.preventDefault()
    return
  }
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
  const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(.folder-arrow)'))
  buttons[buttons.indexOf(row?.querySelector('.folder-choice') ?? e.target) + (e.key === 'ArrowDown' ? 1 : -1)]?.focus()
  e.preventDefault()
}

export const Library = memo(function Library({
  data: {nodes, edges}, active, openNote, focus, view, viewDays: days, setViewDays: setDays, selectView, folder, selectFolder, kind, setKind, onNewView,
}: {
  data: GlobalData; active: string | null; openNote: (path: string) => void; focus: (path: string) => void
  view?: {name: string; activeNote: string}; viewDays: number; setViewDays: (days: number) => void; selectView: (name: string | null) => void
  folder: string; selectFolder: (folder: string) => void; kind: string; setKind: (kind: string) => void; onNewView: () => void
}) {
  const {locale} = useLanguage()
  const names = useNames()
  const desk = useDesk(), [result, setResult] = useState<{view?: {name: string; activeNote: string}; days: number; paths: Set<string>; error?: string}>()
  const [showFolders, setShowFolders] = useState(() => !desk.info.views.length || !!folder)
  const [showTypes, setShowTypes] = useState(false)
  const [openFolders, setOpenFolders] = useState(() => new Set([...folder.matchAll(/\//g)].map((m) => folder.slice(0, m.index + 1))))

  useEffect(() => {
    if (!view) return
    const ctl = new AbortController(), query = {name: view.name, active_note: view.activeNote, recent_days: days}
    let timer: number | undefined
    const refresh = async () => {
      const midnight = new Date().setHours(24, 0, 0, 0)
      try { const paths = await viewPaths(desk.root, query, ctl.signal); if (!ctl.signal.aborted) setResult({view, days, paths: new Set(paths)}) }
      catch (e) { if (!ctl.signal.aborted) setResult({view, days, paths: new Set(), error: errorText(e)}) }
      if (days && !ctl.signal.aborted) timer = window.setTimeout(refresh, midnight - Date.now())
    }
    void refresh()
    return () => { ctl.abort(); window.clearTimeout(timer) }
  }, [desk.root, desk.revision, view, days])

  const current = view && result?.view === view && result.days === days ? result : undefined
  const groups = useMemo(() => viewGroups({nodes, edges}, current?.paths, desk.info.views.find((v) => v.name === view?.name)), [nodes, edges, current, desk.info.views, view, locale])
  const matches = useMemo(() => (current ? nodes.filter((n) => current.paths.has(n.path)) : []), [nodes, current])
  const rootDir = useMemo(() => buildDirectories(nodes, desk.info.folders), [nodes, desk.info.folders])
  const types = useMemo(() => {
    const counts = new Map<string, number>()
    for (const n of nodes) {
      const id = n.node_type || 'note'
      counts.set(id, (counts.get(id) || 0) + 1)
    }
    return [...counts].sort((a, b) => b[1] - a[1] || names.compare(a[0], b[0]))
  }, [nodes, names])

  const visibleNodes = useMemo(() => {
    if (view) return matches
    if (!folder && !kind) return nodes
    return nodes.filter(n => (!folder || n.path.startsWith(folder)) && (!kind || (n.node_type || 'note') === kind))
  }, [view, matches, nodes, folder, kind])

  const mounted = useRef(false)
  useLayoutEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  const context = async (e: React.MouseEvent, path: string) => {
    if (!native) return
    e.preventDefault()
    try {
      const action = await Desktop.fileMenu(false)
      if (!mounted.current) return
      switch (action) {
        case 'folder': case 'move': case 'archive': case 'trash': desk.file(action, path); break
      }
    } catch (error) {
      if (mounted.current) desk.setIssue(errorText(error))
    }
  }

  function renderFolders(parent: FolderNode) {
    return (
      <ul className="sidebar-folder-tree">
        {[...parent.children.values()].sort((a, b) => names.compare(a.name, b.name)).map(g => {
          const nested = g.children.size > 0
          const expanded = nested && openFolders.has(g.path)
          const isCurrent = !view && folder === g.path
          return (
            <li key={g.path}>
              <div className="folder-row" data-current={isCurrent || undefined}>
                {nested ? (
                  <button
                    type="button"
                    className="folder-arrow"
                    aria-expanded={expanded}
                    aria-label={expanded ? tr('收起文件夹 {0}', g.name) : tr('展开文件夹 {0}', g.name)}
                    onClick={() => {
                      const next = new Set(openFolders)
                      if (expanded) next.delete(g.path)
                      else next.add(g.path)
                      setOpenFolders(next)
                    }}
                  >
                    <Icon name={expanded ? 'down' : 'right'} />
                  </button>
                ) : <span className="folder-arrow" />}
                <button
                  type="button"
                  className="folder-choice"
                  aria-current={isCurrent ? 'true' : undefined}
                  title={g.path}
                  onClick={() => { selectView(null); selectFolder(isCurrent ? '' : g.path) }}
                >
                  <Icon name={expanded ? 'folderOpen' : 'folder'} />
                  <span>{g.name}</span>
                  <small>{format(g.count)}</small>
                </button>
              </div>
              {expanded && renderFolders(g)}
            </li>
          )
        })}
      </ul>
    )
  }

  return (
    <div className="sidebar-browser">
      <nav className="quick-views" aria-label={tr('快捷视图')} onKeyDown={navigateViews}>
        <div className="quick-views-head">
          <h2>{tr('快捷视图')}</h2>
          <button type="button" className="icon-button quick-view-add" title={tr('新建快捷视图')} aria-label={tr('新建快捷视图')} onClick={onNewView}>
            <Icon name="plus" />
          </button>
        </div>
        {desk.info.views_error && <p className="inline-error" role="alert">{desk.info.views_error}</p>}
        {desk.info.views.map(v => (
          <button type="button" className="type-choice" key={v.name} aria-pressed={view?.name === v.name} onClick={() => { selectFolder(''); setKind(''); selectView(v.name) }} title={v.description || v.name}>
            <span>{v.name}</span>{view?.name === v.name && <Icon name="check" />}
          </button>
        ))}
        <button type="button" className="type-choice all-notes" aria-pressed={!view && !folder && !kind} onClick={() => { selectView(null); selectFolder(''); setKind('') }}>
          <span>{tr('全部笔记')}</span>
          <small>{format(nodes.length)}</small>
          {!view && !folder && !kind && <Icon name="check" />}
        </button>

        {rootDir.children.size > 0 && (
          <section className="sidebar-nav-section">
            <button type="button" className="sidebar-disclosure" aria-expanded={showFolders} onClick={() => setShowFolders(!showFolders)}>
              <Icon name={showFolders ? 'down' : 'right'} />
              <span>{tr('文件夹')}</span>
            </button>
            {showFolders && renderFolders(rootDir)}
          </section>
        )}

        {types.length > 1 && (
          <section className="sidebar-nav-section">
            <button type="button" className="sidebar-disclosure" aria-expanded={showTypes} onClick={() => setShowTypes(!showTypes)}>
              <Icon name={showTypes ? 'down' : 'right'} />
              <span>{tr('笔记类型')}</span>
            </button>
            {showTypes && (
              <ul className="sidebar-type-list">
                {types.map(([name, count]) => (
                  <li key={name}>
                    <button
                      type="button"
                      className="type-choice"
                      aria-pressed={!view && kind === name}
                      onClick={() => { selectView(null); setKind(kind === name ? '' : name) }}
                    >
                      <i className="note-dot" style={{background: typeColor(name)}} />
                      <span>{nodeTypeLabel(name)}</span>
                      <small>{format(count)}</small>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )}
      </nav>
      <NoteList nodes={visibleNodes} edges={edges} groups={groups}
        view={view && {name: view.name, days, setDays}} filtered={!!view || !!folder || !!kind}
        loading={!!view && !current} error={current?.error} context={context} active={active} openNote={openNote} focus={focus} />
    </div>
  )
})
