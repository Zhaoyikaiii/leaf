import {useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState} from 'react'
import {layoutSteps} from './globalLayout'
import {CanvasViews, type Drawing} from './canvasViews'
import {native} from './api'
import {geometry, initial, project, hit, paint, drawMini, miniFrame, type Point, type Camera} from './graphDrawing'
import type {GlobalData} from './globalTypes'
import {Icon} from './Icon'

import {WalkLayer, WalkDock, readingArea, type Board} from './WalkLayer'
import {MinimizedAgentPills} from './AgentCard'
import {OutlineHost} from './NoteOutline'
import {bounds, canvasPoint, type Rect} from './boardGeometry'
import './noteOutline.css'

interface Props extends GlobalData {
  board: Board
  center: string | null
  labels: boolean
  minimap: boolean
  motion: boolean
}
type Action = 'in' | 'out' | 'fit' | 'locate' | 'reset'

function createSnapshot({root, groups}: Board['walk']) {
  const key = 'leaf.camera.v1.' + root
  const storage = () => (native ? localStorage : sessionStorage)
  let raw: string | null = null
  try {
    if (root) raw = storage().getItem(key)
  } catch {}
  const views = new CanvasViews(groups, raw)
  function save() {
    if (!root) return
    const next = views.serialize()
    if (next === raw) return
    try {
      storage().setItem(key, next)
      raw = next
    } catch {}
  }
  return {root, views, save}
}

function transform(cam: Camera) {
  return 'translate(' + cam.x + 'px,' + cam.y + 'px) scale(' + cam.zoom + ')'
}

