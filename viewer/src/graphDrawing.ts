import {bounds, type Rect} from './boardGeometry.ts'
import type {GlobalLayout} from './globalLayout'
import {nodeColorIndex, nodeColors, type GlobalNode, type GlobalEdge} from './globalTypes.ts'

export interface ThemePalette { bg: string; ink: string; wire: string; accent: string; grid: string; nodes: string[]; accentOnFocus: boolean }

export function readPalette(canvas: HTMLElement): ThemePalette {
  // Read resolved colors. Raw CSS variables can still contain light-dark() or color-mix().
  const s = getComputedStyle(canvas)
  return {
    bg: getComputedStyle(canvas.parentElement!).backgroundColor,
    ink: s.color || '#1e293b',
    wire: s.borderTopColor || 'rgba(100,116,139,0.35)',
    accent: s.caretColor || '#0d7a5f',
    grid: s.borderBottomColor || 'rgba(100,116,139,0.22)',
    nodes: nodeColors.map(name => s.getPropertyValue(name).trim()),
    accentOnFocus: document.documentElement.dataset.palette === 'silver35',
  }
}

export function geometry(nodes: GlobalNode[], edges: GlobalEdge[]) {
  const index = new Map(nodes.map((n, i) => [n.path, i])), ends = new Int32Array(edges.length * 2), neighbors = nodes.map(() => new Set<number>())
  edges.forEach((e, i) => { const a = index.get(e.source)!, b = index.get(e.target)!; ends[2 * i] = a; ends[2 * i + 1] = b; neighbors[a].add(b); neighbors[b].add(a) })
  // Each graph uses one fixed label font. Its measured strings expire with the graph.
  const font = '500 ' + (nodes.length < 25 ? 13 : 12) + 'px -apple-system, BlinkMacSystemFont, "PingFang SC", system-ui, sans-serif'
  const byDegree = nodes.map((_, i) => i).sort((a, b) => neighbors[b].size - neighbors[a].size)
  return {nodes, ends, neighbors, index, byDegree, colors: nodes.map(nodeColorIndex), count: nodes.length, font, labelWidths: new Map<string, number>()}
}
export type Geometry = ReturnType<typeof geometry>
export type Camera = {zoom: number; x: number; y: number}
export const initial = (): Camera => ({zoom: 1, x: 0, y: 0})
export type Point = {x: number; y: number}

export function project(layout: GlobalLayout, width: number, height: number) {
  const [x0, y0, x1, y1] = layout.bounds, cx = (x0 + x1) / 2, cy = (y0 + y1) / 2, count = layout.degree.length
  const padX = Math.min(width * 0.22, count < 24 ? Math.max(width * 0.15, 94) : 38)
  const padY = Math.min(height * 0.28, count < 24 ? Math.max(height * 0.19, 106) : count < 300 ? 86 : 36)
  const sx = (width - 2 * padX) / Math.max(1, x1 - x0), sy = (height - 2 * padY) / Math.max(1, y1 - y0)
  const ax = Math.min(sx, sy * 1.65), ay = Math.min(sy, sx * (height > width ? 2.4 : 1.65))
  const unit = Math.max(0.66, Math.min(1.9, Math.sqrt((width * height) / count) / 22))
  const x = new Float32Array(count), y = new Float32Array(count), r = new Float32Array(count)
  for (let i = 0; i < count; i++) {
    x[i] = (layout.xy[i * 2] - cx) * ax; y[i] = (layout.xy[i * 2 + 1] - cy) * ay
    const d = layout.degree[i]
    r[i] = count < 24 ? Math.min(14, 6 + Math.sqrt(d) * 1.6) : d ? Math.min(13, unit * (1.01 + 1.14 * Math.log1p(d))) : unit * 1.45
  }
  return {width, height, x, y, r, revision: 0, labels: [] as {id: number; x: number; y: number; pad: number}[]}
}
export type Projection = ReturnType<typeof project>

const radius = (r: number, zoom: number) => Math.max(0.8, Math.min(25, r * Math.sqrt(zoom)))

export function hit(p: Projection, cam: Camera, mouse: Point, slop: number) {
  for (const box of p.labels) if (Math.abs(mouse.x - box.x) <= box.pad && Math.abs(mouse.y - box.y) <= 10) return box.id
  let best = -1, distance = Infinity
  for (let i = 0; i < p.x.length; i++) {
    const dx = p.width / 2 + cam.x + p.x[i] * cam.zoom - mouse.x, dy = p.height / 2 + cam.y + p.y[i] * cam.zoom - mouse.y
    const r = radius(p.r[i], cam.zoom) + slop, d = dx * dx + dy * dy
    if (d <= r * r && d < distance) { best = i; distance = d }
  }
  return best
}

