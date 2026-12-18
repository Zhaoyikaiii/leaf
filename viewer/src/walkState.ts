import {noteSize, tile, type Rect, type TileHop} from './boardGeometry.ts'

export interface Placement { point?: {x: number; y: number}; from?: string; reverse?: boolean }
export interface Card extends Rect { path: string; pinned?: boolean; minimized?: boolean; lockedSize?: boolean; originalSize?: {w: number; h: number} }
export interface WalkState {
  root: string; items: Card[]; hops: {from: string; to: string}[]
  history: string[]; index: number; jump: {to: string; fit?: boolean; tiled?: boolean} | null
}

const blank = (root: string): WalkState => ({root, items: [], hops: [], history: [], index: -1, jump: null})

export function splitCards(items: Card[]) {
  const docked = items.filter((c) => c.minimized)
  return {visible: docked.length ? items.filter((c) => !c.minimized) : items, docked}
}

function visit(state: WalkState, path: string, restoring = false): WalkState {
  const forward = restoring ? state.history.indexOf(path, state.index + 1) : -1
  if (forward >= 0) return {...state, index: forward}
  if (state.history[state.index] === path) return state
  const history = [...state.history.slice(0, state.index + 1), path].slice(-200)
  return {...state, history, index: history.length - 1}
}

function refocus(state: WalkState): WalkState {
  const visible = new Set(state.items.filter((c) => !c.minimized).map((c) => c.path))
  if (!visible.size) return {...state, jump: null}
  let index = state.index
  while (index >= 0 && !visible.has(state.history[index])) index--
  if (index < 0) index = state.history.findIndex((p) => visible.has(p))
  if (index >= 0) return {...state, index, jump: {to: state.history[index]}}
  const path = [...visible].at(-1)!, history = [...state.history, path].slice(-200)
  return {...state, history, index: history.length - 1, jump: {to: path}}
}

const validSize = ({w, h}: Pick<Rect, 'w' | 'h'>) => Number.isFinite(w) && Number.isFinite(h) && w >= 240 && h >= 190

export function restoreLayout(root: string, {items, hops, history, index}: WalkState): WalkState | null {
  if (![items, hops, history].every(Array.isArray)) return null
  if (!items.length && !hops.length && !history.length && index === -1) return blank(root)
  const paths = new Set(items.map((c) => c.path))
  if (
    paths.size !== items.length ||
    !items.every((c) =>
      typeof c.path === 'string' && c.path && Number.isFinite(c.x) && Number.isFinite(c.y) && validSize(c) &&
      (c.originalSize === undefined || validSize(c.originalSize)) &&
      (c.lockedSize === undefined || typeof c.lockedSize === 'boolean') &&
      (c.pinned === undefined || typeof c.pinned === 'boolean') &&
      (c.minimized === undefined || typeof c.minimized === 'boolean')
    ) ||
    !hops.every((e) => paths.has(e.from) && paths.has(e.to)) ||
    !history.every((p) => paths.has(p)) ||
    !Number.isInteger(index) || index < 0 || index >= history.length
  ) return null
  return refocus({root, items, hops, history, index, jump: null})
}

export function restoreWalk(root: string, raw?: string | null): WalkState {
  if (!root || !raw) return blank(root)
  try { return restoreLayout(root, JSON.parse(raw)) ?? blank(root) } catch { return blank(root) }
}

export const walkFields = ['items', 'hops', 'history', 'index', 'path', 'x', 'y', 'w', 'h', 'pinned', 'minimized', 'lockedSize', 'originalSize', 'from', 'to']
export const saveWalk = ({items, hops, history, index}: WalkState) => (items.length ? JSON.stringify({items, hops, history, index}, walkFields) : null)

export function show(card: Card): Card {
  if (!card.minimized) return card
  const {minimized, ...shown} = card
  return shown
}
const reveal = (items: Card[], card: Card) => (card.minimized ? items.map((c) => (c === card ? show(c) : c)) : items)

export function openCard(state: WalkState, path: string, from: string | undefined, create: (items: Card[], source?: Card) => Rect, reverse = false): WalkState {
  if (!path) return state
  const source = from ? state.items.find((c) => c.path === from) : undefined, card = state.items.find((c) => c.path === path)
  const items = card ? reveal(state.items, card) : [...state.items, {...create(state.items, source), path}]
  let hops = state.hops
  if (source && source.path !== path) {
    const hop = reverse ? {from: path, to: source.path} : {from: source.path, to: path}
    if (!hops.some((e) => e.from === hop.from && e.to === hop.to)) hops = [...hops, hop]
  }
  return {...visit(state, path, card?.minimized), items, hops, jump: null}
}

export function locateCard(state: WalkState, path: string): WalkState {
  const card = state.items.find((c) => c.path === path)!
  return {...visit(state, path, card.minimized), items: reveal(state.items, card), jump: {to: path}}
}

