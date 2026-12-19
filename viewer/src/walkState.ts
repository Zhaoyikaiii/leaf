import {noteSize, tile, type Rect, type TileHop} from './boardGeometry.ts'

export interface Placement { point?: {x: number; y: number}; from?: string; reverse?: boolean }
export interface Card extends Rect {
  path: string; pinned?: boolean; minimized?: boolean
  lockedSize?: boolean; originalSize?: {w: number; h: number}
  tabGroup?: string; tabHost?: boolean
}
export interface WalkState {
  root: string; items: Card[]; hops: {from: string; to: string}[]
  history: string[]; index: number; jump: {to: string; fit?: boolean; tiled?: boolean} | null
}

const blank = (root: string): WalkState => ({root, items: [], hops: [], history: [], index: -1, jump: null})

export function splitCards(items: Card[]) {
  const docked = items.filter((c) => c.minimized)
  return {visible: docked.length ? items.filter((c) => !c.minimized) : items, docked}
}

const sameStack = (a: Card, b: Card) => a.path === b.path || (!!a.tabGroup && a.tabGroup === b.tabGroup)

export function tabPeers(items: Card[], card: Card): Card[] {
  return card.tabGroup ? items.filter(c => !c.minimized && sameStack(c, card)) : [card]
}

function recentTab({history, index}: WalkState, tabs: Card[]) {
  if (tabs.length < 2) return tabs.at(0)
  const paths = new Map(tabs.map(c => [c.path, c]))
  for (let i = index; i >= 0; i--) if (paths.has(history[i])) return paths.get(history[i])
  for (let i = index + 1; i < history.length; i++) if (paths.has(history[i])) return paths.get(history[i])
  return tabs.at(-1)
}

export function activeTabFor(state: WalkState, groupId: string): Card | undefined {
  return recentTab(state, state.items.filter(c => !c.minimized && c.tabGroup === groupId))
}

// Keep note-level history and links intact. Drawing, camera framing and tiling
// share one projection of those paths onto the visible canvas rectangles.
export function canvasLayout(state: WalkState) {
  const stacks = new Map<string, Card[]>()
  for (const card of state.items) {
    const key = card.tabGroup ? 'group:' + card.tabGroup : 'note:' + card.path
    const peers = stacks.get(key)
    if (peers) peers.push(card)
    else stacks.set(key, [card])
  }
  const visible: Card[] = [], representatives = new Map<string, string>()
  const sheets = Array.from(stacks, ([key, tabs]) => {
    const card = recentTab(state, tabs)!
    if (!card.minimized) {
      visible.push(card)
      for (const tab of tabs) representatives.set(tab.path, card.path)
    }
    // Preserve the reader when enabling/disabling a solo host. A detached
    // origin may still share its path with an existing stack's original ID.
    const initialKey = 'group:tabs:' + card.path
    return {card, tabs, key: !card.tabGroup && !stacks.has(initialKey) ? initialKey : key}
  })
  const seen = new Set<string>(), canvasHops: WalkState['hops'] = []
  for (const hop of state.hops) {
    const from = representatives.get(hop.from), to = representatives.get(hop.to)
    if (!from || !to || from === to) continue
    const key = JSON.stringify([from, to])
    if (!seen.has(key)) { seen.add(key); canvasHops.push({from, to}) }
  }
  return {sheets, visible, canvasHops, docked: state.items.filter(c => c.minimized)}
}

// The originating path may be detached, renamed or reopened while its stack lives on.
export function newTabGroup(items: Card[], path: string) {
  const used = new Set(items.map(c => c.tabGroup)), base = 'tabs:' + path
  let id = base
  for (let i = 2; used.has(id); i++) id = base + ':' + i
  return id
}

export function dissolveSoloTabs(items: Card[]) {
  const counts = new Map<string, number>()
  for (const {tabGroup} of items) if (tabGroup) counts.set(tabGroup, (counts.get(tabGroup) ?? 0) + 1)
  return items.map(card => {
    if (!card.tabGroup || card.tabHost || counts.get(card.tabGroup) !== 1) return card
    const {tabGroup, ...single} = card
    return single
  })
}

function inStack(card: Pick<Card, 'path' | 'pinned'>, target: Card, tabGroup: string): Card {
  const {x, y, w, h} = target
  const next: Card = {path: card.path, x, y, w, h, tabGroup}
  if (card.pinned !== undefined) next.pinned = card.pinned
  if (target.minimized) next.minimized = true
  if (target.lockedSize) next.lockedSize = true
  if (target.originalSize) next.originalSize = target.originalSize
  if (target.tabHost) next.tabHost = true
  return next
}

