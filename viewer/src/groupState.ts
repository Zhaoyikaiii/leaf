import {tr} from './i18n.ts'
import {bounds, place} from './boardGeometry.ts'
import {closeCards, closeUnpinned, dissolveSoloTabs, newTabGroup, openCard, restoreLayout, restoreWalk, show, togglePin, walkFields, type Card, type WalkState} from './walkState.ts'

interface Filters { folder: string; query: string; kind: string; relation: string; connected: boolean }
export interface Scope extends Filters { trail: (Filters & {path: string})[] }
export interface Group { id: string; name: string; color: number; walk: WalkState; scope: Scope; dockCollapsed: boolean }
export interface GroupState { root: string; selected: string; groups: Group[] }

// Localize the built-in label without changing saved names or MCP identifiers.
export const groupLabel = (group: Pick<Group, 'id' | 'name'>) =>
  group.id === 'default' && group.name === '默认' ? tr('默认') : group.name

const emptyGroup = (root: string, id: string, name: string, color: number): Group => ({
  id, name, color, walk: restoreWalk(root), dockCollapsed: false,
  scope: {folder: '', query: '', kind: '', relation: '', connected: false, trail: []},
})
const valid = (name: string, color: number) => !!name && name === name.trim() && [...name].length <= 32 && Number.isInteger(color) && color >= 0 && color < 6
const validFilters = (f: Filters) => [f.folder, f.query, f.kind, f.relation].every((v) => typeof v === 'string') && typeof f.connected === 'boolean'

function restoreGroup(root: string, group: Group): Group | null {
  try {
    const {id, name, color, scope, dockCollapsed} = group
    if (typeof id !== 'string' || !id || !valid(name, color) || typeof dockCollapsed !== 'boolean' || !validFilters(scope) || !scope.trail.every((s) => typeof s.path === 'string' && validFilters(s))) return null
    const walk = restoreLayout(root, group.walk)
    return walk && {id, name, color, scope, dockCollapsed, walk}
  } catch { return null }
}

export function restoreGroups(root: string, raw?: string | null, legacy?: string | null): GroupState {
  if (root && raw) {
    try {
      const saved: GroupState = JSON.parse(raw), ids = new Set<string>(), names = new Set<string>(), groups: Group[] = []
      for (const entry of saved.groups) {
        const g = restoreGroup(root, entry)
        if (!g || ids.has(g.id) || names.has(g.name)) continue
        ids.add(g.id); names.add(g.name); groups.push(g)
      }
      if (groups.length) return {root, groups, selected: ids.has(saved.selected) ? saved.selected : groups[0].id}
    } catch {}
  }
  const group = emptyGroup(root, 'default', '默认', 0)
  if (legacy) group.walk = restoreWalk(root, legacy)
  return {root, groups: [group], selected: group.id}
}

export const saveGroups = (state: GroupState) =>
  JSON.stringify(state, ['groups', 'selected', 'id', 'name', 'color', 'walk', 'dockCollapsed', 'scope', 'folder', 'query', 'kind', 'relation', 'connected', 'trail', ...walkFields])

export const current = (state: GroupState) => state.groups.find((g) => g.id === state.selected)!
const replace = (state: GroupState, next: Group): GroupState => ({...state, groups: state.groups.map((g) => (g.id === next.id ? next : g))})

export const groupUpdate = (root: string, selected: string, apply: (state: GroupState) => GroupState) =>
  (prev: GroupState) => (prev.root === root && prev.selected === selected ? apply(prev) : prev)

export function updateWalk(state: GroupState, apply: (walk: WalkState) => WalkState) {
  const group = current(state), walk = apply(group.walk)
  return walk === group.walk ? state : replace(state, {...group, walk})
}

export function setScope(state: GroupState, patch: Partial<Scope>) {
  const group = current(state)
  return (Object.keys(patch) as (keyof Scope)[]).some((k) => patch[k] !== group.scope[k]) ? replace(state, {...group, scope: {...group.scope, ...patch}}) : state
}

