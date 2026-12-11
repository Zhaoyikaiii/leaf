import type { Graph } from '@antv/g6'
import type { GlobalNode } from './globalTypes'

export interface FocusDrawing {
  // x, y and radius in the original G6 canvas coordinate system.
  points: Float32Array
  neighbors: number[][]
  nodes: GlobalNode[]
  ink: string
  accent: string
}

export function clearFocus(plot: HTMLElement, label: HTMLElement) {
  delete plot.dataset.focused
  label.hidden = true
}

export function paintFocus(
  plot: HTMLElement, canvas: HTMLCanvasElement, label: HTMLElement,
  graph: Graph, drawing: FocusDrawing, index: number,
) {
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const { points, neighbors, nodes, ink, accent } = drawing
  const width = plot.clientWidth, height = plot.clientHeight
  if (!width || !height) return
  const ratio = window.devicePixelRatio || 1
  const pixelsWide = Math.round(width * ratio), pixelsHigh = Math.round(height * ratio)
  if (canvas.width !== pixelsWide || canvas.height !== pixelsHigh) {
    canvas.width = pixelsWide
    canvas.height = pixelsHigh
  }
  ctx.setTransform(pixelsWide / width, 0, 0, pixelsHigh / height, 0, 0)
  ctx.clearRect(0, 0, width, height)

  // This graph only pans and zooms. Project its origin once per frame so a
  // high-degree node does not query G6's camera or display tree per neighbor.
  const [ox, oy] = graph.getViewportByCanvas([0, 0])
  const zoom = graph.getZoom()
  const x = (i: number) => ox + points[i * 3] * zoom
  const y = (i: number) => oy + points[i * 3 + 1] * zoom
  const radius = (i: number) => points[i * 3 + 2] * zoom
  const cx = x(index), cy = y(index)
  const centerRadius = Math.max(4, radius(index) + 1)
  const adjacent = neighbors[index]
  ctx.strokeStyle = accent
  ctx.lineWidth = Math.min(2.5, Math.max(1.05, zoom * .82))
  ctx.globalAlpha = .8
  ctx.beginPath()
  for (const other of adjacent) {
    if (other === index) {
      const loop = centerRadius * .85
      ctx.moveTo(cx + loop, cy - centerRadius)
      ctx.arc(cx, cy - centerRadius, loop, 0, Math.PI * 2)
    } else {
      ctx.moveTo(cx, cy)
      ctx.lineTo(x(other), y(other))
    }
  }
  ctx.stroke()

  ctx.globalAlpha = 1
  ctx.fillStyle = ink
  ctx.beginPath()
  for (const other of adjacent) {
    if (other === index) continue
    const nx = x(other), ny = y(other), r = Math.max(2.2, radius(other))
    ctx.moveTo(nx + r, ny)
    ctx.arc(nx, ny, r, 0, Math.PI * 2)
  }
  ctx.fill()

  ctx.fillStyle = accent
  ctx.globalAlpha = .17
  ctx.beginPath()
  ctx.arc(cx, cy, centerRadius + 3.5, 0, Math.PI * 2)
  ctx.fill()
  ctx.globalAlpha = 1
  ctx.beginPath()
  ctx.arc(cx, cy, centerRadius, 0, Math.PI * 2)
  ctx.fill()

  plot.dataset.focused = 'true'
  label.hidden = cx < 0 || cx > width || cy < 0 || cy > height
  if (!label.hidden) {
    const note = nodes[index]
    const title = note.title || note.path
    if (label.textContent !== title) label.textContent = title
    const onLeft = cx > width / 2
    label.style.left = onLeft ? 'auto' : Math.round(cx + centerRadius + 6) + 'px'
    label.style.right = onLeft ? Math.round(width - cx + centerRadius + 6) + 'px' : 'auto'
    label.style.top = Math.round(Math.max(13, Math.min(height - 13, cy))) + 'px'
  }
}
