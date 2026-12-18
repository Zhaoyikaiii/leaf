export interface Rect {
  x: number
  y: number
  w: number
  h: number
}

const gapX = 72, gapY = 36
const tileGap = 16, wireGapX = 56, wireGapY = 40
export const noteSize = {minW: 276, maxW: 1440, minH: 224, maxH: 1600}

function track(length: number, count: number, gap: number, min: number, max: number) {
  const size = Math.max(min, Math.min(max, Math.floor((length - gap * (count - 1)) / count)))
  const span = count * size + gap * (count - 1)
  return {size, span, at: (i: number) => Math.round(-span / 2) + i * (size + gap)}
}

export type TileHop = readonly [from: number, to: number]

function hopColumns(count: number, hops: readonly TileHop[], width: number) {
  const gridCols = Math.ceil(Math.sqrt(count))
  const limit = Math.max(gridCols, Math.floor((width + wireGapX) / (noteSize.minW + wireGapX)))
  const neighbors = Array.from({length: count}, (): number[] => [])
  const targets = new Set<number>()
  for (const [from, to] of hops) {
    neighbors[from].push(to)
    neighbors[to].push(from)
    targets.add(to)
  }
  // Start at sources, then traverse both ways so even a back edge spans at most one column.
  const pending = new Set(neighbors.keys())
  const isolated = [...pending].filter(i => !neighbors[i].length)
  for (const i of isolated) pending.delete(i)
  let layer = [...pending].filter(i => !targets.has(i))
  const columns: number[][] = []
  while (pending.size) {
    // A component without a source starts at its first visible card.
    if (!layer.length) layer = [pending.values().next().value!]
    for (const i of layer) pending.delete(i)
    for (let depth = 0; layer.length; depth++) {
      // Fold long chains back at the edge so consecutive notes stay adjacent.
      const offset = depth % limit
      const col = Math.floor(depth / limit) % 2 ? limit - 1 - offset : offset
      const column = columns[col] ??= []
      const next: number[] = []
      for (const i of layer) {
        column.push(i)
        for (const j of neighbors[i]) if (pending.delete(j)) next.push(j)
      }
      layer = next
    }
  }
  for (const i of isolated) {
    if (columns.length < gridCols) columns.push([i])
    else columns.reduce((a, b) => a.length <= b.length ? a : b).push(i)
  }
  return columns
}

export function tile(count: number, width: number, height: number, hops: readonly TileHop[] = []): Rect[] {
  if (!count) return []
  const {minW, maxW, minH, maxH} = noteSize
  const rects: Rect[] = []
  if (hops.length) {
    const columns = hopColumns(count, hops, width)
    const x = track(width, columns.length, wireGapX, minW, maxW)
    columns.forEach((column, c) => {
      const y = track(height, column.length, wireGapY, minH, maxH)
      column.forEach((i, r) => { rects[i] = {x: x.at(c), y: y.at(r), w: x.size, h: y.size} })
    })
    return rects
  }

  const cols = count === 3 && width >= 960 && width > height * 1.3 ? 3 : Math.ceil(Math.sqrt(count))
  const rows = Math.ceil(count / cols)
  const grid = track(width, cols, tileGap, minW, maxW)
  const y = track(height, rows, tileGap, minH, maxH)
  for (let r = 0; r < rows; r++) {
    const inRow = Math.min(cols, count - r * cols)
    const x = inRow === cols ? grid : track(grid.span, inRow, tileGap, minW, maxW)
    for (let c = 0; c < inRow; c++) rects.push({x: x.at(c), y: y.at(r), w: x.size, h: y.size})
  }
  return rects
}

export function place(cards: readonly Rect[], source: Rect | undefined, w: number, h: number): Rect {
  const from = source ?? cards.at(-1)
  if (!from) return {x: -w / 2, y: -h / 2, w, h}
  const x = from.x + from.w + gapX, center = from.y + (from.h - h) / 2
  const blocked = cards
    .filter((c) => c.x + c.w + gapX > x && c.x < x + w + gapX)
    .map((c) => ({top: c.y - h - gapY, bottom: c.y + c.h + gapY}))
    .sort((a, b) => a.top - b.top)
  const below = blocked.reduce((y, {top, bottom}) => (top < y && y < bottom ? bottom : y), center)
  const above = blocked.reduceRight((y, {top, bottom}) => (top < y && y < bottom ? top : y), center)
  return {x, y: below - center <= center - above ? below : above, w, h}
}

export function connector(a: Rect, b: Rect, cards: readonly Rect[] = []): string {
  const ax = a.x + a.w / 2, ay = a.y + a.h / 2, bx = b.x + b.w / 2, by = b.y + b.h / 2
  const spaceX = Math.abs(bx - ax) - (a.w + b.w) / 2, spaceY = Math.abs(by - ay) - (a.h + b.h) / 2
  // Keep even the steepest branches inside the open gutter between tiled columns.
  if (spaceX === wireGapX || spaceX >= spaceY) {
    const start = bx >= ax ? a.x + a.w : a.x, end = bx >= ax ? b.x : b.x + b.w, mid = (start + end) / 2
    return `M ${start} ${ay} C ${mid} ${ay} ${mid} ${by} ${end} ${by}`
  }
  // A link that skips a sibling in the same column can use the gutter facing the board center.
  if (a.x === b.x && a.w === b.w && spaceY >= noteSize.minH &&
    cards.some(c => c.x === a.x && c.w === a.w && c.y > Math.min(a.y, b.y) && c.y < Math.max(a.y, b.y))) {
    const side = ax < 0 ? a.x + a.w : a.x, bend = side + (ax < 0 ? wireGapX : -wireGapX) / 2
    return `M ${side} ${ay} C ${bend} ${ay} ${bend} ${by} ${side} ${by}`
  }
  const start = by >= ay ? a.y + a.h : a.y, end = by >= ay ? b.y : b.y + b.h, mid = (start + end) / 2
  return `M ${ax} ${start} C ${ax} ${mid} ${bx} ${mid} ${bx} ${end}`
}

export function bounds(cards: readonly Rect[]): Rect {
  if (!cards.length) return {x: 0, y: 0, w: 0, h: 0}
  let x = Infinity, y = Infinity, right = -Infinity, bottom = -Infinity
  for (const c of cards) {
    x = Math.min(x, c.x); y = Math.min(y, c.y)
    right = Math.max(right, c.x + c.w); bottom = Math.max(bottom, c.y + c.h)
  }
  return {x, y, w: right - x, h: bottom - y}
}

export const canvasPoint = (camera: {x: number; y: number; zoom: number}, dx = 0, dy = 0) => ({
  x: (dx - camera.x) / camera.zoom,
  y: (dy - camera.y) / camera.zoom,
})
