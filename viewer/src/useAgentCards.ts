import {useCallback, useEffect, useRef, useState} from 'react'
import {errorText, native} from './api'
import {
  Agent,
  events,
  type Config,
  type PermissionPolicy,
  type ProviderInfo,
  type ProxyInfo,
} from './mygo'
import type {Point} from './graphDrawing'
import {place, type Rect} from './boardGeometry'
import {applyAgentEvent, beginAgentTurn, type AgentCardState} from './agentState'
export type {AgentCardState, AgentMessage} from './agentState'

export interface AgentController {
  cards: AgentCardState[]
  activeId: string | null
  providers: ProviderInfo[]
  proxy: ProxyInfo | null
  config: Config
  configError: string
  openOrCreate: (anchor: Point, forceNew?: boolean, provider?: string) => void
  askAboutNote: (
    noteRect: Rect & {path: string},
    occupied: readonly Rect[],
    openNotes: string[],
    prompt?: string
  ) => void
  activate: (id: string) => void
  change: (id: string, patch: Partial<Pick<AgentCardState, 'x' | 'y' | 'w' | 'h' | 'sendContext'>>) => void
  toggleSize: (id: string, width: number, height: number) => void
  minimize: (id: string, minimized: boolean) => void
  close: (id: string) => void
  switchProvider: (id: string, provider: string) => void
  setPolicy: (id: string, policy: PermissionPolicy) => void
  saveDefaultPolicy: (policy: PermissionPolicy) => Promise<void>
  resetSession: (id: string) => void
  send: (id: string, text: string, activeNote: string | null, openNotes: string[]) => Promise<void>
  cancel: (id: string) => void
  respondPermission: (cardId: string, requestId: string, optionId: string) => void
  markSaved: (cardId: string, msgId: string, path: string) => void
  reloadConfig: () => Promise<void>
}

const defaultConfig: Config = {default_provider: 'gemini', default_policy: 'ask'}

function uid(prefix: string) {
  return prefix + '-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 7)
}

