import {bounds, type Rect} from './boardGeometry.ts'
import type {GlobalLayout} from './globalLayout'
import {nodeColorIndex, nodeColors, type GlobalNode, type GlobalEdge} from './globalTypes.ts'

export interface ThemePalette { bg: string; ink: string; wire: string; grid: string; accent: string; nodes: string[]; accentOnFocus: boolean }

export function readPalette(canvas: HTMLElement): ThemePalette {
  // Read resolved colors. Raw CSS variables can still contain light-dark() or color-mix().
  const s = getComputedStyle(canvas)
  return {
    bg: getComputedStyle(canvas.parentElement!).backgroundColor,
    ink: s.color || '#1e293b',
    wire: s.borderTopColor || 'rgba(100,116,139,0.35)',
    grid: s.borderLeftColor,
    accent: s.caretColor || '#0d7a5f',
    nodes: nodeColors.map(name => s.getPropertyValue(name).trim()),
    accentOnFocus: document.documentElement.dataset.palette === 'silver35',
  }
}

export function geometry(nodes: GlobalNode[], edges: GlobalEdge[]) {
  const index = new Map(nodes.map((n, i) => [n.path, i])), ends = new Int32Array(edges.length * 2)
  const adjacent = nodes.map(() => new Set<number>()), incident = nodes.map((): number[] => [])
  edges.forEach((e, i) => {
    const a = index.get(e.source)!, b = index.get(e.target)!, k = 2 * i
    ends[k] = a; ends[k + 1] = b
    adjacent[a].add(b); adjacent[b].add(a)
    // Keep direction and parallel edges, but visit a self-loop only once.
    incident[a].push(k)
    if (a !== b) incident[b].push(k)
  })
  // Each graph uses one fixed label font. Its measured strings expire with the graph.
  const font = '500 ' + (nodes.length < 25 ? 13 : 12) + 'px -apple-system, BlinkMacSystemFont, "PingFang SC", system-ui, sans-serif'
  const order = (a: number, b: number) => adjacent[b].size - adjacent[a].size || a - b
  const byDegree = nodes.map((_, i) => i).sort(order), neighbors = adjacent.map(set => [...set].sort(order))
  return {nodes, ends, neighbors, incident, index, byDegree, colors: nodes.map(nodeColorIndex), count: nodes.length, font, labelWidths: new Map<string, number>()}
}
export type Geometry = ReturnType<typeof geometry>
export type Camera = {zoom: number; x: number; y: number}
export const initial = (): Camera => ({zoom: 1, x: 0, y: 0})
export type Point = {x: number; y: number}
export interface Label extends Point {id: number; text: string; main: boolean; pad: number; naturalWidth: number}
export const maxLabels = 140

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
  return {width, height, ax, ay, x, y, r, revision: 0, labels: [] as Label[]}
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

export const pixelRatio = () => Math.min(window.devicePixelRatio || 1, 2)

