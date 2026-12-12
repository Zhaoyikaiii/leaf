import {bounds, type Rect} from './boardGeometry'
import type {GlobalLayout} from './globalLayout'
import {nodeColor, type GlobalNode, type GlobalEdge} from './globalTypes'

export function geometry(nodes: GlobalNode[], edges: GlobalEdge[]) {
  const index = new Map(nodes.map((n, i) => [n.path, i]))
  const ends = new Int32Array(edges.length * 2)
  const neighbors = nodes.map(() => new Set<number>())
  edges.forEach((e, i) => {
    const a = index.get(e.source)!,
      b = index.get(e.target)!
    ends[2 * i] = a
    ends[2 * i + 1] = b
    neighbors[a].add(b)
    neighbors[b].add(a)
  })
  const byDegree = nodes.map((_, i) => i).sort((a, b) => neighbors[b].size - neighbors[a].size)
  const colors = nodes.map(nodeColor)
  return {nodes, ends, neighbors, index, byDegree, colors, count: nodes.length}
}
export type Geometry = ReturnType<typeof geometry>
export type Camera = {zoom: number; x: number; y: number}
export const initial = (): Camera => ({zoom: 1, x: 0, y: 0})
export type Point = {x: number; y: number}

export function project(layout: GlobalLayout, width: number, height: number) {
  const [x0, y0, x1, y1] = layout.bounds
  const cx = (x0 + x1) / 2,
    cy = (y0 + y1) / 2
  const count = layout.degree.length
  const padX = Math.min(width * 0.22, count < 24 ? Math.max(width * 0.15, 94) : 38)
  const padY = Math.min(height * 0.28, count < 24 ? Math.max(height * 0.19, 106) : count < 300 ? 86 : 36)
  const sx = (width - 2 * padX) / Math.max(1, x1 - x0),
    sy = (height - 2 * padY) / Math.max(1, y1 - y0)
  const ax = Math.min(sx, sy * 1.65),
    ay = Math.min(sy, sx * (height > width ? 2.4 : 1.65))
  const unit = Math.max(0.66, Math.min(1.9, Math.sqrt((width * height) / count) / 22))
  const x = new Float32Array(count),
    y = new Float32Array(count),
    r = new Float32Array(count)
  for (let i = 0; i < count; i++) {
    x[i] = (layout.xy[i * 2] - cx) * ax
    y[i] = (layout.xy[i * 2 + 1] - cy) * ay
    const d = layout.degree[i]
    r[i] =
      count < 24
        ? Math.min(14, 6 + Math.sqrt(d) * 1.6)
        : d
          ? Math.min(13, unit * (1.01 + 1.14 * Math.log1p(d)))
          : unit * 1.45
  }
  return {width, height, x, y, r, labels: [] as {id: number; x: number; y: number; pad: number}[]}
}
export type Projection = ReturnType<typeof project>

function radius(r: number, zoom: number) {
  return Math.max(0.8, Math.min(25, r * Math.sqrt(zoom)))
}
export function hit(p: Projection, cam: Camera, mouse: Point, slop: number) {
  for (const box of p.labels) {
    if (Math.abs(mouse.x - box.x) <= box.pad && Math.abs(mouse.y - box.y) <= 10) return box.id
  }
  let best = -1,
    distance = Infinity
  for (let i = 0; i < p.x.length; i++) {
    const dx = p.width / 2 + cam.x + p.x[i] * cam.zoom - mouse.x,
      dy = p.height / 2 + cam.y + p.y[i] * cam.zoom - mouse.y
    const r = radius(p.r[i], cam.zoom) + slop
    const d = dx * dx + dy * dy
    if (d <= r * r && d < distance) {
      best = i
      distance = d
    }
  }
  return best
}

function context(canvas: HTMLCanvasElement, w: number, h: number) {
  const ratio = Math.min(window.devicePixelRatio || 1, 3)
  const width = Math.round(w * ratio),
    height = Math.round(h * ratio)
  if (canvas.width !== width || canvas.height !== height) {
    canvas.width = width
    canvas.height = height
  }
  const ctx = canvas.getContext('2d')!
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0)
  ctx.clearRect(0, 0, w, h)
  return ctx
}