export function setDockCollapsed(state: GroupState, dockCollapsed: boolean) {
  const group = current(state)
  return group.dockCollapsed === dockCollapsed ? state : replace(state, {...group, dockCollapsed})
}

export const selectGroup = (state: GroupState, id: string) =>
  id === state.selected || !state.groups.some((g) => g.id === id) ? state : {...state, selected: id}

export function editGroup(state: GroupState, id: string, name: string, color: number) {
  const group = state.groups.find((g) => g.id === id)
  name = name.trim()
  return !group || !valid(name, color) || state.groups.some((g) => g.id !== id && g.name === name) ? state : replace(state, {...group, name, color})
}

export function removeGroup(state: GroupState, id: string) {
  const i = state.groups.findIndex((g) => g.id === id)
  if (i < 0 || state.groups.length === 1) return state
  const groups = state.groups.filter((g) => g.id !== id)
  return {...state, groups, selected: state.selected === id ? groups[Math.min(i, groups.length - 1)].id : state.selected}
}

function mergeCards(source: WalkState, target: WalkState, cards: Card[], paths: Set<string>): WalkState {
  if (cards.length === 1) {
    const {tabGroup, tabHost, ...c} = show(cards[0])
    let next = openCard(target, c.path, undefined, items => ({...c, ...place(items, undefined, c.w, c.h)}))
    if (c.pinned && next.items.length > target.items.length && !next.items.at(-1)!.pinned) next = togglePin(next, c.path)
    return {...next, jump: {to: c.path}}
  }
  const existing = new Set(target.items.map((c) => c.path)), additions = cards.filter((c) => !existing.has(c.path))
  const box = bounds(additions), slot = place(target.items, undefined, box.w, box.h)
  const reveal = new Set(target.items.filter(c => paths.has(c.path) && c.tabGroup).map(c => c.tabGroup))
  const items = target.items.map(c => paths.has(c.path) || reveal.has(c.tabGroup) ? show(c) : c)
  const groups = new Map<string, string>(), hasHost = target.items.some(c => c.tabHost)
  for (const c of additions) {
    const added = {...show(c), x: c.x + (slot.x - box.x), y: c.y + (slot.y - box.y)}
    if (c.tabGroup) {
      if (!groups.has(c.tabGroup)) groups.set(c.tabGroup, newTabGroup(items, c.path))
      added.tabGroup = groups.get(c.tabGroup)
      if (hasHost) delete added.tabHost
    }
    items.push(added)
  }
  const hops = target.hops.slice(), key = (e: WalkState['hops'][number]) => JSON.stringify([e.from, e.to]), seen = new Set(hops.map(key))
  for (const e of source.hops) if (paths.has(e.from) && paths.has(e.to) && !seen.has(key(e))) { hops.push(e); seen.add(key(e)) }
  const active = source.history[source.index], to = paths.has(active) ? active : cards.at(-1)!.path
  const history = target.history.slice(0, target.index + 1)
  for (const c of additions) if (c.path !== to) history.push(c.path)
  if (history.at(-1) !== to) history.push(to)
  const recent = history.slice(-200)
  return {...target, items: dissolveSoloTabs(items), hops, history: recent, index: recent.length - 1, jump: {to, fit: true}}
}

export function transfer(state: GroupState, paths: string[], targetId: string, copy: boolean, sourceId = state.selected): GroupState {
  const source = state.groups.find(g => g.id === sourceId), target = state.groups.find(g => g.id === targetId)
  if (!source || !target || source === target || !paths.length) return state
  const selected = new Set(paths), cards = source.walk.items.filter((c) => selected.has(c.path))
  if (cards.length !== selected.size) return state
  const walk = mergeCards(source.walk, target.walk, cards, selected)
  return {...state, groups: state.groups.map((g) => (g === target ? {...g, walk} : g === source && !copy ? {...g, walk: closeCards(g.walk, selected)} : g)), selected: targetId}
}

