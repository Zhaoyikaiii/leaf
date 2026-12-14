import {useCallback, useDeferredValue, useEffect, useEffectEvent, useMemo, useRef, useState} from 'react'
import GlobalCanvas from './GlobalCanvas'
import {useWalk} from './useWalk'
import {WalkBar} from './WalkLayer'
import {GroupBar, GroupDialog, type GroupAction} from './Groups'
import {format, nodeTypeLabel, normalizeGraph, type GlobalData} from './globalTypes'
import {api, consumeWorkspaceActions, errorText, native, onIndexEvent, onMenuCommand, onWorkspaceAction, openFolder, post, type Status, type WorkspaceGroupEvent} from './api'
import {Library} from './Library'
import {Icon} from './Icon'
import {Search} from './Search'
import {SchemaOverview} from './SchemaOverview'
import {Desk, useWorkspace} from './desk'
import {HelpModal, IndexModal, VaultModal, WorkspaceDialogs} from './WorkspaceDialogs'
import {AgentPanel} from './AgentPanel'
import {useAgentCards} from './useAgentCards'
import {useCanvasTerminals} from './useCanvasTerminals'
import {Desktop} from './mygo'
import type {SchemaView} from './vault'

const empty: GlobalData = {nodes: [], edges: []}, themeNames = {system: '跟随系统', light: '浅色', dark: '深色'}
type Theme = keyof typeof themeNames
const resetFilters = {query: '', kind: '', relation: '', connected: false}

const sameGraph = (a: GlobalData, b: GlobalData) =>
  a.nodes.length === b.nodes.length && a.edges.length === b.edges.length &&
  a.nodes.every((n, i) => n.path === b.nodes[i].path && n.title === b.nodes[i].title && n.node_type === b.nodes[i].node_type && n.status === b.nodes[i].status) &&
  a.edges.every((e, i) => e.source === b.edges[i].source && e.target === b.edges[i].target && e.relation === b.edges[i].relation && e.tree_scope === b.edges[i].tree_scope && e.is_hierarchy === b.edges[i].is_hierarchy)

function buildLinks(data: GlobalData) {
  const incoming = new Map<string, Set<string>>(), outgoing = new Map<string, Set<string>>()
  const add = (map: Map<string, Set<string>>, p: string, o: string) => { const g = map.get(p); g ? g.add(o) : map.set(p, new Set([o])) }
  for (const e of data.edges) { add(outgoing, e.source, e.target); add(incoming, e.target, e.source) }
  return {incoming: new Map([...incoming].map(([k, v]) => [k, [...v]])), outgoing: new Map([...outgoing].map(([k, v]) => [k, [...v]]))}
}

