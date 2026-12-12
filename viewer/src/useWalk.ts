import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {native} from './api'
import {place, type Rect} from './boardGeometry'
import type {Point} from './graphDrawing'
import * as groups from './groupState'
import type {GroupState, Scope} from './groupState'
import {
  activate,
  change,
  closeCard,
  minimize,
  openCard,
  restoreAll,
  splitCards,
  step,
  toggleSize,
  type WalkState,
} from './walkState'

export type {Card} from './walkState'
export type {Group, Scope} from './groupState'

const storage = () => (native ? localStorage : sessionStorage)
const storageKey = (root: string) => 'leaf.walk.v2.' + root

function restore(root: string) {
  try {
    if (root)
      return groups.restoreGroups(root, storage().getItem(storageKey(root)), storage().getItem('leaf.walk.v1.' + root))
  } catch {
    /* Storage can be disabled. */
  }
  return groups.restoreGroups(root)
}

export function useWalk(root: string) {
  const [state, setState] = useState(() => restore(root))
  if (state.root !== root) setState(restore(root))
  const group = groups.current(state)
  const {items, history, index} = group.walk
  const cards = useMemo(() => splitCards(items), [items])
  const active = cards.visible.length ? history[index] : null

  // Debounce drags, but flush the previous vault on a switch or page exit.
  const pending = useRef<GroupState | null>(null)
  const flush = useCallback(() => {
    const value = pending.current
    if (!value) return
    pending.current = null
    try {
      storage().setItem(storageKey(value.root), groups.saveGroups(value))
    } catch {
      /* Storage can be disabled or full. */
    }
  }, [])
  useEffect(() => {
    if (!state.root) return
    window.addEventListener('pagehide', flush)
    return () => {
      window.removeEventListener('pagehide', flush)
      flush()
    }
  }, [state.root, flush])
  useEffect(() => {
    if (!state.root) return
    pending.current = state
    const timer = setTimeout(flush, 120)
    return () => clearTimeout(timer)
  }, [state, flush])

  const {selected} = state
  const commands = useMemo(() => {
    const update = (apply: (state: GroupState) => GroupState) => setState(groups.groupUpdate(root, selected, apply))
    const walk = (apply: (state: WalkState) => WalkState) => update((prev) => groups.updateWalk(prev, apply))
    return {
      open(path: string, from?: string, anchor?: Point) {
        const w = Math.max(282, Math.min(390, window.innerWidth - 32))
        const h = Math.max(270, Math.min(466, window.innerHeight - 210))
        walk((prev) =>
          openCard(prev, path, from, (cards, source) => {
            if (anchor && !cards.length) return {x: anchor.x + 65, y: anchor.y - h / 2, w, h}
            return place(cards, source, w, h)
          })
        )
      },
      close: (path: string) => walk((prev) => closeCard(prev, path)),
      change: (path: string, rect: Rect) => walk((prev) => change(prev, path, rect)),
      toggleSize: (path: string, width: number, height: number) =>
        walk((prev) => toggleSize(prev, path, width, height)),
      step: (delta: number) => walk((prev) => step(prev, delta)),
      activate: (path: string) => walk((prev) => activate(prev, path)),
      minimize: (path: string) => walk((prev) => minimize(prev, path)),
      minimizeAll: () => walk((prev) => minimize(prev)),
      restoreAll: () => walk(restoreAll),
      setScope: (patch: Partial<Scope>) => update((prev) => groups.setScope(prev, patch)),
      setDockCollapsed: (collapsed: boolean) => update((prev) => groups.setDockCollapsed(prev, collapsed)),
      selectGroup: (id: string) => update((prev) => groups.selectGroup(prev, id)),
      createGroup(name: string, color: number, paths?: string[], copy?: boolean) {
        const id = crypto.randomUUID?.() ?? Date.now().toString(36) + '-' + Math.random().toString(36).slice(2)
        update((prev) => groups.createGroup(prev, id, name, color, paths, copy))
      },
      editGroup: (id: string, name: string, color: number) => update((prev) => groups.editGroup(prev, id, name, color)),
      removeGroup: (id: string) => update((prev) => groups.removeGroup(prev, id)),
      transfer: (paths: string[], targetId: string, copy: boolean) =>
        update((prev) => groups.transfer(prev, paths, targetId, copy)),
    }
  }, [root, selected])

  return useMemo(
    () => ({...group.walk, ...cards, active, group, groups: state.groups, ...commands}),
    [group, state.groups, cards, active, commands]
  )
}

export type Walk = ReturnType<typeof useWalk>
