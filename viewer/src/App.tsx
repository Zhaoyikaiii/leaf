import {useMutation, useQuery} from '@tanstack/react-query'
import {useShallow} from 'zustand/react/shallow'
import {useView, type SettingsTab, type Sidebar} from './store'
import {herdrSummary, terminalActivity} from './agentLabels'
import {LauncherBadge} from './LauncherBadge'
import {LanguageSelect, useLanguage} from './Language'
import {Appearance} from './Appearance'
import {tr} from './i18n.ts'
import {shortcutKeys} from './shortcuts'
import {useCallback, useDeferredValue, useEffect, useEffectEvent, useMemo, useRef, useState} from 'react'
import GlobalCanvas from './GlobalCanvas'
import {useWalk} from './useWalk'
import type {Placement} from './walkState'
import {GroupBar, GroupDialog, type GroupAction} from './Groups'
import {nodeTypeLabel, normalizeGraph, type GlobalData} from './globalTypes'
import {agentApi, api, consumeWorkspaceActions, errorText, native, onIndexEvent, onMenuCommand, onWorkspaceAction, post, type Status, type WorkspaceGroupEvent} from './api'
import {Library, SidebarResize} from './Library'
import {Icon} from './Icon'
import {Search} from './Search'
import {WorkflowDesigner} from './WorkflowDesigner'
import {createWorkflowGuard} from './workflowGuard'
import type {OpenDesignerTarget, WorkflowFocusRequest} from './workflows'
import {WorkflowStatusMenu} from './WorkflowStatusMenu'
import {SchemaOverview} from './SchemaOverview'
import {Desk, useWorkspace} from './desk'
import {HelpModal, IndexModal, SettingsPanel, VaultControls, WorkspaceDialogs} from './WorkspaceDialogs'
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

function MapArea(props: React.ComponentProps<'section'>) {
  const width = useView(state => state.sidebarWidth)
  return <section {...props} className="map-area" style={width ? {'--sidebar-width': `clamp(320px, ${width}px, 100cqw - 320px)`} as React.CSSProperties : undefined} />
}