export default function App() {
  const [data, setData] = useState<GlobalData>(empty), [status, setStatus] = useState<Status | null>(null)
  const [loading, setLoading] = useState(true), [loadError, setLoadError] = useState(''), [revision, setRevision] = useState(0)
  const [statusReady, setStatusReady] = useState(false), [statusError, setStatusError] = useState(''), [actionError, setActionError] = useState(''), [submitting, setSubmitting] = useState(false)
  const storeGen = useRef(0), switching = useRef<AbortController | null>(null), actionReq = useRef<AbortController | null>(null)
  const [switchBusy, setSwitchBusy] = useState(false), [libraryError, setLibraryError] = useState(''), [libraryPath, setLibraryPath] = useState('')
  const statusReq = useRef<AbortController | null>(null), statusSnap = useRef<Status | null>(null), pending = useRef<'reindex' | 'vectors' | null>(null)

  const walk = useWalk(status?.root || ''), {group, groups, setScope, selectGroup} = walk
  const {folder, query, kind, relation, connected, trail} = group.scope, center = trail.at(-1)?.path ?? null
  const [menu, setMenu] = useState<'filter' | 'display' | 'notes' | null>(null), [groupAction, setGroupAction] = useState<GroupAction | null>(null)
  const [labels, setLabels] = useState(true), [minimap, setMinimap] = useState(true), [grid, setGrid] = useState(true)
  const hasFilter = !!(query || kind || relation || connected), command = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl '
  const clear = useCallback(() => setScope(resetFilters), [setScope]), setKind = useCallback((k: string) => setScope({kind: k}), [setScope])

  const [dialog, setDialog] = useState<'search' | 'index' | 'library' | 'help' | null>(null)
  const [libraryOpen, setLibraryOpen] = useState(() => window.innerWidth >= 800)
  const [motion, setMotion] = useState(() => !matchMedia('(prefers-reduced-motion: reduce)').matches)
  const [theme, setTheme] = useState<Theme>(() => { const v = document.documentElement.dataset.theme; return v === 'dark' || v === 'light' ? v : 'system' })
  const filterInput = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!menu) return
    if (menu === 'filter') filterInput.current?.focus()
    const inside = menu === 'notes' ? '.group-notes,.group-select[aria-expanded=true]' : '.tool-menus > :is(.popover,.filter-button,.display)'
    const dismiss = (e: PointerEvent) => { if (!(e.target as Element).closest(inside)) setMenu(null) }
    document.addEventListener('pointerdown', dismiss); return () => document.removeEventListener('pointerdown', dismiss)
  }, [menu])
  useEffect(() => { document.documentElement.dataset.theme = theme; try { localStorage.setItem('leaf.theme', theme) } catch {} }, [theme])
  useEffect(() => {
    const mq = matchMedia('(prefers-reduced-motion: reduce)'), update = () => setMotion(!mq.matches)
    const narrow = matchMedia('(min-width:800px)'), reflow = () => setLibraryOpen(narrow.matches)
    mq.addEventListener('change', update); narrow.addEventListener('change', reflow)
    return () => { mq.removeEventListener('change', update); narrow.removeEventListener('change', reflow) }
  }, [])
  useEffect(() => () => { statusReq.current?.abort(); actionReq.current?.abort(); switching.current?.abort() }, [])

  const checkStatus = useCallback(async (force = false) => {
    if (switching.current && !force) return
    statusReq.current?.abort()
    const ctl = (statusReq.current = new AbortController())
    try {
      const next = await api<Status>('/api/status', ctl.signal)
      if (ctl.signal.aborted) return
      const old = statusSnap.current; statusSnap.current = next; setStatus(next); setStatusError('')
      const changed = !!old && old.root !== next.root
      if (changed) {
        storeGen.current++; actionReq.current?.abort(); pending.current = null
        setData(empty); setLoading(true); setLoadError(''); setActionError(''); setGroupAction(null); setMenu(null); setDialog(null)
      }
      const completedScan = !next.indexing && (old?.indexing || pending.current === 'reindex')
      if (!old || changed || old.revision !== next.revision || completedScan) setRevision((n) => n + 1)
      if (completedScan || (!next.vectors.busy && pending.current === 'vectors')) pending.current = null
    } catch (e) { if (!ctl.signal.aborted) setStatusError(errorText(e)) }
    finally { if (statusReq.current === ctl) statusReq.current = null; if (!ctl.signal.aborted) setStatusReady(true) }
  }, [])

  useEffect(() => onIndexEvent(() => { void checkStatus() }), [checkStatus])
  useEffect(() => {
    void checkStatus()
    const timer = setInterval(() => { if (!statusReq.current) void checkStatus() }, status?.indexing || status?.vectors.busy || submitting ? 900 : 12000)
    return () => clearInterval(timer)
  }, [checkStatus, status?.indexing, status?.vectors.busy, submitting])

  useEffect(() => {
    if (!statusReady) return
    if (statusSnap.current?.root === '') { setLoading(false); return }
    const ctl = new AbortController(), gen = storeGen.current
    setLoading(true); setLoadError('')
    api<GlobalData>('/api/graph', ctl.signal)
      .then((g) => {
        if (ctl.signal.aborted || gen !== storeGen.current) return
        const next = normalizeGraph(g)
        setData((old) => (sameGraph(old, next) ? old : next))
        document.title = (statusSnap.current?.name || '笔记图谱') + ' · Leaf'
      })
      .catch((e) => { if (!ctl.signal.aborted && gen === storeGen.current) setLoadError(errorText(e)) })
      .finally(() => { if (!ctl.signal.aborted && gen === storeGen.current) setLoading(false) })
    return () => ctl.abort()
  }, [revision, statusReady])

  const cards = useMemo(() => new Map(data.nodes.map((n) => [n.path, n])), [data.nodes])
  const nodeTypes = useMemo(() => [...new Set(data.nodes.flatMap((n) => (n.node_type ? [n.node_type] : [])))].sort((a, b) => nodeTypeLabel(a).localeCompare(nodeTypeLabel(b), 'zh-CN')), [data.nodes])
  const links = useMemo(() => buildLinks(data), [data]), relations = useMemo(() => [...new Set(data.edges.map((e) => e.relation))].sort(), [data])
  const filter = useMemo(() => ({root: walk.root, id: group.id, text: query.trim().toLowerCase()}), [walk.root, group.id, query])
  const deferred = useDeferredValue(filter), text = deferred.root === filter.root && deferred.id === filter.id ? deferred.text : filter.text

  const visible = useMemo(() => {
    let nodes = data.nodes
    if (center && cards.has(center)) {
      const paths = new Set([center, ...(links.incoming.get(center) || []), ...(links.outgoing.get(center) || [])])
      nodes = [...paths].flatMap((p) => (cards.has(p) ? [cards.get(p)!] : []))
    }
    if (folder || text || kind) nodes = nodes.filter((n) => (!kind || n.node_type === kind) && n.path.startsWith(folder) && (!text || [n.title, n.path].some((v) => v.toLowerCase().includes(text))))
    if (nodes === data.nodes && !relation && !connected) return data
    const paths = new Set(nodes.map((n) => n.path)), edges = data.edges.filter((e) => (!relation || e.relation === relation) && paths.has(e.source) && paths.has(e.target))
    if (connected || relation) { const linked = new Set(edges.flatMap((e) => [e.source, e.target])); nodes = nodes.filter((n) => linked.has(n.path)) }
    return {nodes, edges}
  }, [data, cards, links, center, folder, text, kind, connected, relation])

  const [searchTag, setSearchTag] = useState(''), [searchView, setSearchView] = useState<SchemaView | null>(null)
  const [sidebarView, setSidebarView] = useState<{name: string; activeNote: string}>(), [viewDays, setViewDays] = useState(3)
  useEffect(() => setViewDays(3), [walk.root])
  const selectView = useCallback((name: string) => setSidebarView(name ? {name, activeNote: walk.active || center || ''} : undefined), [walk.active, center])
  useEffect(() => setSidebarView(undefined), [walk.root, group.id, center, kind, folder])

  const [schemaModal, setSchemaModal] = useState<{explainPath?: string} | null>(null)
  const agents = useAgentCards(walk.root, group.id, checkStatus)
  const visibleRef = useRef(walk.visible); visibleRef.current = walk.visible
  const canvasTerminals = useCanvasTerminals(walk.root, group.id, agents.herdr, agents.herdrScope, () => visibleRef.current, () => walk.viewportCenter.current)
  useEffect(() => {
    if (!walk.root) return
    const liveMap = new Map((agents.herdr?.terminals || []).map((t) => [t.address, t]))
    const activeTerms = canvasTerminals.items.map((c) => {
      const live = liveMap.get(c.terminal)
      return {address: c.terminal, machine: live?.machine || c.machine, title: live?.title || c.title, program: live?.program || c.program, cwd: live?.cwd || c.cwd, status: live?.status || c.status}
    })
    walk.syncRuntimeMeta(agents.herdr?.machines, activeTerms)
  }, [walk.root, agents.herdr?.machines, agents.herdr?.terminals, canvasTerminals.items, walk.syncRuntimeMeta])
  const openSchema = useCallback((explainPath?: string) => { setMenu(null); setSchemaModal({explainPath}) }, [])
  const search = (tag = '') => { setSearchTag(tag); setSearchView(null); setMenu(null); setDialog('search') }
  const openView = (view: SchemaView) => { setSearchTag(''); setSearchView(view); setMenu(null); setDialog('search'); if (window.innerWidth < 800) setLibraryOpen(false) }

  const desk = useWorkspace(walk.root, revision, data.nodes, () => setRevision((v) => v + 1), (tag) => search(tag), walk.open,
    (path, placement) => { setMenu(null); if (window.innerWidth < 800) setLibraryOpen(false); walk.created(path, placement) }, openSchema)

  const {open, minimizeAll} = walk
  const chooseFolder = useCallback((f: string) => { setSidebarView(undefined); setScope({...resetFilters, folder: f, trail: []}) }, [setScope])
  const local = useCallback((path: string) => {
    minimizeAll(); setScope({...resetFilters, folder: '', trail: center === path ? trail : [...trail, {path, folder, query, kind, relation, connected}]})
    if (window.innerWidth < 800) setLibraryOpen(false)
  }, [setScope, minimizeAll, center, trail, folder, query, kind, relation, connected])
  const addCard = useCallback((path: string) => {
    if (!sidebarView && !visible.nodes.length) chooseFolder('')
    setMenu(null); open(path); if (window.innerWidth < 800) setLibraryOpen(false)
  }, [sidebarView, visible.nodes.length, chooseFolder, open])
  const back = () => { const prev = trail.at(-1); if (prev) setScope({folder: prev.folder, query: prev.query, kind: prev.kind, relation: prev.relation, connected: prev.connected, trail: trail.slice(0, -1)}) }

  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      if (e.isComposing || e.defaultPrevented || groupAction || desk.job) return
      if (e.target instanceof HTMLElement && e.target.closest('.herdr-screen[data-control=true]')) return
      if (desk.root && !dialog && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'n') { e.preventDefault(); desk.file('create', folder); return }
      if (desk.root && !dialog && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'j') { e.preventDefault(); agents.panelOpen ? agents.hide() : agents.openHub(); return }
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k' && (!dialog || dialog === 'search')) { e.preventDefault(); dialog ? setDialog(null) : search(); return }
      if (dialog) return
      if (e.key === 'Escape') { if (menu) setMenu(null); else if (libraryOpen && window.innerWidth < 800) setLibraryOpen(false); else if (center) back(); return }
      if (e.target instanceof HTMLElement && e.target.closest('input,textarea,select,[contenteditable]')) return
      if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && /^Digit[1-9]$/.test(e.code)) {
        const target = groups[Number(e.code.slice(-1)) - 1]
        if (target) { e.preventDefault(); setMenu(null); selectGroup(target.id) }
        return
      }
      if (e.key === '/') { e.preventDefault(); setMenu('filter'); filterInput.current?.focus() }
      if (e.key === '?') { setMenu(null); setDialog('help') }
      if ((e.ctrlKey || e.metaKey) && e.key === '\\') { e.preventDefault(); setLibraryOpen((prev) => !prev) }
    }
    window.addEventListener('keydown', keys); return () => window.removeEventListener('keydown', keys)
  }, [dialog, groupAction, menu, libraryOpen, center, trail, groups, selectGroup, setScope, desk, folder, agents.togglePanel])

  async function submitIndex(action: 'reindex' | 'vectors') {
    if (actionReq.current || switching.current) return
    const ctl = (actionReq.current = new AbortController())
    setSubmitting(true); setActionError('')
    try { await post(action, {}, ctl.signal); if (!ctl.signal.aborted) { pending.current = action; await checkStatus() } }
    catch (e) { if (!ctl.signal.aborted) setActionError(errorText(e)) }
    finally { actionReq.current = null; setSubmitting(false) }
  }
  const showLibrary = () => { setMenu(null); if (desk.clean()) { setLibraryPath(status?.root || ''); setLibraryError(''); setDialog('library') } }
  async function changeLibrary(pick?: () => Promise<string>) {
    if (switching.current || (!native && !libraryPath.trim())) return
    const ctl = (switching.current = new AbortController())
    setSwitchBusy(true); setLibraryError('')
    try { const root = pick ? await pick() : await openFolder(libraryPath.trim(), ctl.signal); if (!ctl.signal.aborted && root) { await checkStatus(true); setDialog(null) } }
    catch (e) { if (!ctl.signal.aborted) { setLibraryError(errorText(e)); setDialog('library') } }
    finally { switching.current = null; setSwitchBusy(false) }
  }

  const handleMenuCommand = useEffectEvent((action: string) => {
    if (switching.current || groupAction || desk.job) return
    if (action === 'open') showLibrary()
    else if (action === 'search') search()
    else if (action === 'new' && desk.root && !dialog) desk.file('create', folder)
    else if (action === 'agent' && desk.root && !dialog) { agents.panelOpen ? agents.hide() : agents.openHub() }
  })
  useEffect(() => onMenuCommand(handleMenuCommand), [])

  const handleWorkspaceAction = useEffectEvent((act: WorkspaceGroupEvent) => {
    if (!walk.root) return
    setMenu(null); setDialog(null)
    walk.applyWorkspaceAction(act)
    if (!act.action || act.action === 'open') void checkStatus()
  })
  useEffect(() => onWorkspaceAction(handleWorkspaceAction), [])
  useEffect(() => {
    if (!walk.root) return
    let active = true
    void consumeWorkspaceActions().then((actions) => {
      if (!active || !actions?.length) return
      for (const act of actions) handleWorkspaceAction(act)
    })
    return () => { active = false }
  }, [walk.root])

  const vectors = status?.vectors, indexBusy = !!(status?.indexing || vectors?.busy), themeIcon = theme === 'system' ? 'system' : theme === 'light' ? 'sun' : 'moon'
  const indexIssue = statusError || status?.error || status?.watchError || vectors?.error
  const sidebarToggle = <button className="icon-button collapse" title={libraryOpen ? '收起目录' : '展开目录'} aria-label={libraryOpen ? '收起目录' : '展开目录'} aria-expanded={libraryOpen} onClick={() => setLibraryOpen(!libraryOpen)}><Icon name="menu" /></button>
  const vaultButton = <button className="vault-name" aria-label="打开文件夹" title={status?.root || '打开文件夹'} disabled={switchBusy} onClick={showLibrary}><img src="./assets/leaf.svg" alt="" className="vault-logo" /><span>{status?.name || '打开文件夹'}</span><Icon name="down" /></button>
  const title = center ? cards.get(center)?.title || '关联笔记' : folder ? folder.split('/').at(-2) : '画布'
  const showGroup = (action: GroupAction) => { setMenu(null); setGroupAction(action) }
  const board = {walk, cards, links, revision, search: () => search(), local, create: (point?: {x: number; y: number}) => desk.newNote(folder, {point}), organize: (p: string) => showGroup({type: 'transfer', path: p}), agents, terminals: canvasTerminals, openSettings: (tab?: string) => desk.file('settings', tab || '')}

  return (
    <Desk value={desk}>
      <div className="app" data-library={libraryOpen}>
        <div className="layout">
          {libraryOpen && (
            <>
              <button aria-label="收起目录" className="side-scrim" onClick={() => setLibraryOpen(false)} />
              <aside className="library">
                <div className="brand-row">{vaultButton}{sidebarToggle}</div>
                <button className="open-search" onClick={() => search()}><Icon name="search" /><span>搜索笔记</span><kbd>{command}K</kbd></button>
                <Library key={JSON.stringify([walk.root, group.id])} data={data} folder={folder} select={chooseFolder} local={!!center} type={sidebarView ? '' : kind}
                  setType={setKind} visible={visible} active={walk.active} openNote={addCard} focus={local} filtered={hasFilter}
                  view={sidebarView} viewDays={viewDays} setViewDays={setViewDays} selectView={selectView} />
                <footer className="sidebar-footer">
                  <button className="index-open" title={indexIssue || '索引管理'} aria-label="索引管理" onClick={() => { setDialog('index'); if (window.innerWidth < 800) setLibraryOpen(false) }}>
                    <i data-status={indexIssue ? 'error' : indexBusy ? 'busy' : 'ok'} />
                    <span>{indexIssue ? '索引异常' : indexBusy ? '更新索引中' : !status?.root ? '未打开库' : '索引就绪'}</span>
                  </button>
                  {!!status?.root && <button className="icon-button" title="知识库结构（Schema）" aria-label="知识库结构" onClick={() => openSchema()}><Icon name="layers" /></button>}
                  <button className="icon-button" title="应用设置" aria-label="设置" onClick={() => desk.file('settings')}><Icon name="settings" /></button>
                  <label className="theme-control" title={'外观 · ' + themeNames[theme]}>
                    <Icon name={themeIcon} />
                    <select aria-label="外观" value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>{Object.entries(themeNames).map(([k, l]) => <option key={k} value={k}>{l}</option>)}</select>
                  </label>
                  <button className="icon-button" aria-label="操作指南" title="操作指南  ?" onClick={() => setDialog('help')}><Icon name="help" /></button>
                </footer>
              </aside>
            </>
          )}
          <main className="workspace">
            <header className="workspace-heading">
              <div className="workspace-title">
                {!libraryOpen && <>{sidebarToggle}{vaultButton}<span className="crumb">/</span></>}
                {(center || folder) && <button className="icon-button" title="上一步" aria-label="上一步" onClick={() => (center ? back() : chooseFolder(''))}><Icon name="left" /></button>}
                {(center || folder || !walk.root) && <h1 title={title}>{title}</h1>}
                <div className="graph-stats" role="status"><span>{format(visible.nodes.length)} 篇</span><i /><span>{format(visible.edges.length)} 关系</span></div>
              </div>
              {!!walk.root && <GroupBar walk={walk} cards={cards} show={showGroup} expanded={menu === 'notes'} setExpanded={(o) => setMenu(o ? 'notes' : null)} />}
              <div className="tool-menus">
                {!!walk.root && (
                  <button className="plain-button herdr-launch" aria-expanded={agents.panelOpen} aria-label="终端"
                    aria-controls={agents.panelOpen ? 'agent-panel' : undefined}
                    title={(agents.herdr?.summary || '终端与机器') + '  ' + command + 'J'}
                    onClick={() => (agents.panelOpen ? agents.hide() : agents.openHub())}>
                    <Icon name="terminal" />
                    <span>终端</span>
                    {!!agents.herdr?.terminals?.length && <small className="herdr-count">{agents.herdr.terminals.length}</small>}
                  </button>
                )}
                {!!walk.root && <button className="plain-button new-note" title={'新建笔记  ' + command + 'N'} onClick={() => board.create()}>＋ 新建</button>}
                <WalkBar board={board} showSearch={!libraryOpen} />
                {(!!walk.items.length || !libraryOpen) && <i className="divider" />}
                <button className="filter-button" aria-label="筛选" aria-expanded={menu === 'filter'} data-active={hasFilter} title="筛选  /" onClick={() => setMenu(menu === 'filter' ? null : 'filter')}><Icon name="funnel" /><span>筛选</span></button>
                <button className="icon-button display" aria-label="视图选项" title="视图选项" aria-expanded={menu === 'display'} onClick={() => setMenu(menu === 'display' ? null : 'display')}><Icon name="filter" /></button>
                {menu === 'filter' && (
                  <div className="popover filters" role="group" aria-label="筛选笔记">
                    <header><strong>筛选笔记</strong><button className="text-button" disabled={!hasFilter} onClick={clear}>重置</button></header>
                    <label className="map-filter"><Icon name="search" /><input ref={filterInput} aria-label="过滤笔记" placeholder="名称或路径" value={query} onKeyDown={(e) => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) setMenu(null) }} onChange={(e) => setScope({query: e.target.value})} /></label>
                    {nodeTypes.length > 1 && <label>笔记类型<select value={kind} onChange={(e) => setKind(e.target.value)}><option value="">全部类型</option>{nodeTypes.map((t) => <option key={t} value={t}>{nodeTypeLabel(t)}</option>)}</select></label>}
                    <label>关系<select value={relation} onChange={(e) => setScope({relation: e.target.value})}><option value="">全部关系</option>{relations.map((r) => <option key={r} value={r}>{r}</option>)}</select></label>
                    <label>隐藏孤立节点<input type="checkbox" checked={connected || !!relation} disabled={!!relation} onChange={(e) => setScope({connected: e.target.checked})} /></label>
                  </div>
                )}
                {menu === 'display' && (
                  <div className="popover settings" role="group" aria-label="视图选项">
                    <header><strong>视图选项</strong></header>
                    <label>外观<select aria-label="视图外观" value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>{Object.entries(themeNames).map(([k, l]) => <option key={k} value={k}>{l}</option>)}</select></label>
                    <label>显示标题<input type="checkbox" checked={labels} onChange={(e) => setLabels(e.target.checked)} /></label>
                    <label>背景点阵<input type="checkbox" checked={grid} onChange={(e) => setGrid(e.target.checked)} /></label>
                    <label>导航缩略图<input type="checkbox" checked={minimap} onChange={(e) => setMinimap(e.target.checked)} /></label>
                    <hr />
                    <button onClick={() => { setMenu(null); setDialog('index') }}><Icon name="database" />索引管理</button>
                    {!!status?.root && <button onClick={() => openSchema()}><Icon name="layers" />知识库结构</button>}
                    <button onClick={() => { setMenu(null); desk.file('settings') }}><Icon name="settings" />应用设置</button>
                    <button onClick={() => { setMenu(null); setDialog('help') }}><Icon name="help" />操作指南</button>
                  </div>
                )}
              </div>
            </header>
            <div className="workspace-body">
            <section className="map-area" aria-label="无限画布" data-grid={grid}>
              {(center || hasFilter) && (
                <div className="scope-tools">
                  {center && <button className="scope-pill" onClick={() => chooseFolder('')}><Icon name="network" />返回全局</button>}
                  {hasFilter && <button className="scope-pill" title="清除筛选" aria-label="清除筛选" onClick={clear}><span>{!visible.nodes.length && '无匹配 · '}{[query, kind && nodeTypeLabel(kind), relation, connected && !relation && '隐藏孤立节点'].filter(Boolean).join(' · ')}</span><Icon name="close" /></button>}
                </div>
              )}
              {loadError ? (
                <div className="plot-message" role="alert"><Icon name="network" /><p>{loadError}</p><button className="plain-button" onClick={() => setRevision((v) => v + 1)}>重新读取</button></div>
              ) : (loading || status?.indexing) && !data.nodes.length ? (
                <div className="plot-message" role="status">{status?.indexing ? '正在索引当前文件夹…' : '正在读取图谱…'}</div>
              ) : status && !status.root ? (
                <div className="plot-message">
                  <Icon name="folderOpen" /><h2>打开 Markdown 文件夹</h2>
                  <button className="primary-button" disabled={switchBusy} onClick={showLibrary}>{native ? '打开或新建知识库' : '选择文件夹'}</button>
                  {native && <button className="plain-button" disabled={switchBusy} onClick={() => void changeLibrary(() => Desktop.tryAtlas())}>体验 Atlas 示例库</button>}
                </div>
              ) : (
                <>
                  <GlobalCanvas key={walk.root} {...visible} center={center} board={board} motion={motion} labels={labels} minimap={minimap} grid={grid} />
                  {!visible.nodes.length && !walk.items.length && (
                    <div className="plot-message">
                      <Icon name="network" /><h2>{data.nodes.length ? '没有匹配的笔记' : '还没有已索引的笔记'}</h2>
                      {data.nodes.length ? <button className="plain-button" onClick={() => (hasFilter ? clear() : chooseFolder(''))}>清除筛选</button> : <button className="primary-button" onClick={() => board.create()}>新建第一篇笔记</button>}
                    </div>
                  )}
                </>
              )}
            </section>
            <AgentPanel key={walk.root} board={board} controller={agents} />
            </div>
          </main>
        </div>
        {groupAction && <GroupDialog action={groupAction} walk={walk} cards={cards} close={() => setGroupAction(null)} />}
        {dialog === 'help' && <HelpModal command={command} close={() => setDialog(null)} />}
        {dialog === 'search' && (
          <Search key={searchView ? 'view:' + searchView.name : 'tag:' + searchTag} initialTag={searchTag} initialView={searchView} activeNote={walk.active || center || ''}
            close={() => { setDialog(null); setSearchView(null) }} choose={(p) => { setDialog(null); setSearchView(null); addCard(p) }}
            vectors={vectors} nodes={data.nodes} nodeTypes={nodeTypes} revision={revision} openIndex={() => setDialog('index')} />
        )}
        {schemaModal && !!status?.root && <SchemaOverview explainPath={schemaModal.explainPath} close={() => setSchemaModal(null)} filterEntity={setKind} runView={openView} />}
        {dialog === 'library' && <VaultModal choose={(pick) => void changeLibrary(pick)} submitPath={() => void changeLibrary()} path={libraryPath} setPath={setLibraryPath} busy={switchBusy} error={libraryError} close={() => setDialog(null)} />}
        {dialog === 'index' && <IndexModal status={status} data={data} submitting={submitting} indexBusy={indexBusy} issue={actionError || indexIssue} submit={(act) => void submitIndex(act)} close={() => setDialog(null)} />}
        {desk.job && <WorkspaceDialogs moved={walk.relocate} onAgentConfigSaved={() => { void agents.reloadConfig(); void agents.refreshHerdr() }} />}
        {desk.issue && <div className="workspace-message" role="alert">{desk.issue}<button className="icon-button" aria-label="关闭提示" onClick={() => desk.setIssue('')}><Icon name="close" /></button></div>}
      </div>
    </Desk>
  )
}