function context(canvas: HTMLCanvasElement, w: number, h: number, ratio: number) {
  const width = Math.round(w * ratio), height = Math.round(h * ratio)
  if (canvas.width !== width) canvas.width = width
  if (canvas.height !== height) canvas.height = height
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

export const gridGap = (zoom: number) => 24 * zoom / 2 ** Math.floor(Math.log2(zoom))

export function positionGrid(el: HTMLElement, cam: Camera, previousGap?: number) {
  const gap = gridGap(cam.zoom)
  // Center the repeating tile, then move at most one tile in either direction.
  if (gap !== previousGap) el.style.backgroundSize = `${gap}px ${gap}px`
  el.style.transform = `translate3d(${cam.x % gap}px,${cam.y % gap}px,0)`
  return gap
}

function viewport(p: Projection, z: number, ox: number, oy: number, w: number, h: number) {
  return {
    w, h, z,
    x: (i: number) => ox + p.x[i] * z,
    y: (i: number) => oy + p.y[i] * z,
    r: (i: number) => radius(p.r[i], z),
    visible: (cx: number, cy: number) => cx > -28 && cx < w + 28 && cy > -28 && cy < h + 28,
  }
}

type Viewport = ReturnType<typeof viewport>

export function graphView(p: Projection, cam: Camera) {
  return viewport(p, cam.zoom, p.width / 2 + cam.x, p.height / 2 + cam.y, p.width, p.height)
}

export const edgeWidth = (count: number, zoom: number) => count < 80 ? 1.15 : Math.min(1.2, 0.8 * Math.pow(zoom, 0.28))

function drawLayer(ctx: CanvasRenderingContext2D, g: Geometry, view: Viewport, palette: ThemePalette,
  focus: number, layer: 'background' | 'focus', faded?: CanvasRenderingContext2D) {
  const {x, y, r, visible, w, h, z} = view, {bg, wire, accent} = palette
  const dim = layer === 'background' && focus >= 0, group = layer === 'focus' ? g.neighbors[focus] : undefined
  const edges = group && g.incident[focus]
  // Direct drawing knows the current focus and can omit the overlay from the background.
  const skip = dim ? new Set(g.neighbors[focus]) : undefined
  const focusColor = palette.accentOnFocus ? accent : palette.nodes[g.colors[focus]]
  ctx.lineWidth = group ? 1.4 : edgeWidth(g.count, z)
  ctx.strokeStyle = group ? focusColor : wire
  ctx.globalAlpha = group ? 0.82 : dim ? 0.2 : 0.72
  ctx.beginPath()
  const count = edges ? edges.length : g.ends.length / 2
  for (let j = 0; j < count; j++) {
    const k = edges ? edges[j] : j * 2, a = g.ends[k], b = g.ends[k + 1]
    if (skip && (a === focus || b === focus)) continue
    const ax = x(a), ay = y(a), bx = x(b), by = y(b)
    if (Math.max(ax, bx) < -28 || Math.min(ax, bx) > w + 28 || Math.max(ay, by) < -28 || Math.min(ay, by) > h + 28) continue
    ctx.moveTo(ax, ay); ctx.lineTo(bx, by)
    if (!group) continue
    const dx = bx - ax, dy = by - ay, dist = Math.hypot(dx, dy)
    if (dist < r(a) + r(b) + 13) continue
    const ux = dx / dist, uy = dy / dist, tipX = bx - (r(b) + 2) * ux, tipY = by - (r(b) + 2) * uy
    ctx.moveTo(tipX - 5 * ux + 3 * uy, tipY - 5 * uy - 3 * ux); ctx.lineTo(tipX, tipY); ctx.lineTo(tipX - 5 * ux - 3 * uy, tipY - 5 * uy + 3 * ux)
  }
  ctx.stroke()
  if (faded) {
    // Rasterize the expensive wire path once, before either layer gets its dots.
    faded.globalAlpha = 0.2 / 0.72
    faded.drawImage(ctx.canvas, 0, 0, w, h)
  }

  const dimmed = nodePaths(), normal = nodePaths(), ids = group ?? g.byDegree
  for (let j = ids.length - 1; j >= 0; j--) {
    const i = ids[j], cx = x(i), cy = y(i)
    if (i === focus || skip?.has(i) || !visible(cx, cy)) continue
    const size = r(i), color = g.colors[i]
    const faint = dim || (g.count >= 24 && !g.neighbors[i].length)
    if (size > 6.2) {
      const halos = faint ? dimmed.halos : normal.halos
      circle(halos[color] ??= new Path2D(), cx, cy, size + 3)
    }
    // Large isolated nodes regain their solid core on zoom, unless outside the focus group.
    const layer = faint && (dim || size <= 6.2) ? dimmed : normal
    circle(layer.fills[color] ??= new Path2D(), cx, cy, size)
    if (size > 3.2) {
      // Equal degrees share a radius. Keep the original outline width even while zooming.
      const width = Math.min(1.45, size * 0.19)
      let path = layer.outlines.get(width)
      if (!path) layer.outlines.set(width, path = new Path2D())
      circle(path, cx, cy, size)
    }
  }
  const drawNodes = (ctx: CanvasRenderingContext2D, layer: ReturnType<typeof nodePaths>, alpha: number) => {
    const fill = (path: Path2D, color: number) => { ctx.fillStyle = palette.nodes[color]; ctx.fill(path) }
    ctx.globalAlpha = alpha * 0.13; layer.halos.forEach(fill)
    ctx.globalAlpha = alpha; layer.fills.forEach(fill)
    ctx.strokeStyle = bg
    for (const [width, path] of layer.outlines) { ctx.lineWidth = width; ctx.stroke(path) }
  }
  drawNodes(ctx, dimmed, dim ? 0.19 : 0.42)
  drawNodes(ctx, normal, 1)
  if (faded) {
    drawNodes(faded, dimmed, 0.19)
    drawNodes(faded, normal, 0.19)
  }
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
}

function graphBounds(p: Projection) {
  let left = Infinity, top = Infinity, right = -Infinity, bottom = -Infinity
  for (let i = 0; i < p.x.length; i++) {
    left = Math.min(left, p.x[i]); right = Math.max(right, p.x[i])
    top = Math.min(top, p.y[i]); bottom = Math.max(bottom, p.y[i])
  }
  return {p, revision: p.revision, left, top, right, bottom}
}

interface Bitmap {
  g: Geometry; palette: ThemePalette; ratio: number; zoom: number
  normal: HTMLCanvasElement; dim: HTMLCanvasElement
  left: number; top: number; w: number; h: number
}

// One pair per mounted stage, never per saved view. Wires, isolated dots and
// connected dots have different dimming factors, so a single globalAlpha won't do.
export class GraphCache {
  private bounds?: ReturnType<typeof graphBounds>
  private bitmap?: Bitmap

  clear() {
    if (this.bitmap) this.bitmap.normal.width = this.bitmap.dim.width = 0
    this.bitmap = undefined
  }

  get(g: Geometry, p: Projection, palette: ThemePalette, ratio: number, zoom: number, moving: boolean) {
    if (!this.bounds || this.bounds.p !== p || this.bounds.revision !== p.revision) {
      this.bounds = graphBounds(p)
      this.clear()
    }
    const prev = this.bitmap
    if (prev && prev.g === g && prev.palette === palette && prev.ratio === ratio &&
      (prev.zoom === zoom || (moving && zoom >= prev.zoom * 0.7 && zoom <= prev.zoom * 1.4))) return prev

    // Round outwards in device pixels, including the largest radius (25) and halo (3).
    const b = this.bounds, scale = zoom * ratio, pad = Math.ceil(29 * ratio)
    const left = Math.floor(b.left * scale) - pad, top = Math.floor(b.top * scale) - pad
    const width = Math.ceil(b.right * scale) + pad - left, height = Math.ceil(b.bottom * scale) + pad - top
    // Two RGBA buffers, 80 MiB combined at most. Never allocate a scaled-down graph.
    if (width > 4096 || height > 4096 || width * height > 10 * 1024 * 1024) {
      this.clear()
      return
    }
    const normal = prev?.normal ?? document.createElement('canvas'), dim = prev?.dim ?? document.createElement('canvas')
    const w = width / ratio, h = height / ratio, view = viewport(p, zoom, -left / ratio, -top / ratio, w, h)
    drawLayer(context(normal, w, h, ratio), g, view, palette, -1, 'background', context(dim, w, h, ratio))
    this.bitmap = {g, palette, ratio, zoom, normal, dim, left: left / ratio, top: top / ratio, w, h}
    return this.bitmap
  }
}

export function paint(canvas: HTMLCanvasElement, g: Geometry, p: Projection, cam: Camera, focus: number, labels: boolean, palette: ThemePalette, cache?: GraphCache, moving = false) {
  const {width: w, height: h} = p, ratio = pixelRatio(), ctx = context(canvas, w, h, ratio)
  const ox = w / 2 + cam.x, oy = h / 2 + cam.y, z = cam.zoom
  p.labels.length = 0
  if (!g.count) return
  const group = g.neighbors[focus], view = graphView(p, cam)
  const base = cache?.get(g, p, palette, ratio, z, moving)
  if (base) {
    const scale = z / base.zoom
    const dx = scale === 1 ? Math.round(ox * ratio) / ratio : ox
    const dy = scale === 1 ? Math.round(oy * ratio) / ratio : oy
    ctx.globalAlpha = 1
    // During Retina zoom the source already has two samples per CSS pixel.
    ctx.imageSmoothingEnabled = scale === 1 || ratio < 2
    ctx.drawImage(group ? base.dim : base.normal, dx + base.left * scale, dy + base.top * scale, base.w * scale, base.h * scale)
  } else drawLayer(ctx, g, view, palette, focus, 'background')
  if (group) drawLayer(ctx, g, view, palette, focus, 'focus')
  if (labels || group) {
    prepareLabels(ctx, g)
    for (const box of layoutLabels(g, p, view, focus, labels, text => ctx.measureText(text).width))
      drawLabel(ctx, g, palette, box, box.x, box.y, box.pad)
  }
}

export function prepareLabels(ctx: CanvasRenderingContext2D, g: Geometry) {
  ctx.lineJoin = 'round'; ctx.textAlign = 'center'; ctx.textBaseline = 'middle'
  ctx.font = g.font; ctx.globalAlpha = 1
}

export function drawLabel(ctx: CanvasRenderingContext2D, g: Geometry, palette: ThemePalette, {text, main}: Label, x: number, y: number, pad: number) {
  if (g.count > 24 || main) {
    ctx.globalAlpha = main ? 1 : 0.91; ctx.fillStyle = palette.bg
    ctx.beginPath(); ctx.roundRect(x - pad, y - 10, 2 * pad, 20, 6); ctx.fill(); ctx.globalAlpha = 1
  } else {
    ctx.strokeStyle = palette.bg; ctx.lineWidth = 3; ctx.strokeText(text, x, y, 2 * pad)
  }
  ctx.fillStyle = main ? palette.accent : palette.ink; ctx.fillText(text, x, y, 2 * pad)
}

export function layoutLabels(g: Geometry, p: Projection, view: Viewport, focus: number, labels: boolean, measureText: (text: string) => number) {
  const {x, y, r, visible, w, h, z} = view
  const boxes = p.labels, group = g.neighbors[focus]
  boxes.length = 0
  const budget = g.count < 25 ? g.count : Math.min(maxLabels, Math.max(4, Math.floor(((w * h) / 61000) * Math.pow(z, 0.95))))
  const minDistanceSquared = (Math.min(w, h) * 0.133) ** 2 / z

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
    if (width === undefined) { width = measureText(text); g.labelWidths.set(text, width) }
    const naturalWidth = width + 14, pad = Math.min(naturalWidth / 2, w * 0.44), tx = Math.max(pad, Math.min(w - pad, cx))
    const toolbar = tx - pad < 188 || Math.abs(tx - w / 2) < pad + 216
    const ty = cy + (cy > h - (toolbar ? 100 : 39) ? -1 : 1) * (r(i) + 12)
    if (ty < 9 || ty > h - 9 || (ty > h - 75 && toolbar)) return
    for (const b of boxes) {
      const dx = b.x - tx, dy = b.y - ty
      if (Math.abs(dy) < 22 && Math.abs(dx) < b.pad + pad) return
      if (!main && g.count > 25 && dx * dx + dy * dy < minDistanceSquared) return
    }
    boxes.push({id: i, x: tx, y: ty, pad, text, main, naturalWidth})
  }
  if (group) title(focus)
  if (labels) for (const i of group ?? g.byDegree) { if (i === focus) continue; if (boxes.length >= budget) break; title(i) }
  return boxes
}

