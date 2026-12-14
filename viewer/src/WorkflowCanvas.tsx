import {useLayoutEffect, useRef, useState, type PointerEvent} from 'react'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {connect, fitView, ids, layout, nodeHeight, nodeWidth, type Block, type Flow, type Position} from './workflows'
import type {WorkflowEdge, WorkflowPlan} from './mygo'

export const blocks: Block[] = ['trigger', 'guard', 'scaffold', 'set_property', 'agent_prompt']
export const blockIcon = {trigger: 'bolt', guard: 'funnel', scaffold: 'file', set_property: 'edit', agent_prompt: 'sparkles', exec: 'terminal'}
export const blockLabel = (kind: Block) => ({
  trigger: tr('触发器'), guard: tr('条件'), scaffold: tr('创建关联笔记'), set_property: tr('设置属性'), agent_prompt: tr('智能体提示'), exec: tr('命令钩子'),
})[kind]

export type Selection = string | WorkflowEdge | null
type Drag = {kind: 'move' | 'pan' | 'wire'; id: string; at: Position; origin: Position}
const curve = (a: Position, b: Position) => {
  const dx = Math.max(36, Math.abs(b.x - a.x) * 0.48)
  return `M${a.x},${a.y} C${a.x + dx},${a.y} ${b.x - dx},${b.y} ${b.x},${b.y}`
}

function describe(flow: Flow, id: string): [Block, string, string] {
  const t = flow.trigger, g = flow.guard
  const any = tr('任意')
  if (id === 'trigger') return ['trigger', t.entity, t.type === 'created' ? tr('新建时') : `${t.field || 'status'} · ${t.from || any} → ${t.to || any}`]
  if (id === 'guard' && g) return ['guard', g.type === 'property' ? tr('属性匹配') : g.type === 'all_siblings' ? tr('全部同级笔记') : tr('全部关联笔记'),
    [g.relation, (g.field || 'status') + ' = ' + g.value].filter(Boolean).join(' · ')]
  const a = flow.actions.find(a => a.id === id)!
  if (a.type === 'scaffold') return ['scaffold', a.entity || tr('实体类型'), [a.relation, a.title || '{{title}}'].filter(Boolean).join(' · ')]
  if (a.type === 'set_property') return ['set_property', (a.field || 'status') + ' = ' + (a.value || '…'), a.via || tr('触发笔记')]
  if (a.type === 'exec') return ['exec', a.command || '…', tr('需要本机授权')]
  return ['agent_prompt', a.prompt || tr('输入提示内容'), a.via || tr('触发笔记')]
}

