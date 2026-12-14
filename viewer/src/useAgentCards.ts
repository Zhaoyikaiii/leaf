import {tr} from './i18n.ts'
import {useCallback, useEffect, useRef, useState} from 'react'
import {
  agentApi, errorText, onAgentEvent, onHerdrEvent, onIndexEvent,
  type AddMachineRequest, type AgentProvider, type HerdrInfo, type HerdrTerminal, type SpawnHerdrRequest,
} from './api'
import type {Config, PermissionPolicy} from './mygo'
import {applyAgentEvent, beginAgentTurn, promptContext, type AgentCardState} from './agentState'
export type {AgentCardState, AgentMessage} from './agentState'

export interface AgentController {
  cards: AgentCardState[]; activeId: string | null; providers: AgentProvider[]; herdr: HerdrInfo | null; herdrScope: string; config: Config; configError: string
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
  addMachine: (req: AddMachineRequest) => Promise<void>
  connectMachine: (name: string) => Promise<void>
  removeMachine: (name: string) => Promise<void>
  focusHerdr: (cardId: string, terminal: string, mode: 'focus' | 'peek') => Promise<void>; sendHerdrKeys: (cardId: string, terminal: string, keys: string[]) => Promise<void>
  refreshHerdr: () => Promise<void>; setPolicy: (id: string, policy: PermissionPolicy) => void; saveDefaultPolicy: (policy: PermissionPolicy) => Promise<void>
  send: (id: string, text: string, activeNote: string | null, openNotes: string[]) => Promise<void>
  cancel: (id: string) => void; respondPermission: (cardId: string, requestId: string, optionId: string) => void
  markSaved: (cardId: string, msgId: string, path: string) => void; reloadConfig: () => Promise<void>
}

const defaultConfig: Config = {default_provider: 'gemini', default_policy: 'ask'}
const uid = (prefix: string) => `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`
const isHerdr = (id: string, list: AgentProvider[]) => id.startsWith('herdr:') || list.find((p) => p.id === id)?.runtime === 'herdr'