export function createGroup(state: GroupState, id: string, name: string, color: number, paths: string[] = [], copy = false, sourceId = state.selected): GroupState {
  name = name.trim()
  if (!id || !valid(name, color) || state.groups.some((g) => g.id === id || g.name === name)) return state
  const next = {...state, groups: [...state.groups, emptyGroup(state.root, id, name, color)]}
  if (!paths.length) return {...next, selected: id}
  const moved = transfer(next, paths, id, copy, sourceId)
  return moved === next ? state : moved
}

export interface GroupOpenRequest {
  name: string
  color?: number
  focus?: string
  paths: string[]
  hops?: {from: string; to: string}[]
  replace?: boolean
  include_pinned?: boolean
}

export interface WorkspaceActionRequest {
  action?: string
  name?: string
  new_name?: string
  color?: number
  focus?: string
  paths?: string[]
  hops?: {from: string; to: string}[]
  replace?: boolean
  include_pinned?: boolean
}

export interface WorkspaceSnapshot {
  available: boolean
  root: string
  selected_group: string
  groups: {
    id: string
    name: string
    color: number
    selected: boolean
    active_note: string
    cards: {path: string; pinned: boolean; minimized: boolean}[]
  }[]
}

export function snapshotGroups(state: GroupState): WorkspaceSnapshot {
  const activeGroup = current(state)
  return {
    available: true,
    root: state.root,
    selected_group: activeGroup.name,
    groups: state.groups.map((g) => {
      const hasVisible = g.walk.items.some((c) => !c.minimized)
      const activeNote = hasVisible ? (g.walk.history[g.walk.index] ?? '') : ''
      return {
        id: g.id,
        name: g.name,
        color: g.color,
        selected: g.id === state.selected,
        active_note: activeNote,
        cards: g.walk.items.map((c) => ({path: c.path, pinned: !!c.pinned, minimized: !!c.minimized})),
      }
    }),
  }
}

function pickColor(groups: Group[], requested?: number) {
  if (requested !== undefined && Number.isInteger(requested) && requested >= 0 && requested < 6) return requested
  const used = new Set(groups.map((g) => g.color))
  for (let i = 0; i < 6; i++) if (!used.has(i)) return i
  return groups.length % 6
}

export function openGroup(state: GroupState, id: string, req: GroupOpenRequest, size: {w: number; h: number}): GroupState {
  const name = req.name.trim()
  const unique: string[] = []
  const seen = new Set<string>()
  const push = (p?: string) => { if (p && !seen.has(p)) { seen.add(p); unique.push(p) } }
  push(req.focus)
  for (const p of req.paths) push(p)
  if (!name || [...name].length > 32 || !unique.length) return state
  const focus = unique[0]

  let target = state.groups.find((g) => g.name === name)
  let nextState = state
  if (target) {
    const color = req.color !== undefined && valid(name, req.color) ? req.color : target.color
    if (color !== target.color) {
      target = {...target, color}
      nextState = replace(nextState, target)
    }
  } else {
    if (!id || state.groups.some((g) => g.id === id)) return state
    target = emptyGroup(state.root, id, name, pickColor(state.groups, req.color))
    nextState = {...nextState, groups: [...nextState.groups, target]}
  }

  let walk = req.replace ? (req.include_pinned ? restoreWalk(state.root) : closeUnpinned(target.walk)) : target.walk
  const incomingHops = req.hops ?? []
  const placed = new Set(walk.items.map((c) => c.path))

  for (const p of unique) {
    let from: string | undefined
    let reverse = false
    for (const h of incomingHops) {
      if (h.to === p && placed.has(h.from)) { from = h.from; reverse = false; break }
      if (h.from === p && placed.has(h.to)) { from = h.to; reverse = true; break }
    }
    if (!from && p !== focus && placed.has(focus)) from = focus
    walk = openCard(walk, p, from, (items, src) => place(items, src, size.w, size.h), reverse)
    placed.add(p)
  }

  const hopKey = (e: WalkState['hops'][number]) => JSON.stringify([e.from, e.to])
  const hopSeen = new Set(walk.hops.map(hopKey))
  const hops = walk.hops.slice()
  for (const h of incomingHops) {
    if (h.from === h.to || !placed.has(h.from) || !placed.has(h.to)) continue
    const k = hopKey(h)
    if (!hopSeen.has(k)) { hopSeen.add(k); hops.push(h) }
  }

  const history = walk.history.slice(0, walk.index + 1)
  if (history.at(-1) !== focus) history.push(focus)
  const recent = history.slice(-200)
  walk = {...walk, hops, history: recent, index: recent.length - 1, jump: {to: focus, fit: true}}
  return {...replace(nextState, {...target, walk}), selected: target.id}
}