export function miniFrame(p: Projection, width: number, height: number, cards: Rect[] = []) {
  const area = bounds([{x: -p.width / 2, y: -p.height / 2, w: p.width, h: p.height}, ...cards])
  return {unit: Math.min((width - 12) / area.w, (height - 12) / area.h), cx: area.x + area.w / 2, cy: area.y + area.h / 2}
}

interface MiniBase {
  canvas: HTMLCanvasElement
  g: Geometry; p: Projection; revision: number; cards: Rect[]; palette: ThemePalette; showGraph: boolean
  w: number; h: number; ratio: number; frame: ReturnType<typeof miniFrame>; excluded: number
}
const miniBases = new WeakMap<HTMLCanvasElement, MiniBase>()

function miniCards(ctx: CanvasRenderingContext2D, cards: Rect[], palette: ThemePalette, s: number) {
  if (!cards.length) return
  ctx.strokeStyle = palette.accent; ctx.fillStyle = palette.bg; ctx.globalAlpha = 0.92
  for (const c of cards) { ctx.fillRect(c.x * s, c.y * s, c.w * s, c.h * s); ctx.strokeRect(c.x * s, c.y * s, c.w * s, c.h * s) }
}

const miniRadius = (r: number, s: number) => Math.min(2, Math.max(0.5, r * s * 1.6))

