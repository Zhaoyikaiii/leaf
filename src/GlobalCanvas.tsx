import { CanvasEvent, Graph, GraphEvent, NodeEvent, type IElementEvent, type GraphData } from '@antv/g6'
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { layoutSteps, type GlobalLayout } from './globalLayout'
import type { GlobalNode, GlobalEdge } from './globalTypes'
import { clearFocus, paintFocus, type FocusDrawing } from './globalFocus'

interface Props {
  nodes: GlobalNode[]; edges: GlobalEdge[]; selected: string | null; active: boolean; motion: boolean
  onSelect: (path: string | null) => void; onWalk: (path: string) => void
}
interface Geometry { ends: Int32Array; indices: Map<string,number>; neighbors: number[][]; count: number }
interface Scene { width: number; height: number; ink: string; wire: string; accent: string }

function indexGraph(nodes: GlobalNode[], edges: GlobalEdge[]): Geometry {
  const indices = new Map(nodes.map((note,i) => [note.path,i]))
  const adjacent = nodes.map(() => new Set<number>())
  const ends = new Int32Array(edges.length * 2)
  edges.forEach((edge,i) => {
    const a = indices.get(edge.source), b = indices.get(edge.target)
    if (a === undefined || b === undefined) throw Error('图谱关系缺少端点。')
    ends[i*2] = a; ends[i*2+1] = b
    adjacent[a].add(b)
    adjacent[b].add(a)
  })
  return {ends, indices, neighbors: adjacent.map(group => [...group]), count: nodes.length}
}

// Canvas resolves host tokens including oklch() into sRGB for the G6 renderer.
function readScene(el: HTMLElement): Scene {
  const styles = getComputedStyle(el)
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = 1
  const ctx = canvas.getContext('2d', {willReadFrequently:true})!
  function channels(value: string) {
    ctx.clearRect(0,0,1,1); ctx.fillStyle = value; ctx.fillRect(0,0,1,1)
    const [r,g,b] = ctx.getImageData(0,0,1,1).data
    return [r,g,b]
  }
  const rgb = (parts: number[]) => 'rgb(' + parts.join(',') + ')'
  function luminance(parts: number[]) {
    const linear = parts.map(n => n <= 10 ? n / 3294.6 : ((n / 255 + .055) / 1.055) ** 2.4)
    return .2126 * linear[0] + .7152 * linear[1] + .0722 * linear[2] + .05
  }
  const background = luminance(channels(styles.backgroundColor))
  const hostAccent = [styles.outlineColor, styles.caretColor].map(channels).find(parts => {
    const lightness = luminance(parts)
    return Math.max(...parts) - Math.min(...parts) >= 32 &&
      Math.max(lightness, background) / Math.min(lightness, background) >= 3
  })
  return {width: el.clientWidth, height: el.clientHeight, ink: rgb(channels(styles.color)),
    wire: rgb(channels(styles.borderTopColor)), accent: rgb(hostAccent ?? channels(styles.textDecorationColor))}
}

function chart(model: Geometry, layout: GlobalLayout, scene: Scene, notes: GlobalNode[]) {
  const {width,height,ink,wire} = scene
  const [x0,y0,x1,y1] = layout.bounds
  const pad = Math.min(27, Math.max(9,width*.017))
  const showTitles = model.count <= (width < 560 ? 6 : 12)
  const xPad = showTitles ? Math.min(72, width * .2) : pad
  const yPad = showTitles ? Math.max(30, pad) : pad
  const dx = Math.max(1,x1-x0), dy = Math.max(1,y1-y0)
  const sx = (width-2*xPad)/dx, sy = (height-2*yPad)/dy
  // Let portrait and landscape canvases use their space, with a bounded aspect
  // change so recognisable neighborhoods survive resizing.
  const xScale = Math.min(sx,sy*1.55), yScale = Math.min(sy,sx*1.55)
  const unit = Math.max(1.55, Math.min(5.5, Math.sqrt(width*height / Math.max(1,model.count))*.20))
  const points = new Float32Array(model.count * 3)
  const data: GraphData = {
    nodes: Array.from({length:model.count}, (_,i) => {
      const x = width/2+(layout.xy[2*i]-(x0+x1)/2)*xScale
      const y = height/2+(layout.xy[2*i+1]-(y0+y1)/2)*yScale
      const size = Math.max(showTitles ? 8 : 0, Math.min(23, unit*(.72 + Math.log1p(layout.degree[i])*.45)))
      points.set([x,y,size/2], i*3)
      return { id: 'n:'+i, style: { x, y, size, fill: ink, lineWidth: 0,
        increasedLineWidthForHitTesting: 4, label: showTitles, cursor: 'pointer',
        ...(showTitles && {labelText: abbreviatedTitle(notes[i]), labelFill: ink, labelFontSize: 11,
          labelPlacement: 'bottom', labelOffsetY: 3}) } }
    }),
    edges: Array.from({length:model.ends.length/2}, (_,i) => ({
      id:'e:'+i, source:'n:'+model.ends[2*i], target:'n:'+model.ends[2*i+1],
      style: {stroke:wire, lineWidth: Math.min(.88,Math.max(.42,unit*.16)), pointerEvents:'none', label:false}
    }))
  }
  return {data, points}
}