export function paint(
  canvas: HTMLCanvasElement,
  g: Geometry,
  p: Projection,
  cam: Camera,
  focus: number,
  labels: boolean
) {
  const {width: w, height: h} = p
  const ctx = context(canvas, w, h)
  const style = getComputedStyle(canvas)
  const bg = style.getPropertyValue('background-color'),
    ink = style.color
  const ox = w / 2 + cam.x,
    oy = h / 2 + cam.y,
    z = cam.zoom
  const x = (i: number) => ox + p.x[i] * z,
    y = (i: number) => oy + p.y[i] * z
  const r = (i: number) => radius(p.r[i], z)
  const group = g.neighbors[focus]
  const visible = (i: number) => x(i) > -28 && x(i) < w + 28 && y(i) > -28 && y(i) < h + 28
  // Batch the quiet edges in a single stroke. Draw the active neighborhood last.
  function wires(active: boolean) {
    ctx.lineWidth = active ? 1.4 : g.count < 80 ? 1.2 : Math.min(1.25, 0.8 * Math.pow(z, 0.28))
    ctx.strokeStyle = active ? g.colors[focus] : style.borderTopColor
    ctx.globalAlpha = active ? 0.78 : group ? 0.2 : 0.78
    ctx.beginPath()
    for (let k = 0; k < g.ends.length; k += 2) {
      const a = g.ends[k],
        b = g.ends[k + 1]
      if ((a === focus || b === focus) !== active) continue
      ctx.moveTo(x(a), y(a))
      ctx.lineTo(x(b), y(b))
      if (!active) continue
      const dx = x(b) - x(a),
        dy = y(b) - y(a),
        distance = Math.hypot(dx, dy)
      if (distance < r(a) + r(b) + 13) continue
      const ux = dx / distance,
        uy = dy / distance
      const bx = x(b) - (r(b) + 2) * ux,
        by = y(b) - (r(b) + 2) * uy
      ctx.moveTo(bx - 5 * ux + 3 * uy, by - 5 * uy - 3 * ux)
      ctx.lineTo(bx, by)
      ctx.lineTo(bx - 5 * ux - 3 * uy, by - 5 * uy + 3 * ux)
    }
    ctx.stroke()
  }
  wires(false)
  if (group) wires(true)
  function dot(i: number) {
    if (!visible(i)) return
    const size = r(i),
      color = g.colors[i]
    ctx.globalAlpha =
      group && focus !== i && !group.has(i) ? 0.19 : g.neighbors[i].size || g.count < 24 || i === focus ? 1 : 0.4
    if (i === focus || size > 6.2) {
      ctx.fillStyle = color
      ctx.globalAlpha *= i === focus ? 0.22 : 0.13
      ctx.beginPath()
      ctx.arc(x(i), y(i), size + (i === focus ? 6 : 3), 0, Math.PI * 2)
      ctx.fill()
      ctx.globalAlpha = group && focus !== i && !group.has(i) ? 0.19 : 1
    }
    ctx.fillStyle = color
    ctx.beginPath()
    ctx.arc(x(i), y(i), size, 0, Math.PI * 2)
    ctx.fill()
    if (size > 3.2) {
      ctx.strokeStyle = bg
      ctx.lineWidth = i === focus ? 2 : Math.min(1.45, size * 0.19)
      ctx.stroke()
    }
    if (i === focus) {
      ctx.strokeStyle = color
      ctx.lineWidth = 1.6
      ctx.beginPath()
      ctx.arc(x(i), y(i), size + 2.4, 0, Math.PI * 2)
      ctx.stroke()
    }
  }
  for (let j = g.count - 1; j >= 0; j--) {
    const i = g.byDegree[j]
    if (i !== focus && !group?.has(i)) dot(i)
  }
  if (group) {
    for (const i of group) dot(i)
    dot(focus)
  }
  ctx.globalAlpha = 1
  const boxes = p.labels
  boxes.length = 0
  if (!labels && !group) return

  // Resolve label overlaps in screen space, prioritising hubs at low zoom.
  const budget = g.count < 25 ? g.count : Math.min(140, Math.max(4, Math.floor(((w * h) / 61000) * Math.pow(z, 0.95))))
  ctx.lineJoin = 'round'
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.font =
    '550 ' + (g.count < 25 ? 13 : 12) + 'px -apple-system, BlinkMacSystemFont, "PingFang SC", system-ui, sans-serif'

  function title(i: number) {
    if (!visible(i) || boxes.length >= budget) return
    const main = i === focus,
      limit = main ? 36 : g.count < 25 || z > 2 ? 24 : 15
    const name = g.nodes[i].title || g.nodes[i].path
    const chars = Array.from(name)
    const text = chars.length > limit ? chars.slice(0, limit - 1).join('') + '…' : name
    const pad = Math.min(ctx.measureText(text).width / 2 + 7, w * 0.44)
    const tx = Math.max(pad, Math.min(w - pad, x(i)))
    const toolbar = w <= 620 ? Math.abs(tx - w / 2) < pad + 155 : tx - pad < 336
    const ty = y(i) + (y(i) > h - (toolbar ? 100 : 39) ? -1 : 1) * (r(i) + 12)
    if (
      ty < 9 ||
      ty > h - 9 ||
      (ty > h - 75 && toolbar) ||
      boxes.some((b) => Math.abs(b.y - ty) < 22 && Math.abs(b.x - tx) < b.pad + pad)
    )
      return
    if (
      !main &&
      g.count > 25 &&
      boxes.some((b) => Math.hypot(b.x - tx, b.y - ty) < (Math.min(w, h) * 0.133) / Math.sqrt(z))
    )
      return
    boxes.push({id: i, x: tx, y: ty, pad})
    if (g.count > 24 || main) {
      ctx.globalAlpha = main ? 1 : 0.91
      ctx.fillStyle = bg
      ctx.beginPath()
      ctx.roundRect(tx - pad, ty - 10, 2 * pad, 20, 6)
      ctx.fill()
      ctx.globalAlpha = 1
    }
    ctx.strokeStyle = bg
    ctx.lineWidth = 3
    ctx.strokeText(text, tx, ty, w * 0.88)
    ctx.fillStyle = main ? style.caretColor : ink
    ctx.fillText(text, tx, ty, w * 0.88)
  }
  if (group) title(focus)
  if (!labels) return
  for (const i of g.byDegree) {
    if (i === focus || (group && !group.has(i))) continue
    if (boxes.length >= budget) break
    title(i)
  }
}