const pixelRatio = () => Math.min(window.devicePixelRatio || 1, 2)

function context(canvas: HTMLCanvasElement, w: number, h: number, ratio: number) {
  const width = Math.round(w * ratio), height = Math.round(h * ratio)
  if (canvas.width !== width || canvas.height !== height) { canvas.width = width; canvas.height = height }
  const ctx = canvas.getContext('2d')!
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0); ctx.clearRect(0, 0, w, h)
  return ctx
}

function nodePaths() {
  return {halos: [] as Path2D[], fills: [] as Path2D[], outlines: new Map<number, Path2D>()}
}

function circle(path: Path2D, x: number, y: number, size: number) {
  // A square with half-side radii adds a closed circle without joining adjacent dots.
  path.roundRect(x - size, y - size, 2 * size, 2 * size, size)
}

export function paint(canvas: HTMLCanvasElement, g: Geometry, p: Projection, cam: Camera, focus: number, labels: boolean, palette: ThemePalette, showGrid = true, showGraph = true) {
  const {width: w, height: h} = p, ctx = context(canvas, w, h, pixelRatio()), {bg, ink, wire, accent, grid} = palette
  const ox = w / 2 + cam.x, oy = h / 2 + cam.y, z = cam.zoom
  if (showGrid && w > 0 && h > 0) {
    const gap = 24 * 2 ** (((Math.log2(z) % 1) + 1) % 1)
    // One dashed stroke for all rows. Square dots stay 1.5 CSS pixels at any zoom.
    const start = ((ox % gap) + gap) % gap - 0.75
    ctx.strokeStyle = grid; ctx.globalAlpha = 1; ctx.lineWidth = 1.5
    ctx.setLineDash([1.5, gap - 1.5]); ctx.beginPath()
    for (let row = ((oy % gap) + gap) % gap; row < h; row += gap) {
      ctx.moveTo(start, row); ctx.lineTo(w + 0.75, row)
    }
    ctx.stroke(); ctx.setLineDash([])
  }
  if (!showGraph) {
    p.labels.length = 0
    return
  }
  const x = (i: number) => ox + p.x[i] * z, y = (i: number) => oy + p.y[i] * z, r = (i: number) => radius(p.r[i], z)
  const visible = (cx: number, cy: number) => cx > -28 && cx < w + 28 && cy > -28 && cy < h + 28
  const group = g.neighbors[focus]
  const focusColor = palette.accentOnFocus ? accent : palette.nodes[g.colors[focus]]

  const wires = (active: boolean) => {
    ctx.lineWidth = active ? 1.4 : g.count < 80 ? 1.15 : Math.min(1.2, 0.8 * Math.pow(z, 0.28))
    ctx.strokeStyle = active ? focusColor : wire; ctx.globalAlpha = active ? 0.82 : group ? 0.2 : 0.72; ctx.beginPath()
    for (let k = 0; k < g.ends.length; k += 2) {
      const a = g.ends[k], b = g.ends[k + 1]
      if ((a === focus || b === focus) !== active) continue
      const ax = x(a), ay = y(a), bx = x(b), by = y(b)
      if (Math.max(ax, bx) < -28 || Math.min(ax, bx) > w + 28 || Math.max(ay, by) < -28 || Math.min(ay, by) > h + 28) continue
      ctx.moveTo(ax, ay); ctx.lineTo(bx, by)
      if (!active) continue
      const dx = bx - ax, dy = by - ay, dist = Math.hypot(dx, dy)
      if (dist < r(a) + r(b) + 13) continue
      const ux = dx / dist, uy = dy / dist, tipX = bx - (r(b) + 2) * ux, tipY = by - (r(b) + 2) * uy
      ctx.moveTo(tipX - 5 * ux + 3 * uy, tipY - 5 * uy - 3 * ux); ctx.lineTo(tipX, tipY); ctx.lineTo(tipX - 5 * ux - 3 * uy, tipY - 5 * uy + 3 * ux)
    }
    ctx.stroke()
  }
  wires(false); if (group) wires(true)

  const dimmed = nodePaths(), normal = nodePaths()
  for (let j = g.count - 1; j >= 0; j--) {
    const i = g.byDegree[j], cx = x(i), cy = y(i)
    if (i === focus || !visible(cx, cy)) continue
    const size = r(i), color = g.colors[i]
    const faint = group ? !group.has(i) : g.count >= 24 && !g.neighbors[i].size
    if (size > 6.2) {
      const halos = faint ? dimmed.halos : normal.halos
      circle(halos[color] ??= new Path2D(), cx, cy, size + 3)
    }
    // Large isolated nodes regain their solid core on zoom, unless outside the focus group.
    const layer = faint && (group || size <= 6.2) ? dimmed : normal
    circle(layer.fills[color] ??= new Path2D(), cx, cy, size)
    if (size > 3.2) {
      // Equal degrees share a radius. Keep the original outline width even while zooming.
      const width = Math.min(1.45, size * 0.19)
      let path = layer.outlines.get(width)
      if (!path) layer.outlines.set(width, path = new Path2D())
      circle(path, cx, cy, size)
    }
  }
  const fill = (path: Path2D, color: number) => { ctx.fillStyle = palette.nodes[color]; ctx.fill(path) }
  const drawNodes = (layer: ReturnType<typeof nodePaths>, alpha: number) => {
    ctx.globalAlpha = alpha * 0.13; layer.halos.forEach(fill)
    ctx.globalAlpha = alpha; layer.fills.forEach(fill)
    ctx.strokeStyle = bg
    for (const [width, path] of layer.outlines) { ctx.lineWidth = width; ctx.stroke(path) }
  }
  drawNodes(dimmed, group ? 0.19 : 0.42)
  drawNodes(normal, 1)
  if (group && visible(x(focus), y(focus))) {
    const cx = x(focus), cy = y(focus), size = r(focus)
    ctx.fillStyle = focusColor; ctx.globalAlpha = 0.22
    ctx.beginPath(); ctx.arc(cx, cy, size + 6, 0, Math.PI * 2); ctx.fill()
    ctx.fillStyle = palette.nodes[g.colors[focus]]; ctx.globalAlpha = 1
    ctx.beginPath(); ctx.arc(cx, cy, size, 0, Math.PI * 2); ctx.fill()
    if (size > 3.2) { ctx.strokeStyle = bg; ctx.lineWidth = 2; ctx.stroke() }
    ctx.strokeStyle = focusColor; ctx.lineWidth = 1.6
    ctx.beginPath(); ctx.arc(cx, cy, size + 2.4, 0, Math.PI * 2); ctx.stroke()
  }
  const boxes = p.labels; boxes.length = 0
  if (!labels && !group) return

  const budget = g.count < 25 ? g.count : Math.min(140, Math.max(4, Math.floor(((w * h) / 61000) * Math.pow(z, 0.95))))
  const minDistanceSquared = (Math.min(w, h) * 0.133) ** 2 / z
  ctx.lineJoin = 'round'; ctx.textAlign = 'center'; ctx.textBaseline = 'middle'
  ctx.font = g.font

  const title = (i: number) => {
    const cx = x(i), cy = y(i)
    if (!visible(cx, cy) || boxes.length >= budget) return
    const main = i === focus, limit = main ? 36 : g.count < 25 || z > 2 ? 24 : 15
    let text = g.nodes[i].title || g.nodes[i].path
    if (text.length > limit) {
      const chars = Array.from(text)
      if (chars.length > limit) text = chars.slice(0, limit - 1).join('') + '…'
    }
    let width = g.labelWidths.get(text)
    if (width === undefined) { width = ctx.measureText(text).width; g.labelWidths.set(text, width) }
    const pad = Math.min(width / 2 + 7, w * 0.44), tx = Math.max(pad, Math.min(w - pad, cx))
    const toolbar = tx - pad < 188 || Math.abs(tx - w / 2) < pad + 216
    const ty = cy + (cy > h - (toolbar ? 100 : 39) ? -1 : 1) * (r(i) + 12)
    if (ty < 9 || ty > h - 9 || (ty > h - 75 && toolbar)) return
    for (const b of boxes) {
      const dx = b.x - tx, dy = b.y - ty
      if (Math.abs(dy) < 22 && Math.abs(dx) < b.pad + pad) return
      if (!main && g.count > 25 && dx * dx + dy * dy < minDistanceSquared) return
    }
    boxes.push({id: i, x: tx, y: ty, pad})
    if (g.count > 24 || main) { ctx.globalAlpha = main ? 1 : 0.91; ctx.fillStyle = bg; ctx.beginPath(); ctx.roundRect(tx - pad, ty - 10, 2 * pad, 20, 6); ctx.fill(); ctx.globalAlpha = 1 }
    ctx.strokeStyle = bg; ctx.lineWidth = 3; ctx.strokeText(text, tx, ty, w * 0.88)
    ctx.fillStyle = main ? accent : ink; ctx.fillText(text, tx, ty, w * 0.88)
  }
  if (group) title(focus)
  if (!labels) return
  for (const i of g.byDegree) { if (i === focus || (group && !group.has(i))) continue; if (boxes.length >= budget) break; title(i) }
}

