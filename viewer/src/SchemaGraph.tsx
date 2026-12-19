import {useCallback, useEffect, useMemo, useRef, useState, type PointerEvent, type WheelEvent} from 'react'
import {copyText} from './api'
import {format, nodeTypeLabel, typeColor} from './globalTypes'
import {tr} from './i18n.ts'
import {Icon} from './Icon'
import type {SchemaOverview} from './mygo'
import {buildSchemaGraph, WILDCARD_ID, type SchemaGraphEdge, type SchemaGraphNode} from './schemaGraphLayout'

export type SchemaSelection =
  | {kind: 'entity'; id: string; isFolder?: boolean}
  | {kind: 'edge'; edge: SchemaGraphEdge}
  | null

function clamp(v: number, lo: number, hi: number) {
  return Math.max(lo, Math.min(hi, v))
}

function buildSchemaPrompt(overview: SchemaOverview) {
  const folders = Object.entries(overview.folder_counts || {})
    .sort((a, b) => b[1] - a[1])
    .slice(0, 12)
    .map(([dir, count]) => `- ${dir === '.' ? '(root)' : dir + '/'}: ${count} notes`)
  const rels = Object.entries(overview.relation_counts || {})
    .filter(([name]) => name !== 'links_to')
    .sort((a, b) => b[1] - a[1])
    .slice(0, 12)
    .map(([name, count]) => `- ${name}: ${count}`)
  return [
    '请先调用 Wuwei 的 describe_schema 与 query_vault 抽样阅读当前知识库各个顶层目录的典型笔记，然后帮我在库根目录设计并写入一份清晰的 schema.yaml（包含不同目录对应的 entities、naming/layout 规则、properties 与 relations）。',
    folders.length ? '当前库顶层目录分布：\n' + folders.join('\n') : '',
    rels.length ? '当前库已存在的属性关系：\n' + rels.join('\n') : '',
  ].filter(Boolean).join('\n\n')
}