export default function GlobalCanvas(props: Props) {
  const {nodes, edges, center, labels, minimap} = props
  const plane = useRef<HTMLDivElement>(null)
  const {walk, cards} = props.board
  const {id, scope} = walk.group
  const layer = center ? 'local' : scope.relation || nodes.length !== cards.size ? 'filtered' : 'global'
  const {views, save} = useMemo(() => createSnapshot(walk), [walk.root])
  const prevCards = useRef(cards)
  const canvas = useRef<HTMLCanvasElement>(null),
    mini = useRef<HTMLCanvasElement>(null)
  const cached = useMemo(() => views.find(nodes, edges), [views, nodes, edges])
  const graph = useMemo(() => cached?.graph ?? geometry(nodes, edges), [cached, nodes, edges])
  const [layout, setLayout] = useState<Drawing | null>(null)
  const drawing = cached ?? (layout?.graph === graph ? layout : null)
  const [error, setError] = useState('')
  const [mode, setMode] = useState<'cursor' | 'hand'>('cursor')
  const [zoom, setZoom] = useState(100)
  const live = useRef({...props, mode})
  const controller = useRef<{update: () => void; action: (a: Action) => void} | null>(null)
  const locate = useCallback(() => controller.current?.action('locate'), [])
  const busy = !drawing
  useLayoutEffect(() => {
    if (prevCards.current === cards) return
    prevCards.current = cards
    // Invalidate temporary node positions after the previous effect flushes its camera.
    views.invalidate(walk.groups)
  }, [views, cards])
  useLayoutEffect(() => {
    views.prune(walk.groups)
    save()
  }, [views, save, id, walk.groups.length])
  useLayoutEffect(() => {
    live.current = {...props, mode}
  })
  useLayoutEffect(() => {
    controller.current?.update()
  }, [center, mode, labels, minimap, walk.visible, walk.jump, walk.active])

  useEffect(() => {
    let cancelled = false,
      timer: ReturnType<typeof setTimeout>,
      worker: Worker | undefined
    setError('')
    if (cached) return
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
              setLayout({graph, edges, result: part.value})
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
      worker = new Worker(new URL('assets/globalLayout.js', document.baseURI), {type: 'module'})
      worker.onmessage = ({data}) => {
        if (cancelled) return
        worker?.terminate()
        if (data.error) setError(data.error)
        else setLayout({graph, edges, result: data.layout})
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
  }, [graph, cached, edges])

  useLayoutEffect(() => {
    if (!drawing) {
      // Never leave another group's nodes or card transform behind while a worker runs.
      canvas.current!.width = 0
      const waiting = views.camera(id) ?? initial()
      if (plane.current) plane.current.style.transform = transform(waiting)
      setZoom(Math.round(waiting.zoom * 100))
      return
    }
    const el = canvas.current!,
      overview = mini.current!
    const scene = views.enter(id, layer, drawing)
    const saved = scene.view
    const restored = saved ?? views.resume(id)
    const {result} = drawing
    let p = saved?.p ?? project(result, el.clientWidth, el.clientHeight)
    let cam = restored?.cam ?? initial(),
      hover = -1,
      frame = 0,
      animation = 0
    let lastJump = restored?.lastJump ?? null
    let home = restored?.home ?? null
    let docked = saved?.docked ?? walk.docked.length
    const sheets = () => live.current.board.walk.visible
    const pin = () => graph.index.get(live.current.board.walk.active || live.current.center || '') ?? -1
    let pinned = saved?.pinned ?? (restored ? pin() : -1),
      space = false
    let destination: Camera | null = null
    let timer: ReturnType<typeof setTimeout>
    function persist() {
      clearTimeout(timer)
      views.remember(id, destination ?? cam, home)
      save()
    }
    function schedule() {
      clearTimeout(timer)
      timer = setTimeout(persist, 350)
    }
    const points = new Map<number, Point>()
    let drag: {start: Point; id: number; moved: boolean} | null = null
    function render() {
      frame = 0
      const cards = sheets()
      walk.viewportCenter.current = canvasPoint(cam)
      if (plane.current) plane.current.style.transform = transform(cam)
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
      destination = null
    }
    function move(next: Camera, animate = true) {
      stop()
      schedule()
      if (!animate || !live.current.motion) {
        cam = next
        draw()
        return
      }
      destination = next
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
        else {
          cam = next
          destination = null
        }
      }
      animation = requestAnimationFrame(tick)
    }
    function scale(factor: number, point: Point, animate = false) {
      const zoom = Math.min(sheets().length ? 3 : 24, Math.max(sheets().length ? 0.015 : 0.18, cam.zoom * factor))
      const x = point.x - p.width / 2,
        y = point.y - p.height / 2
      move({zoom, x: x - ((x - cam.x) * zoom) / cam.zoom, y: y - ((y - cam.y) * zoom) / cam.zoom}, animate)
    }
    function frameCards(rect: Rect, minZoom = 0) {
      const area = readingArea(el.parentElement!, rect.w)
      const zoom = Math.max(0.015, Math.min(1, (p.width - 32) / rect.w, area.height / rect.h))
      if (zoom < minZoom) return false
      const offset = Math.min(-9, area.bottom - (p.height + rect.h * zoom) / 2)
      move({zoom, x: -(rect.x + rect.w / 2) * zoom, y: -(rect.y + rect.h / 2) * zoom + offset})
      return true
    }
    function read(to: string, from?: string) {
      const cards = sheets(),
        card = cards.find((c) => c.path === to),
        source = cards.find((c) => c.path === from)
      if (!card) return
      // Keep both ends of a hop visible when they fit at reading scale.
      if (source && frameCards(bounds([card, source]), 0.85)) return
      frameCards(card)
    }
    function reveal(force: boolean) {
      if (sheets().length) {
        const current = live.current.board.walk.active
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
      const walk = live.current.board.walk
      if (walk.visible.length) {
        const entering = !home
        if (entering) home = {...cam}
        if (entering || (walk.jump && lastJump !== walk.jump)) {
          hover = -1
          if (walk.jump?.fit) frameCards(bounds(walk.visible))
          else if (walk.active) read(walk.active, walk.jump?.from)
        } else if (walk.docked.length > docked && walk.visible.length === 1) {
          frameCards(walk.visible[0])
        }
        lastJump = walk.jump
      } else if (home) {
        move(home)
        home = null
        lastJump = null
      }
      docked = walk.docked.length
      const i = pin()
      if (i !== pinned) {
        hover = -1
        pinned = i
        reveal(false)
      }
      cursor()
      draw()
    }
    function resize(restoring = false) {
      const w = el.clientWidth,
        h = el.clientHeight
      if (!w || !h) return
      if (w !== p.width || h !== p.height) {
        stop()
        const next = project(result, w, h)
        // Keep dragged nodes at their relative positions while opening panels.
        for (const i of moved) {
          next.x[i] = (p.x[i] * w) / p.width
          next.y[i] = (p.y[i] * h) / p.height
        }
        function scaled(c: Camera) {
          return {zoom: c.zoom, x: (c.x * w) / p.width, y: (c.y * h) / p.height}
        }
        if (home) home = scaled(home)
        if (!sheets().length) cam = scaled(cam)
        p = next
        schedule()
        if (!restoring) {
          if (sheets().length && live.current.board.walk.jump?.fit) frameCards(bounds(sheets()))
          else reveal(!!sheets().length)
        }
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
          p = project(result, p.width, p.height)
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
        schedule()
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
      if (!moved && e.type === 'pointerup' && !space && live.current.mode === 'cursor' && e.button === 0 && id >= 0) {
        live.current.board.walk.open(graph.nodes[id].path, undefined, {x: p.x[id], y: p.y[id]})
      }
    }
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
      if (!e.ctrlKey && !e.metaKey && (e.deltaX || e.shiftKey)) {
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
        !document.querySelector('dialog[open], .popover') &&
        !(e.target instanceof HTMLElement && e.target.closest('input,select,textarea,[contenteditable]'))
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
        document.querySelector('dialog[open], .popover') ||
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
      else if (e.key === 'Enter' && pinned >= 0 && e.target === el) live.current.board.local(graph.nodes[pinned].path)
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
    el.addEventListener(
      'dblclick',
      (e) => {
        const point = local(e)
        if (!space && live.current.mode === 'cursor' && hit(p, cam, point, 4) < 0)
          live.current.board.create(canvasPoint(cam, point.x - p.width / 2, point.y - p.height / 2))
      },
      options
    )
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
    window.addEventListener('pagehide', persist, options)
    overview.addEventListener('pointerdown', navigate, options)
    overview.addEventListener('pointermove', navigate, options)
    const resizeObserver = new ResizeObserver(() => resize())
    resizeObserver.observe(el)
    const theme = new MutationObserver(draw)
    theme.observe(document.documentElement, {attributes: true, attributeFilter: ['data-theme']})
    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', draw, options)
    controller.current = {action, update}
    resize(true)
    update()
    cancelAnimationFrame(frame)
    render()
    const plot = el.parentElement!
    return () => {
      persist()
      scene.view = {p, cam: destination ?? cam, home, moved, lastJump, docked, pinned}
      delete plot.dataset.space
      controller.current = null
      events.abort()
      resizeObserver.disconnect()
      theme.disconnect()
      cancelAnimationFrame(frame)
      stop()
    }
  }, [drawing, graph, views, save, id, layer])

  const control = (id: Action, icon: string, title: string) => (
    <button title={title} aria-label={title} disabled={busy} onClick={() => controller.current?.action(id)}>
      <Icon name={icon} />
    </button>
  )
  return (
    <div
      className="global-plot"
      data-reading={!!walk.visible.length}
      data-docked={!!walk.docked.length}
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
      <OutlineHost locate={locate} cardWidth={walk.visible.find((c) => c.path === walk.active)?.w ?? 0}>
        <WalkLayer board={props.board} plane={plane} />
      </OutlineHost>
      {props.board.agents && <MinimizedAgentPills controller={props.board.agents} />}
      {!!walk.docked.length && <WalkDock board={props.board} />}
      {busy && (
        <div className="global-progress" role={error ? 'alert' : 'status'}>
          {error || '正在布局…'}
        </div>
      )}
      <div className="global-camera" role="toolbar" aria-label="画布工具">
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
        {control('out', 'minus', '缩小画布')}
        <button
          className="zoom-value"
          title={walk.visible.length ? '恢复阅读比例' : '重置缩放和节点位置'}
          disabled={busy}
          onClick={() => controller.current?.action('reset')}
        >
          {zoom}%
        </button>
        {control('in', 'plus', '放大画布')}
        <i />
        {control('fit', 'fit', walk.visible.length ? '查看所有卡片' : '适应全图')}
        {(center || walk.active) && control('locate', 'focus', '定位选中笔记')}
      </div>
      <div className="minimap" hidden={!minimap || busy}>
        <canvas ref={mini} aria-label="图谱导航缩略图" title="点击或拖动，快速定位" />
      </div>
    </div>
  )
}