export function miniFrame(p: Projection, width: number, height: number, cards: Rect[] = []) {
  const area = bounds([{x: -p.width / 2, y: -p.height / 2, w: p.width, h: p.height}, ...cards])
  return {unit: Math.min((width - 12) / area.w, (height - 12) / area.h), cx: area.x + area.w / 2, cy: area.y + area.h / 2}
}

interface MiniBase {
  canvas: HTMLCanvasElement
  g: Geometry; p: Projection; revision: number; cards: Rect[]; palette: ThemePalette; showGraph: boolean
  w: number; h: number; ratio: number; frame: ReturnType<typeof miniFrame>
}
const miniBases = new WeakMap<HTMLCanvasElement, MiniBase>()

function paintMiniBase({canvas, g, p, cards, palette, showGraph, w, h, ratio, frame}: MiniBase) {
  const ctx = context(canvas, w, h, ratio), {unit: s, cx, cy} = frame
  ctx.translate(w / 2 - cx * s, h / 2 - cy * s)
  if (showGraph) {
    for (let i = 0; i < g.count; i++) {
      ctx.fillStyle = palette.nodes[g.colors[i]]; ctx.globalAlpha = g.neighbors[i].size ? 0.72 : 0.32
      ctx.beginPath(); ctx.arc(p.x[i] * s, p.y[i] * s, Math.min(2, Math.max(0.5, p.r[i] * s * 1.6)), 0, Math.PI * 2); ctx.fill()
    }
  }
  if (cards.length) {
    ctx.strokeStyle = palette.accent; ctx.fillStyle = palette.bg; ctx.globalAlpha = 0.92
    for (const c of cards) { ctx.fillRect(c.x * s, c.y * s, c.w * s, c.h * s); ctx.strokeRect(c.x * s, c.y * s, c.w * s, c.h * s) }
  }
}

