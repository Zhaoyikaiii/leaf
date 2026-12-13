import {bounds, place} from './boardGeometry'
import {closeCards, openCard, restoreLayout, restoreWalk, show, walkFields, type Card, type WalkState} from './walkState'

interface Filters { folder: string; query: string; kind: string; relation: string; connected: boolean }
export interface Scope extends Filters { trail: (Filters & {path: string})[] }
export interface Group { id: string; name: string; color: number; walk: WalkState; scope: Scope; dockCollapsed: boolean }
export interface GroupState { root: string; selected: string; groups: Group[] }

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
    const c = cards[0]
    return openCard(target, c.path, undefined, (items) => ({...show(c), ...place(items, undefined, c.w, c.h)}))
  }
  const existing = new Set(target.items.map((c) => c.path)), additions = cards.filter((c) => !existing.has(c.path))
  const box = bounds(additions), slot = place(target.items, undefined, box.w, box.h)
  const items = target.items.map((c) => (paths.has(c.path) ? show(c) : c))
  for (const c of additions) items.push({...show(c), x: c.x + (slot.x - box.x), y: c.y + (slot.y - box.y)})
  const hops = target.hops.slice(), key = (e: WalkState['hops'][number]) => JSON.stringify([e.from, e.to]), seen = new Set(hops.map(key))
  for (const e of source.hops) if (paths.has(e.from) && paths.has(e.to) && !seen.has(key(e))) { hops.push(e); seen.add(key(e)) }
  const active = source.history[source.index], to = paths.has(active) ? active : cards.at(-1)!.path
  const history = target.history.slice(0, target.index + 1)
  for (const c of additions) if (c.path !== to) history.push(c.path)
  if (history.at(-1) !== to) history.push(to)
  const recent = history.slice(-200)
  return {...target, items, hops, history: recent, index: recent.length - 1, jump: {to, fit: true}}
}

export function transfer(state: GroupState, paths: string[], targetId: string, copy: boolean): GroupState {
  const source = current(state), target = state.groups.find((g) => g.id === targetId)
  if (!target || source === target || !paths.length) return state
  const selected = new Set(paths), cards = source.walk.items.filter((c) => selected.has(c.path))
  if (cards.length !== selected.size) return state
  const walk = mergeCards(source.walk, target.walk, cards, selected)
  return {...state, groups: state.groups.map((g) => (g === target ? {...g, walk} : g === source && !copy ? {...g, walk: closeCards(g.walk, selected)} : g)), selected: targetId}
}

export function createGroup(state: GroupState, id: string, name: string, color: number, paths: string[] = [], copy = false): GroupState {
  name = name.trim()
  if (!id || !valid(name, color) || state.groups.some((g) => g.id === id || g.name === name)) return state
  const next = {...state, groups: [...state.groups, emptyGroup(state.root, id, name, color)]}
  if (!paths.length) return {...next, selected: id}
  const moved = transfer(next, paths, id, copy)
  return moved === next ? state : moved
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
      return {...group, scope, walk: {...w, items, history, index, hops, jump: null}}
    }),
  }
}
