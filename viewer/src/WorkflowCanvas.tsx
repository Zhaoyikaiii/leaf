import {useEffect, useLayoutEffect, useMemo, useRef, useState, type PointerEvent} from 'react'
import {wheelZoom} from './cameraZoom'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {connect, copyPositions, describeCron, fitView, ids, layout, nodeHeight, nodeIssues, nodeWidth, type Block, type Flow, type Position} from './workflows'
import type {WorkflowEdge, WorkflowPlan} from './mygo'

export const blocks: Block[] = ['trigger', 'guard', 'scaffold', 'set_property', 'agent_prompt']
export const blockIcon: Record<Block, string> = {
  trigger: 'bolt', guard: 'funnel', scaffold: 'file', set_property: 'edit', agent_prompt: 'sparkles', exec: 'terminal',
}
export const blockLabel = (kind: Block) => ({
  trigger: tr('触发器'), guard: tr('条件'), scaffold: tr('创建关联笔记'), set_property: tr('设置属性'), agent_prompt: tr('智能体提示'), exec: tr('命令钩子'),
})[kind]

export type Selection = string | WorkflowEdge | null
type Drag = {
  kind: 'move' | 'pan' | 'wire'
  id: string
  at: Position
  origin: Position
  moved: boolean
}
const curve = (a: Position, b: Position) => {
  const dx = Math.max(42, Math.abs(b.x - a.x) * 0.45)
  return `M${a.x},${a.y} C${a.x + dx},${a.y} ${b.x - dx},${b.y} ${b.x},${b.y}`
}
const snapGrid = (n: number) => Math.round(n / 4) * 4

function describe(flow: Flow, id: string): [Block, string, string, string?] {
  const t = flow.trigger, g = flow.guard
  const any = tr('任意')
  if (id === 'trigger') {
    if (t.type === 'schedule') return ['trigger', describeCron(t.cron), t.cron ? tr('按计划自动执行') : tr('选择执行频率与时间'), 'clock']
    return ['trigger', t.entity || tr('选择实体'), t.type === 'created' ? tr('新建时') : `${t.field || 'status'}: ${t.from || any} → ${t.to || any}`]
  }
  if (id === 'guard' && g) return ['guard', g.type === 'property' ? tr('属性匹配') : g.type === 'all_siblings' ? tr('全部同级笔记') : tr('全部关联笔记'),
    [g.relation, `${g.field || 'status'} = ${g.value || '…'}`].filter(Boolean).join(' · ')]
  const a = flow.actions.find(item => item.id === id)!
  if (a.type === 'scaffold') return ['scaffold', a.entity || tr('实体类型'), [a.relation, a.title || '{{title}}'].filter(Boolean).join(' · ')]
  if (a.type === 'set_property') return ['set_property', `${a.field || 'status'} = ${a.value || '…'}`, a.via || tr('触发笔记')]
  if (a.type === 'exec') return ['exec', a.command || '…', tr('需要本机授权')]
  const target = a.agent
    ? [a.machine || tr('本机'), a.agent, a.model, a.permission === 'yolo' ? 'YOLO' : ''].filter(Boolean).join(' · ')
    : (a.via || tr('触发笔记'))
  return ['agent_prompt', a.prompt || tr('输入提示内容'), target]
}

