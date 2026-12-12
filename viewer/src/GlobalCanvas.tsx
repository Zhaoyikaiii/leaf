import {useEffect, useLayoutEffect, useMemo, useRef, useState} from 'react'
import {layoutSteps, type GlobalLayout} from './globalLayout'
import {
  geometry,
  initial,
  project,
  hit,
  paint,
  drawMini,
  miniFrame,
  type Point,
  type Camera,
  type Projection,
} from './graphDrawing'
import type {GlobalData} from './globalTypes'
import {Icon} from './Icon'

import {WalkLayer, WalkBar, type Board} from './WalkLayer'
import {bounds, type Rect} from './boardGeometry'

interface Props extends GlobalData {
  board?: Board
  selected: string | null
  onSelect: (p: string | null) => void
  onWalk: (p: string) => void
  labels: boolean
  minimap: boolean
  motion: boolean
}
type Action = 'in' | 'out' | 'fit' | 'locate' | 'reset'

// Preserve the viewport and temporary positions across list and local views.
// Weak keys release the saved view when the index snapshot is replaced.
const views = new WeakMap<
  GlobalData['nodes'],
  {edges: GlobalData['edges']; result: GlobalLayout; p: Projection; cam: Camera; moved: Set<number>}
>()

export default function GlobalCanvas(props: Props) {
  const {nodes, edges, selected, labels, minimap} = props
  const plane = useRef<HTMLDivElement>(null)
  const walk = props.board?.walk
  const canvas = useRef<HTMLCanvasElement>(null),
    mini = useRef<HTMLCanvasElement>(null)
  const graph = useMemo(() => geometry(nodes, edges), [nodes, edges])
  const [layout, setLayout] = useState<{graph: typeof graph; result: GlobalLayout} | null>(null)
  const [error, setError] = useState('')
  const [mode, setMode] = useState<'cursor' | 'hand'>('cursor')
  const [zoom, setZoom] = useState(100)
  const live = useRef({...props, mode})
  const controller = useRef<{update: () => void; action: (a: Action) => void} | null>(null)
  const busy = layout?.graph !== graph
  useLayoutEffect(() => {
    live.current = {...props, mode}
  })
  useLayoutEffect(() => {
    controller.current?.update()
  }, [selected, mode, labels, minimap, walk?.items, walk?.jump, walk?.active, !!walk])

  useEffect(() => {
    let cancelled = false,
      timer: ReturnType<typeof setTimeout>,
      worker: Worker | undefined
    setError('')
    const saved = views.get(nodes)
    if (saved?.edges === edges) {
      setLayout({graph, result: saved.result})
      return
    }
    const input = {count: graph.count, ends: graph.ends}
    function inSlices() {
      const steps = layoutSteps(input)
      function run() {
        if (cancelled) return
        try {
          const until = performance.now() + 8
          do {
            const part = steps.next()
            if (part.done) {
              setLayout({graph, result: part.value})
              return
            }
          } while (performance.now() < until)
          timer = setTimeout(run, 0)
        } catch (e) {
          setError(String(e))
        }
      }
      run()
    }
    try {
      worker = new Worker(new URL('assets/globalLayout.js', document.baseURI))
      worker.onmessage = ({data}) => {
        if (cancelled) return
        worker?.terminate()
        if (data.error) setError(data.error)
        else setLayout({graph, result: data.layout})
      }
      worker.onerror = (e) => {
        e.preventDefault()
        worker?.terminate()
        inSlices()
      }
      worker.postMessage(input)
    } catch {
      inSlices()
    }
    return () => {
      cancelled = true
      worker?.terminate()
      clearTimeout(timer)
    }
  }, [graph, nodes, edges])

  useLayoutEffect(() => {
    if (!layout || layout.graph !== graph) return
    const el = canvas.current!,
      overview = mini.current!
    const last = views.get(nodes)
    const saved = last?.edges === edges ? last : null
    let p = saved?.p ?? project(layout.result, el.clientWidth, el.clientHeight)
    let cam = saved?.cam ?? initial(),
      hover = -1,
      frame = 0,
      animation = 0
    let lastJump: Board['walk']['jump'] = null
    let home: Camera | null = null
    const sheets = () => live.current.board?.walk.items ?? []
    let pinned = -1,
      space = false
    const points = new Map<number, Point>()
    let drag: {start: Point; id: number; moved: boolean} | null = null
    let lastTap: {id: number; t: number} | null = null
    function render() {
      frame = 0
      const cards = sheets()
      if (plane.current)
        plane.current.style.transform = 'translate(' + cam.x + 'px,' + cam.y + 'px) scale(' + cam.zoom + ')'
      const gap = 22 * 2 ** (Math.log2(cam.zoom) % 1)
      el.style.backgroundSize = gap + 'px ' + gap + 'px'
      el.style.backgroundPosition = cam.x + p.width / 2 + 'px ' + (cam.y + p.height / 2) + 'px'
      el.dataset.hovered = String(hover >= 0)
      paint(el, graph, p, cam, hover >= 0 ? hover : pinned, live.current.labels && !cards.length)
      if (live.current.minimap) drawMini(overview, graph, p, cam, cards)
      setZoom(Math.round(cam.zoom * 100))
    }
    function draw() {
      if (!frame) frame = requestAnimationFrame(render)
    }
    function stop() {
      cancelAnimationFrame(animation)
    }
    function move(next: Camera, animate = true) {
      stop()
      if (!animate || !live.current.motion) {
        cam = next
        draw()
        return
      }
      const from = cam,
        start = performance.now()
      function tick(t: number) {
        const v = 1 - (1 - Math.min(1, Math.max(0, t - start) / 175)) ** 3
        cam = {
          zoom: from.zoom + (next.zoom - from.zoom) * v,
          x: from.x + (next.x - from.x) * v,
          y: from.y + (next.y - from.y) * v,
        }
        draw()
        if (v < 1) animation = requestAnimationFrame(tick)
      }
      animation = requestAnimationFrame(tick)
    }
    function scale(factor: number, point: Point, animate = false) {
      const zoom = Math.min(sheets().length ? 3 : 24, Math.max(sheets().length ? 0.015 : 0.18, cam.zoom * factor))
      const x = point.x - p.width / 2,
        y = point.y - p.height / 2
      move({zoom, x: x - ((x - cam.x) * zoom) / cam.zoom, y: y - ((y - cam.y) * zoom) / cam.zoom}, animate)
    }
    function frameCards(rect: Rect, preferred = 1) {
      const zoom = Math.max(0.015, Math.min(preferred, (p.width - 32) / rect.w, Math.max(80, p.height - 148) / rect.h))
      move({zoom, x: -(rect.x + rect.w / 2) * zoom, y: -(rect.y + rect.h / 2) * zoom - 9})
    }
    function read(to: string, from?: string) {
      const cards = sheets(),
        card = cards.find((c) => c.path === to),
        source = cards.find((c) => c.path === from)
      if (!card) return
      const frame = source ? bounds([card, source]) : card
      // Keep both ends of a hop visible when they fit at reading scale.
      if (source && frame.w * 0.85 < p.width - 36 && frame.h * 0.85 < p.height - 148) frameCards(frame)
      else frameCards(card)
    }
    function reveal(force: boolean) {
      if (sheets().length) {
        const current = live.current.board?.walk.active
        if (force && current) read(current)
        return
      }
      if (pinned < 0) return
      const x = p.x[pinned] * cam.zoom,
        y = p.y[pinned] * cam.zoom
      if (force || Math.abs(x + cam.x) > p.width / 2 - 35 || Math.abs(y + cam.y) > p.height / 2 - 55)
        move({zoom: cam.zoom, x: -x, y: -y})
    }
    function update() {
      const walk = live.current.board?.walk
      if (walk?.items.length) {
        const entering = !home
        if (entering) home = {...cam}
        if (entering || (walk.jump && lastJump !== walk.jump)) {
          hover = -1
          if (walk.active) read(walk.active, walk.jump?.from)
        }
        lastJump = walk.jump
      } else if (home) {
        move(home)
        home = null
        lastJump = null
      }
      const i = graph.index.get(walk?.active || live.current.selected || '') ?? -1
      if (i !== pinned) {
        hover = -1
        pinned = i
        reveal(false)
      }
      cursor()
      draw()
    }
    function resize() {
      const w = el.clientWidth,
        h = el.clientHeight
      if (!w || !h) return
      if (w !== p.width || h !== p.height) {
        stop()
        const next = project(layout!.result, w, h)
        // Keep dragged nodes at their relative positions while opening panels.
        for (const i of moved) {
          next.x[i] = (p.x[i] * w) / p.width
          next.y[i] = (p.y[i] * h) / p.height
        }
        if (!sheets().length) cam = {zoom: cam.zoom, x: (cam.x * w) / p.width, y: (cam.y * h) / p.height}
        p = next
        reveal(false)
      }
      draw()
    }
    function action(a: Action) {
      hover = -1
      if (sheets().length && (a === 'fit' || a === 'reset')) {
        if (a === 'fit') frameCards(bounds(sheets()))
        else reveal(true)
        return
      }
      if (a === 'fit' || a === 'reset') {
        if (a === 'reset') {
          moved.clear()
          p = project(layout!.result, p.width, p.height)
        }
        const next = initial()
        // A node dragged while zoomed out can be outside the original bounds.
        for (const i of moved) {
          next.zoom = Math.min(
            next.zoom,
            Math.max(0.18, (p.width / 2 - 20) / Math.max(1, Math.abs(p.x[i]))),
            Math.max(0.18, (p.height / 2 - 30) / Math.max(1, Math.abs(p.y[i])))
          )
        }
        move(next)
      } else if (a === 'locate') reveal(true)
      else scale(a === 'in' ? 1.3 : 1 / 1.3, {x: p.width / 2, y: p.height / 2}, true)
    }
    function local(e: MouseEvent): Point {
      const b = el.getBoundingClientRect()
      return {x: e.clientX - b.left, y: e.clientY - b.top}
    }
    function cursor() {
      el.style.cursor = drag?.moved
        ? 'grabbing'
        : space || live.current.mode === 'hand'
          ? 'grab'
          : hover >= 0
            ? 'pointer'
            : 'default'
    }
    const moved = saved?.moved ?? new Set<number>()
    function down(e: PointerEvent) {
      if (e.button > 1) return
      el.focus({preventScroll: true})
      stop()
      el.setPointerCapture(e.pointerId)
      const start = local(e)
      points.set(e.pointerId, start)
      const id =
        space || e.button === 1 || live.current.mode === 'hand'
          ? -1
          : hit(p, cam, start, e.pointerType === 'touch' ? 10 : 4)
      drag = {start, id, moved: points.size > 1}
      hover = -1
      cursor()
      draw()
    }
    function pointer(e: PointerEvent) {
      const pos = local(e),
        prev = points.get(e.pointerId)
      if (!prev || !drag) {
        if (drag || e.pointerType === 'touch') return
        const next = space || live.current.mode === 'hand' ? -1 : hit(p, cam, pos, 4)
        if (next !== hover) {
          hover = next
          cursor()
          draw()
        }
        return
      }
      const dx = pos.x - prev.x,
        dy = pos.y - prev.y
      if (!drag.moved && Math.hypot(pos.x - drag.start.x, pos.y - drag.start.y) < 4) return
      drag.moved = true
      points.set(e.pointerId, pos)
      if (points.size > 1) {
        const other = [...points.values()].find((q) => q !== pos)!
        const before = Math.hypot(other.x - prev.x, other.y - prev.y)
        const after = Math.hypot(other.x - pos.x, other.y - pos.y)
        if (before > 0) scale(after / before, {x: (prev.x + other.x) / 2, y: (prev.y + other.y) / 2})
        cam.x += dx / 2
        cam.y += dy / 2
        drag.id = -1
      } else if (drag.id >= 0) {
        p.x[drag.id] += dx / cam.zoom
        p.y[drag.id] += dy / cam.zoom
        moved.add(drag.id)
        hover = drag.id
      } else {
        cam.x += dx
        cam.y += dy
      }
      cursor()
      draw()
    }
    function up(e: PointerEvent) {
      if (!points.delete(e.pointerId) || points.size || !drag) return
      const {id, moved} = drag
      drag = null
      hover = -1
      cursor()
      draw()
      if (moved || e.type !== 'pointerup' || space || live.current.mode === 'hand' || e.button !== 0) {
        lastTap = null
        return
      }
      const walk = live.current.board?.walk
      if (walk) {
        if (id >= 0) walk.open(graph.nodes[id].path, undefined, {x: p.x[id], y: p.y[id]})
        else live.current.onSelect(null)
        return
      }
      // Opening the inspector can resize the canvas between the two clicks.
      const twice =
        lastTap &&
        performance.now() - lastTap.t < 350 &&
        (lastTap.id === id || e.detail === 2 || Math.hypot(e.clientX - lastPoint.x, e.clientY - lastPoint.y) < 5)
      if (lastTap && twice) {
        live.current.onWalk(graph.nodes[lastTap.id].path)
        lastTap = null
        return
      }
      lastTap = id >= 0 ? {id, t: performance.now()} : null
      lastPoint = {x: e.clientX, y: e.clientY}
      live.current.onSelect(id >= 0 ? graph.nodes[id].path : null)
    }
    let lastPoint = {x: 0, y: 0}
    function leave() {
      if (!drag) {
        hover = -1
        cursor()
        draw()
      }
    }
    function wheel(e: WheelEvent) {
      e.preventDefault()
      hover = -1
      cursor()
      if (live.current.board && !e.ctrlKey && !e.metaKey && (e.deltaX || e.shiftKey)) {
        move({...cam, x: cam.x - (e.deltaX || e.deltaY), y: cam.y - (e.deltaX ? e.deltaY : 0)}, false)
        return
      }
      const dy = e.deltaY * (e.deltaMode === 1 ? 16 : 1)
      scale(Math.exp(-Math.max(-0.6, Math.min(0.6, dy * (e.ctrlKey ? 0.009 : 0.002)))), local(e))
    }
    // WKWebView sends magnification gestures separately from mouse-wheel zoom.
    let pinchScale = 1
    function pinch(event: Event) {
      const gesture = event as MouseEvent & {scale: number}
      if (!(gesture.scale > 0)) return
      event.preventDefault()
      if (event.type === 'gesturechange') scale(gesture.scale / pinchScale, local(gesture))
      pinchScale = gesture.scale
    }
    function key(e: KeyboardEvent) {
      if (e.type === 'keyup') {
        if (e.code === 'Space') {
          space = false
          delete el.parentElement!.dataset.space
          cursor()
        }
        return
      }
      if (
        e.altKey &&
        (e.key === 'ArrowLeft' || e.key === 'ArrowRight') &&
        live.current.board &&
        !document.querySelector('dialog[open], .popover:not(.walk-picker)') &&
        !(e.target instanceof HTMLInputElement)
      ) {
        e.preventDefault()
        live.current.board.walk.step(e.key === 'ArrowLeft' ? -1 : 1)
        return
      }
      if (
        e.altKey ||
        e.ctrlKey ||
        e.metaKey ||
        e.isComposing ||
        e.defaultPrevented ||
        document.querySelector('dialog[open], .tool-menus .popover, details[open] .walk-picker') ||
        (e.target instanceof HTMLElement && e.target.closest('input,select,textarea,[contenteditable]'))
      )
        return
      if (e.code === 'Space') {
        if (e.target instanceof HTMLButtonElement && e.target.matches(':focus-visible')) return
        e.preventDefault()
        space = true
        el.parentElement!.dataset.space = 'true'
        hover = -1
        cursor()
        draw()
      } else if (e.key === '=' || e.key === '+') action('in')
      else if (e.key === '-') action('out')
      else if (e.key === '0') action('fit')
      else if (e.key.toLowerCase() === 'v') setMode('cursor')
      else if (e.key.toLowerCase() === 'h') setMode('hand')
      else if (e.key.toLowerCase() === 'f') action(pinned >= 0 || sheets().length ? 'locate' : 'fit')
      else if (e.key === 'Enter' && pinned >= 0 && !(e.target instanceof HTMLButtonElement))
        live.current.onWalk(graph.nodes[pinned].path)
    }
    function blur() {
      space = false
      delete el.parentElement!.dataset.space
      points.clear()
      drag = null
      leave()
    }
    function navigate(e: PointerEvent) {
      if (e.type === 'pointerdown') overview.setPointerCapture(e.pointerId)
      else if (!overview.hasPointerCapture(e.pointerId)) return
      const box = overview.getBoundingClientRect(),
        {unit, cx, cy} = miniFrame(p, box.width, box.height, sheets())
      move(
        {
          zoom: cam.zoom,
          x: (-(e.clientX - box.left - box.width / 2) / unit - cx) * cam.zoom,
          y: (-(e.clientY - box.top - box.height / 2) / unit - cy) * cam.zoom,
        },
        false
      )
    }
    const events = new AbortController(),
      options = {signal: events.signal}
    el.addEventListener('pointerdown', down, options)
    el.addEventListener('pointermove', pointer, options)
    el.addEventListener('pointerleave', leave, options)
    el.addEventListener('pointerup', up, options)
    el.addEventListener('pointercancel', up, options)
    el.parentElement!.addEventListener(
      'wheel',
      (e) => {
        if (e.target === el || e.ctrlKey || e.metaKey) wheel(e)
      },
      {...options, passive: false}
    )
    for (const kind of ['gesturestart', 'gesturechange'])
      el.parentElement!.addEventListener(kind, pinch, {...options, passive: false})
    window.addEventListener('keydown', key, options)
    window.addEventListener('keyup', key, options)
    window.addEventListener('blur', blur, options)
    overview.addEventListener('pointerdown', navigate, options)
    overview.addEventListener('pointermove', navigate, options)
    const resizeObserver = new ResizeObserver(resize)
    resizeObserver.observe(el)
    const theme = new MutationObserver(draw)
    theme.observe(document.documentElement, {attributes: true, attributeFilter: ['data-theme']})
    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', draw, options)
    controller.current = {action, update}
    setZoom(Math.round(cam.zoom * 100))
    resize()
    update()
    return () => {
      views.set(nodes, {edges, result: layout.result, p, cam: home ?? cam, moved})
      controller.current = null
      events.abort()
      resizeObserver.disconnect()
      theme.disconnect()
      cancelAnimationFrame(frame)
      stop()
    }
  }, [layout, graph, nodes, edges])

  const control = (id: Action, icon: string, title: string) => (
    <button title={title} aria-label={title} disabled={busy} onClick={() => controller.current?.action(id)}>
      <Icon name={icon} />
    </button>
  )
  return (
    <div
      className="global-plot"
      data-reading={!!walk?.items.length}
      data-overview={zoom < 50}
      data-mode={mode}
      data-busy={busy}
      aria-busy={busy}
    >
      <canvas
        className="global-stage"
        tabIndex={-1}
        ref={canvas}
        role="img"
        aria-label={nodes.length + ' 个节点、' + edges.length + ' 条关系的图谱'}
      />
      {props.board && (
        <>
          <WalkLayer board={props.board} plane={plane} />
          <WalkBar board={props.board} />
        </>
      )}
      {busy && (
        <div className="global-progress" role={error ? 'alert' : 'status'}>
          {error || '正在布局…'}
        </div>
      )}
      <div className="global-camera" role="toolbar" aria-label="图谱工具">
        <button
          title="选择与拖动节点 (V)"
          aria-label="选择节点"
          aria-pressed={mode === 'cursor'}
          onClick={() => setMode('cursor')}
        >
          <Icon name="cursor" />
        </button>
        <button
          title="平移画布 (H)"
          aria-label="平移画布"
          aria-pressed={mode === 'hand'}
          onClick={() => setMode('hand')}
        >
          <Icon name="hand" />
        </button>
        <i />
        {control('out', 'minus', '缩小图谱')}
        <button
          className="zoom-value"
          title={walk?.items.length ? '恢复阅读比例' : '重置缩放和节点位置'}
          disabled={busy}
          onClick={() => controller.current?.action('reset')}
        >
          {zoom}%
        </button>
        {control('in', 'plus', '放大图谱')}
        <i />
        {control('fit', 'fit', walk?.items.length ? '查看所有卡片' : '适应全图')}
        {(selected || walk?.active) && control('locate', 'focus', '定位选中笔记')}
      </div>
      <div className="minimap" hidden={!minimap || busy}>
        <canvas ref={mini} aria-label="图谱导航缩略图" title="点击或拖动，快速定位" />
      </div>
    </div>
  )
}
