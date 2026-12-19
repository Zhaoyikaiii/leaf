import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {native, syncWorkspaceState, type HerdrMachine, type WorkspaceTerminalSnapshot} from './api.ts'
import {place, placeInView, type Rect} from './boardGeometry.ts'
import type {Point} from './graphDrawing'
import * as groups from './groupState.ts'
import type {GroupState, Scope, WorkspaceActionRequest} from './groupState'
import {activate, canvasLayout, change, closeCard, closeUnpinned, detachTab, locateCard, mergeIntoTabs, minimize, openCard, resizeFocused, restoreAll, step, switchTab, tileCards, togglePin, toggleSize, toggleSizeLock, toggleTabHost, type Placement, type WalkState} from './walkState.ts'

export type {Card} from './walkState'
export type {Group, Scope} from './groupState'

const store = () => (native ? localStorage : sessionStorage)
const keyOf = (root: string) => 'wuwei.walk.v2.' + root
const restore = (root: string) => {
  try { if (root) return groups.restoreGroups(root, store().getItem(keyOf(root)), store().getItem('wuwei.walk.v1.' + root)) } catch {}
  return groups.restoreGroups(root)
}

export function useWalk(root: string) {
  const [state, setState] = useState(() => restore(root))
  if (state.root !== root) setState(restore(root))
  const group = groups.current(state), {history, index} = group.walk
  const cards = useMemo(() => canvasLayout(group.walk), [group.walk])
  const active = cards.visible.length ? history[index] : null
  const pending = useRef<GroupState | null>(null), syncNow = useRef(false)
  const viewportCenter = useRef({x: 0, y: 0, width: window.innerWidth, height: window.innerHeight})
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
    const reveal = (path: string, {from, point, reverse}: Placement, anchor?: Point) => {
      const w = Math.max(282, Math.min(396, window.innerWidth - 32)), h = Math.max(270, Math.min(470, window.innerHeight - 190))
      const view = viewportCenter.current
      walk((prev) => openCard(prev, path, from, (list, src) => {
        if (point) return {x: point.x - w / 2, y: point.y - h / 2, w, h}
        if (src) return place(list, src, w, h)
        return placeInView(list.filter(c => !c.minimized), w, h, view, anchor)
      }, reverse, !!point))
    }
    return {
      viewportCenter,
      open: (path: string, from?: string, anchor?: Point) => reveal(path, {from}, anchor),
      created: (path: string, placement: Placement) => reveal(path, placement),
      locate: (path: string) => walk((p) => locateCard(p, path)),
      relocate: (from: string, to: string) => update((p) => groups.relocate(p, from, to)),
      close: (path: string) => walk((p) => closeCard(p, path)),
      closeUnpinned: () => walk(closeUnpinned),
      toggleTabHost: (path: string) => walk(p => toggleTabHost(p, path)),
      switchTab: (path: string) => walk(p => switchTab(p, path)),
      detachTab: (path: string) => walk(p => detachTab(p, path, (items, source) => place(items, source, source.w, source.h))),
      mergeUnpinnedIntoTabs: (path: string) => walk(p => mergeIntoTabs(p, path)),
      togglePin: (path: string) => walk((p) => togglePin(p, path)),
      toggleSizeLock: (path: string) => walk((p) => toggleSizeLock(p, path)),
      change: (path: string, rect: Rect) => walk((p) => change(p, path, rect)),
      tile: (width: number, height: number) => walk((p) => tileCards(p, width, height)),
      resizeFocused: (path: string, width: number, height: number, delta: 1 | -1) => walk((p) => resizeFocused(p, path, width, height, delta)),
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

  return useMemo(() => ({...group.walk, ...cards, active, group, groups: state.groups, syncRuntimeMeta, commands, ...commands}), [group, state.groups, cards, active, syncRuntimeMeta, commands])
}
export type Walk = ReturnType<typeof useWalk>
