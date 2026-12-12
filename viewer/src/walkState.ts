import type {Rect} from './boardGeometry'

export interface Placement {
  point?: {x: number; y: number}
  from?: string
  reverse?: boolean
}

export interface Card extends Rect {
  path: string
  pinned?: boolean
  minimized?: boolean
  originalSize?: {w: number; h: number}
}

export interface WalkState {
  root: string
  items: Card[]
  hops: {from: string; to: string}[]
  history: string[]
  index: number
  jump: {to: string; from?: string; fit?: boolean} | null
}

function blank(root: string): WalkState {
  return {root, items: [], hops: [], history: [], index: -1, jump: null}
}

export function splitCards(items: Card[]) {
  const docked = items.filter((c) => c.minimized)
  return {visible: docked.length ? items.filter((c) => !c.minimized) : items, docked}
}

function visit(state: WalkState, path: string): WalkState {
  if (state.history[state.index] === path) return state
  const history = [...state.history.slice(0, state.index + 1), path].slice(-200)
  return {...state, history, index: history.length - 1}
}

// Moving focus after a close or minimize should not add a visit or lose
// forward history. With the whole board docked, keep the cursor for restore.
function refocus(state: WalkState): WalkState {
  const visible = new Set(state.items.filter((c) => !c.minimized).map((c) => c.path))
  if (!visible.size) return {...state, jump: null}
  let index = state.index
  while (index >= 0 && !visible.has(state.history[index])) index--
  if (index < 0) index = state.history.findIndex((path) => visible.has(path))
  if (index >= 0) return {...state, index, jump: {to: state.history[index]}}
  // The only visible cards may predate the bounded visit history.
  const path = [...visible].at(-1)!
  const history = [...state.history, path].slice(-200)
  return {...state, history, index: history.length - 1, jump: {to: path}}
}

function validSize({w, h}: Pick<Rect, 'w' | 'h'>) {
  return Number.isFinite(w) && Number.isFinite(h) && w >= 240 && h >= 190
}

export function restoreLayout(root: string, {items, hops, history, index}: WalkState): WalkState | null {
  if (![items, hops, history].every(Array.isArray)) return null
  if (!items.length && !hops.length && !history.length && index === -1) return blank(root)
  const paths = new Set(items.map((c) => c.path))
  if (
    paths.size !== items.length ||
    !items.every(
      (c) =>
        typeof c.path === 'string' &&
        c.path &&
        Number.isFinite(c.x) &&
        Number.isFinite(c.y) &&
        validSize(c) &&
        (c.originalSize === undefined || validSize(c.originalSize)) &&
        (c.pinned === undefined || typeof c.pinned === 'boolean') &&
        (c.minimized === undefined || typeof c.minimized === 'boolean')
    ) ||
    !hops.every((e) => paths.has(e.from) && paths.has(e.to)) ||
    !history.every((p) => paths.has(p)) ||
    !Number.isInteger(index) ||
    index < 0 ||
    index >= history.length
  )
    return null
  return refocus({root, items, hops, history, index, jump: null})
}

export function restoreWalk(root: string, raw?: string | null): WalkState {
  if (!root || !raw) return blank(root)
  try {
    return restoreLayout(root, JSON.parse(raw)) ?? blank(root)
  } catch {
    return blank(root)
  }
}

// Only persist paths and layout, never note text or transient camera commands.
export const walkFields = [
  'items',
  'hops',
  'history',
  'index',
  'path',
  'x',
  'y',
  'w',
  'h',
  'pinned',
  'minimized',
  'originalSize',
  'from',
  'to',
]

export function saveWalk({items, hops, history, index}: WalkState) {
  return items.length ? JSON.stringify({items, hops, history, index}, walkFields) : null
}

export function show(card: Card): Card {
  if (!card.minimized) return card
  const {minimized, ...shown} = card
  return shown
}

function reveal(items: Card[], card: Card) {
  return card.minimized ? items.map((c) => (c === card ? show(c) : c)) : items
}

