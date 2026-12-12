import {bounds, place} from './boardGeometry'
import {
  closeCards,
  openCard,
  restoreLayout,
  restoreWalk,
  show,
  walkFields,
  type Card,
  type WalkState,
} from './walkState'

interface Filters {
  folder: string
  query: string
  kind: string
  relation: string
  connected: boolean
}

export interface Scope extends Filters {
  trail: (Filters & {path: string})[]
}

export interface Group {
  id: string
  name: string
  color: number
  walk: WalkState
  scope: Scope
  dockCollapsed: boolean
}

export interface GroupState {
  root: string
  selected: string
  groups: Group[]
}

function emptyGroup(root: string, id: string, name: string, color: number): Group {
  return {
    id,
    name,
    color,
    walk: restoreWalk(root),
    dockCollapsed: false,
    scope: {folder: '', query: '', kind: '', relation: '', connected: false, trail: []},
  }
}

function valid(name: string, color: number) {
  return !!name && name === name.trim() && [...name].length <= 32 && Number.isInteger(color) && color >= 0 && color < 6
}

function validFilters(f: Filters) {
  return (
    [f.folder, f.query, f.kind, f.relation].every((value) => typeof value === 'string') &&
    typeof f.connected === 'boolean'
  )
}

function restoreGroup(root: string, group: Group): Group | null {
  try {
    const {id, name, color, scope, dockCollapsed} = group
    if (
      typeof id !== 'string' ||
      !id ||
      !valid(name, color) ||
      typeof dockCollapsed !== 'boolean' ||
      !validFilters(scope) ||
      !scope.trail.every((step) => typeof step.path === 'string' && validFilters(step))
    )
      return null
    const walk = restoreLayout(root, group.walk)
    return walk && {id, name, color, scope, dockCollapsed, walk}
  } catch {
    // A malformed layout should not discard another group's work.
    return null
  }
}

export function restoreGroups(root: string, raw?: string | null, legacy?: string | null): GroupState {
  if (root && raw) {
    try {
      const saved: GroupState = JSON.parse(raw)
      const ids = new Set<string>(),
        names = new Set<string>()
      const groups: Group[] = []
      for (const entry of saved.groups) {
        const group = restoreGroup(root, entry)
        if (!group || ids.has(group.id) || names.has(group.name)) continue
        ids.add(group.id)
        names.add(group.name)
        groups.push(group)
      }
      if (groups.length) return {root, groups, selected: ids.has(saved.selected) ? saved.selected : groups[0].id}
    } catch {
      // The independent v1 snapshot is left intact for recovery.
    }
  }
  const group = emptyGroup(root, 'default', '默认', 0)
  if (legacy) group.walk = restoreWalk(root, legacy)
  return {root, groups: [group], selected: group.id}
}

export function saveGroups(state: GroupState) {
  return JSON.stringify(state, [
    'groups',
    'selected',
    'id',
    'name',
    'color',
    'walk',
    'dockCollapsed',
    'scope',
    'folder',
    'query',
    'kind',
    'relation',
    'connected',
    'trail',
    ...walkFields,
  ])
}

export function current(state: GroupState) {
  return state.groups.find((g) => g.id === state.selected)!
}

function replace(state: GroupState, next: Group): GroupState {
  return {...state, groups: state.groups.map((g) => (g.id === next.id ? next : g))}
}

// A drag or an async open can finish after the user switches groups.
export function groupUpdate(root: string, selected: string, apply: (state: GroupState) => GroupState) {
  return (prev: GroupState) => (prev.root === root && prev.selected === selected ? apply(prev) : prev)
}

export function updateWalk(state: GroupState, apply: (walk: WalkState) => WalkState) {
  const group = current(state)
  const walk = apply(group.walk)
  return walk === group.walk ? state : replace(state, {...group, walk})
}

export function setScope(state: GroupState, patch: Partial<Scope>) {
  const group = current(state)
  const keys = Object.keys(patch) as (keyof Scope)[]
  return keys.some((key) => patch[key] !== group.scope[key])
    ? replace(state, {...group, scope: {...group.scope, ...patch}})
    : state
}

export function setDockCollapsed(state: GroupState, dockCollapsed: boolean) {
  const group = current(state)
  return group.dockCollapsed === dockCollapsed ? state : replace(state, {...group, dockCollapsed})
}

export function selectGroup(state: GroupState, id: string) {
  if (id === state.selected || !state.groups.some((g) => g.id === id)) return state
  return {...state, selected: id}
}