export function miniFrame(p: Projection, width: number, height: number, cards: Rect[] = []) {
  const area = bounds([{x: -p.width / 2, y: -p.height / 2, w: p.width, h: p.height}, ...cards])
  return {
    unit: Math.min((width - 12) / area.w, (height - 12) / area.h),
    cx: area.x + area.w / 2,
    cy: area.y + area.h / 2,
  }
}
export function drawMini(el: HTMLCanvasElement, g: Geometry, p: Projection, cam: Camera, cards: Rect[] = []) {
  const w = el.clientWidth,
    h = el.clientHeight
  if (!w || !h) return
  const ctx = context(el, w, h)
  const {unit: s, cx, cy} = miniFrame(p, w, h, cards)
  ctx.translate(w / 2 - cx * s, h / 2 - cy * s)
  for (let i = 0; i < g.count; i++) {
    ctx.fillStyle = g.colors[i]
    ctx.globalAlpha = g.neighbors[i].size ? 0.72 : 0.32
    ctx.beginPath()
    ctx.arc(p.x[i] * s, p.y[i] * s, Math.min(2, Math.max(0.5, p.r[i] * s * 1.6)), 0, Math.PI * 2)
    ctx.fill()
  }
  if (cards.length) {
    ctx.strokeStyle = getComputedStyle(el).color
    ctx.fillStyle = getComputedStyle(el).backgroundColor
    ctx.globalAlpha = 0.92
    for (const c of cards) {
      ctx.fillRect(c.x * s, c.y * s, c.w * s, c.h * s)
      ctx.strokeRect(c.x * s, c.y * s, c.w * s, c.h * s)
    }
  }
  const scale = s / cam.zoom
  const rect = new Path2D()
  rect.roundRect((-p.width / 2 - cam.x) * scale, (-p.height / 2 - cam.y) * scale, p.width * scale, p.height * scale, 3)
  ctx.strokeStyle = ctx.fillStyle = getComputedStyle(el).color
  ctx.globalAlpha = 0.06
  ctx.fill(rect)
  ctx.globalAlpha = 0.72
  ctx.stroke(rect)
}