export function WorkflowCanvas({flow, change, select, selected, add, plan, warn}: {
  flow: Flow
  change: (next: Flow) => void
  select: (s: Selection) => void
  selected: Selection
  add: (kind: Block, pos?: Position, from?: string) => void
  plan: WorkflowPlan | null
  warn: (message: string) => void
}) {
  const stage = useRef<HTMLDivElement>(null)
  const drag = useRef<Drag | null>(null)
  const [camera, setCamera] = useState({x: 0, y: 0, zoom: 1})
  const cameraRef = useRef(camera)
  cameraRef.current = camera
  const [moving, setMoving] = useState<{id: string; pos: Position} | null>(null)
  const [wire, setWire] = useState<{from: string; end: Position; snap: string | null} | null>(null)
  const [quickFrom, setQuickFrom] = useState<string | null>(null)
  const [hoverEdge, setHoverEdge] = useState<number | null>(null)

  const {edges} = flow.ui
  const nodeIDs = useMemo(() => ids(flow), [flow])
  // Share the same fallback coordinates across rendering, wiring, dragging and fitting.
  const positions = useMemo(() => {
    const points = copyPositions(flow.ui.positions)
    const missing = nodeIDs.filter(id => !points[id])
    if (missing.length) {
      const defaults = layout(flow)
      for (const id of missing) points[id] = defaults[id]
    }
    if (moving) points[moving.id] = moving.pos
    return points
  }, [flow, nodeIDs, moving])
  const issues = useMemo(() => nodeIssues(flow), [flow])

  const fit = (points = positions) => {
    const el = stage.current
    if (!el) return
    setCamera(fitView(points, el.clientWidth, el.clientHeight))
  }

  useLayoutEffect(() => { fit() }, [])

  useEffect(() => {
    const el = stage.current
    if (!el) return
    const onWheel = (e: WheelEvent) => {
      if ((e.target as HTMLElement).closest('.wf-quick-menu')) return
      e.preventDefault()
      setQuickFrom(null)
      const cam = cameraRef.current
      if (!e.ctrlKey && !e.metaKey && (e.deltaX || e.shiftKey)) {
        setCamera({...cam, x: cam.x - (e.deltaX || e.deltaY), y: cam.y - (e.deltaX ? e.deltaY : 0)})
        return
      }
      const {factor} = wheelZoom(e)
      if (factor === 1) return
      const rect = el.getBoundingClientRect()
      const px = e.clientX - rect.left, py = e.clientY - rect.top
      const nextZoom = Math.min(2, Math.max(0.25, cam.zoom * factor))
      setCamera({
        x: px - ((px - cam.x) * nextZoom) / cam.zoom,
        y: py - ((py - cam.y) * nextZoom) / cam.zoom,
        zoom: nextZoom,
      })
    }
    el.addEventListener('wheel', onWheel, {passive: false})
    return () => el.removeEventListener('wheel', onWheel)
  }, [])

  const fired = useMemo(() => {
    const set = new Set(plan?.actions.filter(a => a.workflow_id === flow.id && !a.error).map(a => a.action.id))
    if (plan?.matched.includes(flow.id)) { set.add('trigger'); set.add('guard') }
    return set
  }, [plan, flow.id])

  const failed = useMemo(() => (
    new Set(plan?.actions.filter(a => a.workflow_id === flow.id && !!a.error).map(a => a.action.id))
  ), [plan, flow.id])

  const validTargets = useMemo(() => {
    if (!wire) return null
    return new Set(nodeIDs.filter(id => id !== 'trigger' && !!connect(flow, wire.from, id)))
  }, [wire?.from, flow, nodeIDs])

  function zoom(factor: number) {
    const el = stage.current
    if (!el) return
    const cx = el.clientWidth / 2, cy = el.clientHeight / 2
    const nextZoom = Math.min(2, Math.max(0.25, camera.zoom * factor))
    setCamera({
      x: cx - ((cx - camera.x) * nextZoom) / camera.zoom,
      y: cy - ((cy - camera.y) * nextZoom) / camera.zoom,
      zoom: nextZoom,
    })
  }

  function point(e: {clientX: number; clientY: number}): Position {
    const rect = stage.current!.getBoundingClientRect()
    const cam = cameraRef.current
    return {x: (e.clientX - rect.left - cam.x) / cam.zoom, y: (e.clientY - rect.top - cam.y) / cam.zoom}
  }

  const output = (id: string) => ({x: positions[id].x + nodeWidth, y: positions[id].y + nodeHeight / 2})
  const input = (id: string) => ({x: positions[id].x, y: positions[id].y + nodeHeight / 2})

  function findSnap(from: string, cursor: Position): string | null {
    const threshold = 32 / Math.max(0.5, cameraRef.current.zoom)
    let best: string | null = null
    let bestDist = threshold
    for (const id of nodeIDs) {
      if (id === 'trigger' || !positions[id] || !connect(flow, from, id)) continue
      const pt = input(id)
      const dist = Math.hypot(pt.x - cursor.x, pt.y - cursor.y)
      if (dist < bestDist) { bestDist = dist; best = id }
    }
    return best
  }

  function quickOptions(from: string): Block[] {
    if (flow.trigger.type === 'schedule') return ['agent_prompt']
    if (from === 'trigger' && flow.guard) return []
    const next: Block[] = []
    if (from === 'trigger' && !flow.guard) next.push('guard')
    next.push('scaffold', 'set_property', 'agent_prompt')
    return next
  }

  function begin(e: PointerEvent, kind: Drag['kind'], id = '') {
    if (e.button !== 0) return
    e.stopPropagation()
    setQuickFrom(null)
    stage.current!.setPointerCapture(e.pointerId)
    if (kind !== 'wire') select(id || null)
    drag.current = {id, kind, at: {x: e.clientX, y: e.clientY}, origin: id ? positions[id] : cameraRef.current, moved: false}
    if (kind === 'wire') {
      const p = point(e)
      setWire({from: id, end: p, snap: null})
    }
    stage.current!.focus()
  }

  function move(e: PointerEvent) {
    const d = drag.current
    if (!d) return
    const dx = e.clientX - d.at.x, dy = e.clientY - d.at.y
    if (!d.moved && Math.hypot(dx, dy) > 3) d.moved = true
    if (d.kind === 'pan') {
      setCamera({...cameraRef.current, x: d.origin.x + dx, y: d.origin.y + dy})
      return
    }
    if (d.kind === 'wire') {
      const p = point(e)
      const snap = d.moved ? findSnap(d.id, p) : null
      setWire({from: d.id, end: snap ? input(snap) : p, snap})
      return
    }
    if (d.kind === 'move' && d.moved) {
      const pos = {
        x: snapGrid(d.origin.x + dx / cameraRef.current.zoom),
        y: snapGrid(d.origin.y + dy / cameraRef.current.zoom),
      }
      setMoving({id: d.id, pos})
    }
  }

  function end(e: PointerEvent) {
    const d = drag.current
    drag.current = null
    if (d?.kind === 'move') {
      const committed = moving
      setMoving(null)
      if (d.moved && committed && (committed.pos.x !== d.origin.x || committed.pos.y !== d.origin.y)) {
        change({...flow, ui: {...flow.ui, positions: copyPositions(flow.ui.positions, {[committed.id]: committed.pos})}})
      }
      return
    }
    if (d?.kind === 'wire') {
      const currentWire = wire
      setWire(null)
      if (e.type !== 'pointerup') return
      if (!d.moved) {
        if (quickOptions(d.id).length) setQuickFrom(prev => prev === d.id ? null : d.id)
        return
      }
      const to = currentWire?.snap
        ?? document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('[data-input]')?.dataset.input
        ?? null
      if (!to) return
      const next = connect(flow, d.id, to)
      if (!next) { warn(tr('请从触发器经条件连接到动作，避免循环。')); return }
      change({...flow, ui: {...flow.ui, edges: next}})
      select(to)
    }
  }

  function disconnectEdge(edge: WorkflowEdge) {
    change({...flow, ui: {...flow.ui, edges: edges.filter(item => item !== edge)}})
    if (selected === edge) select(null)
    setHoverEdge(null)
  }

  const {x, y, zoom: k} = camera
  const quickMenuPos = quickFrom && positions[quickFrom] ? output(quickFrom) : null
  const activeEdge = typeof selected === 'object' ? selected : null

  return <div className="wf-canvas" ref={stage} tabIndex={0} aria-label={tr('工作流画布')}
    data-wiring={!!wire}
    style={{backgroundPosition: `${x}px ${y}px`, backgroundSize: `${24 * k}px ${24 * k}px`}}
    onPointerDown={e => begin(e, 'pan')} onPointerMove={move} onPointerUp={end} onPointerCancel={end}
    onDoubleClick={e => { if (e.target === stage.current) fit() }}
    onKeyDown={e => {
      if ((e.target as HTMLElement).closest('input,textarea,select')) return
      if (e.key === '0') { e.preventDefault(); fit() }
      else if (e.key === '=' || e.key === '+') { e.preventDefault(); zoom(1.2) }
      else if (e.key === '-') { e.preventDefault(); zoom(1 / 1.2) }
      else if (e.key === 'Escape' && quickFrom) { e.stopPropagation(); setQuickFrom(null) }
    }}
    onDragOver={e => { e.preventDefault(); e.dataTransfer.dropEffect = 'copy' }}
    onDrop={e => {
      e.preventDefault()
      const kind = e.dataTransfer.getData('application/x-leaf-workflow') as Block
      const p = point(e)
      if (blocks.includes(kind)) {
        add(kind, {x: snapGrid(p.x - nodeWidth / 2), y: snapGrid(p.y - nodeHeight / 2)})
      }
    }}>

    <div className="wf-canvas-bar" onPointerDown={e => e.stopPropagation()}>
      <button className="wf-canvas-title" data-active={!selected} onClick={() => select(null)} title={tr('工作流设置')}>
        <Icon name="settings" />
        <b>{flow.name || flow.id || tr('新工作流')}</b>
        {flow.mode === 'preview' && <span className="wf-pill-tag">{tr('仅预览')}</span>}
      </button>
      <label className="wf-switch" title={flow.trigger.type === 'schedule' ? tr('按计划自动触发') : tr('启用')}>
        <input type="checkbox" checked={flow.enabled !== false} onChange={e => change({...flow, enabled: e.target.checked})} />
        <span>{flow.trigger.type === 'schedule'
          ? flow.enabled !== false ? tr('计划已启用') : tr('计划已暂停')
          : flow.enabled !== false ? tr('已启用') : tr('已停用')}</span>
      </label>
    </div>

    <div className="wf-plane" style={{transform: `translate(${x}px,${y}px) scale(${k})`}}>
      <svg width="1" height="1" className="wf-wires">
        {edges.map((edge, i) => {
          if (!positions[edge.from] || !positions[edge.to]) return null
          const a = output(edge.from), b = input(edge.to)
          const path = curve(a, b)
          const isFired = fired.has(edge.from) && fired.has(edge.to)
          const isSelected = activeEdge === edge
          return <g key={`${edge.from}-${edge.to}-${i}`}
            data-selected={isSelected}
            data-hovered={hoverEdge === i}
            data-fired={isFired}
            onPointerEnter={() => setHoverEdge(i)}
            onPointerLeave={() => setHoverEdge(cur => cur === i ? null : cur)}
            onPointerDown={e => { e.stopPropagation(); setQuickFrom(null); select(edge); stage.current!.focus() }}>
            <path className="wf-wire-path" d={path} />
            {isFired && <path className="wf-wire-flow" d={path} />}
            <path className="wf-hit" d={path} />
          </g>
        })}
        {wire && positions[wire.from] && <path className="wf-wire-draft" data-snapped={!!wire.snap} d={curve(output(wire.from), wire.end)} />}
      </svg>

      {edges.map((edge, i) => {
        if (!positions[edge.from] || !positions[edge.to]) return null
        if (activeEdge !== edge && hoverEdge !== i) return null
        const a = output(edge.from), b = input(edge.to)
        return <button key={`cut-${edge.from}-${edge.to}-${i}`}
          className="wf-edge-cut"
          title={tr('删除连线')}
          aria-label={tr('删除连线')}
          style={{left: (a.x + b.x) / 2, top: (a.y + b.y) / 2}}
          onPointerEnter={() => setHoverEdge(i)}
          onPointerLeave={() => setHoverEdge(cur => cur === i ? null : cur)}
          onPointerDown={e => e.stopPropagation()}
          onClick={e => { e.stopPropagation(); disconnectEdge(edge) }}>
          <Icon name="close" />
        </button>
      })}

      {nodeIDs.map(id => {
        const [kind, title, detail, customIcon] = describe(flow, id)
        const nodeErrs = Object.hasOwn(issues, id) ? issues[id] : undefined
        const isDropTarget = !!validTargets?.has(id)
        const isSnapped = wire?.snap === id
        const isDim = !!wire && wire.from !== id && !isDropTarget
        const canQuickAdd = quickOptions(id).length > 0
        return <div key={id} className="wf-node"
          data-kind={kind}
          data-selected={id === selected}
          data-fired={fired.has(id)}
          data-failed={failed.has(id)}
          data-invalid={!!nodeErrs?.length}
          data-dragging={moving?.id === id}
          data-dim={isDim}
          data-drop={isDropTarget}
          data-snapped={isSnapped}
          style={{left: positions[id].x, top: positions[id].y, width: nodeWidth, height: nodeHeight}}
          onPointerDown={e => begin(e, 'move', id)}>
          {id !== 'trigger' && (
            <span data-input={id} data-drop={isDropTarget} data-snapped={isSnapped} className="wf-port in" title={tr('输入端口')} onPointerDown={e => e.stopPropagation()} />
          )}
          <div className="wf-node-body" role="button" tabIndex={-1} onClick={() => select(id)}>
            <div className="wf-node-head">
              <span className="wf-node-badge"><Icon name={customIcon || blockIcon[kind]} /></span>
              <span className="wf-node-kind">{id === 'trigger' && flow.trigger.type === 'schedule' ? tr('定时执行') : blockLabel(kind)}</span>
              {fired.has(id) && <span className="wf-node-state ok" title={tr('已执行')}><Icon name="check" /></span>}
              {failed.has(id) && <span className="wf-node-state err" title={tr('失败')}><Icon name="alert" /></span>}
              {!fired.has(id) && !failed.has(id) && nodeErrs?.length && (
                <span className="wf-node-state warn" title={nodeErrs.join(' · ')}><Icon name="alert" /></span>
              )}
            </div>
            <strong title={title}>{title}</strong>
            <small title={detail}>{detail}</small>
          </div>
          <span className="wf-port out" data-quick={canQuickAdd}
            title={canQuickAdd ? tr('拖动连线，或点击添加下一步') : tr('拖动以连接')}
            onPointerDown={e => begin(e, 'wire', id)}>
            {canQuickAdd && <Icon name="plus" />}
          </span>
        </div>
      })}

      {quickFrom && quickMenuPos && (
        <div className="wf-quick-menu" role="menu"
          style={{left: quickMenuPos.x + 14, top: quickMenuPos.y - 22}}
          onPointerDown={e => e.stopPropagation()}>
          <div className="wf-quick-title">{tr('添加下一步')}</div>
          {quickOptions(quickFrom).map(kind => (
            <button key={kind} role="menuitem" data-kind={kind}
              onClick={() => { add(kind, undefined, quickFrom); setQuickFrom(null) }}>
              <span className="wf-node-badge"><Icon name={blockIcon[kind]} /></span>
              <span>{blockLabel(kind)}</span>
            </button>
          ))}
        </div>
      )}
    </div>

    {!nodeIDs.length && <div className="wf-empty">
      <div className="wf-empty-icon"><Icon name="workflow" /></div>
      <b>{tr('从触发器开始')}</b>
      <p>{tr('点击或拖入左侧组件，然后从输出端口拖到输入端口。')}</p>
      <button className="primary-button" onPointerDown={e => e.stopPropagation()} onClick={() => add('trigger')}>
        <Icon name="bolt" />{tr('添加触发器')}
      </button>
    </div>}

    <div className="wf-tools" onPointerDown={e => e.stopPropagation()}>
      <button title={tr('缩小')} aria-label={tr('缩小')} onClick={() => zoom(1 / 1.2)}><Icon name="minus" /></button>
      <button className="wf-zoom-pct" title={tr('重置缩放')} onClick={() => zoom(1 / k)}>{Math.round(k * 100)}%</button>
      <button title={tr('放大')} aria-label={tr('放大')} onClick={() => zoom(1.2)}><Icon name="plus" /></button>
      <button title={tr('适应画布')} aria-label={tr('适应画布')} onClick={() => fit()}><Icon name="fit" /></button>
      <i className="divider" />
      <button onClick={() => { const nextPos = layout(flow); change({...flow, ui: {positions: nextPos, edges}}); fit(nextPos) }}>
        <Icon name="workflow" />{tr('自动布局')}
      </button>
    </div>
  </div>
}