function miniDots(ctx: CanvasRenderingContext2D, g: Geometry, p: Projection, palette: ThemePalette, s: number,
  ids: Iterable<number>, skip?: ReadonlySet<number>) {
  const solid: Path2D[] = [], faint: Path2D[] = []
  for (const i of ids) {
    if (skip?.has(i)) continue
    const paths = g.neighbors[i].length ? solid : faint
    circle(paths[g.colors[i]] ??= new Path2D(), p.x[i] * s, p.y[i] * s, miniRadius(p.r[i], s))
  }
  const fill = (path: Path2D, color: number) => { ctx.fillStyle = palette.nodes[color]; ctx.fill(path) }
  ctx.globalAlpha = 0.32; faint.forEach(fill)
  ctx.globalAlpha = 0.72; solid.forEach(fill)
}

function paintMiniBase({canvas, g, p, cards, palette, showGraph, w, h, ratio, frame}: MiniBase, moved?: ReadonlySet<number>) {
  const ctx = context(canvas, w, h, ratio), {unit: s, cx, cy} = frame
  ctx.translate(w / 2 - cx * s, h / 2 - cy * s)
  if (showGraph) miniDots(ctx, g, p, palette, s, g.byDegree, moved)
  miniCards(ctx, cards, palette, s)
}