export function useAgentCards(root: string, onVaultRefresh: () => void): AgentController {
  const [cards, setCards] = useState<AgentCardState[]>([])
  const [activeId, setActiveId] = useState<string | null>(null)
  const [providers, setProviders] = useState<ProviderInfo[]>([])
  const [proxy, setProxy] = useState<ProxyInfo | null>(null)
  const [config, setConfig] = useState<Config>(defaultConfig)
  const [configError, setConfigError] = useState('')
  // The bridge dispatches methods concurrently. A stop or reset immediately
  // after Send must wait for the RPC accepting that turn, not for its reply.
  const submissions = useRef(new Map<string, Promise<void>>())
  const cardsRef = useRef(cards)
  cardsRef.current = cards
  const configRef = useRef(config)
  configRef.current = config

  const reloadConfig = useCallback(async () => {
    if (!native) return
    try {
      const [list, cfg, px] = await Promise.all([Agent.providers(), Agent.config(), Agent.proxy()])
      setConfigError('')
      setProviders(list || [])
      setProxy(px || null)
      setConfig({
        default_provider: cfg?.default_provider || 'gemini',
        default_policy: cfg?.default_policy || 'mcp',
        proxy: cfg?.proxy || '',
        providers: cfg?.providers,
      })
    } catch (e) {
      setConfigError('读取 AI 设置失败，新卡片将逐次确认 · ' + errorText(e))
      setConfig(defaultConfig)
    }
  }, [])

  useEffect(() => {
    void reloadConfig()
  }, [reloadConfig])

  // Clear open cards when switching vaults (backend closes sessions on vault switch).
  const prevRoot = useRef(root)
  useEffect(() => {
    if (prevRoot.current !== root) {
      prevRoot.current = root
      setCards([])
      setActiveId(null)
    }
  }, [root])

  useEffect(() => {
    if (!native) return
    return events.leafAgent.on((event) => {
      setCards((prev) => prev.map((card) => applyAgentEvent(card, event)))
    })
  }, [])

  useEffect(() => {
    if (!native || !root) return
    return events.leafIndex.on((event) => {
      if (event.root === root && !event.indexing) onVaultRefresh()
    })
  }, [root, onVaultRefresh])

  const openOrCreate = useCallback(
    (anchor: Point, forceNew = false, preferredProvider?: string) => {
      if (!native || !root) return
      const existing = cardsRef.current
      if (!forceNew && existing.length > 0) {
        const target = existing.find((c) => !c.minimized) || existing[0]
        setCards((prev) => prev.map((c) => (c.id === target.id ? {...c, minimized: false} : c)))
        setActiveId(target.id)
        return
      }
      const w = Math.max(360, Math.min(460, window.innerWidth - 48))
      const h = Math.max(400, Math.min(580, window.innerHeight - 160))
      const offset = existing.filter((c) => !c.minimized).length * 36
      const id = uid('ai')
      const cfg = configRef.current
      const card: AgentCardState = {
        id,
        x: anchor.x - w / 2 + offset,
        y: anchor.y - h / 2 + offset,
        w,
        h,
        provider: preferredProvider || cfg.default_provider || 'gemini',
        agentName: '',
        policy: cfg.default_policy || 'mcp',
        sendContext: true,
        status: 'idle',
        error: '',
        messages: [],
        permissions: [],
      }
      setCards((prev) => [...prev, card])
      setActiveId(id)
    },
    [root]
  )

  const activate = useCallback((id: string) => setActiveId(id || null), [])

  const change = useCallback(
    (id: string, patch: Partial<Pick<AgentCardState, 'x' | 'y' | 'w' | 'h' | 'sendContext'>>) => {
      setCards((prev) =>
        prev.map((c) => (c.id === id ? {...c, ...patch, ...(patch.w || patch.h ? {originalSize: undefined} : {})} : c))
      )
    },
    []
  )

  const toggleSize = useCallback((id: string, width: number, height: number) => {
    setCards((prev) =>
      prev.map((c) => {
        if (c.id !== id) return c
        if (c.originalSize) {
          return {...c, w: c.originalSize.w, h: c.originalSize.h, originalSize: undefined}
        }
        return {...c, originalSize: {w: c.w, h: c.h}, w: width, h: height}
      })
    )
  }, [])

  const minimize = useCallback((id: string, minimized: boolean) => {
    setCards((prev) => prev.map((c) => (c.id === id ? {...c, minimized} : c)))
    if (!minimized) setActiveId(id)
  }, [])

  const closeSession = useCallback(async (id: string) => {
    if (!native) return
    await submissions.current.get(id)?.catch(() => {})
    await Agent.close(id)
  }, [])

  const close = useCallback((id: string) => {
    setCards((prev) => prev.filter((c) => c.id !== id))
    setActiveId((cur) => (cur === id ? null : cur))
    void closeSession(id).catch(() => {})
  }, [closeSession])

  // A new card identity isolates late events and close RPCs from a reset.
  const resetSession = useCallback((id: string, provider?: string) => {
    const next = uid('ai')
    setCards((prev) =>
      prev.map((c) =>
        c.id === id
          ? {
              ...c, id: next, provider: provider || c.provider, agentName: '', status: 'idle',
              sessionId: undefined, generation: undefined, turnId: undefined, mcpVerified: false,
              capabilities: undefined, policyPending: false, error: '', permissions: [], messages: [],
            }
          : c
      )
    )
    setActiveId((cur) => cur === id ? next : cur)
    void closeSession(id).catch(() => {})
  }, [closeSession])

  const setPolicy = useCallback(async (id: string, policy: PermissionPolicy) => {
    if (!native) return
    setCards((prev) => prev.map((c) => c.id === id ? {...c, policyPending: true} : c))
    try {
      await submissions.current.get(id)?.catch(() => {})
      await Agent.setPolicy(id, policy)
      setCards((prev) => prev.map((c) => c.id === id
        ? {...c, policy, policyPending: false, permissions: policy === 'yolo' ? c.permissions.filter((p) => !p.options.some((o) => o.kind === 'allow_once')) : c.permissions}
        : c))
    } catch (e) {
      setCards((prev) => prev.map((c) => c.id === id
        ? {...c, policyPending: false, error: '权限更新失败 · ' + errorText(e)} : c))
    }
  }, [])

  const saveDefaultPolicy = useCallback(async (policy: PermissionPolicy) => {
    if (!native) return
    const next: Config = {...await Agent.config(), default_policy: policy}
    await Agent.saveConfig(next)
    setConfigError('')
    setConfig(next)
  }, [])

  const sendFor = useCallback(async (card: AgentCardState, text: string, activeNote: string | null, openNotes: string[]) => {
    const {id} = card
    const trimmed = text.trim()
    if (!trimmed || !native || !root || submissions.current.has(id)) return
    if (card.turnId || card.policyPending) return
    const source = card.sourcePath || (card.sendContext ? activeNote : null) || undefined
    const turn = uid('turn')
    setCards((prev) => prev.map((c) => c.id === id ? beginAgentTurn(c, turn, trimmed, source) : c))
    try {
      const accepted = Agent.prompt({
        card_id: id,
        vault_root: root,
        turn_id: turn,
        provider: card.provider,
        policy: card.policy,
        text: trimmed,
        active_note: card.sendContext ? source : undefined,
        open_notes: card.sendContext ? openNotes : undefined,
        send_context: card.sendContext,
      })
      submissions.current.set(id, accepted)
      await accepted
    } catch (e) {
      setCards((prev) => prev.map((c) => applyAgentEvent(c, {
        card_id: id, turn_id: turn, generation: c.generation || 0, session_id: c.sessionId,
        type: 'error', error: errorText(e),
      })))
    } finally {
      submissions.current.delete(id)
    }
  }, [root])

  const send = useCallback(async (id: string, text: string, activeNote: string | null, openNotes: string[]) => {
    const card = cardsRef.current.find((c) => c.id === id)
    if (card) await sendFor(card, text, activeNote, openNotes)
  }, [sendFor])

  const askAboutNote = useCallback(
    (noteRect: Rect & {path: string}, occupied: readonly Rect[], openNotes: string[], prompt?: string) => {
      if (!native || !root) return
      const existing = cardsRef.current.find((c) => c.sourcePath === noteRect.path)
      let target: AgentCardState
      if (existing) {
        target = {
          ...existing,
          minimized: false,
          sendContext: true,
          focusNonce: prompt ? existing.focusNonce : (existing.focusNonce || 0) + 1,
        }
        setCards((prev) => prev.map((c) => c.id === existing.id
          ? {...c, minimized: false, sendContext: true, focusNonce: target.focusNonce} : c))
      } else {
        const w = Math.max(380, Math.min(460, window.innerWidth - 64))
        const h = Math.max(420, Math.min(600, Math.round(noteRect.h)))
        const allRects: Rect[] = [
          ...occupied,
          ...cardsRef.current.filter((c) => !c.minimized).map((c) => ({x: c.x, y: c.y, w: c.w, h: c.h})),
        ]
        const rect = place(allRects, noteRect, w, h)
        const cfg = configRef.current
        target = {
          id: uid('ai'),
          x: rect.x,
          y: rect.y,
          w: rect.w,
          h: rect.h,
          sourcePath: noteRect.path,
          focusNonce: prompt ? 0 : 1,
          provider: cfg.default_provider || 'gemini',
          agentName: '',
          policy: cfg.default_policy || 'mcp',
          sendContext: true,
          status: 'idle',
          error: '',
          messages: [],
          permissions: [],
        }
        setCards((prev) => [...prev, target])
      }
      setActiveId(target.id)
      if (prompt?.trim()) void sendFor(target, prompt, noteRect.path, openNotes)
    },
    [root, sendFor]
  )

  const cancel = useCallback(async (id: string) => {
    const turnId = cardsRef.current.find((c) => c.id === id)?.turnId
    if (!native || !turnId) return
    try {
      await submissions.current.get(id)
      await Agent.cancel(id, turnId)
    } catch (e) {
      setCards((prev) => prev.map((c) => c.id === id ? {...c, error: errorText(e)} : c))
    }
  }, [])

  const respondPermission = useCallback(async (cardId: string, requestId: string, optionId: string) => {
    if (!native) return
    try {
      await Agent.respondPermission(requestId, optionId)
      setCards((prev) => prev.map((c) => c.id === cardId
        ? {...c, permissions: c.permissions.filter((p) => p.request_id !== requestId)} : c))
    } catch (e) {
      setCards((prev) => prev.map((c) => c.id === cardId ? {...c, error: errorText(e)} : c))
    }
  }, [])

  const markSaved = useCallback((cardId: string, msgId: string, path: string) => {
    setCards((prev) =>
      prev.map((c) =>
        c.id === cardId
          ? {...c, messages: c.messages.map((m) => (m.id === msgId ? {...m, savedPath: path} : m))}
          : c
      )
    )
  }, [])

  return {
    cards,
    activeId,
    providers,
    proxy,
    config,
    configError,
    openOrCreate,
    askAboutNote,
    activate,
    change,
    toggleSize,
    minimize,
    close,
    switchProvider: resetSession,
    setPolicy,
    saveDefaultPolicy,
    resetSession,
    send,
    cancel,
    respondPermission,
    markSaved,
    reloadConfig,
  }
}