export function toggleTabHost(state: WalkState, path: string): WalkState {
  const card = state.items.find(c => c.path === path)
  if (!card) return state
  const group = card.tabGroup || newTabGroup(state.items, path)
  const items = state.items.map(c => {
    if (!card.tabHost && sameStack(c, card)) return {...c, tabGroup: group, tabHost: true}
    if (!c.tabHost) return c
    const {tabHost, ...rest} = c
    return rest
  })
  return {...state, items: dissolveSoloTabs(items)}
}

export function mergeIntoTabs(state: WalkState, targetPath: string, sourcePaths?: string[]): WalkState {
  const target = state.items.find(c => c.path === targetPath)
  if (!target || target.minimized) return state
  const paths = sourcePaths && new Set(sourcePaths)
  const include = (c: Card) => !c.minimized && !sameStack(c, target) && (paths ? paths.has(c.path) : !c.pinned)
  if (!state.items.some(include)) return state
  const group = target.tabGroup || newTabGroup(state.items, targetPath)
  const items = state.items.map(c => c === target || include(c) ? inStack(c, target, group) : c)
  return {...visit(state, targetPath), items: dissolveSoloTabs(items), jump: null}
}

export function detachTab(state: WalkState, path: string, placeRect: (items: Card[], source: Card) => Rect): WalkState {
  const card = state.items.find(c => c.path === path)
  if (!card?.tabGroup) return state
  const {tabGroup, tabHost, ...single} = show(card)
  const {x, y, w, h} = placeRect(state.items.filter(c => c !== card), card)
  const items = state.items.map(c => c === card ? {...single, x, y, w, h} : c)
  return {...state, items: dissolveSoloTabs(items), jump: null}
}

export function switchTab(state: WalkState, path: string): WalkState {
  const card = state.items.find(c => c.path === path)
  if (!card) return state
  return {...visit(state, path, card.minimized), items: reveal(state.items, card), jump: null}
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
      (c.tabGroup === undefined || (typeof c.tabGroup === 'string' && !!c.tabGroup.trim())) &&
      (c.tabHost === undefined || (typeof c.tabHost === 'boolean' && (!c.tabHost || !!c.tabGroup))) &&
      (c.minimized === undefined || typeof c.minimized === 'boolean')
    ) ||
    !hops.every((e) => paths.has(e.from) && paths.has(e.to)) ||
    !history.every((p) => paths.has(p)) ||
    !Number.isInteger(index) || index < 0 || index >= history.length
  ) return null
  const hosts = new Set(items.filter(c => c.tabHost).map(c => c.tabGroup))
  if (hosts.size > 1) return null
  const stacks = new Map<string, Card>()
  items = items.map(c => {
    if (!c.tabGroup) return c
    const first = stacks.get(c.tabGroup)
    if (first) return inStack(c, first, c.tabGroup)
    const card = hosts.has(c.tabGroup) ? {...c, tabHost: true} : c
    stacks.set(c.tabGroup, card)
    return card
  })
  return refocus({root, items: dissolveSoloTabs(items), hops, history, index, jump: null})
}

export function restoreWalk(root: string, raw?: string | null): WalkState {
  if (!root || !raw) return blank(root)
  try { return restoreLayout(root, JSON.parse(raw)) ?? blank(root) } catch { return blank(root) }
}

export const walkFields = ['items', 'hops', 'history', 'index', 'path', 'x', 'y', 'w', 'h', 'pinned', 'minimized', 'lockedSize', 'originalSize', 'tabGroup', 'tabHost', 'from', 'to']
export const saveWalk = ({items, hops, history, index}: WalkState) => (items.length ? JSON.stringify({items, hops, history, index}, walkFields) : null)

export function show(card: Card): Card {
  if (!card.minimized) return card
  const {minimized, ...shown} = card
  return shown
}
const reveal = (items: Card[], card: Card) => (card.minimized ? items.map(c => sameStack(c, card) ? show(c) : c) : items)

