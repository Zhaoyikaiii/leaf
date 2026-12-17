import {useLanguage} from './Language'
import {tr, type Message} from './i18n.ts'
import {useEffect, useLayoutEffect, memo, useMemo, useRef, useState, type KeyboardEvent} from 'react'
import {type GlobalNode, type GlobalData, nodeColor, nodeTypeLabel, typeColor, format} from './globalTypes'
import {Icon} from './Icon'
import {viewGroups, type ViewGroup} from './viewGroups'
import {useDesk} from './desk'
import {errorText, native, viewPaths} from './api'
import {SidebarWorkflows} from './SidebarWorkflows'
import type {OpenDesignerTarget} from './workflows'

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

function navigateNotes(e: KeyboardEvent<HTMLLIElement>) {
  if (e.nativeEvent.isComposing || e.altKey || e.metaKey || e.ctrlKey || e.shiftKey) return
  const r = e.currentTarget
  const next = e.key === 'ArrowDown' ? r.nextElementSibling : e.key === 'ArrowUp' ? r.previousElementSibling
    : e.key === 'Home' ? r.parentElement!.firstElementChild : e.key === 'End' ? r.parentElement!.lastElementChild
    : e.key === 'ArrowLeft' || e.key === 'ArrowRight' ? r : undefined
  if (next !== undefined) { e.preventDefault(); next?.querySelector<HTMLButtonElement>(e.key === 'ArrowRight' ? '.sidebar-note-focus' : '.sidebar-note-open')?.focus() }
}