export function SchemaGraph({overview, selection, onSelect}: {
  overview: SchemaOverview
  selection: SchemaSelection
  onSelect: (sel: SchemaSelection) => void
}) {
  const layout = useMemo(() => buildSchemaGraph(overview), [overview])
  const [hovered, setHovered] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)
  const [pan, setPan] = useState({x: 0, y: 0, zoom: 1})
  const stageRef = useRef<HTMLDivElement | null>(null)
  const drag = useRef<{id: number; sx: number; sy: number; ox: number; oy: number; moved: boolean} | null>(null)

  const fitView = useCallback(() => {
    const el = stageRef.current
    if (!el || !layout.width || !layout.height) {
      setPan({x: 0, y: 0, zoom: 1})
      return
    }
    const rect = el.getBoundingClientRect()
    if (!rect.width || !rect.height) {
      setPan({x: 0, y: 0, zoom: 1})
      return
    }
    const topReserve = layout.mode === 'inferred' ? 52 : 24
    const pad = 28
    const availW = Math.max(120, rect.width - pad * 2)
    const availH = Math.max(120, rect.height - topReserve - pad)
    const zoom = clamp(Math.min(1, availW / layout.width, availH / layout.height), 0.45, 1)
    const x = Math.round((rect.width - layout.width * zoom) / 2)
    const y = Math.round(topReserve + Math.max(0, (availH - layout.height * zoom) / 2))
    setPan({x, y, zoom})
  }, [layout.width, layout.height, layout.mode])

  useEffect(() => {
    const id = window.requestAnimationFrame(fitView)
    return () => window.cancelAnimationFrame(id)
  }, [fitView])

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

  async function copyPrompt() {
    try {
      await copyText(buildSchemaPrompt(overview))
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    } catch {
      setCopied(false)
    }
  }

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || (e.target as Element).closest('[data-interactive]')) return
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = {id: e.pointerId, sx: e.clientX, sy: e.clientY, ox: pan.x, oy: pan.y, moved: false}
  }
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current
    if (!d || d.id !== e.pointerId) return
    const dx = e.clientX - d.sx, dy = e.clientY - d.sy
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) d.moved = true
    setPan(p => ({...p, x: d.ox + dx, y: d.oy + dy}))
  }
  const onPointerUp = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current
    if (!d || d.id !== e.pointerId) return
    drag.current = null
    if (!d.moved && !(e.target as Element).closest('[data-interactive]')) onSelect(null)
  }
  const onWheel = (e: WheelEvent<HTMLDivElement>) => {
    e.preventDefault()
    const factor = e.deltaY < 0 ? 1.1 : 1 / 1.1
    setPan(p => ({...p, zoom: clamp(p.zoom * factor, 0.45, 1.8)}))
  }

  const nodeLabel = (n: SchemaGraphNode) => {
    if (n.wildcard) return tr('任意实体 (*)')
    if (n.isFolder) return n.id === '.' ? tr('根目录') : n.id + '/'
    return nodeTypeLabel(n.id)
  }
  const edgeTags = (e: SchemaGraphEdge) => [
    e.isHierarchy && tr('层级'),
    e.acyclic && tr('无环'),
    e.isSupersession && tr('替代'),
  ].filter(Boolean) as string[]

  return (
    <div
      ref={stageRef}
      className="schema-graph-stage"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onWheel={onWheel}
    >
      {layout.mode === 'inferred' && (
        <div className="schema-inferred-banner" data-interactive="true">
          <span>{tr('尚未配置 schema.yaml · 以下按顶层目录与实际引用生成结构图')}</span>
          <button type="button" className="plain-button" onClick={() => void copyPrompt()}>
            <Icon name={copied ? 'check' : 'copy'} />
            <span>{copied ? tr('已复制 AI 提示词') : tr('复制 AI 生成 Schema 提示词')}</span>
          </button>
        </div>
      )}

      <div
        className="schema-er-plane"
        style={{
          width: layout.width,
          height: layout.height,
          transform: `translate(${pan.x}px, ${pan.y}px) scale(${pan.zoom})`,
        }}
      >
        <svg className="schema-er-wires" width={layout.width} height={layout.height} aria-hidden="true">
          <defs>
            <marker id="schema-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M0 1.5L9 5L0 8.5L2 5Z" fill="currentColor" />
            </marker>
            <marker id="schema-arrow-accent" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M0 1.5L9 5L0 8.5L2 5Z" fill="var(--accent)" />
            </marker>
          </defs>
          {layout.edges.map(edge => {
            const highlighted = connectedEdges ? connectedEdges.has(edge.id) : false
            const dimmed = connectedEdges ? !highlighted : false
            const selected = activeEdgeId === edge.id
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
              </g>
            )
          })}
        </svg>

        {layout.edges.map(edge => {
          const highlighted = connectedEdges ? connectedEdges.has(edge.id) : false
          const dimmed = connectedEdges ? !highlighted : false
          const selected = activeEdgeId === edge.id
          const tags = edgeTags(edge)
          return (
            <button
              key={'pill:' + edge.id}
              type="button"
              className="schema-edge-pill"
              data-interactive="true"
              data-selected={selected}
              data-highlighted={highlighted}
              data-dimmed={dimmed}
              style={{left: edge.labelX, top: edge.labelY}}
              onClick={() => onSelect({kind: 'edge', edge})}
            >
              <code>{edge.relation}</code>
              {tags.length > 0 && <span className="schema-edge-tag">{tags.join('/')}</span>}
              {edge.count > 0 && <small>{format(edge.count)}</small>}
            </button>
          )
        })}

        {layout.nodes.map(node => {
          const selected = selection?.kind === 'entity' && selection.id === node.id
          const highlighted = connectedNodes ? connectedNodes.has(node.id) : false
          const dimmed = connectedNodes ? !highlighted : false
          const color = node.wildcard ? 'var(--muted)' : typeColor(node.id)
          return (
            <article
              key={node.id}
              className="schema-er-card"
              style={{left: node.x, top: node.y, width: node.w}}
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
              onClick={() => onSelect({kind: 'entity', id: node.id, isFolder: node.isFolder})}
              onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onSelect({kind: 'entity', id: node.id, isFolder: node.isFolder}) } }}
            >
              <header className="schema-er-head">
                {node.isFolder ? <Icon name="folder" /> : <i className="note-dot" style={{background: color}} />}
                <strong>{nodeLabel(node)}</strong>
                {!node.wildcard && <small>{tr('{0} 篇', format(node.noteCount))}</small>}
              </header>

              {node.wildcard ? (
                <div className="schema-er-body">
                  <span className="schema-muted">{tr('未限定端点的通用关系')}</span>
                </div>
              ) : (
                <>
                  <div className="schema-er-dir" title={node.directories.join(', ') || tr('全库范围')}>
                    <Icon name="folder" />
                    <code>{node.directories.length ? node.directories.join(' · ') : tr('全库范围')}</code>
                  </div>

                  <div className="schema-er-body">
                    {!!node.namingSummary.length && (
                      <div className="schema-er-row">
                        <span>{tr('命名')}</span>
                        <code>{node.namingSummary.slice(0, 2).join(' · ')}</code>
                      </div>
                    )}
                    {!!node.layoutSummary.length && (
                      <div className="schema-er-row">
                        <span>{node.isFolder ? tr('子目录') : tr('目录')}</span>
                        <code>{node.layoutSummary.slice(0, 3).join(', ')}</code>
                      </div>
                    )}
                    {(!!node.requiredKeys.length || !!node.requiredHeadings.length) && (
                      <div className="schema-er-row">
                        <span>{tr('必填')}</span>
                        <code>
                          {[
                            ...node.requiredKeys,
                            ...node.requiredHeadings.map(h => '#' + h),
                          ].slice(0, 4).join(', ')}
                        </code>
                      </div>
                    )}
                    {node.properties.slice(0, 3).map(p => (
                      <div className="schema-er-row" key={p.name}>
                        <span>{p.name}</span>
                        <code>{p.values?.length ? p.values.slice(0, 4).join(' | ') : p.type}</code>
                      </div>
                    ))}
                    {node.constraintCount > 0 && (
                      <div className="schema-er-row">
                        <span>{tr('约束')}</span>
                        <code>{tr('{0} 条条件约束', format(node.constraintCount))}</code>
                      </div>
                    )}
                    {!node.namingSummary.length && !node.layoutSummary.length && !node.requiredKeys.length && !node.requiredHeadings.length && !node.properties.length && !node.constraintCount && (
                      <div className="schema-er-row muted">
                        <span>{tr('规则')}</span>
                        <code>{node.isFolder ? tr('按目录推断') : node.id === WILDCARD_ID ? '*' : tr('基础分类实体')}</code>
                      </div>
                    )}
                  </div>

                  {!!node.selfRelations.length && (
                    <footer className="schema-er-self">
                      {node.selfRelations.map(r => (
                        <span key={r.relation} className="schema-er-self-pill" title={r.description || r.relation}>
                          ↻ <code>{r.relation}</code>
                          {r.acyclic && <em>{tr('无环')}</em>}
                          {r.count > 0 && <small>{format(r.count)}</small>}
                        </span>
                      ))}
                    </footer>
                  )}
                </>
              )}
            </article>
          )
        })}
      </div>

      <div className="schema-graph-legend" aria-hidden="true">
        <span><i className="legend-solid" />{layout.mode === 'inferred' ? tr('目录间引用') : tr('实体关联')}</span>
        <span>{tr('拖动画布平移 · 滚轮缩放 · 点击卡片查看完整规则')}</span>
      </div>

      <div className="schema-graph-controls" role="group" aria-label={tr('画布缩放')}>
        <button type="button" className="icon-button" title={tr('缩小')} aria-label={tr('缩小')} onClick={() => setPan(p => ({...p, zoom: clamp(p.zoom / 1.15, 0.45, 1.8)}))}><Icon name="minus" /></button>
        <span className="schema-graph-zoom">{Math.round(pan.zoom * 100)}%</span>
        <button type="button" className="icon-button" title={tr('放大')} aria-label={tr('放大')} onClick={() => setPan(p => ({...p, zoom: clamp(p.zoom * 1.15, 0.45, 1.8)}))}><Icon name="plus" /></button>
        <button type="button" className="icon-button" title={tr('重置视图')} aria-label={tr('重置视图')} onClick={fitView}><Icon name="fit" /></button>
      </div>
    </div>
  )
}