export function editGroup(state: GroupState, id: string, name: string, color: number) {
  const group = state.groups.find((g) => g.id === id)
  name = name.trim()
  if (!group || !valid(name, color) || state.groups.some((g) => g.id !== id && g.name === name)) return state
  return replace(state, {...group, name, color})
}

export function removeGroup(state: GroupState, id: string) {
  const i = state.groups.findIndex((g) => g.id === id)
  if (i < 0 || state.groups.length === 1) return state
  const groups = state.groups.filter((g) => g.id !== id)
  const selected = state.selected === id ? groups[Math.min(i, groups.length - 1)].id : state.selected
  return {...state, groups, selected}
}

function mergeCards(source: WalkState, target: WalkState, cards: Card[], paths: Set<string>): WalkState {
  if (cards.length === 1) {
    const card = cards[0]
    return openCard(target, card.path, undefined, (items) => ({
      ...show(card),
      ...place(items, undefined, card.w, card.h),
    }))
  }

  // Move the entire footprint as one rectangle, leaving existing cards where they are.
  const existing = new Set(target.items.map((c) => c.path))
  const additions = cards.filter((c) => !existing.has(c.path))
  const box = bounds(additions)
  const slot = place(target.items, undefined, box.w, box.h)
  const items = target.items.map((c) => (paths.has(c.path) ? show(c) : c))
  for (const c of additions) items.push({...show(c), x: c.x + (slot.x - box.x), y: c.y + (slot.y - box.y)})

  const hops = target.hops.slice()
  const key = (e: WalkState['hops'][number]) => JSON.stringify([e.from, e.to])
  const seen = new Set(hops.map(key))
  for (const e of source.hops) {
    if (paths.has(e.from) && paths.has(e.to) && !seen.has(key(e))) {
      hops.push(e)
      seen.add(key(e))
    }
  }
  const active = source.history[source.index]
  const to = paths.has(active) ? active : cards.at(-1)!.path
  const history = target.history.slice(0, target.index + 1)
  for (const c of additions) if (c.path !== to) history.push(c.path)
  if (history.at(-1) !== to) history.push(to)
  const recent = history.slice(-200)
  return {...target, items, hops, history: recent, index: recent.length - 1, jump: {to, fit: true}}
}

export function transfer(state: GroupState, paths: string[], targetId: string, copy: boolean): GroupState {
  const source = current(state)
  const target = state.groups.find((g) => g.id === targetId)
  if (!target || source === target || !paths.length) return state
  const selected = new Set(paths)
  const cards = source.walk.items.filter((c) => selected.has(c.path))
  if (cards.length !== selected.size) return state

  const walk = mergeCards(source.walk, target.walk, cards, selected)
  const groups = state.groups.map((g) => {
    if (g === target) return {...g, walk}
    if (g === source && !copy) return {...g, walk: closeCards(g.walk, selected)}
    return g
  })
  return {...state, groups, selected: targetId}
}

export function createGroup(
  state: GroupState,
  id: string,
  name: string,
  color: number,
  paths: string[] = [],
  copy = false
): GroupState {
  name = name.trim()
  if (!id || !valid(name, color) || state.groups.some((g) => g.id === id || g.name === name)) return state
  const group = emptyGroup(state.root, id, name, color)
  const next = {...state, groups: [...state.groups, group]}
  if (!paths.length) return {...next, selected: id}
  const moved = transfer(next, paths, id, copy)
  return moved === next ? state : moved
}

// Keep saved groups and navigation histories attached to renamed notes.
export function relocate(state: GroupState, from: string, to: string): GroupState {
  const map = (p: string) => (p === from || p.startsWith(from + '/') ? (to ? to + p.slice(from.length) : '') : p)
  return {
    ...state,
    groups: state.groups.map((group) => {
      const scope = {
        ...group.scope,
        folder: map(group.scope.folder),
        trail: group.scope.trail.map((t) => ({...t, path: map(t.path), folder: map(t.folder)})).filter((t) => t.path),
      }
      const w = group.walk
      if (!to) return {...group, scope, walk: closeCards(w, new Set([from]))}
      return {
        ...group,
        scope,
        walk: {
          ...w,
          items: w.items.map((c) => ({...c, path: map(c.path)})),
          history: w.history.map(map),
          hops: w.hops.map((h) => ({from: map(h.from), to: map(h.to)})),
          jump: null,
        },
      }
    }),
  }
}