export function openCard(state: WalkState, path: string, from: string | undefined, create: (items: Card[], source?: Card) => Rect, reverse = false, atPoint = false): WalkState {
  if (!path) return state
  const source = from ? state.items.find((c) => c.path === from) : undefined, card = state.items.find((c) => c.path === path)
  let items = state.items
  if (card) items = reveal(items, card)
  else {
    const host = !atPoint && from !== path && items.find(c => c.tabHost && !c.minimized)
    const next = host && host.tabGroup ? inStack({path}, host, host.tabGroup) : {...create(items, source), path}
    items = [...items, next]
  }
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
  const card = state.items.find(c => c.path === path)
  const target = (c: Card) => !c.minimized && (path === undefined || (!!card && sameStack(c, card)))
  if (!state.items.some(target)) return state
  const items = state.items.map((c) => (target(c) ? {...c, minimized: true} : c))
  if (path === undefined) return {...state, items, jump: null}
  return items.find(c => c.path === state.history[state.index])?.minimized ? refocus({...state, items}) : {...state, items}
}

export const restoreAll = (state: WalkState): WalkState =>
  state.items.some((c) => c.minimized) ? {...state, items: state.items.map(show), jump: {to: state.history[state.index], fit: true}} : state

function toggleFlag(state: WalkState, path: string, flag: 'pinned' | 'lockedSize'): WalkState {
  const card = state.items.find((c) => c.path === path)
  if (!card) return state
  const items = state.items.map(c => {
    if (flag === 'pinned' ? c !== card : !sameStack(c, card)) return c
    const next = {...c}
    if (card[flag]) delete next[flag]
    else next[flag] = true
    return next
  })
  return {...state, items}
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
  const next = {...state, items: dissolveSoloTabs(items), hops, history, index: Math.max(0, state.history.slice(0, state.index + 1).filter(keep).length - 1)}
  const current = state.history[state.index]
  // The selected tab of a background stack can also be closed from its strip.
  const closed = state.items.find(c => paths.has(c.path) && (paths.size === 1 || c.path === current))
  if (closed?.tabGroup && !closed.minimized && activeTabFor(state, closed.tabGroup) === closed) {
    const peers = tabPeers(state.items, closed), i = peers.indexOf(closed)
    const adjacent = peers.slice(i + 1).find(c => keep(c.path)) ?? peers.slice(0, i).reverse().find(c => keep(c.path))
    if (adjacent) return switchTab(next, adjacent.path)
  }
  return keep(current) ? next : refocus(next)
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
  const items = state.items.map(c => {
    if (c === card) return resized
    return card.tabGroup && sameStack(c, card) ? inStack(c, resized, card.tabGroup) : c
  })
  return {...visit(state, path), items, jump: {to: path}}
}

export function change(state: WalkState, path: string, {x, y, w, h}: Rect): WalkState {
  const card = state.items.find(c => c.path === path)
  if (!card || (x === card.x && y === card.y && w === card.w && h === card.h)) return state
  const items = state.items.map(c => {
    if (!sameStack(c, card)) return c
    const next = {...c, x, y, w, h}
    if (w !== card.w || h !== card.h) {
      next.lockedSize = true
      delete next.originalSize
    }
    return next
  })
  return {...state, items}
}

export function tileCards(state: WalkState, width: number, height: number): WalkState {
  const {sheets, canvasHops} = canvasLayout(state)
  const index = new Map<string, number>()
  const lockedSizes: (Card | undefined)[] = []
  for (const {card, tabs} of sheets) {
    if (card.minimized) continue
    for (const tab of tabs) index.set(tab.path, lockedSizes.length)
    lockedSizes.push(card.lockedSize ? card : undefined)
  }
  if (!index.size) return state
  const hops: TileHop[] = canvasHops.map(({from, to}) => [index.get(from)!, index.get(to)!])
  const to = state.history[state.index], active = index.get(to)
  const rects = tile(lockedSizes.length, width, height, hops, lockedSizes, active)
  const allLocked = lockedSizes.every(Boolean)
  const items = state.items.map((card) => {
    const i = index.get(card.path)
    if (i === undefined) return card
    const {originalSize, ...rest} = card
    // A solo locked card or a peer stretched by an all-locked layout no longer keeps a manual size lock.
    if (allLocked && (lockedSizes.length === 1 || i !== active)) delete rest.lockedSize
    return {...rest, ...rects[i]}
  })
  return {...state, items, jump: {to, fit: true, tiled: true}}
}