export function applyWorkspaceAction(state: GroupState, id: string, act: WorkspaceActionRequest, size: {w: number; h: number}): GroupState {
  const action = (act.action || 'open').trim()
  const name = (act.name || '').trim()
  const findTarget = () => (name ? state.groups.find((g) => g.name === name) : current(state))

  switch (action) {
    case 'open':
      return openGroup(state, id, {
        name, color: act.color, focus: act.focus, paths: act.paths ?? [],
        hops: act.hops, replace: act.replace, include_pinned: act.include_pinned,
      }, size)
    case 'select': {
      const target = name ? state.groups.find((g) => g.name === name) : undefined
      return target ? selectGroup(state, target.id) : state
    }
    case 'close_notes': {
      const target = findTarget()
      const drop = new Set(act.paths ?? [])
      if (!target || !drop.size) return state
      const walk = closeCards(target.walk, drop)
      return walk === target.walk ? state : replace(state, {...target, walk})
    }
    case 'close_unpinned': {
      const target = findTarget()
      if (!target) return state
      const walk = closeUnpinned(target.walk)
      return walk === target.walk ? state : replace(state, {...target, walk})
    }
    case 'rename': {
      const target = name ? state.groups.find((g) => g.name === name) : undefined
      const nextName = (act.new_name || '').trim()
      if (!target || !nextName) return state
      return editGroup(state, target.id, nextName, act.color ?? target.color)
    }
    case 'delete': {
      const target = name ? state.groups.find((g) => g.name === name) : undefined
      return target ? removeGroup(state, target.id) : state
    }
    default:
      return state
  }
}

export function relocate(state: GroupState, from: string, to: string): GroupState {
  const map = (p: string) => (p === from || p.startsWith(from + '/') ? (to ? to + p.slice(from.length) : '') : p)
  return {
    ...state,
    groups: state.groups.map((group) => {
      const scope = {...group.scope, folder: map(group.scope.folder), trail: group.scope.trail.map((t) => ({...t, path: map(t.path), folder: map(t.folder)})).filter((t) => t.path)}
      const w = group.walk
      if (!to) return {...group, scope, walk: closeCards(w, new Set([from]))}
      const movedSet = new Set(w.items.filter((c) => map(c.path) !== c.path).map((c) => map(c.path)))
      const existing = new Set(w.items.filter((c) => map(c.path) === c.path).map((c) => c.path))
      const seen = new Set<string>(), items: Card[] = []
      for (const c of w.items) {
        const nextPath = map(c.path)
        if (!nextPath || seen.has(nextPath) || (nextPath !== c.path && movedSet.has(nextPath) && existing.has(nextPath))) continue
        seen.add(nextPath); items.push(nextPath === c.path ? c : {...c, path: nextPath})
      }
      const history = w.history.map(map).filter((p) => seen.has(p))
      if (items.length && !history.length) history.push(items.at(-1)!.path)
      const index = items.length ? Math.min(history.length - 1, Math.max(0, w.history.slice(0, w.index + 1).map(map).filter((p) => seen.has(p)).length - 1)) : -1
      const hopSeen = new Set<string>()
      const hops = w.hops.map((h) => ({from: map(h.from), to: map(h.to)})).filter((h) => {
        const k = h.from + '\0' + h.to
        if (h.from === h.to || !seen.has(h.from) || !seen.has(h.to) || hopSeen.has(k)) return false
        hopSeen.add(k); return true
      })
      // Stack IDs stay stable across renames, even when their original path changes.
      return {...group, scope, walk: {...w, items: dissolveSoloTabs(items), history, index, hops, jump: null}}
    }),
  }
}