function NoteList({nodes, edges, groups, active, openNote, focus, filtered, context, view, loading, error}: GlobalData & {
  groups?: ViewGroup[]; view?: {name: string; days: number; setDays: (days: number) => void; clear: () => void}
  loading: boolean; error?: string; active: string | null; openNote: (path: string) => void; focus: (path: string) => void; filtered: boolean; context: (e: React.MouseEvent, p: string) => void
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
    <section className="sidebar-notes" aria-label={tr('笔记列表')}>
      <header className="sidebar-note-heading">
        <h2 aria-live="polite">
          <span title={view?.name}>{view?.name || tr('笔记列表')}</span>
          {!loading && !error && <small data-filtered={filtered}>{format(items.length)}</small>}
          {view && <button type="button" className="sidebar-view-clear" onClick={view.clear} title={tr('退出快捷视图')} aria-label={tr('退出快捷视图')}><Icon name="close" /></button>}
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
              <li key={node.path} draggable={native} onDragStart={(e) => { e.dataTransfer.setData('application/x-leaf-note', node.path); e.dataTransfer.effectAllowed = 'move' }}
                onContextMenu={(e) => context(e, node.path)} data-active={current} onKeyDown={navigateNotes}>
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

interface Folder { name: string; path: string; count: number; children: Map<string, Folder> }
function directories(nodes: GlobalNode[], folders: string[]) {
  const root: Folder = {name: tr('全部笔记'), path: '', count: nodes.length, children: new Map()}
  for (const node of [...nodes, ...folders.map((path) => ({path}))]) {
    let group = root
    for (const name of node.path.split('/').slice(0, -1)) {
      const path = group.path + name + '/'
      let child = group.children.get(name)
      if (!child) group.children.set(name, (child = {name, path, count: 0, children: new Map()}))
      if (!node.path.endsWith('/')) child.count++
      group = child
    }
  }
  return root
}

function navigateFolders(e: KeyboardEvent<HTMLElement>) {
  if (e.nativeEvent.isComposing || e.altKey || e.metaKey || e.ctrlKey || e.shiftKey || !(e.target instanceof HTMLButtonElement)) return
  const row = e.target.closest('.folder-row')
  if (row && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) {
    const arrow = row.querySelector<HTMLButtonElement>('button.folder-arrow'), right = e.key === 'ArrowRight'
    if (arrow && right !== (arrow.getAttribute('aria-expanded') === 'true')) arrow.click()
    else (right ? row.nextElementSibling : row.parentElement!.parentElement!.previousElementSibling)?.querySelector<HTMLButtonElement>('.folder-choice')?.focus()
    e.preventDefault()
  } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(.folder-arrow)'))
    buttons[buttons.indexOf(row?.querySelector('.folder-choice') ?? e.target) + (e.key === 'ArrowDown' ? 1 : -1)]?.focus()
    e.preventDefault()
  }
}

export const Library = memo(function Library({
  data: {nodes, edges}, folder, select, type, setType, local, visible, active, openNote, focus, filtered, view, viewDays: days, setViewDays: setDays, selectView, onOpenWorkflows,
}: {
  data: GlobalData; folder: string; select: (p: string) => void; type: string; setType: (name: string) => void; local: boolean
  visible: GlobalData; active: string | null; openNote: (path: string) => void; focus: (path: string) => void; filtered: boolean
  view?: {name: string; activeNote: string}; viewDays: number; setViewDays: (days: number) => void; selectView: (name: string) => void
  onOpenWorkflows?: (target?: OpenDesignerTarget) => void
}) {
  const names = useNames()
  const [showViews, setShowViews] = useState(true), [showFolders, setShowFolders] = useState(true), [showTypes, setShowTypes] = useState(false)
  const types = useMemo(() => {
    const counts = new Map<string, number>()
    for (const n of nodes) { const id = n.node_type || 'note'; counts.set(id, (counts.get(id) || 0) + 1) }
    return [...counts].sort((a, b) => b[1] - a[1] || names.compare(a[0], b[0]))
  }, [nodes, names])
  const desk = useDesk(), [result, setResult] = useState<{view?: {name: string; activeNote: string}; days: number; paths: Set<string>; error?: string}>()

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
  const groups = useMemo(() => viewGroups({nodes, edges}, current?.paths, desk.info.views.find((v) => v.name === view?.name)), [nodes, edges, current, desk.info.views, view, names])
  const matches = useMemo(() => (current ? nodes.filter((n) => current.paths.has(n.path)) : []), [nodes, current])
  const root = useMemo(() => directories(nodes, desk.info.folders), [nodes, desk.info.folders])
  const [menu, setMenu] = useState<{x: number; y: number; path: string; folder: boolean}>()

  useEffect(() => {
    if (!menu) return
    const close = () => setMenu(undefined), key = (e: globalThis.KeyboardEvent) => { if (e.key === 'Escape') close() }
    window.addEventListener('click', close); window.addEventListener('keydown', key)
    return () => { window.removeEventListener('click', close); window.removeEventListener('keydown', key) }
  }, [menu])

  const context = (e: React.MouseEvent, path: string, isFolder = false) => {
    if (!native) return
    e.preventDefault(); setMenu({path, folder: isFolder, x: Math.min(e.clientX, innerWidth - 190), y: Math.min(e.clientY, innerHeight - 215)})
  }
  const drop = (targetFolder: string) => ({
    onDragOver: (e: React.DragEvent) => { if (e.dataTransfer.types.includes('application/x-leaf-note')) e.preventDefault() },
    onDrop: (e: React.DragEvent) => {
      const path = e.dataTransfer.getData('application/x-leaf-note')
      if (!native || !nodes.some((n) => n.path === path)) return
      e.preventDefault()
      const to = targetFolder + path.split('/').at(-1)
      if (to !== path) desk.file('move', path, to)
    },
  })

  const [open, setOpen] = useState(() => new Set([...folder.matchAll(/\//g)].map((m) => folder.slice(0, m.index + 1))))
  const children = (g: Folder) => <ul>{[...g.children.values()].sort((a, b) => names.compare(a.name, b.name)).map(branch)}</ul>
  function branch(g: Folder) {
    const nested = g.children.size > 0, expanded = nested && open.has(g.path), isCurrent = !view && !local && folder === g.path
    return (
      <li key={g.path}>
        <div className="folder-row" {...drop(g.path)} onContextMenu={(e) => context(e, g.path.slice(0, -1), true)} data-current={isCurrent}>
          {nested ? (
            <button className="folder-arrow" aria-expanded={expanded} aria-label={expanded ? tr('收起文件夹 {0}', g.name) : tr('展开文件夹 {0}', g.name)}
              onClick={() => { const next = new Set(open); expanded ? next.delete(g.path) : next.add(g.path); setOpen(next) }}><Icon name={expanded ? 'down' : 'right'} /></button>
          ) : <span className="folder-arrow" />}
          <button className="folder-choice" aria-current={isCurrent ? 'true' : undefined} title={g.path} onClick={() => select(g.path)}>
            <Icon name={expanded ? 'folderOpen' : 'folder'} /><span>{g.name}</span><small>{format(g.count)}</small>
          </button>
        </div>
        {expanded && children(g)}
      </li>
    )
  }

  return (
    <div className="sidebar-browser">
      {native && desk.root && (
        <div className="new-actions">
          <button className="plain-button" onClick={() => desk.file('create', folder)}><Icon name="plus" />{tr('新建笔记')}</button>
          <button className="plain-button" onClick={() => desk.file('mkdir', folder)}>{tr('新建文件夹')}</button>
        </div>
      )}
      {menu && (
        <div className="file-menu" role="menu" style={{left: menu.x, top: menu.y}}>
          {menu.folder ? (
            <><button onClick={() => desk.file('create', menu.path + '/')}>{tr('在此新建笔记')}</button><button onClick={() => desk.file('mkdir', menu.path + '/')}>{tr('新建子文件夹')}</button><button onClick={() => desk.file('folder', menu.path)}>{tr('重命名或移动文件夹')}</button></>
          ) : (
            <><button onClick={() => desk.file('move', menu.path)}>{tr('重命名或移动')}</button><button onClick={() => desk.file('archive', menu.path)}>{tr('归档')}</button><button className="danger" onClick={() => desk.file('trash', menu.path)}>{tr('移入回收站')}</button></>
          )}
        </div>
      )}
      <nav className="folders" aria-label={tr('浏览知识库')} onKeyDown={navigateFolders}>
        <button className="all-notes" {...drop('')} aria-current={!view && !folder && !local && !filtered && !type ? 'true' : undefined} onClick={() => select('')}>
          <Icon name="layers" /><span>{tr('全部笔记')}</span><small>{format(nodes.length)}</small>
        </button>
        {onOpenWorkflows && <SidebarWorkflows key={desk.root} root={desk.root} revision={desk.revision} onOpenDesigner={onOpenWorkflows} />}
        {desk.info.views_error && <p className="inline-error" role="alert">{desk.info.views_error}</p>}
        {!!desk.info.views.length && (
          <section className="quick-views">
            <h2><button className="sidebar-disclosure" aria-expanded={showViews} onClick={() => setShowViews(!showViews)}><Icon name={showViews ? 'down' : 'right'} />{tr('快捷视图')}</button></h2>
            {showViews && <ul>{desk.info.views.map((v) => <li key={v.name}><button className="view-choice" aria-pressed={v.name === view?.name} title={v.description || v.name} onClick={() => selectView(v.name === view?.name ? '' : v.name)}><Icon name="funnel" /><span>{v.name}</span></button></li>)}</ul>}
          </section>
        )}
        {root.children.size > 0 && (
          <section>
            <h2><button className="sidebar-disclosure" aria-expanded={showFolders} onClick={() => setShowFolders(!showFolders)}><Icon name={showFolders ? 'down' : 'right'} />{tr('文件夹')}</button></h2>
            {showFolders && children(root)}
          </section>
        )}
        {types.length > 1 && (
          <section className="types">
            <h2>
              <button className="sidebar-disclosure" aria-expanded={showTypes} onClick={() => setShowTypes(!showTypes)}><Icon name={showTypes ? 'down' : 'right'} />{tr('笔记类型')}</button>
              {type && <button className="sidebar-clear" title={tr('清除类型筛选')} aria-label={tr('清除类型筛选 · {0}', nodeTypeLabel(type))} onClick={() => setType('')}><span>{nodeTypeLabel(type)}</span><Icon name="close" /></button>}
            </h2>
            {showTypes && (
              <ul>{types.map(([name, count]) => (
                <li key={name}><button className="type-choice" aria-pressed={type === name} onClick={() => { selectView(''); setType(type === name ? '' : name) }}><i className="note-dot" style={{background: typeColor(name)}} /><span>{nodeTypeLabel(name)}</span><small>{format(count)}</small></button></li>
              ))}</ul>
            )}
          </section>
        )}
      </nav>
      <NoteList nodes={view ? matches : visible.nodes} edges={view ? edges : visible.edges} groups={groups}
        view={view && {name: view.name, days, setDays, clear: () => selectView('')}} loading={!!view && !current}
        error={current?.error} context={context} active={active} openNote={openNote} focus={focus} filtered={!!view || filtered || !!folder || local} />
    </div>
  )
})