export function useAgentCards(root: string, groupId: string, onVaultRefresh: () => void): AgentController {
  const [cards, setCards] = useState<AgentCardState[]>([]), [activeId, setActiveId] = useState<string | null>(null)
  const [panelOpen, setPanelOpen] = useState(false), [hubOpen, setHubOpen] = useState(false), [hubMachine, setHubMachine] = useState('')
  const [providers, setProviders] = useState<AgentProvider[]>([]), [herdr, setHerdr] = useState<HerdrInfo | null>(null), [herdrScope, setHerdrScope] = useState('')
  const [config, setConfig] = useState<Config>(defaultConfig), [configError, setConfigError] = useState('')
  const submissions = useRef(new Map<string, Promise<unknown>>()), prevRoot = useRef(root), scopeRef = useRef(`${root}\0${groupId}`)
  scopeRef.current = `${root}\0${groupId}`
  const cardsRef = useRef(cards); cardsRef.current = cards
  const configRef = useRef(config); configRef.current = config
  const providersRef = useRef(providers); providersRef.current = providers

  const refreshHerdr = useCallback(async () => {
    const key = `${root}\0${groupId}`
    try {
      const info = await agentApi.herdr(root, groupId)
      if (key === scopeRef.current) { setHerdr(info); setHerdrScope(key) }
    } catch {}
  }, [root, groupId])
  const reloadConfig = useCallback(async () => {
    try {
      const [list, cfg] = await Promise.all([agentApi.providers(), agentApi.config()])
      if (root !== prevRoot.current) return
      setConfigError(''); setProviders(list || [])
      setConfig({default_provider: cfg?.default_provider || list?.find((p) => p.available)?.id || 'gemini', default_policy: cfg?.default_policy || 'mcp', proxy: cfg?.proxy || '', providers: cfg?.providers})
    } catch (e) {
      if (root !== prevRoot.current) return
      setConfigError(tr('读取 AI 设置失败，新会话将逐次确认 · {0}', errorText(e))); setConfig(defaultConfig)
    }
  }, [root])

  useEffect(() => { void reloadConfig() }, [reloadConfig])
  useEffect(() => {
    if (prevRoot.current !== root) {
      prevRoot.current = root
      setCards([]); setActiveId(null); setPanelOpen(false); setHubOpen(false); setHubMachine(''); setHerdr(null); setHerdrScope('')
    }
  }, [root])
  useEffect(() => { if (root) void refreshHerdr() }, [root, refreshHerdr])
  useEffect(() => onHerdrEvent(() => { void refreshHerdr() }), [refreshHerdr])
  useEffect(() => onAgentEvent((ev) => {
    setCards((prev) => prev.map((card) => applyAgentEvent(card, ev)))
    if (ev.terminal && (ev.type === 'turn_done' || ev.status === 'blocked' || ev.status === 'ready')) void refreshHerdr()
  }), [refreshHerdr])
  useEffect(() => (!root ? undefined : onIndexEvent((ev) => { if (ev.root === root && !ev.indexing) onVaultRefresh() })), [root, onVaultRefresh])

  useEffect(() => { if (panelOpen) void refreshHerdr() }, [panelOpen, refreshHerdr])
  const hasOpenHerdr = panelOpen && (hubOpen || cards.some((c) => c.id === activeId && c.runtime === 'herdr'))
  useEffect(() => {
    if (!hasOpenHerdr) return
    const timer = setInterval(() => void refreshHerdr(), 4000)
    return () => clearInterval(timer)
  }, [hasOpenHerdr, refreshHerdr])

  const makeCard = useCallback((extra: Partial<AgentCardState> = {}): AgentCardState => {
    const cfg = configRef.current, provider = extra.provider || cfg.default_provider || 'gemini', id = uid('ai')
    return {id, tabId: id, provider, runtime: isHerdr(provider, providersRef.current) ? 'herdr' : 'acp', agentName: '', policy: cfg.default_policy || 'mcp', sendContext: true, status: 'idle', error: '', messages: [], permissions: [], ...extra}
  }, [])
  const activate = useCallback((id: string) => { setHubOpen(false); setActiveId(id); setPanelOpen(true) }, [])
  const openHub = useCallback((machine?: string) => {
    if (!root) return
    if (machine !== undefined) setHubMachine(machine)
    setHubOpen(true)
    setPanelOpen(true)
    void refreshHerdr()
  }, [root, refreshHerdr])
  const hide = useCallback(() => setPanelOpen(false), [])
  const add = useCallback((card: AgentCardState) => {
    setCards((prev) => [...prev, card]); activate(card.id)
  }, [activate])
  const togglePanel = useCallback((forceNew = false) => {
    if (!root) return
    if (forceNew) { add(makeCard()); return }
    if (!cardsRef.current.length && !hubOpen) add(makeCard())
    else setPanelOpen((v) => !v)
  }, [root, add, makeCard, hubOpen])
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
      const starting = agentApi.start({vault_root: root, card_id: cardId, provider: prov, policy, terminal: term.address})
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
  }, [root, refreshHerdr])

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
    const term = await agentApi.spawnHerdr({...req, vault_root: req.vault_root || root, group_id: req.group_id || groupId})
    await refreshHerdr()
    return term
  }, [root, groupId, refreshHerdr])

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

  const killTerminal = useCallback(async (terminal: string) => {
    await agentApi.killHerdr(terminal)
    void refreshHerdr()
  }, [refreshHerdr])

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

  const setPolicy = useCallback(async (id: string, policy: PermissionPolicy) => {
    setCards((prev) => prev.map((c) => (c.id === id ? {...c, policyPending: true} : c)))
    try {
      await submissions.current.get(id)?.catch(() => {}); await agentApi.setPolicy(id, policy)
      setCards((prev) => prev.map((c) => (c.id === id ? {...c, policy, policyPending: false, permissions: policy === 'yolo' ? c.permissions.filter((p) => !p.options.some((o) => o.kind === 'allow_once')) : c.permissions} : c)))
    } catch (e) { setCards((prev) => prev.map((c) => (c.id === id ? {...c, policyPending: false, error: tr('权限更新失败 · {0}', errorText(e))} : c))) }
  }, [])
  const saveDefaultPolicy = useCallback(async (policy: PermissionPolicy) => {
    const next: Config = {...(await agentApi.config()), default_policy: policy}
    await agentApi.saveConfig(next); setConfigError(''); setConfig(next)
  }, [])

  const send = useCallback<AgentController['send']>(async (id, text, activeNote, openNotes) => {
    const card = cardsRef.current.find((c) => c.id === id), trimmed = text.trim()
    if (!card || card.status === 'connecting') return
    if (!trimmed || !root || submissions.current.has(id) || card.turnId || card.policyPending) return
    const request = promptContext(card, trimmed, activeNote, openNotes), turn = uid('turn')
    setCards((prev) => prev.map((c) => (c.id === id ? beginAgentTurn(c, turn, request.text, request.active_note) : c)))
    try {
      const accepted = agentApi.prompt({card_id: id, vault_root: root, turn_id: turn, provider: card.provider, policy: card.policy, terminal: card.terminal, ...request})
      submissions.current.set(id, accepted); await accepted
    } catch (e) { setCards((prev) => prev.map((c) => applyAgentEvent(c, {card_id: id, turn_id: turn, generation: c.generation || 0, session_id: c.sessionId, type: 'error', error: errorText(e)}))) }
    finally { submissions.current.delete(id) }
  }, [root])

  const cancel = useCallback(async (id: string) => {
    const turnId = cardsRef.current.find((c) => c.id === id)?.turnId
    if (!turnId) return
    try { await submissions.current.get(id); await agentApi.cancel(id, turnId) }
    catch (e) { setCards((prev) => prev.map((c) => (c.id === id ? {...c, error: errorText(e)} : c))) }
  }, [])
  const respondPermission = useCallback(async (cardId: string, requestId: string, optionId: string) => {
    try { await agentApi.respondPermission(requestId, optionId); setCards((prev) => prev.map((c) => (c.id === cardId ? {...c, permissions: c.permissions.filter((p) => p.request_id !== requestId)} : c))) }
    catch (e) { setCards((prev) => prev.map((c) => (c.id === cardId ? {...c, error: errorText(e)} : c))) }
  }, [])
  const markSaved = useCallback((cardId: string, msgId: string, path: string) =>
    setCards((prev) => prev.map((c) => (c.id === cardId ? {...c, messages: c.messages.map((m) => (m.id === msgId ? {...m, savedPath: path} : m))} : c))), [])

  return {
    cards, activeId, providers, herdr, herdrScope, config, configError, panelOpen, hubOpen, hubMachine,
    hide, togglePanel, openHub, setHubMachine, askAboutNote, activate, change, close,
    switchProvider, attachTerminal, openTerminalInPanel, spawnTerminal, listExternalTerminals, bindTerminal, unbindTerminal, killTerminal,
    addMachine, connectMachine, removeMachine,
    focusHerdr, sendHerdrKeys, refreshHerdr, setPolicy, saveDefaultPolicy, send, cancel, respondPermission, markSaved, reloadConfig,
  }
}
