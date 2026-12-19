import {useMemo, useRef, useState, type PointerEvent, type WheelEvent} from 'react'
import {format, nodeTypeLabel, typeColor} from './globalTypes'
import {tr} from './i18n.ts'
import {Icon} from './Icon'
import type {SchemaOverview} from './mygo'
import {buildSchemaGraph, WILDCARD_ID, type SchemaGraphEdge, type SchemaGraphNode} from './schemaGraphLayout'

export type SchemaSelection =
  | {kind: 'entity'; id: string}
  | {kind: 'edge'; edge: SchemaGraphEdge}
  | null

function clamp(v: number, lo: number, hi: number) {
  return Math.max(lo, Math.min(hi, v))
}

export function SchemaGraph({overview, selection, onSelect}: {
  overview: SchemaOverview
  selection: SchemaSelection
  onSelect: (sel: SchemaSelection) => void
}) {
  const layout = useMemo(() => buildSchemaGraph(overview), [overview])
  const [hovered, setHovered] = useState<string | null>(null)
  const [pan, setPan] = useState({x: 0, y: 0, zoom: 1})
  const drag = useRef<{id: number; sx: number; sy: number; ox: number; oy: number; moved: boolean} | null>(null)

  const activeEntity = hovered ?? (selection?.kind === 'entity' ? selection.id : null)
  const activeEdgeId = selection?.kind === 'edge' ? selection.edge.id : null

  const connectedNodes = useMemo(() => {
    if (!activeEntity && !activeEdgeId) return null
    const set = new Set<string>()
    if (activeEntity) {
      set.add(activeEntity)
      for (const e of layout.edges) {
        if (e.from === activeEntity || e.to === activeEntity) {
          set.add(e.from)
          set.add(e.to)
        }
      }
    } else if (selection?.kind === 'edge') {
      set.add(selection.edge.from)
      set.add(selection.edge.to)
    }
    return set
  }, [activeEntity, activeEdgeId, selection, layout.edges])

  const connectedEdges = useMemo(() => {
    if (!activeEntity && !activeEdgeId) return null
    const set = new Set<string>()
    for (const e of layout.edges) {
      if (activeEdgeId ? e.id === activeEdgeId : (e.from === activeEntity || e.to === activeEntity)) {
        set.add(e.id)
      }
    }
    return set
  }, [activeEntity, activeEdgeId, layout.edges])

  const onPointerDown = (e: PointerEvent<SVGSVGElement>) => {
    if (e.button !== 0 || (e.target as Element).closest('[data-interactive]')) return
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = {id: e.pointerId, sx: e.clientX, sy: e.clientY, ox: pan.x, oy: pan.y, moved: false}
  }
  const onPointerMove = (e: PointerEvent<SVGSVGElement>) => {
    const d = drag.current
    if (!d || d.id !== e.pointerId) return
    const dx = e.clientX - d.sx, dy = e.clientY - d.sy
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) d.moved = true
    setPan(p => ({...p, x: d.ox + dx, y: d.oy + dy}))
  }
  const onPointerUp = (e: PointerEvent<SVGSVGElement>) => {
    const d = drag.current
    if (!d || d.id !== e.pointerId) return
    drag.current = null
    if (!d.moved && !(e.target as Element).closest('[data-interactive]')) onSelect(null)
  }
  const onWheel = (e: WheelEvent<SVGSVGElement>) => {
    e.preventDefault()
    const factor = e.deltaY < 0 ? 1.12 : 1 / 1.12
    setPan(p => ({...p, zoom: clamp(p.zoom * factor, 0.45, 2.2)}))
  }

  const nodeLabel = (n: SchemaGraphNode) => (n.wildcard ? tr('任意实体 (*)') : nodeTypeLabel(n.id))
  const edgeBadges = (e: SchemaGraphEdge) => [
    e.isHierarchy && tr('层级'),
    e.acyclic && tr('无环'),
    e.isSupersession && tr('替代'),
  ].filter(Boolean) as string[]

  return (
    <div className="schema-graph-stage">
      <svg
        className="schema-graph-svg"
        viewBox={`0 0 ${layout.width} ${layout.height}`}
        role="img"
        aria-label={tr('知识库实体与关联关系图')}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
        onWheel={onWheel}
      >
        <defs>
          <marker id="schema-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0 1.5L9 5L0 8.5L2 5Z" fill="currentColor" />
          </marker>
          <marker id="schema-arrow-accent" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0 1.5L9 5L0 8.5L2 5Z" fill="var(--accent)" />
          </marker>
        </defs>
        <g transform={`translate(${pan.x} ${pan.y}) scale(${pan.zoom})`} style={{transformOrigin: 'center'}}>
          {layout.edges.map(edge => {
            const highlighted = connectedEdges ? connectedEdges.has(edge.id) : false
            const dimmed = connectedEdges ? !highlighted : false
            const selected = activeEdgeId === edge.id
            const tags = edgeBadges(edge)
            const text = edge.count > 0 ? `${edge.relation} · ${format(edge.count)}` : edge.relation
            const pillW = Math.max(66, text.length * 7.2 + (tags.length ? tags.length * 26 + 8 : 0) + 18)
            return (
              <g
                key={edge.id}
                className="schema-edge-group"
                data-interactive="true"
                data-declared={edge.declared}
                data-hierarchy={edge.isHierarchy}
                data-selected={selected}
                data-highlighted={highlighted}
                data-dimmed={dimmed}
                onClick={() => onSelect({kind: 'edge', edge})}
              >
                <path className="schema-edge-hit" d={edge.path} />
                <path
                  className="schema-edge-line"
                  d={edge.path}
                  markerEnd={selected || highlighted ? 'url(#schema-arrow-accent)' : 'url(#schema-arrow)'}
                />
                <g className="schema-edge-label" transform={`translate(${edge.labelX} ${edge.labelY})`}>
                  <rect x={-pillW / 2} y={-11} width={pillW} height={22} rx={4} />
                  <text textAnchor="middle" dominantBaseline="central">
                    {text}{tags.length ? ` [${tags.join('/')}]` : ''}
                  </text>
                </g>
              </g>
            )
          })}

          {layout.nodes.map(node => {
            const selected = selection?.kind === 'entity' && selection.id === node.id
            const highlighted = connectedNodes ? connectedNodes.has(node.id) : false
            const dimmed = connectedNodes ? !highlighted : false
            const color = node.wildcard ? 'var(--muted)' : typeColor(node.id)
            const badges = [
              node.hasNaming && tr('命名'),
              node.hasLayout && tr('目录'),
              node.hasConstraints && tr('约束'),
              node.hasRequiredHeadings && tr('标题'),
            ].filter(Boolean) as string[]
            return (
              <g
                key={node.id}
                className="schema-node-group"
                transform={`translate(${node.x} ${node.y})`}
                data-interactive="true"
                data-selected={selected}
                data-declared={node.declared}
                data-wildcard={!!node.wildcard}
                data-dimmed={dimmed}
                tabIndex={0}
                role="button"
                aria-label={`${nodeLabel(node)} · ${tr('{0} 篇', format(node.noteCount))}`}
                onMouseEnter={() => setHovered(node.id)}
                onMouseLeave={() => setHovered(cur => (cur === node.id ? null : cur))}
                onClick={() => onSelect({kind: 'entity', id: node.id})}
                onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onSelect({kind: 'entity', id: node.id}) } }}
              >
                <rect className="schema-node-box" width={node.w} height={node.h} rx={6} />
                <circle cx={16} cy={22} r={4.5} fill={color} />
                <text className="schema-node-title" x={28} y={26}>
                  {nodeLabel(node).slice(0, 16)}{nodeLabel(node).length > 16 ? '…' : ''}
                </text>
                {!node.wildcard && (
                  <text className="schema-node-count" x={node.w - 12} y={26} textAnchor="end">
                    {tr('{0} 篇', format(node.noteCount))}
                  </text>
                )}
                <line className="schema-node-sep" x1={1} y1={40} x2={node.w - 1} y2={40} />
                <text className="schema-node-meta" x={12} y={59}>
                  {node.wildcard
                    ? tr('未限定端点的通用关系')
                    : badges.length
                      ? badges.join(' · ')
                      : node.requiredKeyCount || node.propertyCount
                        ? tr('{0} 必填 · {1} 属性', format(node.requiredKeyCount), format(node.propertyCount))
                        : node.id === WILDCARD_ID
                          ? ''
                          : tr('通用实体规则')}
                </text>
              </g>
            )
          })}
        </g>
      </svg>

      <div className="schema-graph-legend" aria-hidden="true">
        <span><i className="legend-solid" />{tr('声明关系')}</span>
        <span><i className="legend-dashed" />{tr('实际链接')}</span>
        <span>{tr('点击节点或连线查看规则')}</span>
      </div>

      <div className="schema-graph-controls" role="group" aria-label={tr('画布缩放')}>
        <button type="button" className="icon-button" title={tr('缩小')} aria-label={tr('缩小')} onClick={() => setPan(p => ({...p, zoom: clamp(p.zoom / 1.2, 0.45, 2.2)}))}><Icon name="minus" /></button>
        <span className="schema-graph-zoom">{Math.round(pan.zoom * 100)}%</span>
        <button type="button" className="icon-button" title={tr('放大')} aria-label={tr('放大')} onClick={() => setPan(p => ({...p, zoom: clamp(p.zoom * 1.2, 0.45, 2.2)}))}><Icon name="plus" /></button>
        <button type="button" className="icon-button" title={tr('重置视图')} aria-label={tr('重置视图')} onClick={() => setPan({x: 0, y: 0, zoom: 1})}><Icon name="fit" /></button>
      </div>
    </div>
  )
}
