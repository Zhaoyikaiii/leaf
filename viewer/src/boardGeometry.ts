import type {Camera, Point} from './graphDrawing.ts'

export interface Rect {
  x: number
  y: number
  w: number
  h: number
}

const gapX = 72, gapY = 36
const tileGap = 16, wireGapX = 56, wireGapY = 40
export const noteSize = {minW: 276, maxW: 3200, minH: 224, maxH: 3200}

export function noteLimits(width: number, height: number) {
  return {...noteSize, maxW: Math.max(noteSize.maxW, Math.ceil(width)), maxH: Math.max(noteSize.maxH, Math.ceil(height))}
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

type LockedSizes = readonly (Pick<Rect, 'w' | 'h'> | undefined)[]

const span = (sizes: number[], gap: number) => sizes.reduce((sum, size) => sum + size, (sizes.length - 1) * gap)

export function cardFitZoom(width: number, height: number, requiredW: number, requiredH: number) {
  return Math.max(0.015, Math.min(1, width / requiredW, height / requiredH))
}

// At fit zoom the other axis has more room in board coordinates. Round down
// so filling it never forces the camera to zoom out a second time.
function tileSize(width: number, height: number, requiredW: number, requiredH: number) {
  const zoom = cardFitZoom(width, height, requiredW, requiredH)
  if (zoom === 1) return {w: width, h: height}
  return {w: Math.max(requiredW, Math.floor(width / zoom)), h: Math.max(requiredH, Math.floor(height / zoom))}
}

// Give any odd pixels to the first flexible tracks, keeping both outer edges exact.
function tracks(length: number, gap: number, sizes: number[], flexible?: boolean[]) {
  let remaining = Math.max(0, length - span(sizes, gap))
  let count = flexible ? flexible.filter(Boolean).length : sizes.length
  return sizes.map((size, i) => {
    if (flexible && !flexible[i]) return size
    const extra = Math.min(remaining, Math.ceil(remaining / count--))
    remaining -= extra
    return size + extra
  })
}

function tileHops(columns: number[][], width: number, height: number, locks: LockedSizes) {
  const {minW, minH} = noteSize
  const widths = columns.map(col => Math.max(minW, ...col.map(i => locks[i]?.w ?? 0)))
  const heights = columns.map(col => col.map(i => locks[i]?.h ?? minH))
  const target = tileSize(width, height, span(widths, wireGapX), Math.max(...heights.map(sizes => span(sizes, wireGapY))))
  // Only mixed columns can take surplus width when every column contains a lock.
  const free = columns.map(col => col.every(i => !locks[i]))
  const grow = free.some(Boolean) ? free : columns.map(col => col.some(i => !locks[i]))
  const rects: Rect[] = []
  let x = 0
  tracks(target.w, wireGapX, widths, grow).forEach((w, c) => {
    const column = columns[c]
    let y = 0
    tracks(target.h, wireGapY, heights[c], column.map(i => !locks[i])).forEach((h, r) => {
      const i = column[r]
      rects[i] = {x, y, w: locks[i]?.w ?? w, h}
      y += h + wireGapY
    })
    x += w + wireGapX
  })
  return rects
}

const across = (w: number) => Math.floor((w + tileGap) / (noteSize.minW + tileGap))
const down = (h: number) => Math.floor((h + tileGap) / (noteSize.minH + tileGap))
const capacity = ({w, h}: Rect) => across(w) * down(h)
const area = ({w, h}: Rect) => w * h

function fillGrid(rects: Rect[], ids: number[], region: Rect) {
  const {w, h} = region, count = ids.length
  let cols = count === 3 && w >= 960 && w > h * 1.3 ? 3 : Math.ceil(Math.sqrt(count))
  // Plan at least one track on tiny screens, but fit against the actual viewport.
  const fitCols = Math.max(1, across(w)), fitRows = Math.max(1, down(h))
  if (fitCols * fitRows >= count) cols = Math.min(fitCols, Math.max(cols, Math.ceil(count / fitRows)))
  const rows = Math.ceil(count / cols)
  const target = tileSize(w, h, cols * (noteSize.minW + tileGap) - tileGap, rows * (noteSize.minH + tileGap) - tileGap)
  let y = region.y, offset = 0
  for (const height of tracks(target.h, tileGap, Array(rows).fill(noteSize.minH))) {
    let x = region.x
    const n = Math.min(cols, count - offset)
    for (const width of tracks(target.w, tileGap, Array(n).fill(noteSize.minW))) {
      rects[ids[offset++]] = {x, y, w: width, h: height}
      x += width + tileGap
    }
    y += height + tileGap
  }
}

function fitRegions(locked: Rect[], count: number, regions: Rect[], width: number, height: number) {
  const slots = regions.reduce((sum, r) => sum + capacity(r), 0)
  const extent = bounds([...locked, ...regions])
  if (slots < count) {
    // Make room for the remaining cards at the right edge before computing fit zoom.
    let right = regions.find(r => r.x + r.w === extent.w)
    if (!right) {
      right = {x: extent.w + tileGap, y: 0, w: 0, h: Math.max(height, extent.h)}
      regions.push(right)
    }
    const cols = Math.ceil((count - slots + capacity(right)) / down(right.h))
    right.w = cols * (noteSize.minW + tileGap) - tileGap
    extent.w = right.x + right.w
  }
  const target = tileSize(width, height, extent.w, extent.h)
  if (!regions.length) return target
  // Insert the extra space at the last flexible edge. Locks beyond it move
  // together so a region sandwiched between locks can still grow.
  for (const [axis, size] of [['x', 'w'], ['y', 'h']] as const) {
    const edge = Math.max(...regions.map(r => r[axis] + r[size]))
    if (edge === target[size]) continue
    const trailing = locked.filter(r => r[axis] >= edge)
    const extra = target[size] - Math.max(edge, ...trailing.map(r => r[axis] + r[size]))
    for (const r of trailing) r[axis] += extra
    for (const r of regions) if (r[axis] + r[size] === edge) r[size] += extra
  }
  return target
}

function fillRegions(rects: Rect[], free: number[], regions: Rect[]) {
  let slots = regions.reduce((sum, r) => sum + capacity(r), 0)
  let remaining = regions.reduce((sum, r) => sum + area(r), 0), offset = 0
  regions.forEach((region, i) => {
    const count = free.length - offset, room = capacity(region)
    slots -= room
    const share = Math.round(count * area(region) / remaining)
    // Reserve a note for every other region and stay within its readable capacity.
    const n = Math.max(1, count - slots, Math.min(share, room, count - (regions.length - i - 1)))
    fillGrid(rects, free.slice(offset, offset + n), region)
    offset += n
    remaining -= area(region)
  })
}

// Unequal locks can leave a strip too small for another card. Let each adjacent
// flexible card reach its nearest neighbor, checking the new width before growing vertically.
function expandIntoGaps(rects: Rect[], free: number[], width: number, height: number) {
  const axes = [['x', 'w', 'y', 'h', width], ['y', 'h', 'x', 'w', height]] as const
  for (const i of free) {
    const a = rects[i]
    for (const [axis, size, cross, breadth, limit] of axes) {
      let start = 0, end = limit
      for (const b of rects) {
        // Fractional sizes can leave a rounding error at an exact gutter boundary.
        const gap = Math.max(a[cross] - b[cross] - b[breadth], b[cross] - a[cross] - a[breadth])
        if (a === b || gap >= tileGap - 1e-7) continue
        if (b[axis] < a[axis]) start = Math.max(start, b[axis] + b[size] + tileGap)
        else end = Math.min(end, b[axis] - tileGap)
      }
      a[axis] = start
      a[size] = end - start
    }
  }
}

function tileGrid(width: number, height: number, locks: LockedSizes) {
  const {minW, minH} = noteSize
  const fixed: number[] = [], free: number[] = []
  locks.forEach((size, i) => (size ? fixed : free).push(i))
  if (!fixed.length) {
    const rects: Rect[] = []
    fillGrid(rects, free, {x: 0, y: 0, w: width, h: height})
    return rects
  }

  function partition(vertical: boolean) {
    const rects: Rect[] = []
    const regions: Rect[] = []
    let w = Math.max(width, minW), h = Math.max(height, minH)
    for (const i of fixed) {
      const size = locks[i]!
      // Prefer a snug width for stacked locks, a snug height for neighboring locks.
      regions.sort((a, b) => vertical ? a.w - b.w : a.h - b.h)
      const slot = regions.findIndex(r => r.w >= size.w && r.h >= size.h)
      let region: Rect
      if (i === fixed[0]) region = {x: 0, y: 0, w, h}
      else if (slot >= 0) region = regions.splice(slot, 1)[0]
      else if (vertical) region = {x: w + tileGap, y: 0, w: size.w, h}
      else region = {x: 0, y: h + tileGap, w, h: size.h}
      const {x, y} = region
      rects[i] = {x, y, ...size}
      w = Math.max(w, x + size.w)
      h = Math.max(h, y + size.h)
      // Cut directly under the lock and keep the full height on the right.
      // A wide banner instead leaves the full width below it.
      const remW = region.w - size.w - tileGap, remH = region.h - size.h - tileGap
      const fullRight = remH < minH || (vertical && remW >= minW)
      if (remH >= minH) regions.push({x, y: y + size.h + tileGap, w: fullRight ? size.w : region.w, h: remH})
      if (remW >= minW) regions.push({x: x + size.w + tileGap, y, w: remW, h: fullRight ? region.h : size.h})
    }
    // For one lock, the full-height right region takes priority over the lower one.
    if (fixed.length > 1) regions.sort((a, b) => area(a) - area(b))
    if (regions.length > free.length) regions.splice(0, regions.length - free.length)
    const target = fitRegions(fixed.map(i => rects[i]), free.length, regions, width, height)
    fillRegions(rects, free, regions)
    if (fixed.length > 1) expandIntoGaps(rects, free, target.w, target.h)
    const covered = rects.reduce((sum, r) => sum + (r.w + tileGap) * (r.h + tileGap), 0)
    return {rects, covered, extent: target.w * target.h}
  }

  // With several locks, compare both cut directions before committing to a larger canvas.
  const columns = partition(true)
  if (fixed.length === 1) return columns.rects
  const rows = partition(false)
  return rows.extent < columns.extent || (rows.extent === columns.extent && rows.covered > columns.covered) ? rows.rects : columns.rects
}

export function tile(count: number, width: number, height: number, hops: readonly TileHop[] = [], lockedSizes: LockedSizes = [], active = -1): Rect[] {
  if (!count) return []
  const {minW, minH} = noteSize
  const sizes = Array.from({length: count}, (_, i) => lockedSizes[i])
  const allLocked = sizes.every(Boolean)
  const locks = sizes.map((size, i) => {
    if (!size || (allLocked && (count === 1 || i !== active))) return undefined
    return {w: Math.max(minW, size.w), h: Math.max(minH, size.h)}
  })
  width = Math.floor(width)
  height = Math.floor(height)
  const rects = hops.length ? tileHops(hopColumns(count, hops, width), width, height, locks) : tileGrid(width, height, locks)
  const {w, h} = bounds(rects)
  const left = Math.round(-Math.max(w, width) / 2), top = Math.round(-Math.max(h, height) / 2)
  for (const rect of rects) {
    rect.x += left
    rect.y += top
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

const overlaps = (a: Rect, b: Rect) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

export function placeInView(cards: readonly Rect[], w: number, h: number, view: ReturnType<typeof canvasViewport>, anchor?: Point): Rect {
  const x = view.x - w / 2, y = view.y - h / 2
  const dx = Math.max(0, (view.width - w) / 2), dy = Math.max(0, (view.height - h) / 2)
  const within = (left: number, top: number) => ({
    x: Math.max(x - dx, Math.min(x + dx, left)), y: Math.max(y - dy, Math.min(y + dy, top)), w, h,
  })
  const clear = (r: Rect) => !cards.some(c => overlaps(r, c))
  if (anchor) {
    // 点击位置附近先试左右，再试上下。视野已满时仍让新卡片出现在点击处。
    const {x: ax, y: ay} = anchor, left = ax - w / 2, top = ay - h / 2
    const sides = [within(ax + 65, top), within(ax - 65 - w, top), within(left, ay + 65), within(left, ay - 65 - h)]
    return sides.find(r => (r.x > ax || r.x + w < ax || r.y > ay || r.y + h < ay) && clear(r)) ?? within(left, top)
  }
  const screen = {x: view.x - view.width / 2, y: view.y - view.height / 2, w: view.width, h: view.height}
  const last = cards.filter(c => overlaps(c, screen)).at(-1), center = {x, y, w, h}
  if (!last) return center
  const next = place(cards, last, w, h)
  return [within(next.x, next.y), within(last.x - gapX - w, last.y + (last.h - h) / 2), center].find(clear) ?? center
}

export function connector(a: Rect, b: Rect, cards: readonly Rect[] = []): string {
  const ax = a.x + a.w / 2, ay = a.y + a.h / 2, bx = b.x + b.w / 2, by = b.y + b.h / 2
  const spaceX = Math.abs(bx - ax) - (a.w + b.w) / 2, spaceY = Math.abs(by - ay) - (a.h + b.h) / 2
  // A narrow lock can end before its column does. Reach the gutter horizontally
  // before turning so the curve never passes through a wider sibling.
  if (spaceX > wireGapX) {
    const [left, right] = ax < bx ? [a, b] : [b, a]
    const edge = right.x - wireGapX, mid = edge + wireGapX / 2
    if (cards.some(c => c.x === left.x && c.w > left.w && Math.round(c.x + c.w - edge) === 0)) {
      return ax < bx
        ? `M ${a.x + a.w} ${ay} H ${edge} C ${mid} ${ay} ${mid} ${by} ${b.x} ${by}`
        : `M ${a.x} ${ay} C ${mid} ${ay} ${mid} ${by} ${edge} ${by} H ${b.x + b.w}`
    }
  }
  // Keep even the steepest branches inside the open gutter between tiled columns.
  if (Math.round(spaceX) === wireGapX || spaceX >= spaceY) {
    const start = bx >= ax ? a.x + a.w : a.x, end = bx >= ax ? b.x : b.x + b.w, mid = (start + end) / 2
    return `M ${start} ${ay} C ${mid} ${ay} ${mid} ${by} ${end} ${by}`
  }
  // All siblings share a left edge, including locks of different widths.
  if (a.x === b.x && spaceY >= noteSize.minH &&
    cards.some(c => c.x === a.x && c.y > Math.min(a.y, b.y) && c.y < Math.max(a.y, b.y))) {
    const {x, w} = bounds(cards)
    const right = ax < 0 && a.w === b.w && !cards.some(c => c.x === a.x && c.w > a.w)
    const side = right ? a.x + a.w : a.x
    const bend = right ? Math.min(side + wireGapX / 2, x + w + 8) : Math.max(side - wireGapX / 2, x - 8)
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

export const canvasPoint = (camera: Camera, dx = 0, dy = 0) => ({
  x: (dx - camera.x) / camera.zoom,
  y: (dy - camera.y) / camera.zoom,
})

export const canvasViewport = (camera: Camera, width: number, height: number) => ({
  ...canvasPoint(camera), width: width / camera.zoom, height: height / camera.zoom,
})
