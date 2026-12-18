import {useQuery} from '@tanstack/react-query'
import {groupTerminals} from './agentLabels'
import {defaultHerdrAgent, herdrAgents} from './agentModels'
import {tr} from './i18n.ts'
import {useView} from './store'
import {useCallback, useEffect, useRef, useState} from 'react'
import {
  agentApi, errorText, onAgentEvent, onHerdrEvent, onIndexEvent,
  type AddMachineRequest, type AgentProvider, type HerdrInfo, type HerdrTerminal, type SpawnHerdrRequest,
} from './api'
import type {Config, PermissionPolicy} from './mygo'
import {applyAgentEvent, beginAgentTurn, promptContext, type AgentCardState} from './agentState'
export type {AgentCardState, AgentMessage} from './agentState'

export interface AgentController {
  cards: AgentCardState[]; activeId: string | null; providers: AgentProvider[]; herdr: HerdrInfo | null; herdrScope: string; config: Config; configError: string; configLoaded: boolean
  panelOpen: boolean; hubOpen: boolean; hubMachine: string
  hide: () => void; togglePanel: (forceNew?: boolean) => void
  openHub: (machine?: string) => void; setHubMachine: (machine: string) => void
  askAboutNote: (path: string, selection?: string) => void; activate: (id: string) => void
  change: (id: string, patch: Partial<Pick<AgentCardState, 'sendContext' | 'selection'>>) => void
  close: (id: string) => void
  switchProvider: (id: string, provider: string) => void; attachTerminal: (id: string, term: HerdrTerminal) => Promise<void>
  openTerminalInPanel: (term: HerdrTerminal) => Promise<void>
  spawnTerminal: (req: SpawnHerdrRequest) => Promise<HerdrTerminal>
  listExternalTerminals: () => Promise<HerdrTerminal[]>
  bindTerminal: (terminal: string) => Promise<HerdrTerminal>
  unbindTerminal: (terminal: string) => Promise<void>
  killTerminal: (terminal: string) => Promise<void>
  clearIdleTerminals: (targets: HerdrTerminal[]) => Promise<{ended: string[]; failures: string[]}>
  addMachine: (req: AddMachineRequest) => Promise<void>
  connectMachine: (name: string) => Promise<void>
  removeMachine: (name: string) => Promise<void>
  focusHerdr: (cardId: string, terminal: string, mode: 'focus' | 'peek') => Promise<void>; sendHerdrKeys: (cardId: string, terminal: string, keys: string[]) => Promise<void>
  refreshHerdr: () => Promise<void>
  send: (id: string, text: string, activeNote: string | null, openNotes: string[]) => Promise<void>
  cancel: (id: string) => void
  markSaved: (cardId: string, msgId: string, path: string) => void; reloadConfig: () => Promise<void>
}

// Share the unlinked list with the active header without including it in
// workspace counts, filters or cleanup.
export function useExternalTerminals(controller: AgentController, enabled: boolean) {
  return useQuery({
    queryKey: ['herdr-external', controller.herdrScope],
    queryFn: controller.listExternalTerminals,
    enabled: enabled && !!controller.herdrScope,
    refetchInterval: 4000,
    gcTime: 0,
  })
}

const defaultConfig: Config = {default_provider: '', default_policy: 'ask'}
const uid = (prefix: string) => `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`

