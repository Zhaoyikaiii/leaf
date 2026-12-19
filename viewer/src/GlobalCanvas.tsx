import {tr} from './i18n.ts'
import {useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode} from 'react'
import {layoutSteps} from './globalLayout'
import {CanvasViews, type Drawing} from './canvasViews'
import {native} from './api'
import {geometry, initial, project, hit, pixelRatio, drawMini, miniFrame, readPalette, type Point, type Camera} from './graphDrawing.ts'
import {graphRenderer} from './graphGL.ts'
import type {GlobalData} from './globalTypes'
import {Icon} from './Icon'
import {WalkLayer, WalkBar, WalkDock, tileVisibleNotes, type Board} from './WalkLayer'
import {OutlineHost} from './NoteOutline'
import {canvasPoint, canvasViewport} from './boardGeometry.ts'
import {walkCamera, type CardAction} from './boardViewport.ts'
import {stepCameraZoom, wheelZoom, zoomAround} from './cameraZoom'
import {matchesCombo, resolveShortcut} from './commands'
import {useView} from './store'

interface Props extends GlobalData {
  filterControls: ReactNode
  board: Board; center: string | null; showGraph?: boolean; labels: boolean; minimap: boolean; grid?: boolean; motion: boolean
}
type Action = 'in' | 'out' | 'fit' | 'locate' | 'reset'
function planeTransform(c: Camera, width = 0, height = 0, moving = false) {
  const dpr = window.devicePixelRatio || 1
  const snap = (v: number, size: number) => {
    if (moving) return v
    const half = size / 2
    return Math.round((half + v) * dpr) / dpr - half
  }
  const x = snap(c.x, width), y = snap(c.y, height)
  return Math.abs(c.zoom - 1) < 1e-4 ? `translate(${x}px,${y}px)` : `translate(${x}px,${y}px) scale(${c.zoom})`
}

function createSnapshot({root, groups}: Board['walk']) {
  const key = 'wuwei.camera.v1.' + root, store = () => (native ? localStorage : sessionStorage)
  let raw: string | null = null
  try { if (root) raw = store().getItem(key) } catch {}
  const views = new CanvasViews(groups, raw)
  return {
    views,
    save() {
      if (!root) return
      const next = views.serialize()
      if (next !== raw) try { store().setItem(key, next); raw = next } catch {}
    },
  }
}

