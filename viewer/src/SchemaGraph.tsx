import {useCallback, useEffect, useMemo, useRef, useState, type PointerEvent, type WheelEvent} from 'react'
import {copyText} from './api'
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

function EmptySchemaStage({overview}: {overview: SchemaOverview}) {
  const [copied, setCopied] = useState(false)
  const folders = useMemo(
    () => Object.entries(overview.folder_counts || {}).sort((a, b) => b[1] - a[1]),
    [overview.folder_counts],
  )
  const relations = useMemo(
    () => Object.entries(overview.relation_counts || {}).sort((a, b) => b[1] - a[1]),
    [overview.relation_counts],
  )

  async function copyPrompt() {
    try {
      await copyText(buildSchemaPrompt(overview))
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    } catch {
      setCopied(false)
    }
  }

  return (
    <div className="schema-bootstrap-stage">
      <div className="schema-bootstrap-head">
        <div>
          <h3>{tr('当前知识库尚未配置 schema.yaml')}</h3>
          <p>{tr('配置 schema.yaml 后，这里会按目录清晰展示各个实体、它们的命名与目录规则，以及实体之间的关联关系图。')}</p>
        </div>
        <button type="button" className="primary-button" onClick={() => void copyPrompt()}>
          <Icon name={copied ? 'check' : 'copy'} />
          <span>{copied ? tr('已复制 AI 提示词') : tr('复制 AI 生成 Schema 提示词')}</span>
        </button>
      </div>

      <div className="schema-bootstrap-grid">
        <section className="schema-bootstrap-panel">
          <h4>{tr('当前库目录分布（{0}）', format(folders.length))}</h4>
          {!folders.length ? (
            <p className="schema-muted">{tr('暂无已索引笔记。')}</p>
          ) : (
            <ul className="schema-folder-bars">
              {folders.map(([dir, count]) => {
                const pct = Math.max(4, Math.round((count / Math.max(1, overview.total_notes)) * 100))
                return (
                  <li key={dir}>
                    <div className="schema-folder-row">
                      <Icon name="folder" />
                      <code>{dir === '.' ? tr('根目录') : dir + '/'}</code>
                      <small>{tr('{0} 篇', format(count))}</small>
                    </div>
                    <div className="schema-bar-track" aria-hidden="true"><i style={{width: `${pct}%`}} /></div>
                  </li>
                )
              })}
            </ul>
          )}
        </section>

        <section className="schema-bootstrap-panel">
          <h4>{tr('已探测到的笔记关系（{0}）', format(relations.length))}</h4>
          {!relations.length ? (
            <p className="schema-muted">{tr('当前库尚未检测到笔记链接。')}</p>
          ) : (
            <ul className="schema-detected-rels">
              {relations.map(([name, count]) => (
                <li key={name}>
                  <code>{name}</code>
                  <span className="schema-muted">{name === 'links_to' ? tr('正文双链') : tr('属性关系')}</span>
                  <small>{tr('{0} 条', format(count))}</small>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </div>
  )
}

export function SchemaGraph({overview, selection, onSelect}: {
  overview: SchemaOverview
  selection: SchemaSelection
  onSelect: (sel: SchemaSelection) => void
}) {
  const hasSchemaStructure = overview.entities.length > 0 || overview.relations.length > 0
  const layout = useMemo(() => buildSchemaGraph(overview), [overview])
  const [hovered, setHovered] = useState<string | null>(null)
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
    const pad = 28
    const zoom = clamp(Math.min(1, (rect.width - pad * 2) / layout.width, (rect.height - pad * 2) / layout.height), 0.45, 1)
    const x = Math.round((rect.width - layout.width * zoom) / 2)
    const y = Math.round(Math.max(16, (rect.height - layout.height * zoom) / 2))
    setPan({x, y, zoom})
  }, [layout.width, layout.height])

  useEffect(() => {
    if (!hasSchemaStructure) return
    const id = window.requestAnimationFrame(fitView)
    return () => window.cancelAnimationFrame(id)
  }, [hasSchemaStructure, fitView])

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

  if (!hasSchemaStructure) {
    return <EmptySchemaStage overview={overview} />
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

  const nodeLabel = (n: SchemaGraphNode) => (n.wildcard ? tr('任意实体 (*)') : nodeTypeLabel(n.id))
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
              onClick={() => onSelect({kind: 'entity', id: node.id})}
              onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onSelect({kind: 'entity', id: node.id}) } }}
            >
              <header className="schema-er-head">
                <i className="note-dot" style={{background: color}} />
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
                        <span>{tr('目录')}</span>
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
                        <code>{node.id === WILDCARD_ID ? '*' : tr('基础分类实体')}</code>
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
        <span><i className="legend-solid" />{tr('实体关联')}</span>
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
