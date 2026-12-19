import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {agentApi, errorText, native, type HerdrInfo, type HerdrTerminal} from './api'
import {place, type Rect} from './boardGeometry'
import type {Point} from './graphDrawing'

export interface CanvasTerminalCard {
  id: string
  terminal: string
  machine: string
  title: string
  program: string
  cwd: string
  x: number
  y: number
  w: number
  h: number
  originalRect?: Rect
  minimized?: boolean
  sessionId?: string
  generation?: number
  status: 'connecting' | 'ready' | 'disconnected' | 'error'
  error?: string
}

interface StoredTerminalCard {
  terminal: string
  machine: string
  title: string
  program: string
  cwd: string
  x: number
  y: number
  w: number
  h: number
  originalRect?: Rect
  minimized?: boolean
}

export interface CanvasTerminalsController {
  items: CanvasTerminalCard[]
  groups: Record<string, CanvasTerminalCard[]>
  currentGroupId: string
  visible: CanvasTerminalCard[]
  docked: CanvasTerminalCard[]
  activeId: string | null
  place: (term: HerdrTerminal, point?: Point) => Promise<string | null>
  move: (id: string, rect: Rect) => void
  activate: (id: string) => void
  deactivate: () => void
  toggleFullscreen: (id: string, area: {width: number; height: number}, center?: Point) => void
  minimize: (id: string) => void
  restore: (id: string) => void
  minimizeAll: () => void
  restoreAll: () => void
  remove: (id: string) => void
  removeByAddress: (address: string) => void
  hasTerminal: (address: string) => boolean
  isMinimized: (address: string) => boolean
  hideByAddress: (address: string) => void
}

const uid = () => `cterm-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`
const storage = () => (native ? localStorage : sessionStorage)
const groupKey = (groupId: string) => groupId || 'default'
const storageKey = (root: string, groupId: string) => `wuwei.canvas-terms.v2.${root}.${groupKey(groupId)}`

function loadStored(root: string, groupId: string): CanvasTerminalCard[] {
  if (!root) return []
  try {
    const raw = storage().getItem(storageKey(root, groupId))
    if (!raw) return []
    const parsed = JSON.parse(raw) as StoredTerminalCard[]
    if (!Array.isArray(parsed)) return []
    return parsed
      .filter((item) => item && typeof item.terminal === 'string' && item.terminal.trim() !== '')
      .map((item) => ({
        id: uid(),
        terminal: item.terminal,
        machine: item.machine || '',
        title: item.title || item.terminal,
        program: item.program || '',
        cwd: item.cwd || '',
        x: Number.isFinite(item.x) ? item.x : 80,
        y: Number.isFinite(item.y) ? item.y : 80,
        w: Number.isFinite(item.w) ? Math.max(360, item.w) : 560,
        h: Number.isFinite(item.h) ? Math.max(240, item.h) : 400,
        minimized: !!item.minimized,
        status: 'disconnected',
      }))
  } catch {
    return []
  }
}

function saveStored(root: string, groupId: string, items: CanvasTerminalCard[]) {
  if (!root) return
  try {
    const compact: StoredTerminalCard[] = items.map((c) => ({
      terminal: c.terminal,
      machine: c.machine,
      title: c.title,
      program: c.program,
      cwd: c.cwd,
      x: c.x,
      y: c.y,
      w: c.w,
      h: c.h,
      minimized: c.minimized || undefined,
    }))
    storage().setItem(storageKey(root, groupId), JSON.stringify(compact))
  } catch {}
}