function abbreviatedTitle(note: GlobalNode) {
  const title = Array.from(note.title || note.path)
  return title.length > 12 ? title.slice(0, 11).join('') + '…' : title.join('')
}

export default function GlobalCanvas({nodes,edges,selected,onSelect,onWalk,active,motion}: Props) {
  const stage = useRef<HTMLDivElement>(null)
  const plot = useRef<HTMLDivElement>(null)
  const overlay = useRef<HTMLCanvasElement>(null)
  const label = useRef<HTMLSpanElement>(null)
  const graph = useRef<Graph|null>(null)
  const drawQueue = useRef(Promise.resolve())
  const rendered = useRef<{layout: GlobalLayout; scene: Scene; drawing: FocusDrawing; model: Geometry} | null>(null)
  const model = useMemo(() => indexGraph(nodes,edges),[nodes,edges])
  const [arrangement,setArrangement] = useState<{model:Geometry;result:GlobalLayout}|null>(null)
  const [scene,setScene] = useState<Scene|null>(null)
  const [busy,setBusy] = useState(true)
  const [error,setError] = useState('')
  const [started,setStarted] = useState(active)
  const live = useRef({active,onSelect,onWalk,selected})
  const hovered = useRef<number | null>(null)
  const frame = useRef<number | null>(null)
  const ready = useRef(false)
  useLayoutEffect(() => {live.current = {active,onSelect,onWalk,selected}})
  useEffect(() => { if (active) setStarted(true) },[active])

  const redrawFocus = useCallback(() => {
    if (frame.current !== null) return
    frame.current = requestAnimationFrame(() => {
      frame.current = null
      const current = rendered.current
      const g = graph.current
      if (!plot.current || !label.current || !overlay.current) return
      const pinned = current?.model.indices.get(live.current.selected ?? '')
      const index = pinned ?? hovered.current
      if (!live.current.active || !ready.current || !current || !g || index === null) {
        clearFocus(plot.current, label.current)
        return
      }
      paintFocus(plot.current, overlay.current, label.current, g, current.drawing, index)
    })
  }, [])
  useLayoutEffect(() => {
    if (!active || busy) hovered.current = null
    redrawFocus()
  }, [active, selected, busy, redrawFocus])
  useEffect(() => () => {
    if (frame.current !== null) cancelAnimationFrame(frame.current)
  }, [])

  useEffect(() => {
    if (!started) return
    let cancelled = false, timer: ReturnType<typeof setTimeout>, worker: Worker | undefined
    setError(''); setBusy(true); hovered.current = null; ready.current = false
    const input = {count:model.count, ends:model.ends}
    function inSlices() {
      if (cancelled) return
      const steps = layoutSteps(input)
      function run() {
        if (cancelled) return
        try {
          const until = performance.now()+8
          do {
            const part = steps.next()
            if (part.done) {setArrangement({model,result:part.value});return}
          } while (performance.now()<until)
          timer = setTimeout(run,0)
        } catch (e) {setError(String(e));setBusy(false)}
      }
      run()
    }
    try {
      worker = new Worker(new URL('assets/globalLayout.js',document.baseURI))
      worker.onmessage = ({data}) => {
        if (cancelled) return
        worker?.terminate()
        if (data.error) {setError(data.error);setBusy(false)}
        else setArrangement({model,result:data.layout})
      }
      worker.onerror = e => {e.preventDefault();worker?.terminate();inSlices()}
      worker.postMessage(input)
    } catch { inSlices() }
    return () => {cancelled=true;worker?.terminate();clearTimeout(timer)}
  },[model,started])

  useLayoutEffect(() => {
    if (!active) return
    const el = stage.current!
    let timer: ReturnType<typeof setTimeout>
    function update() {
      clearTimeout(timer)
      timer = setTimeout(() => {
        if (!el.clientWidth || !el.clientHeight) return
        const next = readScene(el)
        setScene(old => old && Object.entries(next).every(([k,v]) => v === old[k as keyof Scene]) ? old : next)
      },55)
    }
    update()
    const resize = new ResizeObserver(update), theme = new MutationObserver(update)
    resize.observe(el)
    for (const ancestor of [document.documentElement,document.body]) {
      theme.observe(ancestor,{attributes:true,attributeFilter:['class','style','data-theme']})
    }
    const media = matchMedia('(prefers-color-scheme: dark)')
    media.addEventListener('change',update)
    return () => {resize.disconnect();theme.disconnect();media.removeEventListener('change',update);clearTimeout(timer)}
  },[active])

  useEffect(() => {
    if (!started) return
    const el = stage.current!
    const g = new Graph({container:el, width:Math.max(1,el.clientWidth), height:Math.max(1,el.clientHeight),
      animation:false, padding: 16, zoomRange:[.12,30], behaviors:['drag-canvas','zoom-canvas'],
      node:{type:'circle'}, edge:{type:'line'}
    })
    graph.current = g
    return () => {graph.current=null; ready.current=false; rendered.current=null; void drawQueue.current.finally(() => g.destroy())}
  },[started])

  useEffect(() => {
    const g = graph.current, el = stage.current
    if (!active || !started || !g || !el) return
    let down: {x: number; y: number} | null = null
    let clientX = NaN, clientY = NaN
    let dragged = false
    function clearHover() {
      if (hovered.current === null) return
      hovered.current = null
      redrawFocus()
    }
    function handleDown(e: PointerEvent) {
      down = {x: e.clientX, y: e.clientY}
      dragged = false
    }
    function handleMove(e: PointerEvent) {
      clientX = e.clientX
      clientY = e.clientY
      if (down && Math.hypot(e.clientX-down.x, e.clientY-down.y) > 4) {
        dragged = true
        clearHover()
      }
    }
    function handleUp() { down = null }
    const noteIndex = (e: IElementEvent) => Number(e.target.id.slice(2))
    function enter(e: IElementEvent) {
      if (!ready.current || (down && dragged)) return
      const index = noteIndex(e)
      if (hovered.current === index) return
      hovered.current = index
      redrawFocus()
    }
    function click(e: IElementEvent) {
      const note = rendered.current?.drawing.nodes[noteIndex(e)]
      if (ready.current && !dragged && note) live.current.onSelect(note.path)
    }
    function doubleClick(e: IElementEvent) {
      const note = rendered.current?.drawing.nodes[noteIndex(e)]
      if (ready.current && !dragged && note) live.current.onWalk(note.path)
    }
    function clearSelection() {
      clearHover()
      if (live.current.selected !== null) live.current.onSelect(null)
    }
    function background() { if (!dragged && ready.current) clearSelection() }
    function transform() {
      // Zooming around the pointer can leave the same node under it. A pan
      // can move it away without a G6 pointer-leave event.
      const index = hovered.current, drawing = rendered.current?.drawing
      if (index !== null && drawing && Number.isFinite(clientX)) {
        const pts = drawing.points
        const [x, y] = g!.getViewportByCanvas([pts[index*3], pts[index*3+1]])
        const rect = el!.getBoundingClientRect()
        const hitRadius = (pts[index*3+2] + 2) * g!.getZoom()
        if (Math.hypot(clientX-rect.left-x, clientY-rect.top-y) > hitRadius) clearHover()
      }
      if (live.current.selected !== null || hovered.current !== null) redrawFocus()
    }
    function escape(e: KeyboardEvent) {
      if (e.key === 'Escape' && !e.isComposing && !e.defaultPrevented) clearSelection()
    }
    el.addEventListener('pointerdown', handleDown, true)
    el.addEventListener('pointermove', handleMove, true)
    el.addEventListener('pointerleave', clearHover)
    window.addEventListener('pointerup', handleUp, true)
    window.addEventListener('pointercancel', handleUp, true)
    window.addEventListener('keydown', escape)
    g.on(NodeEvent.POINTER_ENTER, enter)
    g.on(NodeEvent.POINTER_MOVE, enter)
    g.on(NodeEvent.POINTER_LEAVE, clearHover)
    g.on(NodeEvent.CLICK, click)
    g.on(NodeEvent.DBLCLICK, doubleClick)
    g.on(CanvasEvent.CLICK, background)
    g.on(GraphEvent.AFTER_TRANSFORM, transform)
    return () => {
      el.removeEventListener('pointerdown', handleDown, true)
      el.removeEventListener('pointermove', handleMove, true)
      el.removeEventListener('pointerleave', clearHover)
      window.removeEventListener('pointerup', handleUp, true)
      window.removeEventListener('pointercancel', handleUp, true)
      window.removeEventListener('keydown', escape)
      g.off(NodeEvent.POINTER_ENTER, enter)
      g.off(NodeEvent.POINTER_MOVE, enter)
      g.off(NodeEvent.POINTER_LEAVE, clearHover)
      g.off(NodeEvent.CLICK, click)
      g.off(NodeEvent.DBLCLICK, doubleClick)
      g.off(CanvasEvent.CLICK, background)
      g.off(GraphEvent.AFTER_TRANSFORM, transform)
    }
  }, [active, started, redrawFocus])

  useEffect(() => {
    const g=graph.current
    if (!g || !scene || !arrangement || arrangement.model!==model) return
    let current=true
    setBusy(true);setError('');hovered.current=null;ready.current=false
    const draw=async () => {
      if (!current) return
      g.setSize(scene.width,scene.height)
      const previous = rendered.current
      const sameColors = previous?.scene.ink === scene.ink && previous.scene.wire === scene.wire && previous.scene.accent === scene.accent
      if (previous?.layout === arrangement.result && sameColors && model.count > 12) {
        await g.fitView({},false)
        if (current) {ready.current=true;setBusy(false)}
        return
      }
      const {data,points} = chart(model,arrangement.result,scene,nodes)
      const allNodes = data.nodes!, allEdges = data.edges!
      // G6 creates a display object and picking geometry for every element.
      // Yield between batches on a large first draw so controls can still respond.
      if (g.getNodeData().length === 0 && allNodes.length + allEdges.length > 1800) {
        const pause = () => new Promise<void>(resolve => setTimeout(resolve,0))
        g.setData({nodes: allNodes.slice(0,400),edges: []})
        await g.render()
        for (let i = 400; i < allNodes.length; i += 400) {
          await pause()
          if (!current) return
          g.addNodeData(allNodes.slice(i,i+400))
          await g.draw()
        }
        for (let i = 0; i < allEdges.length; i += 600) {
          await pause()
          if (!current) return
          g.addEdgeData(allEdges.slice(i,i+600))
          await g.draw()
        }
      } else {
        g.setData(data)
        await g.render()
      }
      if (!current) return
      rendered.current = {layout:arrangement.result,scene,model,
        drawing: {points,nodes,neighbors:model.neighbors,ink:scene.ink,accent:scene.accent}}
      await g.zoomTo(1,false)
      await g.translateTo([0,0],false)
      if (!current) return
      ready.current=true;setBusy(false)
    }
    drawQueue.current=drawQueue.current.then(draw).catch(e=>{if(current){setError(String(e));setBusy(false)}})
    return () => {current=false}
  },[scene,model,arrangement,nodes])

  async function camera(action: 'in'|'out'|'fit') {
    const g=graph.current
    if (!g || !ready.current) return
    hovered.current = null
    redrawFocus()
    if(action==='fit'){
      if (rendered.current?.scene.width===scene?.width && rendered.current?.scene.height===scene?.height) {
        await g.zoomTo(1,false);await g.translateTo([0,0],false)
      } else await g.fitView({},false)
    }
    else await g.zoomBy(action==='in'?1.35:1/1.35,false)
  }

  return <div ref={plot} className="global-plot" data-busy={busy} data-motion={motion} aria-busy={busy}>
    <div ref={stage} className="global-stage" role="img" aria-label={nodes.length+' 个节点、'+edges.length+' 条关系的全局图谱'}/>
    {busy && !error && <div className="global-progress" role="status">正在绘制全局图谱…</div>}
    {error && <div className="global-progress" role="alert">{error}</div>}
    <canvas ref={overlay} className="global-focus-overlay" aria-hidden="true"/>
    <span ref={label} className="global-tooltip" role="tooltip" hidden/>
    <div className="global-camera" aria-label="图谱缩放">
      <button type="button" aria-label="缩小全局图谱" disabled={busy} onClick={()=>void camera('out')}>−</button>
      <button type="button" aria-label="放大全局图谱" disabled={busy} onClick={()=>void camera('in')}>＋</button>
      <button type="button" disabled={busy} onClick={()=>void camera('fit')}>适应全图</button>
    </div>
  </div>
}