export default function GlobalCanvas(props: Props) {
  const {nodes, edges, center, showGraph = true, labels, minimap, grid = true} = props
  const plane = useRef<HTMLDivElement>(null), zoomBtn = useRef<HTMLButtonElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null), surface = useRef<HTMLCanvasElement>(null)
  const mini = useRef<HTMLCanvasElement>(null)
  const {walk, cards} = props.board, {id, scope} = walk.group
  const layer = center ? 'local' : scope.relation || nodes.length !== cards.size ? 'filtered' : 'global'
  const {views, save} = useMemo(() => createSnapshot(walk), [walk.root])
  const prevCards = useRef(cards), zoomPct = useRef(100)
  const hasVisibleCards = !!(walk.visible.length || props.board.terminals?.visible.length)
  const cached = useMemo(() => views.find(nodes, edges), [views, nodes, edges])
  const graph = useMemo(() => cached?.graph ?? geometry(nodes, edges), [cached, nodes, edges])
  const [layout, setLayout] = useState<Drawing | null>(null)
  const drawing = cached ?? (layout?.graph === graph ? layout : null), busy = !drawing
  const [error, setError] = useState('')
  const [mode, setMode] = useState<'cursor' | 'hand'>('cursor')
  const [overview, setOverview] = useState(false)
  const [minimapActive, setMinimapActive] = useState(false)
  const [navSignal, setNavSignal] = useState(0)
  const minimapTimer = useRef<number | undefined>(undefined)
  const minimapHover = useRef(false)
  const cardDragging = useRef(false)
  const live = useRef({...props, mode, grid, showGraph, hasVisibleCards})
  const controller = useRef<{update: () => void; action: (a: Action) => void} | null>(null)
  const locate = useCallback(() => controller.current?.action('locate'), [])

  const revealMinimap = useCallback((hold = false) => {
    setMinimapActive(true)
    window.clearTimeout(minimapTimer.current)
    if (!hold && !minimapHover.current && !cardDragging.current) {
      minimapTimer.current = window.setTimeout(() => setMinimapActive(false), 1100)
    }
  }, [])
  const notifyNavigation = useCallback((hold = false) => {
    revealMinimap(hold)
    setNavSignal(n => n + 1)
  }, [revealMinimap])
  const onCardInteract = useCallback((active: boolean) => {
    cardDragging.current = active
    if (active) {
      notifyNavigation(true)
      controller.current?.update()
    } else {
      revealMinimap(false)
    }
  }, [notifyNavigation, revealMinimap])
  useEffect(() => () => window.clearTimeout(minimapTimer.current), [])

  const syncZoomUI = (z: number) => {
    const pct = Math.round(z * 100), previous = zoomPct.current
    if (pct === previous) return
    zoomPct.current = pct
    if (zoomBtn.current) zoomBtn.current.textContent = pct + '%'
    if ((pct < 50) !== (previous < 50)) setOverview(pct < 50)
  }

  useLayoutEffect(() => { if (prevCards.current !== cards) { prevCards.current = cards; views.invalidate(walk.groups) } }, [views, cards])
  useLayoutEffect(() => { views.prune(walk.groups); save() }, [views, save, id, walk.groups.length])
  useLayoutEffect(() => { live.current = {...props, mode, grid, showGraph, hasVisibleCards} })
  useLayoutEffect(() => { controller.current?.update() }, [center, mode, showGraph, labels, minimap, grid, walk.visible, walk.jump, walk.active, hasVisibleCards])

  useEffect(() => {
    let cancelled = false, timer: ReturnType<typeof setTimeout>, worker: Worker | undefined
    setError('')
    if (cached) return
    const input = {count: graph.count, ends: graph.ends}
    const inSlices = () => {
      const steps = layoutSteps(input)
      const run = () => {
        if (cancelled) return
        try {
          const until = performance.now() + 8
          do { const part = steps.next(); if (part.done) return setLayout({graph, edges, result: part.value}) } while (performance.now() < until)
          timer = setTimeout(run, 0)
        } catch (e) { setError(String(e)) }
      }
      run()
    }
    try {
      worker = new Worker(new URL('assets/globalLayout.js', document.baseURI), {type: 'module'})
      worker.onmessage = ({data}) => { if (!cancelled) { worker?.terminate(); data.error ? setError(data.error) : setLayout({graph, edges, result: data.layout}) } }
      worker.onerror = (e) => { e.preventDefault(); worker?.terminate(); inSlices() }
      worker.postMessage(input)
    } catch { inSlices() }
    return () => { cancelled = true; worker?.terminate(); clearTimeout(timer) }
  }, [graph, cached, edges])

  useLayoutEffect(() => {
    if (!drawing) {
      canvas.current!.width = surface.current!.width = 0
      const waiting = views.camera(id) ?? initial()
      walk.viewportCenter.current = canvasViewport(waiting, canvas.current!.clientWidth, canvas.current!.clientHeight)
      if (plane.current) {
        plane.current.style.transform = planeTransform(waiting, canvas.current?.clientWidth || 0, canvas.current?.clientHeight || 0, false)
      }
      syncZoomUI(waiting.zoom)
      return
    }
    const el = canvas.current!, base = surface.current!, overviewCanvas = mini.current!, plot = el.parentElement!
    let palette = readPalette(el), origin: DOMRect, miniBox: DOMRect
    const scene = views.enter(id, layer, drawing), saved = scene.view, restored = saved ?? views.resume(id), {result} = drawing
    let p = saved?.p ?? project(result, el.clientWidth, el.clientHeight)
    let cam = restored?.cam ?? initial(), hover = -1, frame = 0, animation = 0
    let lastJump = restored?.lastJump ?? null, docked = saved?.docked ?? walk.docked.length
    const sheets = () => live.current.board.walk.visible
    const pin = () => graph.index.get(live.current.board.walk.active || live.current.center || '') ?? -1
    let pinned = saved?.pinned ?? (restored ? pin() : -1), space = false, destination: Camera | null = null, wheelZooming = false
    let timer: ReturnType<typeof setTimeout>, settleTimer: ReturnType<typeof setTimeout> | undefined, resizeTimer: number | undefined
    let drag: {start: Point; id: number; moved: boolean} | null = null, pinchScale = 1
    const points = new Map<number, Point>(), moved = saved?.moved ?? new Set<number>()

    let lastTransform = ''
    const moving = () => !!(animation || settleTimer || (drag?.moved && drag.id < 0))
    const applyPlane = () => {
      if (!plane.current || !live.current.hasVisibleCards) return
      const transform = planeTransform(cam, p.width, p.height, moving())
      if (lastTransform === transform) return
      plane.current.style.transform = transform
      lastTransform = transform
    }
    const stop = () => {
      cancelAnimationFrame(animation)
      animation = 0; destination = null; wheelZooming = false
      clearTimeout(settleTimer)
      settleTimer = undefined
    }
    const persist = () => { clearTimeout(timer); views.remember(id, destination ?? cam); save() }
    const schedule = () => { clearTimeout(timer); timer = setTimeout(persist, 350) }
    const local = (e: MouseEvent): Point => ({x: e.clientX - origin.left, y: e.clientY - origin.top})
    const cursor = () => {
      const next = drag?.moved ? 'grabbing' : space || live.current.mode === 'hand' ? 'grab' : live.current.showGraph && hover >= 0 ? 'pointer' : 'default'
      if (el.style.cursor !== next) el.style.cursor = next
    }

    function renderMini() {
      if (!live.current.minimap) return
      const visible = live.current.showGraph, preview = visible && (resizeTimer !== undefined || (drag?.moved && drag.id >= 0))
      drawMini(overviewCanvas, graph, p, cam, sheets(), palette, visible, miniBox, preview ? moved : undefined)
    }
    function render() {
      frame = 0
      const {showGraph, grid, hasVisibleCards, labels} = live.current, hovered = showGraph && hover >= 0
      walk.viewportCenter.current = canvasViewport(cam, p.width, p.height)
      renderMini()
      renderer.draw(p, cam, palette, {
        showGraph, focus: hovered ? hover : pinned, labels: labels && !sheets().length,
        // 阅读时悬停只提亮图谱，抵消共用画布从 .42 到 .76 的透明度变化。
        gridOpacity: !grid ? 0 : hasVisibleCards && hovered ? 0.42 / 0.76 : 1,
        dragging: !!drag?.moved && drag.id >= 0, moving: !!(animation || settleTimer), resizing: resizeTimer !== undefined,
      })
      applyPlane()
      if (plot.dataset.hovered !== String(hovered)) plot.dataset.hovered = String(hovered)
      syncZoomUI(cam.zoom)
    }
    const draw = () => { if (!frame && !animation) frame = requestAnimationFrame(render) }
    const refreshTheme = () => { palette = readPalette(el); draw() }

    function move(next: Camera, animate = true) {
      stop(); schedule()
      if (!animate || !live.current.motion) {
        const zoomed = next.zoom !== cam.zoom
        cam = next
        // Snap the card plane and settle the Canvas2D fallback after the last delta.
        if (!drag || zoomed) settleTimer = setTimeout(() => {
          settleTimer = undefined
          if (renderer.fallback && live.current.showGraph) draw()
          else applyPlane()
        }, 120)
        draw(); return
      }
      cancelAnimationFrame(frame); frame = 0
      destination = next
      const from = cam
      let start = 0
      const tick = (t: number) => {
        if (!start) start = t
        const v = 1 - (1 - Math.min(1, (t - start) / 175)) ** 3
        cam = {zoom: from.zoom + (next.zoom - from.zoom) * v, x: from.x + (next.x - from.x) * v, y: from.y + (next.y - from.y) * v}
        if (v < 1) animation = requestAnimationFrame(tick)
        else { cam = next; animation = 0; destination = null }
        render()
      }
      animation = requestAnimationFrame(tick)
    }
    const zoomLimits = () => (sheets().length ? {min: 0.015, max: 3} : {min: 0.18, max: 24})
    function scale(factor: number, pt: Point, animate = false) {
      move(zoomAround(cam, factor, pt, p, zoomLimits()), animate)
    }
    function smoothScale(factor: number, pt: Point) {
      const base = wheelZooming && destination ? destination : cam
      const next = zoomAround(base, factor, pt, p, zoomLimits())
      if (!live.current.motion) { move(next, false); return }
      if (!wheelZooming && next.zoom === base.zoom && next.x === base.x && next.y === base.y) return
      if (!wheelZooming) stop()
      schedule()
      destination = next
      wheelZooming = true
      if (animation) return
      cancelAnimationFrame(frame); frame = 0
      let last = 0
      const tick = (now: number) => {
        if (!destination || !wheelZooming) { animation = 0; return }
        const dt = last ? now - last : 16
        last = now
        const step = stepCameraZoom(cam, destination, dt)
        cam = step.cam
        if (step.done) { animation = 0; destination = null; wheelZooming = false }
        render()
        if (!step.done) animation = requestAnimationFrame(tick)
      }
      animation = requestAnimationFrame(tick)
    }
    function frameCards(action: CardAction) {
      const next = walkCamera(plot, live.current.board.walk, action)
      if (next) move(next)
    }
    function revealNode(force: boolean) {
      if (!live.current.showGraph || pinned < 0) return
      const x = p.x[pinned] * cam.zoom, y = p.y[pinned] * cam.zoom
      if (force || Math.abs(x + cam.x) > p.width / 2 - 35 || Math.abs(y + cam.y) > p.height / 2 - 55) move({zoom: cam.zoom, x: -x, y: -y})
    }
    function update() {
      const w = live.current.board.walk
      if (w.visible.length && w.jump !== lastJump) {
        hover = -1
        frameCards('jump')
      } else if (w.docked.length > docked && w.visible.length === 1) frameCards('locate')
      lastJump = w.jump
      docked = w.docked.length
      if (!live.current.showGraph) hover = -1
      const i = pin()
      if (i !== pinned) { hover = -1; pinned = i }
      // A previously empty plane needs the current camera before its first visible frame.
      applyPlane(); cursor(); draw()
    }
    let resizeFrame: number | undefined, ratio = pixelRatio()
    function resize(restoring = false) {
      resizeFrame = undefined
      origin = el.getBoundingClientRect()
      const box = overviewCanvas.getBoundingClientRect(), dpr = pixelRatio()
      const sameMini = miniBox?.width === box.width && miniBox.height === box.height
      miniBox = box
      const w = el.clientWidth, h = el.clientHeight
      if (!w || !h || (w === p.width && h === p.height && sameMini && ratio === dpr)) return
      ratio = dpr
      if (w !== p.width || h !== p.height) {
        stop()
        const next = project(result, w, h), scaled = (c: Camera) => ({zoom: c.zoom, x: (c.x * w) / p.width, y: (c.y * h) / p.height})
        for (const i of moved) { next.x[i] = (p.x[i] * w) / p.width; next.y[i] = (p.y[i] * h) / p.height }
        if (!sheets().length) cam = scaled(cam)
        p = next; schedule()
        if (!restoring) {
          clearTimeout(resizeTimer)
          resizeTimer = window.setTimeout(() => {
            resizeTimer = undefined
            if (!drag && !moving()) {
              if (sheets().length) frameCards('resize')
              else revealNode(false)
            }
            draw()
          }, 150)
        }
      }
      if (!restoring && !animation) { cancelAnimationFrame(frame); render() }
    }
    const queueResize = () => { resizeFrame ??= requestAnimationFrame(() => resize()) }
    function action(a: Action) {
      hover = -1
      notifyNavigation(false)
      if (sheets().length && a !== 'in' && a !== 'out') return frameCards(a)
      if (a === 'fit' || a === 'reset') {
        if (a === 'reset') { moved.clear(); p = project(result, p.width, p.height) }
        const next = initial()
        for (const i of moved) next.zoom = Math.min(next.zoom, Math.max(0.18, (p.width / 2 - 20) / Math.max(1, Math.abs(p.x[i]))), Math.max(0.18, (p.height / 2 - 30) / Math.max(1, Math.abs(p.y[i]))))
        move(next)
      } else if (a === 'locate') revealNode(true)
      else scale(a === 'in' ? 1.3 : 1 / 1.3, {x: p.width / 2, y: p.height / 2}, true)
    }

    const evs = new AbortController(), opt = {signal: evs.signal}
    const renderer = graphRenderer(base, el, graph, draw, evs.signal)
    el.addEventListener('dblclick', (e) => {
      const pt = local(e)
      if (!space && live.current.mode === 'cursor' && (!live.current.showGraph || hit(p, cam, pt, 4) < 0)) live.current.board.create(canvasPoint(cam, pt.x - p.width / 2, pt.y - p.height / 2))
    }, opt)
    el.addEventListener('pointerdown', (e) => {
      if (e.button > 1) return
      el.focus({preventScroll: true}); stop(); el.setPointerCapture(e.pointerId)
      const start = local(e)
      points.set(e.pointerId, start)
      drag = {start, id: !live.current.showGraph || space || e.button === 1 || live.current.mode === 'hand' ? -1 : hit(p, cam, start, e.pointerType === 'touch' ? 10 : 4), moved: points.size > 1}
      hover = -1; cursor(); draw()
    }, opt)
    el.addEventListener('pointermove', (e) => {
      if (!drag && moving()) return
      const pos = local(e), prev = points.get(e.pointerId)
      if (!prev || !drag) {
        if (!drag && e.pointerType !== 'touch') {
          const next = !live.current.showGraph || space || live.current.mode === 'hand' ? -1 : hit(p, cam, pos, 4)
          if (next !== hover) { hover = next; cursor(); draw() }
        }
        return
      }
      const dx = pos.x - prev.x, dy = pos.y - prev.y
      if (!drag.moved && Math.hypot(pos.x - drag.start.x, pos.y - drag.start.y) < 4) return
      drag.moved = true; points.set(e.pointerId, pos)
      notifyNavigation(true)
      if (points.size > 1) {
        const other = [...points.values()].find((q) => q !== pos)!
        const before = Math.hypot(other.x - prev.x, other.y - prev.y), after = Math.hypot(other.x - pos.x, other.y - pos.y)
        if (before > 0) scale(after / before, {x: (prev.x + other.x) / 2, y: (prev.y + other.y) / 2})
        cam.x += dx / 2; cam.y += dy / 2; drag.id = -1
      } else if (drag.id >= 0) {
        p.x[drag.id] += dx / cam.zoom; p.y[drag.id] += dy / cam.zoom
        p.revision++; moved.add(drag.id); hover = drag.id
      } else { cam.x += dx; cam.y += dy; schedule() }
      cursor(); draw()
    }, opt)
    const up = (e: PointerEvent) => {
      if (!points.delete(e.pointerId) || points.size || !drag) return
      const {id: nodeId, moved: wasMoved} = drag
      drag = null; hover = -1; cursor(); draw()
      if (wasMoved) revealMinimap(false)
      if (!wasMoved && e.type === 'pointerup' && !space && live.current.mode === 'cursor' && e.button === 0 && live.current.showGraph && nodeId >= 0)
        live.current.board.walk.open(graph.nodes[nodeId].path, undefined, {x: p.x[nodeId], y: p.y[nodeId]})
    }
    const leave = () => { if (!drag) { hover = -1; cursor(); draw() } }
    el.addEventListener('pointerleave', leave, opt)
    el.addEventListener('pointerup', up, opt)
    el.addEventListener('pointercancel', up, opt)
    plot.addEventListener('wheel', (e) => {
      if (e.target !== el && !e.ctrlKey && !e.metaKey) return
      e.preventDefault(); hover = -1; cursor(); notifyNavigation(false)
      if (!e.ctrlKey && !e.metaKey && (e.deltaX || e.shiftKey)) return move({...cam, x: cam.x - (e.deltaX || e.deltaY), y: cam.y - (e.deltaX ? e.deltaY : 0)}, false)
      const {factor, smooth} = wheelZoom(e)
      if (factor === 1) return
      if (smooth) smoothScale(factor, local(e))
      else scale(factor, local(e))
    }, {...opt, passive: false})
    for (const kind of ['gesturestart', 'gesturechange']) plot.addEventListener(kind, (ev) => {
      const g = ev as MouseEvent & {scale: number}
      if (!(g.scale > 0)) return
      ev.preventDefault()
      notifyNavigation(false)
      if (ev.type === 'gesturestart') { hover = -1; cursor(); draw() }
      if (ev.type === 'gesturechange') scale(g.scale / pinchScale, local(g))
      pinchScale = g.scale
    }, {...opt, passive: false})
    const key = (e: KeyboardEvent) => {
      if (e.type === 'keyup') { if (e.code === 'Space') { space = false; delete plot.dataset.space; cursor() } return }
      const inField = !!(document.querySelector('dialog[open], .popover') || (e.target instanceof HTMLElement && e.target.closest('input,select,textarea,[contenteditable],.herdr-screen[data-control=true]')))
      if (inField || e.isComposing || e.defaultPrevented) return
      const kb = useView.getState().keybindings
      if (sheets().length > 0 && matchesCombo(e, resolveShortcut('canvas.tile', kb))) {
        e.preventDefault()
        if (!e.repeat) tileVisibleNotes(plot, live.current.board.walk)
        return
      }
      if (matchesCombo(e, resolveShortcut('canvas.back', kb))) { e.preventDefault(); live.current.board.walk.step(-1); return }
      if (matchesCombo(e, resolveShortcut('canvas.forward', kb))) { e.preventDefault(); live.current.board.walk.step(1); return }
      if (matchesCombo(e, resolveShortcut('canvas.dockAll', kb))) { e.preventDefault(); live.current.board.walk.minimizeAll(); live.current.board.terminals?.minimizeAll(); return }
      if (matchesCombo(e, resolveShortcut('canvas.restoreAll', kb))) { e.preventDefault(); live.current.board.walk.restoreAll(); live.current.board.terminals?.restoreAll(); return }
      if (e.altKey || e.ctrlKey || e.metaKey) return
      if (e.code === 'Space') {
        if (e.target instanceof HTMLButtonElement && e.target.matches(':focus-visible')) return
        e.preventDefault(); space = true; plot.dataset.space = 'true'; hover = -1; cursor(); draw()
      } else if (e.key === '=' || e.key === '+') action('in')
      else if (e.key === '-') action('out')
      else if (e.key === '0') action('fit')
      else if (e.key.toLowerCase() === 'v') setMode('cursor')
      else if (e.key.toLowerCase() === 'h') setMode('hand')
      else if (e.key.toLowerCase() === 'f') action((live.current.showGraph && pinned >= 0) || sheets().length ? 'locate' : 'fit')
      else if (e.key === 'Enter' && live.current.showGraph && pinned >= 0 && e.target === el) live.current.board.local(graph.nodes[pinned].path)
    }
    window.addEventListener('keydown', key, opt)
    window.addEventListener('keyup', key, opt)
    window.addEventListener('blur', () => { space = false; delete plot.dataset.space; points.clear(); drag = null; leave() }, opt)
    window.addEventListener('pagehide', persist, opt)
    const navMini = (e: PointerEvent) => {
      if (e.type === 'pointerdown') { overviewCanvas.setPointerCapture(e.pointerId); notifyNavigation(true) }
      else if (e.type === 'pointerup' || e.type === 'pointercancel') { revealMinimap(false); return }
      else if (!overviewCanvas.hasPointerCapture(e.pointerId)) return
      const {left, top, width, height} = miniBox, {unit, cx, cy} = miniFrame(p, width, height, sheets())
      move({zoom: cam.zoom, x: (-(e.clientX - left - width / 2) / unit - cx) * cam.zoom, y: (-(e.clientY - top - height / 2) / unit - cy) * cam.zoom}, false)
    }
    overviewCanvas.addEventListener('pointerdown', navMini, opt)
    overviewCanvas.addEventListener('pointermove', navMini, opt)
    overviewCanvas.addEventListener('pointerup', navMini, opt)
    overviewCanvas.addEventListener('pointercancel', navMini, opt)
    const ro = new ResizeObserver(queueResize); ro.observe(el); ro.observe(overviewCanvas)
    window.addEventListener('resize', queueResize, opt)
    const theme = new MutationObserver(refreshTheme); theme.observe(document.documentElement, {attributes: true, attributeFilter: ['data-theme', 'data-palette']})
    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', refreshTheme, opt)
    controller.current = {action, update}
    resize(true); update(); cancelAnimationFrame(frame); render()
    return () => {
      persist()
      scene.view = {p, cam: destination ?? cam, moved, lastJump, docked, pinned}
      delete plot.dataset.space; delete plot.dataset.hovered; controller.current = null
      evs.abort(); ro.disconnect(); theme.disconnect(); cancelAnimationFrame(frame)
      if (resizeFrame !== undefined) cancelAnimationFrame(resizeFrame)
      clearTimeout(resizeTimer); stop(); renderer.dispose()
    }
  }, [drawing, graph, views, save, id, layer])

  const control = (act: Action, icon: string, title: string) => (
    <button title={title} aria-label={title} disabled={busy} onClick={() => controller.current?.action(act)}><Icon name={icon} /></button>
  )
  const hasDockedCards = !!(walk.docked.length || props.board.terminals?.docked.length)
  return (
    <div className="global-plot" data-graph={showGraph} data-reading={hasVisibleCards} data-overview={overview} data-mode={mode} data-busy={busy} aria-busy={busy}>
      <canvas className="global-gl" ref={surface} aria-hidden="true" />
      <canvas className="global-stage" width={0} tabIndex={-1} ref={canvas} role="img" aria-label={showGraph ? tr('{0} 个节点、{1} 条关系的图谱', nodes.length, edges.length) : tr('无限画布')} />
      <OutlineHost locate={locate} card={walk.visible.find((c) => c.path === walk.active)} navSignal={navSignal} overview={overview}>
        <WalkLayer board={props.board} plane={plane} overview={overview} onCardInteract={onCardInteract} />
      </OutlineHost>
      {busy && <div className="global-progress" role={error ? 'alert' : 'status'}>{error || tr('正在布局…')}</div>}
      <div className="canvas-toolbar">
        <div className="global-camera" role="toolbar" aria-label={tr('画布工具')}>
          <button title={tr('选择与拖动节点 (V)')} aria-label={tr('选择节点')} aria-pressed={mode === 'cursor'} onClick={() => setMode('cursor')}><Icon name="cursor" /></button>
          <button title={tr('平移画布 (H)')} aria-label={tr('平移画布')} aria-pressed={mode === 'hand'} onClick={() => setMode('hand')}><Icon name="hand" /></button>
          <i />
          {control('out', 'minus', tr('缩小画布'))}
          <button ref={zoomBtn} className="zoom-value" title={walk.visible.length ? tr('恢复阅读比例') : tr('重置缩放和节点位置')} disabled={busy} onClick={() => controller.current?.action('reset')}>100%</button>
          {control('in', 'plus', tr('放大画布'))}
          <i />
          {control('fit', 'fit', walk.visible.length ? tr('查看所有卡片') : tr('适应全图'))}
          {(showGraph ? (center || walk.active) : !!(walk.visible.length && walk.active)) && control('locate', 'focus', tr('定位选中笔记'))}
        </div>
        <div className="canvas-tools">
          {props.filterControls}
          <WalkBar board={props.board} />
        </div>
        {hasDockedCards && <WalkDock board={props.board} />}
      </div>
      <div className="minimap" hidden={!minimap || busy} data-visible={minimapActive}
        onPointerEnter={() => { minimapHover.current = true; window.clearTimeout(minimapTimer.current) }}
        onPointerLeave={() => { minimapHover.current = false; revealMinimap(false) }}>
        <canvas ref={mini} aria-label={tr('图谱导航缩略图')} title={tr('点击或拖动，快速定位')} />
      </div>
    </div>
  )
}
