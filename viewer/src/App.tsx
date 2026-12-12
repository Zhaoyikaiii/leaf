import {useCallback, useDeferredValue, useEffect, useEffectEvent, useMemo, useRef, useState} from 'react'
import GlobalCanvas from './GlobalCanvas'
import {useWalk} from './useWalk'
import {WalkBar} from './WalkLayer'
import {GroupBar, GroupDialog, type GroupAction} from './Groups'
import {format, nodeTypeLabel, normalizeGraph, type GlobalData} from './globalTypes'
import {api, errorText, native, onMenuCommand, openFolder, post, type Status} from './api'
import {Library} from './Library'
import {Icon} from './Icon'
import {Search, Modal} from './Search'
import {SchemaOverview} from './SchemaOverview'
import {Desk, useWorkspace} from './desk'
import {WorkspaceDialogs, VaultPicker} from './WorkspaceDialogs'
import {useAgentCards} from './useAgentCards'
import {Desktop} from './mygo'
import type {SchemaView} from './vault'

const empty: GlobalData = {nodes: [], edges: []}
const themeNames = {system: '跟随系统', light: '浅色', dark: '深色'}
type Theme = keyof typeof themeNames
const resetFilters = {query: '', kind: '', relation: '', connected: false}

// Content-only index updates should refresh the reader without resetting the camera.
function sameGraph(a: GlobalData, b: GlobalData) {
  return (
    a.nodes.length === b.nodes.length &&
    a.edges.length === b.edges.length &&
    a.nodes.every(
      (n, i) => n.path === b.nodes[i].path && n.title === b.nodes[i].title &&
        n.node_type === b.nodes[i].node_type && n.status === b.nodes[i].status
    ) &&
    a.edges.every(
      (e, i) => e.source === b.edges[i].source && e.target === b.edges[i].target && e.relation === b.edges[i].relation &&
        e.tree_scope === b.edges[i].tree_scope && e.is_hierarchy === b.edges[i].is_hierarchy
    )
  )
}

