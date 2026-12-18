import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {native, syncWorkspaceState, type HerdrMachine, type WorkspaceTerminalSnapshot} from './api'
import {place, type Rect} from './boardGeometry'
import type {Point} from './graphDrawing'
import * as groups from './groupState'
import type {GroupState, Scope, WorkspaceActionRequest} from './groupState'
import {activate, change, closeCard, closeUnpinned, minimize, openCard, restoreAll, splitCards, step, tileCards, togglePin, toggleSize, toggleSizeLock, type Placement, type WalkState} from './walkState'

export type {Card} from './walkState'
export type {Group, Scope} from './groupState'

const store = () => (native ? localStorage : sessionStorage)
const keyOf = (root: string) => 'leaf.walk.v2.' + root
const restore = (root: string) => {
  try { if (root) return groups.restoreGroups(root, store().getItem(keyOf(root)), store().getItem('leaf.walk.v1.' + root)) } catch {}
  return groups.restoreGroups(root)
}

export function useWalk(root: string) {
  const [state, setState] = useState(() => restore(root))
  if (state.root !== root) setState(restore(root))
  const group = groups.current(state), {items, history, index} = group.walk
  const cards = useMemo(() => splitCards(items), [items])
  const active = cards.visible.length ? history[index] : null
  const pending = useRef<GroupState | null>(null), syncNow = useRef(false), viewportCenter = useRef<Point>({x: 0, y: 0})
  const runtimeMeta = useRef<{machines?: HerdrMachine[]; terminals?: WorkspaceTerminalSnapshot[]}>({})

  const flush = useCallback(() => {
    const v = pending.current
    if (!v) return
    pending.current = null
    try { store().setItem(keyOf(v.root), groups.saveGroups(v)) } catch {}
  }, [])
  const syncRuntimeMeta = useCallback((machines?: HerdrMachine[], terminals?: WorkspaceTerminalSnapshot[]) => {
    runtimeMeta.current = {machines, terminals}
    if (!state.root) return
    void syncWorkspaceState({...groups.snapshotGroups(state), machines, terminals}).catch(() => {})
  }, [state])
  useEffect(() => {
    if (!state.root) return
    const publish = () => void syncWorkspaceState({...groups.snapshotGroups(state), ...runtimeMeta.current}).catch(() => {})
    const heartbeat = window.setInterval(publish, 30000)
    window.addEventListener('pageshow', publish)
    return () => { window.clearInterval(heartbeat); window.removeEventListener('pageshow', publish) }
  }, [state])
  useEffect(() => {
    if (!state.root) return
    window.addEventListener('pagehide', flush)
    return () => { window.removeEventListener('pagehide', flush); flush() }
  }, [state.root, flush])
  useEffect(() => {
    if (!state.root) return
    pending.current = state
    if (syncNow.current) { syncNow.current = false; flush(); return }
    const t = setTimeout(flush, 120)
    return () => clearTimeout(t)
  }, [state, flush])

  const {selected} = state
  const commands = useMemo(() => {
    const update = (apply: (s: GroupState) => GroupState) => setState(groups.groupUpdate(root, selected, apply))
    const walk = (apply: (s: WalkState) => WalkState) => update((p) => groups.updateWalk(p, apply))
    const reveal = (path: string, from?: string, anchor?: Point, placement?: Placement) => {
      const w = Math.max(282, Math.min(396, window.innerWidth - 32)), h = Math.max(270, Math.min(470, window.innerHeight - 190))
      const pt = placement && (placement.point ?? viewportCenter.current)
      walk((prev) => openCard(prev, path, from, (list, src) => pt && !src ? {x: pt.x - w / 2, y: pt.y - h / 2, w, h} : anchor && !list.length ? {x: anchor.x + 65, y: anchor.y - h / 2, w, h} : place(list, src, w, h), placement?.reverse))
    }
    return {
      viewportCenter,
      open: (path: string, from?: string, anchor?: Point) => reveal(path, from, anchor),
      created: (path: string, placement: Placement) => reveal(path, placement.from, undefined, placement),
      relocate: (from: string, to: string) => update((p) => groups.relocate(p, from, to)),
      close: (path: string) => walk((p) => closeCard(p, path)),
      closeUnpinned: () => walk(closeUnpinned),
      togglePin: (path: string) => walk((p) => togglePin(p, path)),
      toggleSizeLock: (path: string) => walk((p) => toggleSizeLock(p, path)),
      change: (path: string, rect: Rect) => walk((p) => change(p, path, rect)),
      tile: (width: number, height: number) => walk((p) => tileCards(p, width, height)),
      toggleSize: (path: string, width: number, height: number) => walk((p) => toggleSize(p, path, width, height)),
      step: (delta: number) => walk((p) => step(p, delta)),
      activate: (path: string) => walk((p) => activate(p, path)),
      minimize: (path: string) => walk((p) => minimize(p, path)),
      minimizeAll: () => walk((p) => minimize(p)),
      restoreAll: () => walk(restoreAll),
      setScope: (patch: Partial<Scope>) => update((p) => groups.setScope(p, patch)),
      setDockCollapsed: (collapsed: boolean) => update((p) => groups.setDockCollapsed(p, collapsed)),
      selectGroup: (id: string) => update((p) => groups.selectGroup(p, id)),
      createGroup: (name: string, color: number, paths: string[], copy: boolean, sourceId: string) =>
        update((p) => groups.createGroup(p, crypto.randomUUID?.() ?? Date.now().toString(36) + '-' + Math.random().toString(36).slice(2), name, color, paths, copy, sourceId)),
      applyWorkspaceAction: (req: WorkspaceActionRequest) => {
        const w = Math.max(282, Math.min(396, window.innerWidth - 32)), h = Math.max(270, Math.min(470, window.innerHeight - 190))
        const id = crypto.randomUUID?.() ?? Date.now().toString(36) + '-' + Math.random().toString(36).slice(2)
        syncNow.current = true
        setState((prev) => (prev.root === root ? groups.applyWorkspaceAction(prev, id, req, {w, h}) : prev))
      },
      editGroup: (id: string, name: string, color: number) => update((p) => groups.editGroup(p, id, name, color)),
      removeGroup: (id: string) => update((p) => groups.removeGroup(p, id)),
      transfer: (paths: string[], targetId: string, copy: boolean, sourceId: string) => update((p) => groups.transfer(p, paths, targetId, copy, sourceId)),
    }
  }, [root, selected])

  return useMemo(() => ({...group.walk, ...cards, active, group, groups: state.groups, syncRuntimeMeta, ...commands}), [group, state.groups, cards, active, syncRuntimeMeta, commands])
}
export type Walk = ReturnType<typeof useWalk>