export default function App() {
  const {locale} = useLanguage()
  const [data, setData] = useState<GlobalData>(empty), [status, setStatus] = useState<Status | null>(null)
  const [loading, setLoading] = useState(true), [loadError, setLoadError] = useState(''), [revision, setRevision] = useState(0)
  const [statusReady, setStatusReady] = useState(false), [statusError, setStatusError] = useState(''), [actionError, setActionError] = useState(''), [submitting, setSubmitting] = useState(false)
  const storeGen = useRef(0), switching = useRef<AbortController | null>(null), actionReq = useRef<AbortController | null>(null)
  const [switchBusy, setSwitchBusy] = useState(false), [libraryError, setLibraryError] = useState('')
  const statusReq = useRef<AbortController | null>(null), statusSnap = useRef<Status | null>(null), pending = useRef<'reindex' | 'vectors' | null>(null)

  const walk = useWalk(status?.root || ''), {group, groups, setScope, selectGroup} = walk
  const {folder, query, kind, relation, connected, trail} = group.scope, center = trail.at(-1)?.path ?? null
  const [menu, setMenu] = useState<'filter' | 'notes' | null>(null), [groupAction, setGroupAction] = useState<GroupAction | null>(null)
  const hasFilter = !!(query || kind || relation || connected)
  const {mac, command} = shortcutKeys()
  const clear = useCallback(() => setScope(resetFilters), [setScope]), setKind = useCallback((k: string) => setScope({kind: k}), [setScope])

  const [dialog, setDialog] = useState<'search' | 'index' | 'help' | null>(null)
  const [workflowPanel, setWorkflowPanel] = useState<HTMLElement | null>(null)
  const [workflowsOpen, setWorkflowsOpen] = useState(false)
  const [workflowsFocused, setWorkflowsFocused] = useState(false)
  const [workflowsMinimized, setWorkflowsMinimized] = useState(false)
  const [workflowFocusReq, setWorkflowFocusReq] = useState<WorkflowFocusRequest>()
  const workflowGuard = useMemo(() => createWorkflowGuard(), [])
  const {sidebar, setSidebar, toggleSidebar, closeDrawer, theme, palette, graph, labels, grid, minimap, setCanvasOption} =
    useView(useShallow(({sidebarWidth, ...view}) => view))
  const [motion, setMotion] = useState(() => !matchMedia('(prefers-reduced-motion: reduce)').matches)
  const filterInput = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!menu) return
    if (menu === 'filter') filterInput.current?.focus()
    const inside = {
      notes: '.group-notes,.group-select[aria-expanded=true]',
      filter: '.filters,.filter-button',
    }[menu]
    const dismiss = (e: PointerEvent) => { if (!(e.target as Element).closest(inside)) setMenu(null) }
    document.addEventListener('pointerdown', dismiss); return () => document.removeEventListener('pointerdown', dismiss)
  }, [menu])
  useEffect(() => {
    document.documentElement.lang = locale
    document.title = 'Wuwei · ' + tr('本地笔记图谱')
  }, [locale])

  useEffect(() => {
    document.documentElement.dataset.theme = theme
    try { localStorage.setItem('wuwei.theme', theme) } catch {}
    if (native) void Desktop.setTheme(theme).catch(e => desk.setIssue(errorText(e)))
  }, [theme])
  useEffect(() => {
    document.documentElement.dataset.palette = palette
    try { localStorage.setItem('wuwei.palette', palette) } catch {}
  }, [palette])
  useEffect(() => {
    const mq = matchMedia('(prefers-reduced-motion: reduce)'), update = () => setMotion(!mq.matches)
    mq.addEventListener('change', update)
    return () => mq.removeEventListener('change', update)
  }, [])
  useEffect(() => () => { statusReq.current?.abort(); actionReq.current?.abort(); switching.current?.abort() }, [])

  const closeWorkflows = useCallback(() => {
    setWorkflowsOpen(false); setWorkflowsFocused(false); setWorkflowsMinimized(false); setWorkflowFocusReq(undefined)
  }, [])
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
        closeWorkflows()
        storeGen.current++; actionReq.current?.abort(); pending.current = null
        setData(empty); setLoading(!!next.root); setLoadError(''); setActionError(''); setLibraryError(''); setGroupAction(null); setMenu(null); setDialog(null)
      }
      const completedScan = !next.indexing && (old?.indexing || pending.current === 'reindex')
      if (!old || changed || old.revision !== next.revision || completedScan) setRevision((n) => n + 1)
      if (completedScan || (!next.vectors.busy && pending.current === 'vectors')) pending.current = null
    } catch (e) { if (!ctl.signal.aborted) setStatusError(errorText(e)) }
    finally { if (statusReq.current === ctl) statusReq.current = null; if (!ctl.signal.aborted) setStatusReady(true) }
  }, [workflowGuard, closeWorkflows])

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

  const [searchTag, setSearchTag] = useState(''), [searchView, setSearchView] = useState<SchemaView | null>(null), [searchExpand, setSearchExpand] = useState(false)
  const [sidebarView, setSidebarView] = useState<{name: string; activeNote: string} | null>(), [viewDays, setViewDays] = useState(0)
  useEffect(() => setViewDays(0), [walk.root])
  const selectView = useCallback((name: string | null) => setSidebarView(name === null ? null : {name, activeNote: walk.active || center || ''}), [walk.active, center])
  useEffect(() => setSidebarView(undefined), [walk.root, group.id])

  const [settingsTab, setSettingsTab] = useState<SettingsTab>('vault')
  const [schemaModal, setSchemaModal] = useState<{explainPath?: string} | null>(null)
  const [hoverPeek, setHoverPeek] = useState(false)
  const peekTimer = useRef<number | undefined>(undefined)
  const clearPeekTimer = useCallback(() => { window.clearTimeout(peekTimer.current); peekTimer.current = undefined }, [])
  useEffect(() => clearPeekTimer, [clearPeekTimer])
  const agents = useAgentCards(walk.root, group.id, checkStatus)
  const terminals = terminalActivity(agents.herdr, agents.cards)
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
  const openSchema = useCallback((explainPath?: string) => {
    setMenu(null)
    if (sidebar === 'settings') setSidebar(null)
    setSchemaModal({explainPath})
  }, [sidebar, setSidebar])
  const search = useCallback((tag = '', expand = false) => { setSearchTag(tag); setSearchView(null); setSearchExpand(expand); setMenu(null); setDialog('search') }, [])
  const openView = (view: SchemaView) => { setSearchTag(''); setSearchView(view); setSearchExpand(false); setMenu(null); setDialog('search'); closeDrawer() }

  const minimizeWorkflows = useCallback(() => { setWorkflowsMinimized(true); setWorkflowsFocused(false) }, [])
  const openSettings = useCallback((tab?: SettingsTab) => {
    setMenu(null)
    if (workflowsOpen && !workflowsMinimized) minimizeWorkflows()
    if (tab) setSettingsTab(tab)
    setSidebar('settings')
  }, [workflowsOpen, workflowsMinimized, minimizeWorkflows, setSidebar])
  const refresh = useCallback(() => setRevision(v => v + 1), [])
  const openCreated = useCallback((path: string, placement: Placement) => { setMenu(null); closeDrawer(); walk.created(path, placement) }, [closeDrawer, walk.created])
  const desk = useWorkspace(walk.root, group.id, revision, data.nodes, refresh, search, walk.open, openCreated, openSchema, openSettings)

  // Keep writes ordered even when the settings sidebar closes between selections.
  const defaultAgent = useMutation({
    scope: {id: 'default-agent'},
    networkMode: 'always',
    mutationFn: async (provider: string) => {
      const cfg = await agentApi.config()
      await agentApi.saveConfig({...cfg, default_provider: provider})
    },
    onSuccess: agents.reloadConfig,
    onError: e => desk.setIssue(tr('设置保存失败 · {0}', errorText(e))),
  })

  useEffect(() => {
    const views = desk.info.views
    if ((sidebar !== 'views' && !hoverPeek) || sidebarView === null) return
    if (!views.length) setSidebarView(undefined)
    else if (!views.some(v => v.name === sidebarView?.name)) selectView(views[0].name)
  }, [sidebar, hoverPeek, desk.info.views, sidebarView, selectView])

  const {open, minimizeAll} = walk
  const chooseFolder = useCallback((f: string) => setScope({...resetFilters, folder: f, trail: []}), [setScope])
  const local = useCallback((path: string) => {
    setCanvasOption('graph', true)
    minimizeAll(); setScope({...resetFilters, folder: '', trail: center === path ? trail : [...trail, {path, folder, query, kind, relation, connected}]})
    closeDrawer()
  }, [setCanvasOption, setScope, minimizeAll, center, trail, folder, query, kind, relation, connected, closeDrawer])
  const addCard = useCallback((path: string) => {
    setMenu(null); setWorkflowsFocused(false); clearPeekTimer(); setHoverPeek(false); open(path); closeDrawer()
  }, [open, closeDrawer, clearPeekTimer])
  const selectSidebar = (mode: Sidebar) => {
    setMenu(null); clearPeekTimer(); setHoverPeek(false)
    if (workflowsOpen && !workflowsMinimized) {
      minimizeWorkflows()
      if (sidebar === mode) return
    }
    if (mode === 'terminal') agents.togglePanel()
    else toggleSidebar(mode)
  }
  const openWorkflowDesigner = useCallback((target?: OpenDesignerTarget) => {
    setMenu(null); closeDrawer()
    setWorkflowsOpen(true); setWorkflowsMinimized(false); setWorkflowsFocused(true)
    if (target) setWorkflowFocusReq(prev => ({...target, seq: (prev?.seq || 0) + 1}))
  }, [closeDrawer])
  const back = () => { const prev = trail.at(-1); if (prev) setScope({folder: prev.folder, query: prev.query, kind: prev.kind, relation: prev.relation, connected: prev.connected, trail: trail.slice(0, -1)}) }

  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      if (e.isComposing || e.defaultPrevented || groupAction || desk.job || schemaModal) return
      if (e.key === 'Escape' && sidebar === 'settings' && document.querySelector<HTMLElement>('.settings-sidebar .agent-model-menu')?.offsetHeight) return
      if (e.target instanceof HTMLElement && e.target.closest('.herdr-screen[data-control=true]')) return
      if (desk.root && !dialog && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'n') {
        if (e.shiftKey && !native) return
        e.preventDefault(); setMenu(null); desk.file(e.shiftKey ? 'mkdir' : 'create', folder); return
      }
      if (desk.root && !dialog && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'j') { e.preventDefault(); setMenu(null); agents.togglePanel(e.shiftKey); return }
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k' && (!dialog || dialog === 'search')) { e.preventDefault(); dialog ? setDialog(null) : search(); return }
      if (dialog) return
      if (e.key === 'Escape') { if (menu) setMenu(null); else if (sidebar) setSidebar(null); else if (hoverPeek) { clearPeekTimer(); setHoverPeek(false) } else if (center) back(); return }
      if (e.target instanceof HTMLElement && e.target.closest('input,textarea,select,[contenteditable]')) return
      if (desk.root && e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && /^Digit[0-9]$/.test(e.code)) {
        if (e.code === 'Digit0') { e.preventDefault(); setMenu(null); setGroupAction({type: 'new'}); return }
        const target = groups[Number(e.code.slice(-1)) - 1]
        if (target) { e.preventDefault(); setMenu(null); selectGroup(target.id) }
        return
      }
      if (e.key === '/' && desk.root) { e.preventDefault(); setMenu('filter'); filterInput.current?.focus() }
      if (e.key === '?') { setMenu(null); setDialog('help') }
      if ((!native || mac) && (e.ctrlKey || e.metaKey) && e.key === '\\') { e.preventDefault(); setSidebar(sidebar ? null : 'views') }
    }
    window.addEventListener('keydown', keys); return () => window.removeEventListener('keydown', keys)
  }, [dialog, groupAction, schemaModal, menu, sidebar, hoverPeek, clearPeekTimer, setSidebar, center, trail, groups, selectGroup, setScope, desk, folder, agents.togglePanel])

  async function submitIndex(action: 'reindex' | 'vectors') {
    if (actionReq.current || switching.current) return
    const ctl = (actionReq.current = new AbortController())
    setSubmitting(true); setActionError('')
    try { await post(action, {}, ctl.signal); if (!ctl.signal.aborted) { pending.current = action; await checkStatus() } }
    catch (e) { if (!ctl.signal.aborted) setActionError(errorText(e)) }
    finally { actionReq.current = null; setSubmitting(false) }
  }
  const showLibrary = () => {
    setDialog(null)
    openSettings('vault')
  }
  async function changeLibrary(pick: (signal: AbortSignal) => Promise<string>, removing?: string) {
    if (switching.current) return
    const changesRoot = removing === undefined || removing === desk.root
    if (changesRoot && (!desk.clean() || !workflowGuard.canDiscard())) return
    const approvedRevision = changesRoot ? workflowGuard.revision : undefined
    if (changesRoot) statusReq.current?.abort()
    const ctl = (switching.current = new AbortController())
    setSwitchBusy(true); setLibraryError('')
    try {
      const root = await pick(ctl.signal)
      // An empty result means cancellation for pickers, but a closed vault for removal.
      if (!ctl.signal.aborted && (removing === undefined ? root : root !== desk.root)) await checkStatus(true, approvedRevision)
    } catch (e) {
      if (ctl.signal.aborted) return
      if (removing === desk.root) await checkStatus(true, approvedRevision)
      setLibraryError(errorText(e))
      if (desk.root) showLibrary()
    } finally { switching.current = null; setSwitchBusy(false) }
  }

  const handleMenuCommand = useEffectEvent((action: string) => {
    if (switching.current || groupAction || desk.job) return
    if (action === 'open') showLibrary()
    else if (action === 'search') search()
    else if (action === 'sidebar' && !dialog) setSidebar(sidebar ? null : 'views')
    else if (action === 'settings' && !dialog) openSettings()
    else if (action === 'new' && desk.root && !dialog) desk.file('create', folder)
    else if (action === 'agent' && desk.root && !dialog) { agents.togglePanel() }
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

  const vectors = status?.vectors, indexBusy = !!(status?.indexing || vectors?.busy)
  const indexIssue = statusError || status?.error || status?.watchError || vectors?.error
  const indexProps = {status, data, submitting, indexBusy, issue: actionError || indexIssue, submit: (act: 'reindex' | 'vectors') => void submitIndex(act)}
  const welcome = !!status && !status.root
  const peekAllowed = !!desk.root && !schemaModal && !dialog
  const effectiveSidebar: Sidebar | null = sidebar ?? (hoverPeek && peekAllowed ? 'views' : null)
  const showSidebar = !!effectiveSidebar && (!!desk.root || effectiveSidebar === 'settings')
  const isPeeking = !sidebar && showSidebar
  const enterLeftEdge = () => {
    if (sidebar || !peekAllowed) return
    clearPeekTimer()
    peekTimer.current = window.setTimeout(() => setHoverPeek(true), 50)
  }
  const keepPeek = () => { if (hoverPeek) clearPeekTimer() }
  const leavePeek = (e: React.PointerEvent<HTMLElement>) => {
    if (!hoverPeek || sidebar) return
    if (e.currentTarget.dataset.resizing === 'true') return
    clearPeekTimer()
    peekTimer.current = window.setTimeout(() => setHoverPeek(false), 260)
  }
  const {data: recent = [], error: recentError, refetch: refreshRecent} = useQuery({
    queryKey: ['recent-vaults', desk.root],
    enabled: native && (welcome || (sidebar === 'settings' && settingsTab === 'vault')),
    queryFn: async () => (await Desktop.preferences()).recent || [],
    gcTime: 0,
  })
  function removeRecent(path: string) {
    changeLibrary(async () => {
      const next = await Desktop.removeRecent(path)
      if (next === desk.root) await refreshRecent({throwOnError: true})
      return next
    }, path)
  }
  const vaultControls = {choose: changeLibrary, busy: switchBusy, recent, removeRecent}
  const vaultError = libraryError || (recentError ? errorText(recentError) : '')
  const filterControls = (
    <>
      <button className="icon-button filter-button" aria-label={tr('筛选')} aria-expanded={menu === 'filter'} data-active={hasFilter}
        title={tr('筛选  /')} onClick={() => setMenu(menu === 'filter' ? null : 'filter')}><Icon name="funnel" /></button>
      {menu === 'filter' && (
        <div className="popover filters" role="group" aria-label={tr('筛选笔记')}>
          <header><strong>{tr('筛选笔记')}</strong><button className="text-button" disabled={!hasFilter} onClick={clear}>{tr('重置')}</button></header>
          <label className="map-filter"><Icon name="search" /><input ref={filterInput} aria-label={tr('过滤笔记')} placeholder={tr('名称或路径')} value={query} onKeyDown={(e) => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) setMenu(null) }} onChange={(e) => setScope({query: e.target.value})} /></label>
          {nodeTypes.length > 1 && <label>{tr('笔记类型')}<select value={kind} onChange={(e) => setKind(e.target.value)}><option value="">{tr('全部类型')}</option>{nodeTypes.map((t) => <option key={t} value={t}>{nodeTypeLabel(t)}</option>)}</select></label>}
          <label>{tr('关系')}<select value={relation} onChange={(e) => setScope({relation: e.target.value})}><option value="">{tr('全部关系')}</option>{relations.map((r) => <option key={r} value={r}>{r}</option>)}</select></label>
          <label>{tr('隐藏孤立节点')}<input type="checkbox" checked={connected || !!relation} disabled={!!relation} onChange={(e) => setScope({connected: e.target.checked})} /></label>
        </div>
      )}
    </>
  )
  const scopeTitle = center ? cards.get(center)?.title || tr('关联笔记') : folder.split('/').at(-2)
  const showGroup = useCallback((action: GroupAction) => { setMenu(null); setGroupAction(action) }, [])
  const organize = useCallback((path: string) => showGroup({type: 'transfer', path}), [showGroup])
  const board = {walk, cards, links, revision, search, local, create: (point?: {x: number; y: number}) => desk.newNote(folder, {point}), organize, agents, terminals: canvasTerminals}

  return (
    <Desk value={desk}>
      <div className="app" data-sidebar={sidebar || 'closed'}>
        <div className="layout">
          <main className="workspace">
            <header className="workspace-heading">
              {!!walk.root && <GroupBar walk={walk} cards={cards} show={showGroup} expanded={menu === 'notes'} setExpanded={(o) => setMenu(o ? 'notes' : null)} />}
            </header>
            <div className="workspace-body">
              <nav className="canvas-actions" aria-label={tr('画布导航')} onPointerEnter={keepPeek}>
                <button className="icon-button quick-routes" disabled={!desk.root} aria-label={tr('快捷视图')} aria-pressed={sidebar === 'views'}
                  title={tr('快捷视图') + '  ' + (mac ? '⌃⌘S' : command + '\\')} onClick={() => selectSidebar('views')}><Icon name="groups" /></button>
                <button className="icon-button schema-launch" disabled={!desk.root} aria-label={tr('知识库结构')} aria-pressed={!!schemaModal}
                  title={tr('知识库结构（Schema）')} onClick={() => { setMenu(null); setSchemaModal(cur => (cur ? null : {})) }}><Icon name="layers" /></button>
                <WorkflowStatusMenu key={desk.root} root={desk.root} revision={revision}
                  panel={workflowPanel} toggle={() => selectSidebar('workflows')} onOpenDesigner={openWorkflowDesigner} />
                <button className="icon-button herdr-launch" disabled={!desk.root} aria-pressed={agents.panelOpen} aria-label={tr('终端')}
                  aria-controls={agents.panelOpen ? 'agent-panel' : undefined} aria-description={terminals.summary || undefined}
                  title={[tr('终端'), terminals.summary, herdrSummary(agents.herdr), command + 'J'].filter(Boolean).join(' · ')}
                  onClick={() => selectSidebar('terminal')}>
                  <Icon name="terminal" />
                  <LauncherBadge summary={terminals.summary} running={terminals.running} pending={terminals.pending > 0} />
                </button>
                <button className="icon-button settings-launch" aria-pressed={sidebar === 'settings'}
                  aria-controls={sidebar === 'settings' ? 'settings-panel' : undefined} data-index={indexIssue ? 'error' : indexBusy ? 'busy' : 'ok'}
                  title={indexIssue || tr('应用设置')} aria-label={tr('设置')} onClick={() => selectSidebar('settings')}><Icon name="settings" /></button>
                <i className="divider" aria-hidden="true" />
                <button type="button" className="icon-button graph-toggle" disabled={!desk.root} aria-pressed={graph}
                  aria-label={graph ? tr('关闭脑图') : tr('开启脑图')}
                  title={graph ? tr('关闭脑图') : tr('开启脑图')}
                  onClick={() => setCanvasOption('graph', !graph)}><Icon name="network" /></button>
              </nav>
              <MapArea aria-label={tr('无限画布')} data-grid={grid}
                onPointerDownCapture={(e) => {
                  if (workflowsOpen && !(e.target as HTMLElement).closest('.wf-window,.wf-minimized,.canvas-toolbar')) setWorkflowsFocused(false)
                }}>
                {showSidebar && !isPeeking && <button aria-label={tr('收起侧栏')} className="side-scrim" onClick={() => setSidebar(null)} />}
                {!showSidebar && peekAllowed && (
                  <div className="sidebar-edge-trigger" aria-hidden="true"
                    onPointerEnter={enterLeftEdge} onPointerLeave={clearPeekTimer} />
                )}
                <div className="library" data-open={showSidebar} data-peek={isPeeking} aria-hidden={!showSidebar}
                  onPointerEnter={keepPeek} onPointerLeave={leavePeek}>
                  {desk.root && effectiveSidebar === 'views' && <>
                    <button className="open-search" onClick={() => search()}><Icon name="search" /><span>{tr('搜索笔记')}</span><kbd>{command}K</kbd></button>
                    <Library key={JSON.stringify([walk.root, group.id])} data={data} active={walk.active}
                      openNote={addCard} focus={local} view={sidebarView ?? undefined} viewDays={viewDays} setViewDays={setViewDays} selectView={selectView}
                      folder={folder} selectFolder={chooseFolder} kind={kind} setKind={setKind} onNewView={() => search('', true)} />
                  </>}
                  {effectiveSidebar === 'workflows' && (
                    <aside id="workflow-panel" className="wf-sidebar" aria-label={tr('工作流状态与记录')} ref={setWorkflowPanel} />
                  )}
                  {effectiveSidebar === 'settings' && (
                    <SettingsPanel key={'settings-' + desk.root} tab={settingsTab} setTab={setSettingsTab}
                      groups={groups} agents={agents} provider={defaultAgent.isPending ? defaultAgent.variables : agents.config.default_provider ?? ''}
                      setProvider={defaultAgent.mutate}
                      vault={{...indexProps, ...vaultControls, error: vaultError,
                        openSchema: () => openSchema(), openHelp: () => setDialog('help')}}
                      appearance={<Appearance />} />
                  )}
                  <AgentPanel key={walk.root} board={board} controller={agents} />
                  <SidebarResize />
                </div>
                {(center || folder || hasFilter) && (
                  <div className="scope-tools">
                    {(center || folder) && (
                      <button className="scope-pill" title={tr('上一步')} onClick={() => center ? back() : chooseFolder('')}>
                        <Icon name="left" /><span>{scopeTitle}</span>
                      </button>
                    )}
                    {center && <button className="scope-pill" onClick={() => chooseFolder('')}><Icon name="network" />{tr('返回全局')}</button>}
                    {hasFilter && <button className="scope-pill" title={tr('清除筛选')} aria-label={tr('清除筛选')} onClick={clear}><span>{!visible.nodes.length && tr('无匹配 · ')}{[query, kind && nodeTypeLabel(kind), relation, connected && !relation && tr('隐藏孤立节点')].filter(Boolean).join(' · ')}</span><Icon name="close" /></button>}
                  </div>
                )}
                {welcome ? (
                  <div className="vault-welcome">
                    <section aria-labelledby="welcome-title">
                      <header>
                        <h2 id="welcome-title">{tr('欢迎使用 Wuwei')}</h2>
                        <LanguageSelect />
                      </header>
                      <p>{tr('笔记 100% 保存在本地，采用标准 Markdown 格式，可直接用 Obsidian 打开。')}</p>
                      {(vaultError || indexIssue) && <p className="inline-error" role="alert">{vaultError || indexIssue}</p>}
                      <VaultControls root="" {...vaultControls} />
                    </section>
                  </div>
                ) : loadError ? (
                  <div className="plot-message" role="alert"><Icon name="network" /><p>{loadError}</p><button className="plain-button" onClick={() => setRevision((v) => v + 1)}>{tr('重新读取')}</button></div>
                ) : (loading || status?.indexing) && !data.nodes.length ? (
                  <div className="plot-message" role="status">{status?.indexing ? tr('正在索引当前文件夹…') : tr('正在读取图谱…')}</div>
                ) : (
                  <>
                    <GlobalCanvas key={walk.root} {...visible} center={center} board={board} filterControls={filterControls} motion={motion} showGraph={graph} labels={labels} minimap={minimap} grid={grid} />
                    {!visible.nodes.length && !walk.items.length && (
                      <div className="plot-message">
                        <Icon name="network" /><h2>{data.nodes.length ? tr('没有匹配的笔记') : tr('还没有已索引的笔记')}</h2>
                        {!!data.nodes.length && <button className="plain-button" onClick={() => (hasFilter ? clear() : chooseFolder(''))}>{tr('清除筛选')}</button>}
                      </div>
                    )}
                  </>
                )}
                {workflowsOpen && desk.root && (
                  <div className="workflow-space">
                    <WorkflowDesigner key={desk.root} focused={workflowsFocused} minimized={workflowsMinimized}
                      focusRequest={workflowFocusReq}
                      onFocus={() => { setWorkflowsMinimized(false); setWorkflowsFocused(true) }}
                      onMinimize={minimizeWorkflows}
                      onOpenNote={addCard}
                      onDirtyChange={workflowGuard.onDirtyChange}
                      close={closeWorkflows} />
                  </div>
                )}
                {schemaModal && !!status?.root && (
                  <SchemaOverview explainPath={schemaModal.explainPath} close={() => setSchemaModal(null)}
                    filterEntity={kind => { if (sidebar === 'settings') setSidebar(null); setKind(kind) }}
                    filterFolder={f => { if (sidebar === 'settings') setSidebar(null); chooseFolder(f) }}
                    runView={view => { if (sidebar === 'settings') setSidebar(null); openView(view) }} />
                )}
              </MapArea>
            </div>
          </main>
        </div>
        {groupAction && <GroupDialog action={groupAction} walk={walk} cards={cards} close={() => setGroupAction(null)} />}
        {dialog === 'help' && <HelpModal close={() => setDialog(null)} />}
        {dialog === 'search' && (
          <Search key={searchView ? 'view:' + searchView.name : `tag:${searchTag}:${searchExpand}`} initialTag={searchTag} initialView={searchView} initialExpanded={searchExpand} activeNote={walk.active || center || ''}
            close={() => { setDialog(null); setSearchView(null); setSearchExpand(false) }} choose={(p) => { setDialog(null); setSearchView(null); setSearchExpand(false); addCard(p) }}
            vectors={vectors} nodes={data.nodes} nodeTypes={nodeTypes} revision={revision} openIndex={() => setDialog('index')} />
        )}
        {dialog === 'index' && <IndexModal {...indexProps} close={() => setDialog(null)} />}
        {desk.job && <WorkspaceDialogs moved={walk.relocate} />}
        {desk.issue && <div className="workspace-message" role="alert">{desk.issue}<button className="icon-button" aria-label={tr('关闭提示')} onClick={() => desk.setIssue('')}><Icon name="close" /></button></div>}
      </div>
    </Desk>
  )
}
