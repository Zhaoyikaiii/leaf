import {herdrSummary} from './agentLabels'
import {LanguageSelect, useLanguage} from './Language'
import {Appearance} from './Appearance'
import {palettes, parsePalette, type Theme} from './palettes.ts'
import {tr} from './i18n.ts'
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
import {WorkflowDesigner} from './WorkflowDesigner'
import {createWorkflowGuard} from './workflowGuard'
import type {OpenDesignerTarget, WorkflowFocusRequest} from './workflows'
import {WorkflowStatusMenu} from './WorkflowStatusMenu'
import {SchemaOverview} from './SchemaOverview'
import {Desk, useWorkspace} from './desk'
import {HelpModal, IndexModal, VaultModal, WorkspaceDialogs} from './WorkspaceDialogs'
import {AgentPanel} from './AgentPanel'
import {useAgentCards} from './useAgentCards'
import {useCanvasTerminals} from './useCanvasTerminals'
import {Desktop} from './mygo'
import type {SchemaView} from './vault'

const empty: GlobalData = {nodes: [], edges: []}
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
  const {locale} = useLanguage()
  const themeNames = {system: tr('跟随系统'), light: tr('浅色'), dark: tr('深色')}
  const [data, setData] = useState<GlobalData>(empty), [status, setStatus] = useState<Status | null>(null)
  const [loading, setLoading] = useState(true), [loadError, setLoadError] = useState(''), [revision, setRevision] = useState(0)
  const [statusReady, setStatusReady] = useState(false), [statusError, setStatusError] = useState(''), [actionError, setActionError] = useState(''), [submitting, setSubmitting] = useState(false)
  const storeGen = useRef(0), switching = useRef<AbortController | null>(null), actionReq = useRef<AbortController | null>(null)
  const [switchBusy, setSwitchBusy] = useState(false), [libraryError, setLibraryError] = useState(''), [libraryPath, setLibraryPath] = useState('')
  const statusReq = useRef<AbortController | null>(null), statusSnap = useRef<Status | null>(null), pending = useRef<'reindex' | 'vectors' | null>(null)

  const walk = useWalk(status?.root || ''), {group, groups, setScope, selectGroup} = walk
  const {folder, query, kind, relation, connected, trail} = group.scope, center = trail.at(-1)?.path ?? null
  const [menu, setMenu] = useState<'filter' | 'display' | 'notes' | 'workflows' | null>(null), [groupAction, setGroupAction] = useState<GroupAction | null>(null)
  const [labels, setLabels] = useState(true), [minimap, setMinimap] = useState(true), [grid, setGrid] = useState(true)
  const hasFilter = !!(query || kind || relation || connected), command = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl '
  const clear = useCallback(() => setScope(resetFilters), [setScope]), setKind = useCallback((k: string) => setScope({kind: k}), [setScope])

  const [dialog, setDialog] = useState<'search' | 'index' | 'library' | 'help' | null>(null)
  const [workflowsOpen, setWorkflowsOpen] = useState(false)
  const [workflowsFocused, setWorkflowsFocused] = useState(false)
  const [workflowsMinimized, setWorkflowsMinimized] = useState(false)
  const [workflowFocusReq, setWorkflowFocusReq] = useState<WorkflowFocusRequest>()
  const workflowGuard = useMemo(() => createWorkflowGuard(), [])
  const [libraryOpen, setLibraryOpen] = useState(() => window.innerWidth >= 800)
  const [motion, setMotion] = useState(() => !matchMedia('(prefers-reduced-motion: reduce)').matches)
  const [theme, setTheme] = useState<Theme>(() => { const v = document.documentElement.dataset.theme; return v === 'dark' || v === 'light' ? v : 'system' })
  const [palette, setPalette] = useState(() => parsePalette(document.documentElement.dataset.palette))
  const filterInput = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!menu) return
    if (menu === 'filter') filterInput.current?.focus()
    const inside = menu === 'notes' ? '.group-notes,.group-select[aria-expanded=true]' : '.tool-menus > :is(.popover,.filter-button,.display,.wf-status-trigger)'
    const dismiss = (e: PointerEvent) => { if (!(e.target as Element).closest(inside)) setMenu(null) }
    document.addEventListener('pointerdown', dismiss); return () => document.removeEventListener('pointerdown', dismiss)
  }, [menu])
  useEffect(() => {
    document.documentElement.lang = locale
    document.title = status?.name ? status.name + ' · Leaf' : 'Leaf · ' + tr('本地笔记图谱')
  }, [locale, status?.name])

  useEffect(() => { document.documentElement.dataset.theme = theme; try { localStorage.setItem('leaf.theme', theme) } catch {} }, [theme])
  useEffect(() => {
    document.documentElement.dataset.palette = palette
    try { localStorage.setItem('leaf.palette', palette) } catch {}
  }, [palette])
  useEffect(() => {
    const mq = matchMedia('(prefers-reduced-motion: reduce)'), update = () => setMotion(!mq.matches)
    const narrow = matchMedia('(min-width:800px)'), reflow = () => setLibraryOpen(narrow.matches)
    mq.addEventListener('change', update); narrow.addEventListener('change', reflow)
    return () => { mq.removeEventListener('change', update); narrow.removeEventListener('change', reflow) }
  }, [])
  useEffect(() => () => { statusReq.current?.abort(); actionReq.current?.abort(); switching.current?.abort() }, [])

  const checkStatus = useCallback(async (force = false, approvedRevision?: number) => {
    if (switching.current && !force) return
    statusReq.current?.abort()
    const ctl = (statusReq.current = new AbortController())
    try {
      const next = await api<Status>('/api/status', ctl.signal)
      if (ctl.signal.aborted) return
      const old = statusSnap.current
      const changed = !!old && old.root !== next.root
      if (changed && !workflowGuard.allowRootChange(next.root, approvedRevision)) return
      statusSnap.current = next; setStatus(next); setStatusError('')
      if (changed) {
        storeGen.current++; actionReq.current?.abort(); pending.current = null
        setData(empty); setLoading(true); setLoadError(''); setActionError(''); setGroupAction(null); setMenu(null); setDialog(null)
      }
      const completedScan = !next.indexing && (old?.indexing || pending.current === 'reindex')
      if (!old || changed || old.revision !== next.revision || completedScan) setRevision((n) => n + 1)
      if (completedScan || (!next.vectors.busy && pending.current === 'vectors')) pending.current = null
    } catch (e) { if (!ctl.signal.aborted) setStatusError(errorText(e)) }
    finally { if (statusReq.current === ctl) statusReq.current = null; if (!ctl.signal.aborted) setStatusReady(true) }
  }, [workflowGuard])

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
      })
      .catch((e) => { if (!ctl.signal.aborted && gen === storeGen.current) setLoadError(errorText(e)) })
      .finally(() => { if (!ctl.signal.aborted && gen === storeGen.current) setLoading(false) })
    return () => ctl.abort()
  }, [revision, statusReady])

  const cards = useMemo(() => new Map(data.nodes.map((n) => [n.path, n])), [data.nodes])
  const nodeTypes = useMemo(() => [...new Set(data.nodes.flatMap((n) => (n.node_type ? [n.node_type] : [])))].sort((a, b) => nodeTypeLabel(a).localeCompare(nodeTypeLabel(b), locale)), [data.nodes, locale])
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
    setMenu(null); setWorkflowsFocused(false); open(path); if (window.innerWidth < 800) setLibraryOpen(false)
  }, [sidebarView, visible.nodes.length, chooseFolder, open])
  const closeWorkflows = useCallback(() => {
    setWorkflowsOpen(false); setWorkflowsFocused(false); setWorkflowsMinimized(false)
  }, [])
  const toggleWorkflows = useCallback(() => {
    if (!workflowsOpen) { setWorkflowsOpen(true); setWorkflowsMinimized(false); setWorkflowsFocused(true) }
    else if (workflowsMinimized || !workflowsFocused) { setWorkflowsMinimized(false); setWorkflowsFocused(true) }
    else if (workflowGuard.canDiscard()) closeWorkflows()
  }, [workflowsOpen, workflowsMinimized, workflowsFocused, workflowGuard, closeWorkflows])
  const openWorkflowDesigner = useCallback((target?: OpenDesignerTarget) => {
    setWorkflowsOpen(true); setWorkflowsMinimized(false); setWorkflowsFocused(true)
    if (target) setWorkflowFocusReq(prev => ({...target, seq: (prev?.seq || 0) + 1}))
  }, [])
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
    if (!desk.clean() || !workflowGuard.canDiscard()) return
    const approvedRevision = workflowGuard.revision
    statusReq.current?.abort()
    const ctl = (switching.current = new AbortController())
    setSwitchBusy(true); setLibraryError('')
    try {
      const root = pick ? await pick() : await openFolder(libraryPath.trim(), ctl.signal)
      if (!ctl.signal.aborted && root) { await checkStatus(true, approvedRevision); setDialog(null) }
    } catch (e) { if (!ctl.signal.aborted) { setLibraryError(errorText(e)); setDialog('library') } }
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
  const sidebarToggle = <button className="icon-button collapse" title={libraryOpen ? tr('收起目录') : tr('展开目录')} aria-label={libraryOpen ? tr('收起目录') : tr('展开目录')} aria-expanded={libraryOpen} onClick={() => setLibraryOpen(!libraryOpen)}><Icon name="menu" /></button>
  const vaultButton = <button className="vault-name" aria-label={tr('打开文件夹')} title={status?.root || tr('打开文件夹')} disabled={switchBusy} onClick={showLibrary}><img src="./assets/leaf.svg" alt="" className="vault-logo" /><span>{status?.name || tr('打开文件夹')}</span><Icon name="down" /></button>
  const title = center ? cards.get(center)?.title || tr('关联笔记') : folder ? folder.split('/').at(-2) : tr('画布')
  const showGroup = (action: GroupAction) => { setMenu(null); setGroupAction(action) }
  const board = {walk, cards, links, revision, search: () => search(), local, create: (point?: {x: number; y: number}) => desk.newNote(folder, {point}), organize: (p: string) => showGroup({type: 'transfer', path: p}), agents, terminals: canvasTerminals, openSettings: (tab?: string) => desk.file('settings', tab || '')}

  return (
    <Desk value={desk}>
      <div className="app" data-library={libraryOpen}>
        <div className="layout">
          {libraryOpen && (
            <>
              <button aria-label={tr('收起目录')} className="side-scrim" onClick={() => setLibraryOpen(false)} />
              <aside className="library">
                <div className="brand-row">{vaultButton}{sidebarToggle}</div>
                <button className="open-search" onClick={() => search()}><Icon name="search" /><span>{tr('搜索笔记')}</span><kbd>{command}K</kbd></button>
                <Library key={JSON.stringify([walk.root, group.id])} data={data} folder={folder} select={chooseFolder} local={!!center} type={sidebarView ? '' : kind}
                  setType={setKind} visible={visible} active={walk.active} openNote={addCard} focus={local} filtered={hasFilter}
                  view={sidebarView} viewDays={viewDays} setViewDays={setViewDays} selectView={selectView} onOpenWorkflows={openWorkflowDesigner} />
                <footer className="sidebar-footer">
                  <button className="index-open" title={indexIssue || tr('索引管理')} aria-label={tr('索引管理')} onClick={() => { setDialog('index'); if (window.innerWidth < 800) setLibraryOpen(false) }}>
                    <i data-status={indexIssue ? 'error' : indexBusy ? 'busy' : 'ok'} />
                    <span>{indexIssue ? tr('索引异常') : indexBusy ? tr('更新索引中') : !status?.root ? tr('未打开库') : tr('索引就绪')}</span>
                  </button>
                  {!!status?.root && <button className="icon-button" aria-pressed={workflowsOpen && !workflowsMinimized && workflowsFocused} title={tr('工作流设计器')} aria-label={tr('工作流设计器')} onClick={toggleWorkflows}><Icon name="workflow" /></button>}
                  {!!status?.root && <button className="icon-button" title={tr('知识库结构（Schema）')} aria-label={tr('知识库结构')} onClick={() => openSchema()}><Icon name="layers" /></button>}
                  <button className="icon-button" title={tr('应用设置')} aria-label={tr('设置')} onClick={() => desk.file('settings')}><Icon name="settings" /></button>
                  <label className="theme-control" title={tr('外观 · {0}', themeNames[theme])}>
                    <Icon name={themeIcon} />
                    <select aria-label={tr('外观')} value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>{Object.entries(themeNames).map(([k, l]) => <option key={k} value={k}>{l}</option>)}</select>
                  </label>
                  <button className="icon-button" aria-label={tr('操作指南')} title={tr('操作指南  ?')} onClick={() => setDialog('help')}><Icon name="help" /></button>
                </footer>
              </aside>
            </>
          )}
          <main className="workspace">
            <header className="workspace-heading">
              <div className="workspace-title">
                {!libraryOpen && <>{sidebarToggle}{vaultButton}<span className="crumb">/</span></>}
                {(center || folder) && <button className="icon-button" title={tr('上一步')} aria-label={tr('上一步')} onClick={() => (center ? back() : chooseFolder(''))}><Icon name="left" /></button>}
                {(center || folder || !walk.root) && <h1 title={title}>{title}</h1>}
                <div className="graph-stats" role="status"><span>{tr('{0} 篇', format(visible.nodes.length))}</span><i /><span>{tr('{0} 关系', format(visible.edges.length))}</span></div>
              </div>
              {!!walk.root && <GroupBar walk={walk} cards={cards} show={showGroup} expanded={menu === 'notes'} setExpanded={(o) => setMenu(o ? 'notes' : null)} />}
              <div className="tool-menus">
                {!!walk.root && (
                  <WorkflowStatusMenu key={desk.root}
                    root={desk.root}
                    revision={revision}
                    open={menu === 'workflows'}
                    setOpen={(o) => setMenu(o ? 'workflows' : null)}
                    onOpenDesigner={openWorkflowDesigner}
                  />
                )}
                {!!walk.root && (
                  <button className="plain-button herdr-launch" aria-expanded={agents.panelOpen} aria-label={tr('终端')}
                    aria-controls={agents.panelOpen ? 'agent-panel' : undefined}
                    title={(herdrSummary(agents.herdr) || tr('终端与机器')) + '  ' + command + 'J'}
                    onClick={() => (agents.panelOpen ? agents.hide() : agents.openHub())}>
                    <Icon name="terminal" />
                    <span>{tr('终端')}</span>
                    {!!agents.herdr?.terminals?.length && <small className="herdr-count">{agents.herdr.terminals.length}</small>}
                  </button>
                )}
                {!!walk.root && <button className="plain-button new-note" title={tr('新建笔记  {0}N', command)} onClick={() => board.create()}>{tr('＋ 新建')}</button>}
                <WalkBar board={board} showSearch={!libraryOpen} />
                {(!!walk.items.length || !libraryOpen) && <i className="divider" />}
                <button className="filter-button" aria-label={tr('筛选')} aria-expanded={menu === 'filter'} data-active={hasFilter} title={tr('筛选  /')} onClick={() => setMenu(menu === 'filter' ? null : 'filter')}><Icon name="funnel" /><span>{tr('筛选')}</span></button>
                <button className="icon-button display" aria-label={tr('视图选项')} title={tr('视图选项')} aria-expanded={menu === 'display'} onClick={() => setMenu(menu === 'display' ? null : 'display')}><Icon name="filter" /></button>
                {menu === 'filter' && (
                  <div className="popover filters" role="group" aria-label={tr('筛选笔记')}>
                    <header><strong>{tr('筛选笔记')}</strong><button className="text-button" disabled={!hasFilter} onClick={clear}>{tr('重置')}</button></header>
                    <label className="map-filter"><Icon name="search" /><input ref={filterInput} aria-label={tr('过滤笔记')} placeholder={tr('名称或路径')} value={query} onKeyDown={(e) => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) setMenu(null) }} onChange={(e) => setScope({query: e.target.value})} /></label>
                    {nodeTypes.length > 1 && <label>{tr('笔记类型')}<select value={kind} onChange={(e) => setKind(e.target.value)}><option value="">{tr('全部类型')}</option>{nodeTypes.map((t) => <option key={t} value={t}>{nodeTypeLabel(t)}</option>)}</select></label>}
                    <label>{tr('关系')}<select value={relation} onChange={(e) => setScope({relation: e.target.value})}><option value="">{tr('全部关系')}</option>{relations.map((r) => <option key={r} value={r}>{r}</option>)}</select></label>
                    <label>{tr('隐藏孤立节点')}<input type="checkbox" checked={connected || !!relation} disabled={!!relation} onChange={(e) => setScope({connected: e.target.checked})} /></label>
                  </div>
                )}
                {menu === 'display' && (
                  <div className="popover settings" role="group" aria-label={tr('视图选项')}>
                    <header><strong>{tr('视图选项')}</strong></header>
                    <label>{tr('外观')}<select aria-label={tr('视图外观')} value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>{Object.entries(themeNames).map(([k, l]) => <option key={k} value={k}>{l}</option>)}</select></label>
                    <label>{tr('配色方案')}<select value={palette} onChange={e => setPalette(parsePalette(e.target.value))}>{Object.entries(palettes).map(([id, label]) => <option key={id} value={id}>{label}</option>)}</select></label>
                    <label>{tr('显示标题')}<input type="checkbox" checked={labels} onChange={(e) => setLabels(e.target.checked)} /></label>
                    <label>{tr('背景点阵')}<input type="checkbox" checked={grid} onChange={(e) => setGrid(e.target.checked)} /></label>
                    <label>{tr('导航缩略图')}<input type="checkbox" checked={minimap} onChange={(e) => setMinimap(e.target.checked)} /></label>
                    <hr />
                    <button onClick={() => { setMenu(null); setDialog('index') }}><Icon name="database" />{tr('索引管理')}</button>
                    {!!status?.root && <button onClick={() => { setMenu(null); setWorkflowsOpen(true); setWorkflowsMinimized(false); setWorkflowsFocused(true) }}><Icon name="workflow" />{tr('工作流设计器')}</button>}
                    {!!status?.root && <button onClick={() => openSchema()}><Icon name="layers" />{tr('知识库结构')}</button>}
                    <button onClick={() => { setMenu(null); desk.file('settings') }}><Icon name="settings" />{tr('应用设置')}</button>
                    <button onClick={() => { setMenu(null); setDialog('help') }}><Icon name="help" />{tr('操作指南')}</button>
                  </div>
                )}
              </div>
            </header>
            <div className="workspace-body">
            <section className="map-area" aria-label={tr('无限画布')} data-grid={grid}
              onPointerDownCapture={(e) => {
                if (workflowsOpen && !(e.target as HTMLElement).closest('.wf-window,.wf-minimized')) setWorkflowsFocused(false)
              }}>
              {(center || hasFilter) && (
                <div className="scope-tools">
                  {center && <button className="scope-pill" onClick={() => chooseFolder('')}><Icon name="network" />{tr('返回全局')}</button>}
                  {hasFilter && <button className="scope-pill" title={tr('清除筛选')} aria-label={tr('清除筛选')} onClick={clear}><span>{!visible.nodes.length && tr('无匹配 · ')}{[query, kind && nodeTypeLabel(kind), relation, connected && !relation && tr('隐藏孤立节点')].filter(Boolean).join(' · ')}</span><Icon name="close" /></button>}
                </div>
              )}
              {loadError ? (
                <div className="plot-message" role="alert"><Icon name="network" /><p>{loadError}</p><button className="plain-button" onClick={() => setRevision((v) => v + 1)}>{tr('重新读取')}</button></div>
              ) : (loading || status?.indexing) && !data.nodes.length ? (
                <div className="plot-message" role="status">{status?.indexing ? tr('正在索引当前文件夹…') : tr('正在读取图谱…')}</div>
              ) : status && !status.root ? (
                <div className="plot-message">
                  <Icon name="folderOpen" /><h2>{tr('打开 Markdown 文件夹')}</h2>
                  <LanguageSelect />
                  <button className="primary-button" disabled={switchBusy} onClick={showLibrary}>{native ? tr('打开或新建知识库') : tr('选择文件夹')}</button>
                  {native && <button className="plain-button" disabled={switchBusy} onClick={() => void changeLibrary(() => Desktop.tryAtlas())}>{tr('体验 Atlas 示例库')}</button>}
                </div>
              ) : (
                <>
                  <GlobalCanvas key={walk.root} {...visible} center={center} board={board} motion={motion} labels={labels} minimap={minimap} grid={grid} />
                  {!visible.nodes.length && !walk.items.length && (
                    <div className="plot-message">
                      <Icon name="network" /><h2>{data.nodes.length ? tr('没有匹配的笔记') : tr('还没有已索引的笔记')}</h2>
                      {data.nodes.length ? <button className="plain-button" onClick={() => (hasFilter ? clear() : chooseFolder(''))}>{tr('清除筛选')}</button> : <button className="primary-button" onClick={() => board.create()}>{tr('新建第一篇笔记')}</button>}
                    </div>
                  )}
                </>
              )}
              {workflowsOpen && desk.root && (
                <WorkflowDesigner key={desk.root} focused={workflowsFocused} minimized={workflowsMinimized}
                  focusRequest={workflowFocusReq}
                  onFocus={() => { setWorkflowsMinimized(false); setWorkflowsFocused(true) }}
                  onMinimize={() => { setWorkflowsMinimized(true); setWorkflowsFocused(false) }}
                  onOpenNote={addCard}
                  onDirtyChange={workflowGuard.onDirtyChange}
                  close={closeWorkflows} />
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
        {desk.job && <WorkspaceDialogs moved={walk.relocate} onAgentConfigSaved={() => { void agents.reloadConfig(); void agents.refreshHerdr() }}
          appearance={<Appearance theme={theme} setTheme={setTheme} themeNames={themeNames} palette={palette} setPalette={setPalette} />} />}
        {desk.issue && <div className="workspace-message" role="alert">{desk.issue}<button className="icon-button" aria-label={tr('关闭提示')} onClick={() => desk.setIssue('')}><Icon name="close" /></button></div>}
      </div>
    </Desk>
  )
}