export function useCanvasTerminals(
  root: string,
  groupId: string,
  herdr: HerdrInfo | null,
  herdrScope: string,
  noteRects: () => Rect[],
  viewportCenter: () => Point,
): CanvasTerminalsController {
  const gKey = groupKey(groupId)
  const scopeKey = `${root}\0${groupId}`
  const [byGroup, setByGroup] = useState<Record<string, CanvasTerminalCard[]>>(() => (root ? {[gKey]: loadStored(root, groupId)} : {}))
  const [activeByGroup, setActiveByGroup] = useState<Record<string, string | null>>({})
  // Returning to a vault starts a new lifetime, even when the path matches.
  const vault = useMemo(() => ({root}), [root])
  const currentVault = useRef(vault)
  const switchingVault = currentVault.current !== vault
  const byGroupRef = useRef(byGroup)
  byGroupRef.current = byGroup
  const connecting = useRef(new Set<string>())

  // Keep canvas terminal sessions alive when switching workspace groups inside the same vault;
  // only tear them down when switching to a different vault root.
  useEffect(() => {
    if (currentVault.current === vault) return
    for (const list of Object.values(byGroupRef.current)) {
      for (const c of list) void agentApi.close(c.id).catch(() => {})
    }
    connecting.current.clear()
    currentVault.current = vault
    setByGroup(root ? {[gKey]: loadStored(root, groupId)} : {})
    setActiveByGroup({})
  }, [root, groupId, gKey, vault])

  // Lazily load a workspace group's stored terminal cards the first time it is visited.
  useEffect(() => {
    if (!root || switchingVault) return
    setByGroup((prev) => (gKey in prev ? prev : {...prev, [gKey]: loadStored(root, groupId)}))
  }, [root, groupId, gKey, switchingVault])

  // Close all canvas terminal sessions on unmount.
  useEffect(() => () => {
    for (const list of Object.values(byGroupRef.current)) {
      for (const c of list) void agentApi.close(c.id).catch(() => {})
    }
  }, [])

  const items = switchingVault ? [] : byGroup[gKey] || []
  const activeId = switchingVault ? null : activeByGroup[gKey] ?? null

  const updateGroup = useCallback((targetGroup: string, updater: (prev: CanvasTerminalCard[]) => CanvasTerminalCard[]) => {
    setByGroup((prev) => {
      if (currentVault.current !== vault) return prev
      const cur = prev[targetGroup] || []
      const next = updater(cur)
      if (next === cur) return prev
      if (vault.root) saveStored(vault.root, targetGroup, next)
      return {...prev, [targetGroup]: next}
    })
  }, [vault])

  const connectCard = useCallback(async (targetGroup: string, cardId: string, address: string) => {
    if (!root || currentVault.current !== vault || connecting.current.has(cardId)) return
    connecting.current.add(cardId)
    updateGroup(targetGroup, (prev) => prev.map((c) => (c.id === cardId ? {...c, status: 'connecting', error: ''} : c)))
    try {
      const info = await agentApi.start({vault_root: root, group_id: targetGroup, card_id: cardId, provider: 'herdr:terminal', terminal: address})
      if (currentVault.current !== vault) { await agentApi.close(cardId); return }
      updateGroup(targetGroup, (prev) =>
        prev.map((c) =>
          c.id === cardId
            ? {
                ...c,
                sessionId: info.session_id,
                generation: info.generation,
                title: info.agent_name || c.title,
                status: 'ready',
                error: '',
              }
            : c,
        ),
      )
    } catch (e) {
      updateGroup(targetGroup, (prev) =>
        prev.map((c) => (c.id === cardId ? {...c, status: 'error', error: errorText(e)} : c)),
      )
    } finally {
      connecting.current.delete(cardId)
    }
  }, [root, vault, updateGroup])

  // Auto-connect restored canvas terminals when matching scope Herdr info reports them live, and refresh metadata.
  useEffect(() => {
    if (!root || switchingVault || !herdr?.terminals || herdrScope !== scopeKey) return
    const liveMap = new Map(herdr.terminals.map((t) => [t.address, t]))
    const currentCards = byGroupRef.current[gKey] || []
    if (!currentCards.length) return

    const toConnect: CanvasTerminalCard[] = []
    for (const card of currentCards) {
      const live = liveMap.get(card.terminal)
      if (live && card.status === 'disconnected' && !card.sessionId && !connecting.current.has(card.id)) {
        toConnect.push(card)
      }
    }

    updateGroup(gKey, (prev) => {
      let changed = false
      const next = prev.map((card) => {
        const live = liveMap.get(card.terminal)
        if (!live) return card
        const nextTitle = live.title || live.name || live.program || card.title
        const nextProg = live.program || live.agent || card.program
        const nextCwd = live.cwd || card.cwd
        const nextMachine = live.machine || card.machine
        if (nextTitle !== card.title || nextProg !== card.program || nextCwd !== card.cwd || nextMachine !== card.machine) {
          changed = true
          return {...card, title: nextTitle, program: nextProg, cwd: nextCwd, machine: nextMachine}
        }
        return card
      })
      return changed ? next : prev
    })

    for (const card of toConnect) {
      void connectCard(gKey, card.id, card.terminal)
    }
  }, [herdr, herdrScope, scopeKey, switchingVault, root, gKey, items.length, updateGroup, connectCard])

  const placeCard = useCallback(async (term: HerdrTerminal, point?: Point): Promise<string | null> => {
    if (!root || currentVault.current !== vault || (term.group_id && term.group_id !== gKey)) return null
    const currentCards = byGroupRef.current[gKey] || []
    const existing = currentCards.find((c) => c.terminal === term.address)
    if (existing) {
      const needsReposition = !!point && (
        existing.minimized ||
        Math.abs((existing.x + existing.w / 2) - point.x) > 360 ||
        Math.abs((existing.y + existing.h / 2) - point.y) > 260
      )
      if (existing.minimized || needsReposition) {
        updateGroup(gKey, (prev) => prev.map((c) => (
          c.id === existing.id
            ? {
                ...c,
                minimized: false,
                ...(needsReposition && point ? {x: Math.round(point.x - c.w / 2), y: Math.round(point.y - c.h / 2)} : {}),
              }
            : c
        )))
      }
      setActiveByGroup((prev) => ({...prev, [gKey]: existing.id}))
      if (!existing.sessionId || existing.status !== 'ready') {
        await connectCard(gKey, existing.id, existing.terminal)
      }
      return existing.id
    }
    const w = 580, h = 420
    const occupied: Rect[] = [...noteRects(), ...currentCards.filter((c) => !c.minimized).map((c) => ({x: c.x, y: c.y, w: c.w, h: c.h}))]
    const rect = point
      ? {x: Math.round(point.x - w / 2), y: Math.round(point.y - h / 2), w, h}
      : occupied.length
        ? place(occupied, undefined, w, h)
        : (() => { const pt = viewportCenter(); return {x: Math.round(pt.x - w / 2), y: Math.round(pt.y - h / 2), w, h} })()
    const id = uid()
    const card: CanvasTerminalCard = {
      id,
      terminal: term.address,
      machine: term.machine || '',
      title: term.title || term.name || term.program || term.address,
      program: term.program || term.agent || '',
      cwd: term.cwd || '',
      x: Math.round(rect.x),
      y: Math.round(rect.y),
      w: Math.round(rect.w),
      h: Math.round(rect.h),
      status: 'connecting',
    }
    updateGroup(gKey, (prev) => [...prev, card])
    setActiveByGroup((prev) => ({...prev, [gKey]: id}))
    await connectCard(gKey, id, term.address)
    return id
  }, [root, vault, gKey, noteRects, viewportCenter, updateGroup, connectCard])

  const move = useCallback((id: string, rect: Rect) => {
    updateGroup(gKey, (prev) => prev.map((c) => {
      if (c.id !== id) return c
      const next: CanvasTerminalCard = {...c, x: Math.round(rect.x), y: Math.round(rect.y), w: Math.round(rect.w), h: Math.round(rect.h)}
      if (next.w !== c.w || next.h !== c.h) delete next.originalRect
      return next
    }))
  }, [gKey, updateGroup])

  const toggleFullscreen = useCallback((id: string, area: {width: number; height: number}, center?: Point) => {
    updateGroup(gKey, (prev) => prev.map((c) => {
      if (c.id !== id) return c
      if (c.originalRect) {
        const {originalRect, ...rest} = c
        return {...rest, minimized: false, x: Math.round(originalRect.x), y: Math.round(originalRect.y), w: Math.round(originalRect.w), h: Math.round(originalRect.h)}
      }
      const w = Math.max(360, Math.round(area.width))
      const h = Math.max(240, Math.round(area.height))
      const pt = center ?? viewportCenter()
      return {
        ...c,
        minimized: false,
        originalRect: {x: c.x, y: c.y, w: c.w, h: c.h},
        x: Math.round(pt.x - w / 2),
        y: Math.round(pt.y - h / 2),
        w,
        h,
      }
    }))
    setActiveByGroup((prev) => ({...prev, [gKey]: id}))
  }, [gKey, updateGroup, viewportCenter])

  const activate = useCallback((id: string) => {
    setActiveByGroup((prev) => ({...prev, [gKey]: id}))
  }, [gKey])

  const deactivate = useCallback(() => {
    setActiveByGroup((prev) => (prev[gKey] ? {...prev, [gKey]: null} : prev))
  }, [gKey])

  const minimize = useCallback((id: string) => {
    updateGroup(gKey, (prev) => prev.map((c) => (c.id === id ? {...c, minimized: true} : c)))
    setActiveByGroup((prev) => (prev[gKey] === id ? {...prev, [gKey]: null} : prev))
  }, [gKey, updateGroup])

  const restore = useCallback((id: string) => {
    updateGroup(gKey, (prev) => prev.map((c) => (c.id === id ? {...c, minimized: false} : c)))
    setActiveByGroup((prev) => ({...prev, [gKey]: id}))
  }, [gKey, updateGroup])

  const minimizeAll = useCallback(() => {
    updateGroup(gKey, (prev) => (prev.some((c) => !c.minimized) ? prev.map((c) => ({...c, minimized: true})) : prev))
    setActiveByGroup((prev) => ({...prev, [gKey]: null}))
  }, [gKey, updateGroup])

  const restoreAll = useCallback(() => {
    updateGroup(gKey, (prev) => (prev.some((c) => c.minimized) ? prev.map((c) => ({...c, minimized: false})) : prev))
  }, [gKey, updateGroup])

  const remove = useCallback((id: string) => {
    updateGroup(gKey, (prev) => prev.filter((c) => c.id !== id))
    setActiveByGroup((prev) => (prev[gKey] === id ? {...prev, [gKey]: null} : prev))
    void agentApi.close(id).catch(() => {})
  }, [gKey, updateGroup])

  const removeByAddress = useCallback((address: string) => {
    const victims = (byGroupRef.current[gKey] || []).filter((c) => c.terminal === address)
    if (!victims.length) return
    updateGroup(gKey, (prev) => prev.filter((c) => c.terminal !== address))
    setActiveByGroup((prev) => (victims.some((v) => v.id === prev[gKey]) ? {...prev, [gKey]: null} : prev))
    for (const v of victims) void agentApi.close(v.id).catch(() => {})
  }, [gKey, updateGroup])

  const hideByAddress = useCallback((address: string) => {
    const targets = (byGroupRef.current[gKey] || []).filter((c) => c.terminal === address && !c.minimized)
    if (!targets.length) return
    updateGroup(gKey, (prev) => prev.map((c) => (c.terminal === address ? {...c, minimized: true} : c)))
    setActiveByGroup((prev) => (targets.some((v) => v.id === prev[gKey]) ? {...prev, [gKey]: null} : prev))
  }, [gKey, updateGroup])

  const hasTerminal = useCallback((address: string) => (byGroupRef.current[gKey] || []).some((c) => c.terminal === address), [gKey])
  const isMinimized = useCallback((address: string) => {
    const card = (byGroupRef.current[gKey] || []).find((c) => c.terminal === address)
    return !!card?.minimized
  }, [gKey])
  const visible = items.filter((c) => !c.minimized)
  const docked = items.filter((c) => c.minimized)

  return {items, groups: switchingVault ? {} : byGroup, currentGroupId: gKey, visible, docked, activeId, place: placeCard, move, activate, deactivate, toggleFullscreen, minimize, restore, minimizeAll, restoreAll, remove, removeByAddress, hasTerminal, isMinimized, hideByAddress}
}