export function drawMini(el: HTMLCanvasElement, g: Geometry, p: Projection, cam: Camera, cards: Rect[], palette: ThemePalette, showGraph: boolean,
  box: Pick<DOMRect, 'width' | 'height'>, moved?: ReadonlySet<number>) {
  const {width: w, height: h} = box, ratio = pixelRatio()
  if (!w || !h) return
  // 调整尺寸时原始布局只沿两轴缩放。手动挪过的节点和卡片使用各自的实时坐标。
  const fixed = moved ? [] : cards, excluded = moved?.size ?? 0
  let base = miniBases.get(el)
  if (!base || base.g !== g || base.palette !== palette || base.showGraph !== showGraph ||
    base.w !== w || base.h !== h || base.ratio !== ratio || base.excluded !== excluded ||
    (!moved && (base.p !== p || base.revision !== p.revision)) || base.cards.length !== fixed.length ||
    base.cards.some((c, i) => c.x !== fixed[i].x || c.y !== fixed[i].y || c.w !== fixed[i].w || c.h !== fixed[i].h)) {
    base = {
      canvas: base?.canvas ?? document.createElement('canvas'), g, p, revision: p.revision, palette, showGraph, w, h, ratio, excluded,
      cards: fixed.map(({x, y, w, h}) => ({x, y, w, h})), frame: miniFrame(p, w, h, cards),
    }
    paintMiniBase(base, moved)
    miniBases.set(el, base)
  }
  const ctx = context(el, w, h, ratio), {unit: s, cx, cy} = moved ? miniFrame(p, w, h, cards) : base.frame
  ctx.globalAlpha = 1
  ctx.translate(w / 2 - cx * s, h / 2 - cy * s)
  if (moved) {
    const {unit, cx: x, cy: y} = base.frame
    const sx = p.ax * s / (base.p.ax * unit), sy = p.ay * s / (base.p.ay * unit)
    if (showGraph) {
      ctx.drawImage(base.canvas, (x * unit - w / 2) * sx, (y * unit - h / 2) * sy, w * sx, h * sy)
      if (moved.size) miniDots(ctx, g, p, palette, s, moved)
    }
    miniCards(ctx, cards, palette, s)
  } else ctx.drawImage(base.canvas, cx * s - w / 2, cy * s - h / 2, w, h)
  const scale = s / cam.zoom
  ctx.beginPath()
  ctx.roundRect((-p.width / 2 - cam.x) * scale, (-p.height / 2 - cam.y) * scale, p.width * scale, p.height * scale, 3)
  ctx.strokeStyle = ctx.fillStyle = palette.accent
  ctx.globalAlpha = 0.08; ctx.fill(); ctx.globalAlpha = 0.75; ctx.stroke()
}