export function resizeFocused(state: WalkState, path: string, width: number, height: number, delta: 1 | -1): WalkState {
  const {sheets} = canvasLayout(state)
  const visible = sheets.filter(s => !s.card.minimized)
  if (!visible.length) return state
  const activeSheet = visible.find(s => s.tabs.some(t => t.path === path)) || visible[0]
  const activePath = activeSheet.tabs.some(t => t.path === path) ? path : activeSheet.card.path

  const W = Math.max(320, Math.round(width))
  const H = Math.max(240, Math.round(height))
  const GAP = 14
  const rectBySheet = new Map<string, Rect>()

  if (visible.length === 1) {
    const cur = Math.max(0.35, Math.min(1, activeSheet.card.w / W))
    const next = delta > 0
      ? (cur >= 0.85 ? 1 : Math.min(1, cur + 0.16))
      : Math.max(0.38, cur - 0.16)
    const w = next >= 0.99 ? W : Math.round(W * next)
    const h = next >= 0.99 ? H : Math.round(Math.max(280, Math.min(H, H * Math.min(1, next + 0.08))))
    rectBySheet.set(activeSheet.card.path, {
      x: Math.round((W - w) / 2),
      y: Math.round((H - h) / 2),
      w,
      h,
    })
  } else {
    const others = visible
      .filter(s => s !== activeSheet)
      .sort((a, b) => a.card.y - b.card.y || a.card.x - b.card.x)
    const minX = Math.min(...visible.map(s => s.card.x))
    const maxX = Math.max(...visible.map(s => s.card.x + s.card.w))
    const activeCenter = activeSheet.card.x + activeSheet.card.w / 2
    const onRight = activeCenter > (minX + maxX) / 2 + 24

    const cur = Math.max(0.28, Math.min(1, activeSheet.card.w / W))
    const next = delta > 0
      ? (cur >= 0.82 ? 1 : Math.min(1, cur + 0.16))
      : (cur <= 0.36 ? 0.28 : Math.max(0.28, cur - 0.16))

    const MIN_SIBLING_W = 140
    const rawActiveW = Math.round((W - GAP) * next)
    const rawRemW = W - rawActiveW - GAP
    const fillCanvas = next >= 0.99 || (delta > 0 && rawRemW < MIN_SIBLING_W)

    if (fillCanvas) {
      rectBySheet.set(activeSheet.card.path, {x: 0, y: 0, w: W, h: H})
      const tuckW = Math.min(180, Math.max(120, Math.round(W * 0.18)))
      const tuckX = onRight ? 0 : W - tuckW
      const rowH = Math.max(80, Math.floor((H - GAP * Math.max(0, others.length - 1)) / others.length))
      others.forEach((s, i) => {
        rectBySheet.set(s.card.path, {x: tuckX, y: i * (rowH + GAP), w: tuckW, h: rowH})
      })
    } else {
      const remW = Math.max(MIN_SIBLING_W, rawRemW)
      const activeW = Math.max(220, W - remW - GAP)
      const activeX = onRight ? remW + GAP : 0
      const sibX = onRight ? 0 : activeW + GAP
      rectBySheet.set(activeSheet.card.path, {x: activeX, y: 0, w: activeW, h: H})

      const cols = others.length >= 4 && remW >= 420 ? 2 : 1
      const rows = Math.ceil(others.length / cols)
      const colW = Math.floor((remW - GAP * (cols - 1)) / cols)
      const rowH = Math.max(100, Math.floor((H - GAP * Math.max(0, rows - 1)) / rows))
      others.forEach((s, i) => {
        const col = i % cols
        const row = Math.floor(i / cols)
        const isLastCol = col === cols - 1 || i === others.length - 1
        const isLastRow = row === rows - 1
        const w = isLastCol ? remW - col * (colW + GAP) : colW
        const h = isLastRow ? H - row * (rowH + GAP) : rowH
        rectBySheet.set(s.card.path, {x: sibX + col * (colW + GAP), y: row * (rowH + GAP), w, h})
      })
    }
  }

  const rectByPath = new Map<string, Rect>()
  for (const s of visible) {
    const r = rectBySheet.get(s.card.path)
    if (!r) continue
    for (const tab of s.tabs) rectByPath.set(tab.path, r)
  }
  const activeSet = new Set(activeSheet.tabs.map(t => t.path))
  const updated = state.items.map(card => {
    const r = rectByPath.get(card.path)
    if (!r) return card
    const {originalSize, lockedSize, ...rest} = card
    void originalSize
    void lockedSize
    return {...rest, ...r}
  })
  // Keep active sheet cards at the end so full-canvas expansion always renders cleanly on top.
  const ordered = [
    ...updated.filter(c => !activeSet.has(c.path)),
    ...updated.filter(c => activeSet.has(c.path)),
  ]
  return {...state, items: ordered, jump: {to: activePath, fit: true, tiled: true}}
}