export function useAgentCards(root: string, groupId: string, onVaultRefresh: () => void): AgentController {
  const [allCards, setCards] = useState<AgentCardState[]>([]), [selectedId, setActiveId] = useState<string | null>(null)
  const scope = `${root}\0${groupId}`
  const cards = allCards.filter(card => card.workspaceScope === scope)
  const activeId = cards.some(card => card.id === selectedId) ? selectedId : null
  const panelOpen = useView(state => state.sidebar === 'terminal')
  const setSidebar = useView(state => state.setSidebar)
  const hide = useCallback(() => {
    if (useView.getState().sidebar === 'terminal') setSidebar(null)
  }, [setSidebar])
  const [hubOpen, setHubOpen] = useState(false), [hubMachine, setHubMachine] = useState('')
  const [providers, setProviders] = useState<AgentProvider[] | null>(null)
  const configRequest = useRef(0)
  const {data: herdr = null, refetch} = useQuery({
    queryKey: ['herdr', root, groupId],
    queryFn: () => agentApi.herdr(root, groupId),
    enabled: !!root,
    gcTime: 0,
    // Herdr events normally update the badge immediately. Poll as a fallback
    // even when the user is looking at another sidebar.
    refetchInterval: query => {
      if (panelOpen || query.state.data?.terminals?.length) return 4000
      return query.state.data?.available || query.state.error ? 15000 : false
    },
  })
  const herdrScope = herdr ? `${root}\0${groupId}` : ''
  const [config, setConfig] = useState<Config>(defaultConfig), [configError, setConfigError] = useState('')
  const submissions = useRef(new Map<string, Promise<unknown>>()), prevRoot = useRef(root)
  const workspace = useRef({scope, herdrScope, herdr})
  workspace.current = {scope, herdrScope, herdr}
  const cardsRef = useRef(cards); cardsRef.current = cards
  const configRef = useRef(config); configRef.current = config

  const refreshHerdr = useCallback(async () => {
    if (root) await refetch()
  }, [root, refetch])
  const reloadConfig = useCallback(async () => {
    const request = ++configRequest.current
    try {
      const [list, cfg] = await Promise.all([agentApi.providers(), agentApi.config()])
      if (root !== prevRoot.current || request !== configRequest.current) return
      const provider = defaultHerdrAgent(list, cfg?.default_provider)
      setConfigError(''); setProviders(herdrAgents(list))
      setConfig({...cfg, default_provider: provider, default_policy: 'ask'})
      setCards(prev => prev.map(c => c.provider || c.terminal ? c : {...c, provider}))
    } catch (e) {
      if (root !== prevRoot.current || request !== configRequest.current) return
      setConfigError(tr('读取 Herdr 设置失败 · {0}', errorText(e))); setConfig(defaultConfig)
    }
  }, [root])

  useEffect(() => { void reloadConfig() }, [reloadConfig])
  useEffect(() => {
    if (prevRoot.current !== root) {
      prevRoot.current = root
      setCards([]); setActiveId(null); hide(); setHubOpen(false); setHubMachine('')
    }
  }, [root, hide])
  useEffect(() => onHerdrEvent(() => { void refreshHerdr() }), [refreshHerdr])
  useEffect(() => onAgentEvent((ev) => {
    setCards((prev) => prev.map((card) => applyAgentEvent(card, ev)))
    if (ev.terminal && (ev.type === 'turn_done' || ev.status === 'blocked' || ev.status === 'running' || ev.status === 'ready')) void refreshHerdr()
  }), [refreshHerdr])
  useEffect(() => (!root ? undefined : onIndexEvent((ev) => { if (ev.root === root && !ev.indexing) onVaultRefresh() })), [root, onVaultRefresh])

  useEffect(() => { if (panelOpen) void refreshHerdr() }, [panelOpen, refreshHerdr])

  const makeCard = useCallback((extra: Partial<AgentCardState> = {}): AgentCardState => {
    const cfg = configRef.current, provider = extra.provider || cfg.default_provider || '', id = uid('ai')
    return {id, workspaceScope: scope, tabId: id, provider, runtime: 'herdr', agentName: '', policy: cfg.default_policy || 'mcp', sendContext: true, status: 'idle', error: '', messages: [], permissions: [], ...extra}
  }, [scope])
  const activate = useCallback((id: string) => { setHubOpen(false); setActiveId(id); setSidebar('terminal') }, [setSidebar])
  const openHub = useCallback((machine?: string) => {
    if (!root) return
    if (machine !== undefined) setHubMachine(machine)
    setHubOpen(true)
    setSidebar('terminal')
    if (panelOpen) void refreshHerdr()
  }, [root, panelOpen, refreshHerdr, setSidebar])
  const add = useCallback((card: AgentCardState) => {
    setCards((prev) => [...prev, card]); activate(card.id)
  }, [activate])
  const togglePanel = useCallback((forceNew = false) => {
    if (!root) return
    if (forceNew) { add(makeCard()); return }
    if (panelOpen) hide()
    else if (activeId && !hubOpen) activate(activeId)
    else openHub()
  }, [root, add, makeCard, panelOpen, hide, activeId, hubOpen, activate, openHub])
  const change = useCallback<AgentController['change']>((id, patch) =>
    setCards((prev) => prev.map((c) => c.id === id ? {...c, ...patch} : c)), [])
  const askAboutNote = useCallback((path: string, selection?: string) => {
    const existing = cardsRef.current.find((c) => c.id === activeId && c.sourcePath === path) ||
      [...cardsRef.current].reverse().find((c) => c.sourcePath === path)
    const quote = selection && selection.length > 1500 ? selection.slice(0, 1500) + '…' : selection
    if (!existing) return add(makeCard({sourcePath: path, selection: quote}))
    setCards((prev) => prev.map((c) => c.id === existing.id
      ? {...c, sendContext: true, selection: quote || c.selection, focusNonce: (c.focusNonce || 0) + 1} : c))
    activate(existing.id)
  }, [activeId, activate, add, makeCard])

  const closeSession = useCallback(async (id: string) => { await submissions.current.get(id)?.catch(() => {}); await agentApi.close(id) }, [])
  const close = useCallback((id: string) => {
    const remaining = cardsRef.current.filter((c) => c.id !== id)
    setCards((prev) => prev.filter((c) => c.id !== id))
    setActiveId((cur) => cur === id ? remaining.at(-1)?.id || null : cur)
    if (!remaining.length && !hubOpen) hide()
    void closeSession(id).catch(() => {})
  }, [closeSession, hide, hubOpen])

  // Keep completed conversations available when switching providers or terminals.
  const replaceOrAdd = useCallback((cur: AgentCardState, next: AgentCardState) => {
    if (cur.messages.length || cur.sessionId) return add(next)
    setCards((prev) => prev.map((c) => c.id === cur.id ? {...next, tabId: cur.tabId, selection: cur.selection} : c))
    activate(next.id)
    void closeSession(cur.id).catch(() => {})
  }, [add, activate, closeSession])
  const switchProvider = useCallback((id: string, provider: string) => {
    const cur = cardsRef.current.find((c) => c.id === id)
    if (cur) replaceOrAdd(cur, makeCard({provider, policy: cur.policy, sourcePath: cur.sourcePath, sendContext: cur.sendContext}))
  }, [makeCard, replaceOrAdd])

  const startHerdrTab = useCallback(async (cardId: string, prov: string, policy: PermissionPolicy, term: HerdrTerminal, fallback?: {provider: string; runtime?: string}) => {
    try {
      const starting = agentApi.start({vault_root: root, group_id: groupId, card_id: cardId, provider: prov, policy, terminal: term.address})
      submissions.current.set(cardId, starting)
      const info = await starting
      setCards((prev) => prev.map((c) => (c.id === cardId ? {...c, sessionId: info.session_id, generation: info.generation, capabilities: info.capabilities, agentName: info.agent_name || c.agentName, runtime: info.runtime || 'herdr', terminal: info.terminal || term.address, status: 'ready', error: ''} : c)))
      void refreshHerdr()
    } catch (e) {
      setCards((prev) => prev.map((c) => c.id === cardId ? {
        ...c,
        provider: fallback ? fallback.provider : c.provider,
        runtime: fallback ? fallback.runtime : c.runtime,
        terminal: fallback ? undefined : c.terminal,
        agentName: fallback ? '' : c.agentName,
        status: 'error',
        error: tr('接入 Herdr 终端失败 · {0}', errorText(e)),
      } : c))
    } finally { submissions.current.delete(cardId) }
  }, [root, groupId, refreshHerdr])

  const attachTerminal = useCallback(async (id: string, term: HerdrTerminal) => {
    const cur = cardsRef.current.find((c) => c.id === id)
    if (!cur || !root) return
    const existing = cardsRef.current.find((c) => c.terminal === term.address && c.sessionId)
    if (existing) return activate(existing.id)
    const prov = 'herdr:' + (term.agent || term.program || 'terminal')
    const next = makeCard({provider: prov, policy: cur.policy, sourcePath: cur.sourcePath, sendContext: cur.sendContext,
      runtime: 'herdr', terminal: term.address, agentName: term.title || term.name || term.program || term.address, status: 'connecting'})
    replaceOrAdd(cur, next)
    await startHerdrTab(next.id, prov, cur.policy, term, {provider: cur.provider, runtime: cur.runtime})
  }, [root, makeCard, activate, replaceOrAdd, startHerdrTab])

  const openTerminalInPanel = useCallback(async (term: HerdrTerminal) => {
    if (!root) return
    const existing = cardsRef.current.find((c) => c.terminal === term.address)
    if (existing) {
      activate(existing.id)
      if (!existing.sessionId) {
        await startHerdrTab(existing.id, existing.provider, existing.policy, term)
      }
      return
    }
    const prov = 'herdr:' + (term.agent || term.program || 'terminal')
    const next = makeCard({
      provider: prov,
      runtime: 'herdr',
      terminal: term.address,
      agentName: term.title || term.name || term.program || term.address,
      status: 'connecting',
    })
    add(next)
    await startHerdrTab(next.id, prov, next.policy, term)
  }, [root, makeCard, add, activate, startHerdrTab])

  const spawnTerminal = useCallback(async (req: SpawnHerdrRequest) => {
    const term = await agentApi.spawnHerdr({...req, vault_root: root, group_id: groupId})
    await refreshHerdr()
    if (workspace.current.scope !== scope) throw new Error(tr('工作组已切换'))
    return term
  }, [root, groupId, scope, refreshHerdr])

  const listExternalTerminals = useCallback(async () => {
    if (!root) return []
    return (await agentApi.externalHerdr(root, groupId)) || []
  }, [root, groupId])

  const bindTerminal = useCallback(async (terminal: string) => {
    const term = await agentApi.bindHerdr({terminal, vault_root: root, group_id: groupId})
    await refreshHerdr()
    return term
  }, [root, groupId, refreshHerdr])

  const unbindTerminal = useCallback(async (terminal: string) => {
    await agentApi.unbindHerdr(terminal)
    await refreshHerdr()
  }, [refreshHerdr])

  const closeEndedTabs = useCallback((ended: string[]) => {
    const closed = cardsRef.current.filter(c => c.terminal && ended.includes(c.terminal))
    if (closed.length) {
      const ids = new Set(closed.map(c => c.id))
      const remaining = cardsRef.current.filter(c => !ids.has(c.id))
      setCards(prev => prev.filter(c => !ids.has(c.id)))
      setActiveId(id => id && ids.has(id) ? remaining.at(-1)?.id || null : id)
      for (const id of ids) void closeSession(id).catch(() => {})
    }
  }, [closeSession])

  const killTerminal = useCallback(async (terminal: string) => {
    await agentApi.killHerdr(terminal)
    if (workspace.current.herdrScope === herdrScope) {
      closeEndedTabs([terminal])
      await refreshHerdr()
    }
  }, [herdrScope, closeEndedTabs, refreshHerdr])

  const clearIdleTerminals = useCallback(async (targets: HerdrTerminal[]) => {
    const ended: string[] = [], failures: string[] = []
    for (const terminal of targets) {
      if (!herdrScope || workspace.current.herdrScope !== herdrScope) break
      const current = workspace.current.herdr?.terminals || []
      const matches = current.filter(t => t.address === terminal.address)
      if (!groupTerminals(matches, cardsRef.current).idle.length) continue
      try {
        if (await agentApi.killIdleHerdr({vault_root: root, group_id: groupId, terminal})) ended.push(terminal.address)
      } catch (e) {
        failures.push(terminal.address + ' · ' + errorText(e))
      }
    }
    if (workspace.current.herdrScope === herdrScope) {
      closeEndedTabs(ended)
      await refreshHerdr()
    }
    return {ended, failures}
  }, [root, groupId, herdrScope, closeEndedTabs, refreshHerdr])

  const addMachine = useCallback(async (req: AddMachineRequest) => {
    await agentApi.addHerdrMachine(req)
    await refreshHerdr()
  }, [refreshHerdr])

  const connectMachine = useCallback(async (name: string) => {
    await agentApi.connectHerdrMachine(name)
    await refreshHerdr()
  }, [refreshHerdr])

  const removeMachine = useCallback(async (name: string) => {
    await agentApi.removeHerdrMachine(name)
    setHubMachine((cur) => (cur === name ? '' : cur))
    await refreshHerdr()
  }, [refreshHerdr])

  const focusHerdr = useCallback(async (cardId: string, terminal: string, mode: 'focus' | 'peek') => {
    try { await agentApi.focusHerdr(terminal, mode) } catch (e) { setCards((prev) => prev.map((c) => (c.id === cardId ? {...c, error: errorText(e)} : c))) }
  }, [])
  const sendHerdrKeys = useCallback(async (cardId: string, terminal: string, keys: string[]) => {
    try { await agentApi.sendHerdrKeys(terminal, keys); setTimeout(() => void refreshHerdr(), 300) }
    catch (e) { setCards((prev) => prev.map((c) => (c.id === cardId ? {...c, error: errorText(e)} : c))) }
  }, [refreshHerdr])

  const send = useCallback<AgentController['send']>(async (id, text, activeNote, openNotes) => {
    const card = cardsRef.current.find((c) => c.id === id), trimmed = text.trim()
    if (!card || card.status === 'connecting') return
    if (!trimmed || !root || !card.provider || submissions.current.has(id) || card.turnId || card.policyPending) return
    const request = promptContext(card, trimmed, activeNote, openNotes), turn = uid('turn')
    setCards((prev) => prev.map((c) => (c.id === id ? beginAgentTurn(c, turn, request.text, request.active_note) : c)))
    try {
      const accepted = agentApi.prompt({card_id: id, vault_root: root, group_id: groupId, turn_id: turn, provider: card.provider, policy: card.policy, terminal: card.terminal, ...request})
      submissions.current.set(id, accepted); await accepted
    } catch (e) { setCards((prev) => prev.map((c) => applyAgentEvent(c, {card_id: id, turn_id: turn, generation: c.generation || 0, session_id: c.sessionId, type: 'error', error: errorText(e)}))) }
    finally { submissions.current.delete(id) }
  }, [root, groupId])

  const cancel = useCallback(async (id: string) => {
    const turnId = cardsRef.current.find((c) => c.id === id)?.turnId
    if (!turnId) return
    try { await submissions.current.get(id); await agentApi.cancel(id, turnId) }
    catch (e) { setCards((prev) => prev.map((c) => (c.id === id ? {...c, error: errorText(e)} : c))) }
  }, [])
  const markSaved = useCallback((cardId: string, msgId: string, path: string) =>
    setCards((prev) => prev.map((c) => (c.id === cardId ? {...c, messages: c.messages.map((m) => (m.id === msgId ? {...m, savedPath: path} : m))} : c))), [])

  return {
    cards, activeId, providers: providers ?? [], herdr, herdrScope, config, configError, configLoaded: providers !== null, panelOpen, hubOpen, hubMachine,
    hide, togglePanel, openHub, setHubMachine, askAboutNote, activate, change, close,
    switchProvider, attachTerminal, openTerminalInPanel, spawnTerminal, listExternalTerminals, bindTerminal, unbindTerminal, killTerminal, clearIdleTerminals,
    addMachine, connectMachine, removeMachine,
    focusHerdr, sendHerdrKeys, refreshHerdr, send, cancel, markSaved, reloadConfig,
  }
}
