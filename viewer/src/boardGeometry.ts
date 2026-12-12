export interface Rect {
  x: number
  y: number
  w: number
  h: number
}

const gapX = 72,
  gapY = 36

export function place(cards: readonly Rect[], source: Rect | undefined, w: number, h: number): Rect {
  const from = source ?? cards.at(-1)
  if (!from) return {x: -w / 2, y: -h / 2, w, h}

  const x = from.x + from.w + gapX
  const center = from.y + (from.h - h) / 2
  // Each nearby card excludes an open interval of possible top coordinates.
  // Sweep both ways to find the closest free position, including after a drag.
  const blocked = cards
    .filter((c) => c.x + c.w + gapX > x && c.x < x + w + gapX)
    .map((c) => ({top: c.y - h - gapY, bottom: c.y + c.h + gapY}))
    .sort((a, b) => a.top - b.top)
  const below = blocked.reduce((y, {top, bottom}) => (top < y && y < bottom ? bottom : y), center)
  const above = blocked.reduceRight((y, {top, bottom}) => (top < y && y < bottom ? top : y), center)
  return {x, y: below - center <= center - above ? below : above, w, h}
}

export function connector(a: Rect, b: Rect): string {
  const ax = a.x + a.w / 2,
    ay = a.y + a.h / 2
  const bx = b.x + b.w / 2,
    by = b.y + b.h / 2
  // Pick the pair of facing sides with more clearance between the cards.
  if (Math.abs(bx - ax) - (a.w + b.w) / 2 >= Math.abs(by - ay) - (a.h + b.h) / 2) {
    const start = bx >= ax ? a.x + a.w : a.x
    const end = bx >= ax ? b.x : b.x + b.w
    const mid = (start + end) / 2
    return `M ${start} ${ay} C ${mid} ${ay} ${mid} ${by} ${end} ${by}`
  }
  const start = by >= ay ? a.y + a.h : a.y
  const end = by >= ay ? b.y : b.y + b.h
  const mid = (start + end) / 2
  return `M ${ax} ${start} C ${ax} ${mid} ${bx} ${mid} ${bx} ${end}`
}

export function bounds(cards: readonly Rect[]): Rect {
  if (!cards.length) return {x: 0, y: 0, w: 0, h: 0}
  let x = Infinity,
    y = Infinity,
    right = -Infinity,
    bottom = -Infinity
  for (const c of cards) {
    x = Math.min(x, c.x)
    y = Math.min(y, c.y)
    right = Math.max(right, c.x + c.w)
    bottom = Math.max(bottom, c.y + c.h)
  }
  return {x, y, w: right - x, h: bottom - y}
}

export function canvasPoint(camera: {x: number; y: number; zoom: number}, dx = 0, dy = 0) {
  return {x: (dx - camera.x) / camera.zoom, y: (dy - camera.y) / camera.zoom}
}