export function WorkflowCanvas({flow, change, select, selected, add, plan, warn}: {
  flow: Flow; change: (next: Flow) => void; select: (s: Selection) => void; selected: Selection
  add: (kind: Block, pos?: Position) => void; plan: WorkflowPlan | null; warn: (message: string) => void
}) {
  const stage = useRef<HTMLDivElement>(null), drag = useRef<Drag | null>(null)
  const [camera, setCamera] = useState({x: 0, y: 0, zoom: 1})
  const [wire, setWire] = useState<{from: string; end: Position} | null>(null)
  const {positions, edges} = flow.ui
  const fit = (points = positions) => setCamera(fitView(points, stage.current!.clientWidth, stage.current!.clientHeight))
  const nodeIDs = ids(flow)
  useLayoutEffect(() => { fit() }, [])
  const fired = new Set(plan?.actions.filter(a => a.workflow_id === flow.id && !a.error).map(a => a.action.id))
  if (plan?.matched.includes(flow.id)) { fired.add('trigger'); fired.add('guard') }

  function zoom(factor: number) {
    const x = stage.current!.clientWidth / 2, y = stage.current!.clientHeight / 2
    const zoom = Math.min(2, Math.max(0.1, camera.zoom * factor))
    setCamera({x: x - (x - camera.x) * zoom / camera.zoom, y: y - (y - camera.y) * zoom / camera.zoom, zoom})
  }
  function point(e: {clientX: number; clientY: number}) {
    const rect = stage.current!.getBoundingClientRect()
    return {x: (e.clientX - rect.left - camera.x) / camera.zoom, y: (e.clientY - rect.top - camera.y) / camera.zoom}
  }
  function begin(e: PointerEvent, kind: Drag['kind'], id = '') {
    if (e.button !== 0) return
    e.stopPropagation()
    stage.current!.setPointerCapture(e.pointerId)
    select(id || null)
    drag.current = {id, kind, at: {x: e.clientX, y: e.clientY}, origin: id ? positions[id] : camera}
    if (kind === 'wire') setWire({from: id, end: point(e)})
    stage.current!.focus()
  }
  function move(e: PointerEvent) {
    const d = drag.current
    if (!d) return
    const dx = e.clientX - d.at.x, dy = e.clientY - d.at.y
    if (d.kind === 'pan') setCamera({...camera, x: d.origin.x + dx, y: d.origin.y + dy})
    if (d.kind === 'wire') setWire({from: d.id, end: point(e)})
    if (d.kind === 'move' && (dx || dy)) {
      const pos = {x: Math.round(d.origin.x + dx / camera.zoom), y: Math.round(d.origin.y + dy / camera.zoom)}
      change({...flow, ui: {...flow.ui, positions: {...positions, [d.id]: pos}}})
    }
  }
  function end(e: PointerEvent) {
    const d = drag.current
    drag.current = null; setWire(null)
    if (d?.kind !== 'wire' || e.type !== 'pointerup') return
    const to = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('[data-input]')?.dataset.input
    if (!to) return
    const next = connect(flow, d.id, to)
    if (!next) { warn(tr('请从触发器经条件连接到动作，避免循环。')); return }
    change({...flow, ui: {...flow.ui, edges: next}}); select(to)
  }
  const output = (id: string) => ({x: positions[id].x + nodeWidth, y: positions[id].y + nodeHeight / 2})
  const input = (id: string) => ({x: positions[id].x, y: positions[id].y + nodeHeight / 2})
  const {x, y, zoom: k} = camera
  return <div className="wf-canvas" ref={stage} tabIndex={0} aria-label={tr('工作流画布')}
    style={{backgroundPosition: x + 'px ' + y + 'px', backgroundSize: 22 * k + 'px ' + 22 * k + 'px'}}
    onPointerDown={e => begin(e, 'pan')} onPointerMove={move} onPointerUp={end} onPointerCancel={end}
    onDragOver={e => { e.preventDefault(); e.dataTransfer.dropEffect = 'copy' }}
    onDrop={e => {
      e.preventDefault()
      const kind = e.dataTransfer.getData('application/x-leaf-workflow') as Block
      const p = point(e)
      if (blocks.includes(kind)) add(kind, {x: Math.round(p.x - nodeWidth / 2), y: Math.round(p.y - nodeHeight / 2)})
    }}>
    <div className="wf-plane" style={{transform: `translate(${x}px,${y}px) scale(${k})`}}>
      <svg width="1" height="1" className="wf-wires">
        {edges.map((edge, i) => {
          if (!positions[edge.from] || !positions[edge.to]) return null
          const path = curve(output(edge.from), input(edge.to))
          return <g key={i} data-selected={selected === edge} data-fired={fired.has(edge.from) && fired.has(edge.to)}
            onPointerDown={e => { e.stopPropagation(); select(edge); stage.current!.focus() }}>
            <path d={path} /><path className="wf-hit" d={path} />
          </g>
        })}
        {wire && <path className="wf-wire-draft" d={curve(output(wire.from), wire.end)} />}
      </svg>
      {nodeIDs.map(id => {
        const [kind, title, detail] = describe(flow, id)
        return <div key={id} className="wf-node" data-kind={kind} data-selected={id === selected} data-fired={fired.has(id)}
          style={{left: positions[id].x, top: positions[id].y, width: nodeWidth, height: nodeHeight}}
          onPointerDown={e => begin(e, 'move', id)}>
          {id !== 'trigger' && <span data-input={id} className="wf-port in" title={tr('输入端口')} onPointerDown={e => e.stopPropagation()} />}
          <button onClick={() => select(id)}><span><Icon name={blockIcon[kind]} />{blockLabel(kind)}{fired.has(id) && <Icon name="check" />}</span>
            <strong title={title}>{title}</strong><small title={detail}>{detail}</small>
          </button>
          <span className="wf-port out" title={tr('拖动以连接')} onPointerDown={e => begin(e, 'wire', id)} />
        </div>
      })}
    </div>
    {!nodeIDs.length && <div className="wf-empty"><Icon name="workflow" /><b>{tr('从触发器开始')}</b><p>{tr('点击或拖入左侧组件，然后从输出端口拖到输入端口。')}</p></div>}
    <div className="wf-tools" onPointerDown={e => e.stopPropagation()}>
      <button title={tr('缩小')} onClick={() => zoom(1 / 1.2)}><Icon name="minus" /></button>
      <button onClick={() => zoom(1 / k)}>{Math.round(k * 100)}%</button>
      <button title={tr('放大')} onClick={() => zoom(1.2)}><Icon name="plus" /></button>
      <button title={tr('适应画布')} onClick={() => fit()}><Icon name="fit" /></button>
      <i className="divider" />
      <button onClick={() => { const positions = layout(flow); change({...flow, ui: {positions, edges}}); fit(positions) }}><Icon name="workflow" />{tr('自动布局')}</button>
    </div>
  </div>
}