export function openCard(
  state: WalkState,
  path: string,
  from: string | undefined,
  create: (items: Card[], source?: Card) => Rect,
  reverse = false
): WalkState {
  if (!path) return state
  const source = from ? state.items.find((c) => c.path === from) : undefined
  const card = state.items.find((c) => c.path === path)
  const items = card ? reveal(state.items, card) : [...state.items, {...create(state.items, source), path}]
  let hops = state.hops
  if (source && source.path !== path) {
    const hop = reverse ? {from: path, to: source.path} : {from: source.path, to: path}
    if (!hops.some((e) => e.from === hop.from && e.to === hop.to)) hops = [...hops, hop]
  }
  // Reopening a docked entry ahead of the cursor is equivalent to moving
  // forward to it. Keep the rest of that branch available.
  const forward = card?.minimized ? state.history.indexOf(path, state.index + 1) : -1
  const next = forward < 0 ? visit(state, path) : {...state, index: forward}
  return {...next, items, hops, jump: {to: path, from: source?.path}}
}

export function minimize(state: WalkState, path?: string): WalkState {
  const target = (c: Card) => !c.minimized && (path === undefined || c.path === path)
  if (!state.items.some(target)) return state
  const items = state.items.map((c) => (target(c) ? {...c, minimized: true} : c))
  if (path === undefined) return {...state, items, jump: null}
  return state.history[state.index] === path ? refocus({...state, items}) : {...state, items}
}

export function restoreAll(state: WalkState): WalkState {
  if (!state.items.some((c) => c.minimized)) return state
  const items = state.items.map(show)
  return {...state, items, jump: {to: state.history[state.index], fit: true}}
}

export function togglePin(state: WalkState, path: string): WalkState {
  const card = state.items.find((c) => c.path === path)
  if (!card) return state
  const {pinned, ...rest} = card
  const next = pinned ? rest : {...rest, pinned: true}
  return {...state, items: state.items.map((c) => (c === card ? next : c))}
}

export function closeUnpinned(state: WalkState): WalkState {
  return closeCards(state, new Set(state.items.filter((c) => !c.pinned).map((c) => c.path)))
}

export function closeCard(state: WalkState, path: string): WalkState {
  return closeCards(state, new Set([path]))
}

export function closeCards(state: WalkState, paths: ReadonlySet<string>): WalkState {
  const keep = (path: string) => !paths.has(path)
  const items = state.items.filter((c) => keep(c.path))
  if (items.length === state.items.length) return state
  if (!items.length) return blank(state.root)
  const hops = state.hops.filter((e) => keep(e.from) && keep(e.to))
  const history = state.history.filter(keep)
  if (!history.length) history.push(items[items.length - 1].path)
  const index = Math.max(0, state.history.slice(0, state.index + 1).filter(keep).length - 1)
  const next = {...state, items, hops, history, index}
  return keep(state.history[state.index]) ? next : refocus(next)
}

export function step(state: WalkState, delta: number): WalkState {
  const index = state.index + delta
  const to = state.history[index]
  if (!to) return state
  const card = state.items.find((c) => c.path === to)!
  return {...state, items: reveal(state.items, card), index, jump: {to}}
}

export function activate(state: WalkState, path: string): WalkState {
  // Manual selection should not move the sheet out from under the pointer.
  if (state.history[state.index] === path || !state.items.some((c) => c.path === path && !c.minimized)) return state
  return {...visit(state, path), jump: null}
}

export function toggleSize(state: WalkState, path: string, width: number, height: number): WalkState {
  const card = state.items.find((c) => c.path === path)
  if (!card) return state
  const {originalSize, ...visible} = show(card)
  const {w, h} = originalSize ?? {w: width, h: height}
  // Use the current center so a move while expanded also moves the restored card.
  const resized: Card = {...visible, w, h, x: card.x + (card.w - w) / 2, y: card.y + (card.h - h) / 2}
  if (!originalSize) resized.originalSize = {w: card.w, h: card.h}
  const items = state.items.map((c) => (c === card ? resized : c))
  return {...visit(state, path), items, jump: {to: path}}
}

export function change(state: WalkState, path: string, {x, y, w, h}: Rect): WalkState {
  const i = state.items.findIndex((c) => c.path === path)
  const card = state.items[i]
  if (!card || (x === card.x && y === card.y && w === card.w && h === card.h)) return state
  const items = state.items.slice()
  items[i] = {...card, x, y, w, h}
  if (w !== card.w || h !== card.h) delete items[i].originalSize
  return {...state, items}
}