export function minimize(state: WalkState, path?: string): WalkState {
  const target = (c: Card) => !c.minimized && (path === undefined || c.path === path)
  if (!state.items.some(target)) return state
  const items = state.items.map((c) => (target(c) ? {...c, minimized: true} : c))
  return path === undefined ? {...state, items, jump: null} : state.history[state.index] === path ? refocus({...state, items}) : {...state, items}
}

export const restoreAll = (state: WalkState): WalkState =>
  state.items.some((c) => c.minimized) ? {...state, items: state.items.map(show), jump: {to: state.history[state.index], fit: true}} : state

function toggleFlag(state: WalkState, path: string, flag: 'pinned' | 'lockedSize'): WalkState {
  const card = state.items.find((c) => c.path === path)
  if (!card) return state
  const next = {...card}
  if (next[flag]) delete next[flag]
  else next[flag] = true
  return {...state, items: state.items.map((c) => (c === card ? next : c))}
}

export const togglePin = (state: WalkState, path: string) => toggleFlag(state, path, 'pinned')
export const toggleSizeLock = (state: WalkState, path: string) => toggleFlag(state, path, 'lockedSize')

export const closeUnpinned = (state: WalkState): WalkState => closeCards(state, new Set(state.items.filter((c) => !c.pinned).map((c) => c.path)))
export const closeCard = (state: WalkState, path: string): WalkState => closeCards(state, new Set([path]))

export function closeCards(state: WalkState, paths: ReadonlySet<string>): WalkState {
  const keep = (p: string) => !paths.has(p), items = state.items.filter((c) => keep(c.path))
  if (items.length === state.items.length) return state
  if (!items.length) return blank(state.root)
  const hops = state.hops.filter((e) => keep(e.from) && keep(e.to)), history = state.history.filter(keep)
  if (!history.length) history.push(items[items.length - 1].path)
  const next = {...state, items, hops, history, index: Math.max(0, state.history.slice(0, state.index + 1).filter(keep).length - 1)}
  return keep(state.history[state.index]) ? next : refocus(next)
}

export function step(state: WalkState, delta: number): WalkState {
  const index = state.index + delta, to = state.history[index]
  return to ? {...state, items: reveal(state.items, state.items.find((c) => c.path === to)!), index, jump: {to}} : state
}

export const activate = (state: WalkState, path: string): WalkState =>
  state.history[state.index] === path || !state.items.some((c) => c.path === path && !c.minimized) ? state : {...visit(state, path), jump: null}

export function toggleSize(state: WalkState, path: string, width: number, height: number): WalkState {
  const card = state.items.find((c) => c.path === path)
  if (!card) return state
  const {originalSize, lockedSize, ...visible} = show(card)
  const {w, h} = originalSize ?? {w: Math.max(noteSize.minW, width), h: Math.max(noteSize.minH, height)}
  const resized: Card = {...visible, w, h, x: card.x + (card.w - w) / 2, y: card.y + (card.h - h) / 2}
  if (!originalSize) resized.originalSize = {w: card.w, h: card.h}
  return {...visit(state, path), items: state.items.map((c) => (c === card ? resized : c)), jump: {to: path}}
}

export function change(state: WalkState, path: string, {x, y, w, h}: Rect): WalkState {
  const i = state.items.findIndex((c) => c.path === path), card = state.items[i]
  if (!card || (x === card.x && y === card.y && w === card.w && h === card.h)) return state
  const items = state.items.slice()
  items[i] = {...card, x, y, w, h}
  if (w !== card.w || h !== card.h) {
    items[i].lockedSize = true
    delete items[i].originalSize
  }
  return {...state, items}
}

export function tileCards(state: WalkState, width: number, height: number): WalkState {
  const index = new Map<string, number>()
  const lockedSizes: (Card | undefined)[] = []
  for (const card of state.items) {
    if (card.minimized) continue
    index.set(card.path, index.size)
    lockedSizes.push(card.lockedSize ? card : undefined)
  }
  if (!index.size) return state
  const hops: TileHop[] = []
  for (const {from, to} of state.hops) {
    const a = index.get(from), b = index.get(to)
    if (a !== undefined && b !== undefined && a !== b) hops.push([a, b])
  }
  const to = state.history[state.index]
  const rects = tile(index.size, width, height, hops, lockedSizes, index.get(to))
  const allLocked = lockedSizes.every(Boolean)
  const items = state.items.map((card) => {
    const i = index.get(card.path)
    if (i === undefined) return card
    const {originalSize, ...rest} = card
    // A peer stretched by the all-locked layout no longer has a manually chosen size.
    if (allLocked && card.path !== to) delete rest.lockedSize
    return {...rest, ...rects[i]}
  })
  return {...state, items, jump: {to, fit: true, tiled: true}}
}