export function drawMini(el: HTMLCanvasElement, g: Geometry, p: Projection, cam: Camera, cards: Rect[], palette: ThemePalette, showGraph = true) {
  const w = el.clientWidth, h = el.clientHeight, ratio = pixelRatio()
  if (!w || !h) return
  let base = miniBases.get(el)
  if (!base || base.g !== g || base.p !== p || base.revision !== p.revision || base.palette !== palette || base.showGraph !== showGraph ||
    base.w !== w || base.h !== h || base.ratio !== ratio || base.cards.length !== cards.length ||
    base.cards.some((c, i) => c.x !== cards[i].x || c.y !== cards[i].y || c.w !== cards[i].w || c.h !== cards[i].h)) {
    base = {
      canvas: base?.canvas ?? document.createElement('canvas'), g, p, revision: p.revision, palette, showGraph, w, h, ratio,
      cards: cards.map(({x, y, w, h}) => ({x, y, w, h})), frame: miniFrame(p, w, h, cards),
    }
    paintMiniBase(base)
    miniBases.set(el, base)
  }
  const ctx = context(el, w, h, ratio), {unit: s, cx, cy} = base.frame
  ctx.globalAlpha = 1
  ctx.drawImage(base.canvas, 0, 0, w, h)
  ctx.translate(w / 2 - cx * s, h / 2 - cy * s)
  const scale = s / cam.zoom
  ctx.beginPath()
  ctx.roundRect((-p.width / 2 - cam.x) * scale, (-p.height / 2 - cam.y) * scale, p.width * scale, p.height * scale, 3)
  ctx.strokeStyle = ctx.fillStyle = palette.accent
  ctx.globalAlpha = 0.08; ctx.fill(); ctx.globalAlpha = 0.75; ctx.stroke()
}