function buildLinks(data: GlobalData) {
  const incoming = new Map<string, Set<string>>(),
    outgoing = new Map<string, Set<string>>()
  function add(map: Map<string, Set<string>>, path: string, other: string) {
    const group = map.get(path)
    if (group) group.add(other)
    else map.set(path, new Set([other]))
  }
  for (const e of data.edges) {
    add(outgoing, e.source, e.target)
    add(incoming, e.target, e.source)
  }
  return {
    incoming: new Map([...incoming].map(([k, v]) => [k, [...v]])),
    outgoing: new Map([...outgoing].map(([k, v]) => [k, [...v]])),
  }
}
export default function App() {
  const [data, setData] = useState<GlobalData>(empty),
    [status, setStatus] = useState<Status | null>(null)
  const [loading, setLoading] = useState(true),
    [loadError, setLoadError] = useState(''),
    [revision, setRevision] = useState(0)
  const [statusReady, setStatusReady] = useState(false)
  const [statusError, setStatusError] = useState(''),
    [actionError, setActionError] = useState(''),
    [submitting, setSubmitting] = useState(false)
  const storeGeneration = useRef(0),
    switching = useRef<AbortController | null>(null),
    actionRequest = useRef<AbortController | null>(null)
  const [switchBusy, setSwitchBusy] = useState(false),
    [libraryError, setLibraryError] = useState(''),
    [libraryPath, setLibraryPath] = useState('')
  const statusRequest = useRef<AbortController | null>(null),
    statusSnapshot = useRef<Status | null>(null),
    pending = useRef<'reindex' | 'vectors' | null>(null)
  const walk = useWalk(status?.root || '')
  const {group, groups, setScope, selectGroup} = walk
  const {folder, query, kind, relation, connected, trail} = group.scope
  const center = trail.at(-1)?.path ?? null
  const [menu, setMenu] = useState<'filter' | 'display' | 'notes' | null>(null)
  const [groupAction, setGroupAction] = useState<GroupAction | null>(null)
  const [labels, setLabels] = useState(true),
    [minimap, setMinimap] = useState(true)
  const [grid, setGrid] = useState(true)
  const hasFilter = !!(query || kind || relation || connected)
  const command = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl '
  const clear = useCallback(() => setScope(resetFilters), [setScope])
  const setKind = useCallback((kind: string) => setScope({kind}), [setScope])
  useEffect(() => {
    if (!menu) return
    if (menu === 'filter') filterInput.current?.focus()
    const inside =
      menu === 'notes'
        ? '.group-notes,.group-select[aria-expanded=true]'
        : '.tool-menus > :is(.popover,.filter-button,.display)'
    function dismiss(e: PointerEvent) {
      if (!(e.target as Element).closest(inside)) setMenu(null)
    }
    document.addEventListener('pointerdown', dismiss)
    return () => document.removeEventListener('pointerdown', dismiss)
  }, [menu])
  const [dialog, setDialog] = useState<'search' | 'index' | 'library' | 'help' | null>(null),
    [libraryOpen, setLibraryOpen] = useState(() => window.innerWidth >= 800)
  const [motion, setMotion] = useState(() => !matchMedia('(prefers-reduced-motion: reduce)').matches)
  const [theme, setTheme] = useState<Theme>(() => {
    const value = document.documentElement.dataset.theme
    return value === 'dark' || value === 'light' ? value : 'system'
  })
  const filterInput = useRef<HTMLInputElement>(null)
  useEffect(() => {
    document.documentElement.dataset.theme = theme
    try {
      localStorage.setItem('leaf.theme', theme)
    } catch {}
  }, [theme])
  useEffect(() => {
    const mq = matchMedia('(prefers-reduced-motion: reduce)'),
      update = () => setMotion(!mq.matches)
    const narrow = matchMedia('(min-width:800px)'),
      reflow = () => setLibraryOpen(narrow.matches)
    mq.addEventListener('change', update)
    narrow.addEventListener('change', reflow)
    return () => {
      mq.removeEventListener('change', update)
      narrow.removeEventListener('change', reflow)
    }
  }, [])
  useEffect(
    () => () => {
      statusRequest.current?.abort()
      actionRequest.current?.abort()
      switching.current?.abort()
    },
    []
  )
  const checkStatus = useCallback(async (force = false) => {
    if (switching.current && !force) return
    statusRequest.current?.abort()
    const ctl = new AbortController()
    statusRequest.current = ctl
    try {
      const next = await api<Status>('/api/status', ctl.signal)
      if (ctl.signal.aborted) return
      const old = statusSnapshot.current
      statusSnapshot.current = next
      setStatus(next)
      setStatusError('')
      const changed = !!old && old.root !== next.root
      if (changed) {
        storeGeneration.current++
        actionRequest.current?.abort()
        pending.current = null
        setData(empty)
        setLoading(true)
        setLoadError('')
        setActionError('')
        setGroupAction(null)
        setMenu(null)
        setDialog(null)
      }
      const completedScan = !next.indexing && (old?.indexing || pending.current === 'reindex')
      if (!old || changed || old.revision !== next.revision || completedScan) setRevision((n) => n + 1)
      if (completedScan || (!next.vectors.busy && pending.current === 'vectors')) pending.current = null
    } catch (e) {
      if (!ctl.signal.aborted) setStatusError(errorText(e))
    } finally {
      if (statusRequest.current === ctl) statusRequest.current = null
      if (!ctl.signal.aborted) setStatusReady(true)
    }
  }, [])
  useEffect(() => {
    void checkStatus()
    const timer = setInterval(
      () => {
        if (!statusRequest.current) void checkStatus()
      },
      status?.indexing || status?.vectors.busy || submitting ? 900 : 4500
    )
    return () => clearInterval(timer)
  }, [checkStatus, status?.indexing, status?.vectors.busy, submitting])
  useEffect(() => {
    if (!statusReady) return
    if (statusSnapshot.current?.root === '') {
      setLoading(false)
      return
    }
    const ctl = new AbortController(),
      generation = storeGeneration.current
    setLoading(true)
    setLoadError('')
    api<GlobalData>('/api/graph', ctl.signal)
      .then((graph) => {
        if (ctl.signal.aborted || generation !== storeGeneration.current) return
        const next = normalizeGraph(graph)
        setData((old) => (sameGraph(old, next) ? old : next))
        document.title = (statusSnapshot.current?.name || '笔记图谱') + ' · Leaf'
      })
      .catch((e) => {
        if (!ctl.signal.aborted && generation === storeGeneration.current) setLoadError(errorText(e))
      })
      .finally(() => {
        if (!ctl.signal.aborted && generation === storeGeneration.current) setLoading(false)
      })
    return () => ctl.abort()
  }, [revision, statusReady])
  const cards = useMemo(() => new Map(data.nodes.map((n) => [n.path, n])), [data.nodes])
  const nodeTypes = useMemo(() => {
    const types = new Set(data.nodes.flatMap((note) => (note.node_type ? [note.node_type] : [])))
    return [...types].sort((a, b) => nodeTypeLabel(a).localeCompare(nodeTypeLabel(b), 'zh-CN'))
  }, [data.nodes])
  const links = useMemo(() => buildLinks(data), [data])
  const relations = useMemo(() => [...new Set(data.edges.map((e) => e.relation))].sort(), [data])
  const filter = useMemo(
    () => ({root: walk.root, id: group.id, text: query.trim().toLowerCase()}),
    [walk.root, group.id, query]
  )
  const deferred = useDeferredValue(filter)
  const text = deferred.root === filter.root && deferred.id === filter.id ? deferred.text : filter.text
  const visible = useMemo(() => {
    let nodes = data.nodes
    if (center && cards.has(center)) {
      const paths = new Set([center, ...(links.incoming.get(center) || []), ...(links.outgoing.get(center) || [])])
      nodes = [...paths].flatMap((p) => (cards.has(p) ? [cards.get(p)!] : []))
    }
    if (folder || text || kind)
      nodes = nodes.filter(
        (n) =>
          (!kind || n.node_type === kind) &&
          n.path.startsWith(folder) &&
          (!text || [n.title, n.path].some((v) => v.toLowerCase().includes(text)))
      )
    if (nodes === data.nodes && !relation && !connected) return data
    const paths = new Set(nodes.map((n) => n.path))
    const edges = data.edges.filter(
      (e) => (!relation || e.relation === relation) && paths.has(e.source) && paths.has(e.target)
    )
    if (connected || relation) {
      const linked = new Set(edges.flatMap((e) => [e.source, e.target]))
      nodes = nodes.filter((n) => linked.has(n.path))
    }
    return {nodes, edges}
  }, [data, cards, links, center, folder, text, kind, connected, relation])
  const [searchTag, setSearchTag] = useState('')
  const [searchView, setSearchView] = useState<SchemaView | null>(null)
  const [sidebarView, setSidebarView] = useState<{name: string; activeNote: string}>()
  const [viewDays, setViewDays] = useState(3)
  useEffect(() => setViewDays(3), [walk.root])
  const selectView = useCallback((name: string) => {
    setSidebarView(name ? {name, activeNote: walk.active || center || ''} : undefined)
  }, [walk.active, center])
  useEffect(() => setSidebarView(undefined), [walk.root, group.id, center, kind, folder])
  const [schemaModal, setSchemaModal] = useState<{explainPath?: string} | null>(null)
  const agents = useAgentCards(walk.root, checkStatus)
  const openSchema = useCallback((explainPath?: string) => {
    setMenu(null)
    setSchemaModal({explainPath})
  }, [])
  const desk = useWorkspace(
    walk.root,
    revision,
    data.nodes,
    () => setRevision((v) => v + 1),
    (tag) => search(tag),
    walk.open,
    (path, placement) => {
      setMenu(null)
      if (window.innerWidth < 800) setLibraryOpen(false)
      walk.created(path, placement)
    },
    openSchema
  )
  function search(tag = '') {
    setSearchTag(tag)
    setSearchView(null)
    setMenu(null)
    setDialog('search')
  }
  function openView(view: SchemaView) {
    setSearchTag('')
    setSearchView(view)
    setMenu(null)
    setDialog('search')
    if (window.innerWidth < 800) setLibraryOpen(false)
  }
  // Keep the sidebar independent of card drags and resizes.
  const {open, minimizeAll} = walk
  const chooseFolder = useCallback((folder: string) => {
    setSidebarView(undefined)
    setScope({...resetFilters, folder, trail: []})
  }, [setScope])
  const local = useCallback(
    (path: string) => {
      minimizeAll()
      const nextTrail = center === path ? trail : [...trail, {path, folder, query, kind, relation, connected}]
      setScope({...resetFilters, folder: '', trail: nextTrail})
      if (window.innerWidth < 800) setLibraryOpen(false)
    },
    [setScope, minimizeAll, center, trail, folder, query, kind, relation, connected]
  )
  const addCard = useCallback(
    (path: string) => {
      if (!sidebarView && !visible.nodes.length) chooseFolder('')
      setMenu(null)
      open(path)
      if (window.innerWidth < 800) setLibraryOpen(false)
    },
    [sidebarView, visible.nodes.length, chooseFolder, open]
  )
  function back() {
    const previous = trail.at(-1)
    if (!previous) return
    const {folder, query, kind, relation, connected} = previous
    setScope({folder, query, kind, relation, connected, trail: trail.slice(0, -1)})
  }
  useEffect(() => {
    function keys(e: KeyboardEvent) {
      if (e.isComposing || e.defaultPrevented || groupAction || desk.job) return
      if (desk.root && !dialog && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'n') {
        e.preventDefault()
        desk.file('create', folder)
        return
      }
      if (native && desk.root && !dialog && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'j') {
        e.preventDefault()
        agents.openOrCreate(walk.viewportCenter.current, e.shiftKey)
        return
      }
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k' && (!dialog || dialog === 'search')) {
        e.preventDefault()
        if (dialog) setDialog(null)
        else search()
        return
      }
      if (dialog) return
      if (e.key === 'Escape') {
        if (menu) setMenu(null)
        else if (libraryOpen && window.innerWidth < 800) setLibraryOpen(false)
        else if (center) back()
        return
      }
      if (e.target instanceof HTMLElement && e.target.closest('input,textarea,select,[contenteditable]')) return
      if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && /^Digit[1-9]$/.test(e.code)) {
        const target = groups[Number(e.code.slice(-1)) - 1]
        if (target) {
          e.preventDefault()
          setMenu(null)
          selectGroup(target.id)
        }
        return
      }
      if (e.key === '/') {
        e.preventDefault()
        setMenu('filter')
        filterInput.current?.focus()
      }
      if (e.key === '?') {
        setMenu(null)
        setDialog('help')
      }
      if ((e.ctrlKey || e.metaKey) && e.key === '\\') {
        e.preventDefault()
        setLibraryOpen((prev) => !prev)
      }
    }
    window.addEventListener('keydown', keys)
    return () => window.removeEventListener('keydown', keys)
  }, [dialog, groupAction, menu, libraryOpen, center, trail, groups, selectGroup, setScope, desk, folder, agents.openOrCreate, walk.viewportCenter])
  async function submit(action: 'reindex' | 'vectors') {
    if (actionRequest.current || switching.current) return
    const ctl = new AbortController()
    actionRequest.current = ctl
    setSubmitting(true)
    setActionError('')
    try {
      await post(action, {}, ctl.signal)
      if (!ctl.signal.aborted) {
        pending.current = action
        await checkStatus()
      }
    } catch (e) {
      if (!ctl.signal.aborted) setActionError(errorText(e))
    } finally {
      actionRequest.current = null
      setSubmitting(false)
    }
  }
  function showLibrary() {
    setMenu(null)
    if (!desk.clean()) return
    setLibraryPath(status?.root || '')
    setLibraryError('')
    setDialog('library')
  }
  async function changeLibrary(pick?: () => Promise<string>) {
    if (switching.current || (!native && !libraryPath.trim())) return
    const ctl = new AbortController()
    switching.current = ctl
    setSwitchBusy(true)
    setLibraryError('')

    try {
      const root = pick ? await pick() : await openFolder(libraryPath.trim(), ctl.signal)
      if (ctl.signal.aborted || !root) return
      await checkStatus(true)
      setDialog(null)
    } catch (e) {
      if (!ctl.signal.aborted) {
        setLibraryError(errorText(e))
        setDialog('library')
      }
    } finally {
      switching.current = null
      setSwitchBusy(false)
    }
  }
  const handleMenuCommand = useEffectEvent((action: string) => {
    if (switching.current || groupAction || desk.job) return
    if (action === 'open') showLibrary()
    else if (action === 'search') search()
    else if (action === 'new' && desk.root && !dialog) desk.file('create', folder)
    else if (action === 'agent' && native && desk.root && !dialog) agents.openOrCreate(walk.viewportCenter.current)
  })
  useEffect(() => onMenuCommand(handleMenuCommand), [])
  const vectors = status?.vectors
  const indexBusy = !!(status?.indexing || vectors?.busy)
  const themeIcon = theme === 'system' ? 'system' : theme === 'light' ? 'sun' : 'moon'
  const indexIssue = statusError || status?.error || status?.watchError || vectors?.error
  const sidebarToggle = (
    <button
      className="icon-button collapse"
      title={libraryOpen ? '收起目录' : '展开目录'}
      aria-label={libraryOpen ? '收起目录' : '展开目录'}
      aria-expanded={libraryOpen}
      onClick={() => setLibraryOpen(!libraryOpen)}
    >
      <Icon name="menu" />
    </button>
  )
  const title = center ? cards.get(center)?.title || '关联笔记' : folder ? folder.split('/').at(-2) : '无限画布'
  function showGroup(action: GroupAction) {
    setMenu(null)
    setGroupAction(action)
  }
  const board = {
    walk,
    cards,
    links,
    revision,
    search: () => search(),
    local,
    create: (point?: {x: number; y: number}) => desk.newNote(folder, {point}),
    organize: (path: string) => showGroup({type: 'transfer', path}),
    agents: native ? agents : undefined,
    openSettings: native ? () => desk.file('settings') : undefined,
  }
  return (
    <Desk value={desk}>
      <div className="app" data-library={libraryOpen}>
        <div className="layout">
          {libraryOpen && (
            <>
              <button aria-label="收起目录" className="side-scrim" onClick={() => setLibraryOpen(false)} />
              <aside className="library">
                <div className="brand-row">
                  <div className="wordmark">
                    <img src="./assets/leaf.svg" alt="" />
                    Leaf
                  </div>
                  {sidebarToggle}
                </div>
                <button className="open-search" onClick={() => search()}>
                  <Icon name="search" />
                  <span>搜索笔记</span>
                  <kbd>{command}K</kbd>
                </button>
                <Library
                  key={JSON.stringify([walk.root, group.id])}
                  data={data}
                  folder={folder}
                  select={chooseFolder}
                  local={!!center}
                  type={sidebarView ? '' : kind}
                  setType={setKind}
                  visible={visible}
                  active={walk.active}
                  openNote={addCard}
                  focus={local}
                  filtered={hasFilter}
                  view={sidebarView}
                  viewDays={viewDays}
                  setViewDays={setViewDays}
                  selectView={selectView}
                />
                <footer className="sidebar-footer">
                  <button
                    className="index-open"
                    title={indexIssue || '索引管理'}
                    aria-label="索引管理"
                    onClick={() => {
                      setDialog('index')
                      if (window.innerWidth < 800) setLibraryOpen(false)
                    }}
                  >
                    <i data-status={indexIssue ? 'error' : indexBusy ? 'busy' : 'ok'} />
                    <span>
                      {indexIssue ? '索引异常' : indexBusy ? '更新索引中' : !status?.root ? '未打开文件夹' : '索引就绪'}
                    </span>
                  </button>
                  {!!status?.root && (
                    <button
                      className="icon-button"
                      title="知识库结构（Schema 与快捷视图）"
                      aria-label="知识库结构"
                      onClick={() => openSchema()}
                    >
                      <Icon name="layers" />
                    </button>
                  )}
                  {native && (
                    <button
                      className="icon-button"
                      title="设置"
                      aria-label="设置"
                      onClick={() => desk.file('settings')}
                    >
                      <Icon name="filter" />
                    </button>
                  )}
                  <label className="theme-control" title={'外观 · ' + themeNames[theme]}>
                    <Icon name={themeIcon} />
                    <select aria-label="外观" value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>
                      {Object.entries(themeNames).map(([key, label]) => (
                        <option key={key} value={key}>
                          {label}
                        </option>
                      ))}
                    </select>
                  </label>
                  <button
                    className="icon-button"
                    aria-label="操作指南"
                    title="操作指南  ?"
                    onClick={() => setDialog('help')}
                  >
                    <Icon name="help" />
                  </button>
                </footer>
              </aside>
            </>
          )}
          <main className="workspace">
            <header className="workspace-heading">
              <div className="workspace-title">
                {!libraryOpen && sidebarToggle}
                <button
                  className="vault-name"
                  aria-label="打开文件夹"
                  title={status?.root || '打开文件夹'}
                  disabled={switchBusy}
                  onClick={showLibrary}
                >
                  <Icon name="folderOpen" />
                  <span>{status?.name || '打开文件夹'}</span>
                  <Icon name="down" />
                </button>
                <span className="crumb">/</span>
                {(center || folder) && (
                  <button
                    className="icon-button"
                    title="上一步"
                    aria-label="上一步"
                    onClick={() => (center ? back() : chooseFolder(''))}
                  >
                    <Icon name="left" />
                  </button>
                )}
                <h1 title={title}>{title}</h1>
                <div className="graph-stats" role="status">
                  <span>{format(visible.nodes.length)} 篇笔记</span>
                  <i />
                  <span>{format(visible.edges.length)} 条关系</span>
                </div>
              </div>
              {!!walk.root && (
                <GroupBar
                  walk={walk}
                  cards={cards}
                  show={showGroup}
                  expanded={menu === 'notes'}
                  setExpanded={(open) => setMenu(open ? 'notes' : null)}
                />
              )}
              <div className="tool-menus">
                {native && !!walk.root && (
                  <button
                    className="plain-button agent-launch"
                    title={'打开 AI 助手卡片  ' + command + 'J（按住 Shift 新开一张）'}
                    onClick={(e) => agents.openOrCreate(walk.viewportCenter.current, e.shiftKey)}
                  >
                    <Icon name="sparkles" />
                    <span>AI</span>
                  </button>
                )}
                {!!walk.root && (
                  <button
                    className="plain-button new-note"
                    title={'新建笔记  ' + command + 'N'}
                    onClick={() => board.create()}
                  >
                    ＋ 新建
                  </button>
                )}
                <WalkBar board={board} showSearch={!libraryOpen} />
                {(!!walk.items.length || !libraryOpen) && <i className="divider" />}
                <button
                  className="filter-button"
                  aria-label="筛选"
                  aria-expanded={menu === 'filter'}
                  data-active={hasFilter}
                  title="筛选  /"
                  onClick={() => setMenu(menu === 'filter' ? null : 'filter')}
                >
                  <Icon name="funnel" />
                  <span>筛选</span>
                </button>
                <button
                  className="icon-button display"
                  aria-label="视图设置"
                  title="视图设置"
                  aria-expanded={menu === 'display'}
                  onClick={() => setMenu(menu === 'display' ? null : 'display')}
                >
                  <Icon name="filter" />
                </button>
                {menu === 'filter' && (
                  <div className="popover filters" role="group" aria-label="筛选笔记">
                    <header>
                      <strong>筛选笔记</strong>
                      <button className="text-button" disabled={!hasFilter} onClick={clear}>
                        重置
                      </button>
                    </header>
                    <label className="map-filter">
                      <Icon name="search" />
                      <input
                        ref={filterInput}
                        aria-label="过滤笔记"
                        placeholder="名称或路径"
                        value={query}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && !e.nativeEvent.isComposing) setMenu(null)
                        }}
                        onChange={(e) => setScope({query: e.target.value})}
                      />
                    </label>
                    {nodeTypes.length > 1 && (
                      <label>
                        笔记类型
                        <select value={kind} onChange={(e) => setKind(e.target.value)}>
                          <option value="">全部类型</option>
                          {nodeTypes.map((t) => (
                            <option key={t} value={t}>
                              {nodeTypeLabel(t)}
                            </option>
                          ))}
                        </select>
                      </label>
                    )}
                    <label>
                      关系
                      <select value={relation} onChange={(e) => setScope({relation: e.target.value})}>
                        <option value="">全部关系</option>
                        {relations.map((r) => (
                          <option key={r} value={r}>
                            {r}
                          </option>
                        ))}
                      </select>
                    </label>
                    <label>
                      隐藏孤立节点
                      <input
                        type="checkbox"
                        checked={connected || !!relation}
                        disabled={!!relation}
                        onChange={(e) => setScope({connected: e.target.checked})}
                      />
                    </label>
                  </div>
                )}
                {menu === 'display' && (
                  <div className="popover settings" role="group" aria-label="视图设置">
                    <header>
                      <strong>视图设置</strong>
                    </header>
                    <label>
                      外观
                      <select aria-label="视图外观" value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>
                        {Object.entries(themeNames).map(([key, label]) => (
                          <option key={key} value={key}>
                            {label}
                          </option>
                        ))}
                      </select>
                    </label>
                    <label>
                      显示标题
                      <input type="checkbox" checked={labels} onChange={(e) => setLabels(e.target.checked)} />
                    </label>
                    <label>
                      背景网格
                      <input type="checkbox" checked={grid} onChange={(e) => setGrid(e.target.checked)} />
                    </label>
                    <label>
                      导航缩略图
                      <input type="checkbox" checked={minimap} onChange={(e) => setMinimap(e.target.checked)} />
                    </label>
                    <hr />
                    <button
                      onClick={() => {
                        setMenu(null)
                        setDialog('index')
                      }}
                    >
                      <Icon name="database" />
                      索引管理
                    </button>
                    {!!status?.root && (
                      <button onClick={() => openSchema()}>
                        <Icon name="layers" />
                        知识库结构
                      </button>
                    )}
                    <button
                      onClick={() => {
                        setMenu(null)
                        setDialog('help')
                      }}
                    >
                      <Icon name="help" />
                      操作指南
                    </button>
                  </div>
                )}
              </div>
            </header>
            <section className="map-area" aria-label="无限画布" data-grid={grid}>
              {(center || hasFilter) && (
                <div className="scope-tools">
                  {center && (
                    <button className="scope-pill" onClick={() => chooseFolder('')}>
                      <Icon name="network" />
                      返回全局
                    </button>
                  )}
                  {hasFilter && (
                    <button className="scope-pill" title="清除筛选" aria-label="清除筛选" onClick={clear}>
                      <span>
                        {!visible.nodes.length && '无匹配 · '}
                        {[query, kind && nodeTypeLabel(kind), relation, connected && !relation && '隐藏孤立节点']
                          .filter(Boolean)
                          .join(' · ')}
                      </span>
                      <Icon name="close" />
                    </button>
                  )}
                </div>
              )}
              {loadError ? (
                <div className="plot-message" role="alert">
                  <Icon name="network" />
                  <p>{loadError}</p>
                  <button className="plain-button" onClick={() => setRevision((v) => v + 1)}>
                    重新读取
                  </button>
                </div>
              ) : (loading || status?.indexing) && !data.nodes.length ? (
                <div className="plot-message" role="status">
                  {status?.indexing ? '正在索引当前文件夹…' : '正在读取图谱…'}
                </div>
              ) : status && !status.root ? (
                <div className="plot-message">
                  <Icon name="folderOpen" />
                  <h2>打开 Markdown 文件夹</h2>
                  <button className="primary-button" disabled={switchBusy} onClick={showLibrary}>
                    {native ? '打开或新建知识库' : '选择文件夹'}
                  </button>
                  {native && (
                    <button
                      className="plain-button"
                      disabled={switchBusy}
                      onClick={() => void changeLibrary(() => Desktop.tryAtlas())}
                    >
                      体验 Atlas 示例库
                    </button>
                  )}
                </div>
              ) : (
                <>
                  <GlobalCanvas
                    key={walk.root}
                    {...visible}
                    center={center}
                    board={board}
                    motion={motion}
                    labels={labels}
                    minimap={minimap}
                  />
                  {!visible.nodes.length && !walk.items.length && (
                    <div className="plot-message">
                      <Icon name="network" />
                      <h2>{data.nodes.length ? '没有匹配的笔记' : '还没有已索引的笔记'}</h2>
                      {data.nodes.length ? (
                        <button className="plain-button" onClick={() => (hasFilter ? clear() : chooseFolder(''))}>
                          清除筛选
                        </button>
                      ) : (
                        <button className="primary-button" onClick={() => board.create()}>
                          新建第一篇笔记
                        </button>
                      )}
                    </div>
                  )}
                </>
              )}
            </section>
          </main>
        </div>
        {groupAction && (
          <GroupDialog action={groupAction} walk={walk} cards={cards} close={() => setGroupAction(null)} />
        )}
        {dialog === 'help' && (
          <Modal title="操作指南" close={() => setDialog(null)}>
            <div className="modal-head">
              <h2>操作指南</h2>
              <button className="icon-button" aria-label="关闭操作指南" onClick={() => setDialog(null)}>
                <Icon name="close" />
              </button>
            </div>
            <div className="shortcuts">
              {[
                ['在画布打开笔记', '点节点、侧栏笔记或搜索结果'],
                ['切换工作组', '点组名或 ⌥ 1–9'],
                ['组内笔记', '点当前组名，双击定位或点 × 关闭'],
                ['保留固定笔记', '点图钉固定，在组内列表关闭未固定的笔记'],
                ['整理卡片', '点标题栏的工作组图标'],
                ['沿链接展开', '点正文链接或关联笔记'],
                ['后退 / 前进', '⌥ ← / ⌥ →'],
                ['移动 / 调整大小', '拖动标题栏 / 右下角'],
                ['展开 / 还原阅读', '双击卡片标题栏'],
                ['跳转到章节', '点画布右上角「本文目录」中的标题'],
                ['收进 Dock / 恢复', '点卡片的 − / 点底部笔记'],
                ['查看局部关系', '点卡片上的连线图标'],
                ['移动节点', '拖动节点'],
                ['平移画布', '拖动空白处或按住空格'],
                ['缩放', '滚轮或双指捏合'],
                ['选择 / 平移工具', 'V / H'],
                ['定位所选 / 查看全部', 'F / 0'],
                ['恢复阅读比例', '点按缩放百分比'],
                ['搜索笔记', command + 'K'],
                ['筛选画布与列表', '/'],
                ['新建笔记', '双击空白处 / ' + command + 'N'],
                ['AI 助手卡片（ACP + Leaf MCP）', command + 'J'],
                ['新建关联笔记', '关联笔记 → ＋ 关联新笔记'],
                ['编辑段落 / 全文', '点击段落 / 点「源码」'],
                ['保存当前卡片', command + 'S'],
                ['跟随双链或新建笔记', command + '点击双链'],
                ['加粗选区', command + 'B'],
                ['切换二级标题', command + 'Shift H'],
                ['插入代码块', command + 'Alt C'],
                ['关闭或返回', 'Esc'],
              ].map(([label, key]) => (
                <div key={label}>
                  <span>{label}</span>
                  <kbd>{key}</kbd>
                </div>
              ))}
            </div>
          </Modal>
        )}
        {dialog === 'search' && (
          <Search
            key={searchView ? 'view:' + searchView.name : 'tag:' + searchTag}
            initialTag={searchTag}
            initialView={searchView}
            activeNote={walk.active || center || ''}
            close={() => {
              setDialog(null)
              setSearchView(null)
            }}
            choose={(p) => {
              setDialog(null)
              setSearchView(null)
              addCard(p)
            }}
            vectors={vectors}
            nodes={data.nodes}
            nodeTypes={nodeTypes}
            revision={revision}
            openIndex={() => setDialog('index')}
          />
        )}
        {schemaModal && !!status?.root && (
          <SchemaOverview
            explainPath={schemaModal.explainPath}
            close={() => setSchemaModal(null)}
            filterEntity={setKind}
            runView={openView}
          />
        )}
        {dialog === 'library' && native && (
          <VaultPicker
            choose={(pick) => void changeLibrary(pick)}
            busy={switchBusy}
            error={libraryError}
            close={() => {
              if (!switchBusy) setDialog(null)
            }}
          />
        )}
        {dialog === 'library' && !native && (
          <Modal
            title="打开文件夹"
            close={() => {
              if (!switchBusy) setDialog(null)
            }}
          >
            <form
              onSubmit={(e) => {
                e.preventDefault()
                void changeLibrary()
              }}
            >
              <div className="modal-head">
                <div>
                  <Icon name="folderOpen" />
                  <h2>打开文件夹</h2>
                </div>
                <button
                  type="button"
                  className="icon-button"
                  aria-label="关闭打开文件夹"
                  disabled={switchBusy}
                  onClick={() => setDialog(null)}
                >
                  <Icon name="close" />
                </button>
              </div>
              <label className="path-field">
                Markdown 文件夹路径
                <input
                  autoFocus
                  required
                  spellCheck={false}
                  placeholder="输入本机文件夹的绝对路径"
                  value={libraryPath}
                  onChange={(e) => setLibraryPath(e.target.value)}
                />
              </label>
              {libraryError && (
                <p className="inline-error" role="alert">
                  {libraryError}
                </p>
              )}
              <div className="modal-actions">
                <button type="button" className="plain-button" disabled={switchBusy} onClick={() => setDialog(null)}>
                  取消
                </button>
                <button className="primary-button" disabled={switchBusy || !libraryPath.trim()}>
                  {switchBusy ? '正在打开…' : '打开并索引'}
                </button>
              </div>
            </form>
          </Modal>
        )}
        {dialog === 'index' && (
          <Modal title="索引管理" close={() => setDialog(null)}>
            <div className="modal-head">
              <div>
                <Icon name="database" />
                <h2>索引管理</h2>
              </div>
              <button autoFocus className="icon-button" aria-label="关闭索引管理" onClick={() => setDialog(null)}>
                <Icon name="close" />
              </button>
            </div>
            {status?.root && <p className="index-root">{status.root}</p>}
            <div className="index-row">
              <div>
                <h3>笔记与链接</h3>
                <p>
                  {status?.indexing
                    ? '正在更新索引…'
                    : format(data.nodes.length) + ' 篇笔记 · ' + format(data.edges.length) + ' 条链接'}
                </p>
              </div>
              <button
                className="plain-button"
                disabled={!status?.root || submitting || indexBusy}
                onClick={() => void submit('reindex')}
              >
                <Icon name="refresh" />
                刷新索引
              </button>
            </div>
            <div className="index-row">
              <div>
                <h3>语义搜索</h3>
                <p>
                  {!vectors
                    ? '正在读取状态…'
                    : !vectors.enabled
                      ? '尚未配置向量模型'
                      : vectors.busy
                        ? '正在建立向量索引…'
                        : !vectors.indexed
                          ? '模型已配置，尚未建立向量索引'
                          : format(vectors.indexed) + ' / ' + format(vectors.total) + ' 已索引'}
                </p>
              </div>
              <button
                className="plain-button"
                disabled={!vectors?.enabled || submitting || indexBusy}
                onClick={() => void submit('vectors')}
              >
                {vectors?.indexed ? '更新向量' : '建立向量'}
              </button>
            </div>
            {(actionError || indexIssue) && (
              <p className="inline-error" role="alert">
                {actionError || indexIssue}
              </p>
            )}
          </Modal>
        )}
        {desk.job && (native || desk.job.action === 'create') && (
          <WorkspaceDialogs moved={walk.relocate} onAgentConfigSaved={() => void agents.reloadConfig()} />
        )}
        {desk.issue && (
          <div className="workspace-message" role="alert">
            {desk.issue}
            <button className="icon-button" aria-label="关闭提示" onClick={() => desk.setIssue('')}>
              <Icon name="close" />
            </button>
          </div>
        )}
      </div>
    </Desk>
  )
}
