import {useEffect, useMemo, useState} from 'react'
import {errorText, post, type SearchItem} from './api'
import {useDesk} from './desk'
import {format, nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {Icon} from './Icon'
import {
  allPropertyKeys,
  buildQueryRequest,
  emptyQueryState,
  operatorLabels,
  operatorsForProperty,
  propertyRuleFor,
  relationPresetsFor,
  scopedEntityOptions,
  scopedPropertyOptions,
  stateFromSchemaView,
  viewsForCard,
  type QueryBuilderState,
  type WhereCondition,
  type WhereOperator,
} from './queryBuilder'

interface Props {
  note: GlobalNode
  cards: Map<string, GlobalNode>
  revision: number
  open: (path: string) => void
}

export function CardRelationQuery({note, cards, revision, open}: Props) {
  const desk = useDesk()
  const [state, setState] = useState<QueryBuilderState>(() => ({
    ...emptyQueryState('', 'relation', note.path),
    enrichAncestors: true,
  }))
  const [response, setResponse] = useState<{
    items: SearchItem[]
    entity_counts?: Record<string, number>
    property_counts?: Record<string, number>
    error?: string
  } | null>(null)
  const [loading, setLoading] = useState(false)
  const [activeView, setActiveView] = useState('')

  const patch = (next: Partial<QueryBuilderState>) => {
    setActiveView('')
    setState((prev) => ({...prev, ...next}))
  }
  const anchorEntity = note.node_type && note.node_type !== 'note' ? note.node_type : ''
  const quickViews = useMemo(() => viewsForCard(desk.info.views, note.path), [desk.info.views, note.path])

  const presets = useMemo(
    () => relationPresetsFor(desk.schema, desk.info.relations, anchorEntity, note.path, state.preset),
    [desk.schema, desk.info.relations, anchorEntity, note.path, state.preset]
  )
  const activePreset = presets.some((p) => p.id === state.preset) ? state.preset : presets[0].id

  const nodeTypes = useMemo(() => {
    const types = new Set<string>()
    for (const e of desk.schema.entities || []) if (e.entity) types.add(e.entity)
    for (const n of cards.values()) if (n.node_type) types.add(n.node_type)
    return [...types].sort((a, b) => nodeTypeLabel(a).localeCompare(nodeTypeLabel(b), 'zh-CN'))
  }, [desk.schema.entities, cards])

  const propertyKeys = useMemo(() => allPropertyKeys(desk.schema), [desk.schema])
  const effectiveState = useMemo(
    () => ({...state, kind: 'relation' as const, anchor: note.path, preset: activePreset}),
    [state, note.path, activePreset]
  )
  const requestBody = useMemo(() => buildQueryRequest(effectiveState, desk.schema), [effectiveState, desk.schema])

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    const timer = setTimeout(async () => {
      try {
        const result = await post<{
          items: SearchItem[]
          entity_counts?: Record<string, number>
          property_counts?: Record<string, number>
        }>('query', requestBody, controller.signal)
        if (!controller.signal.aborted) setResponse(result)
      } catch (e) {
        if (!controller.signal.aborted) setResponse({items: [], error: errorText(e)})
      } finally {
        if (!controller.signal.aborted) setLoading(false)
      }
    }, 120)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [requestBody, revision])

  const items = response?.items || []
  const scopeCounts = response && !response.error ? response.entity_counts || {} : undefined
  const propertyCounts = response && !response.error ? response.property_counts || {} : undefined
  const entityOptions = useMemo(
    () => scopedEntityOptions(nodeTypes, scopeCounts, state.nodeType, nodeTypeLabel),
    [nodeTypes, scopeCounts, state.nodeType]
  )
  const propertyOptions = useMemo(
    () =>
      scopedPropertyOptions(
        desk.schema,
        propertyKeys,
        propertyCounts,
        state.nodeType,
        state.where.map((c) => c.key)
      ),
    [desk.schema, propertyKeys, propertyCounts, state.nodeType, state.where]
  )
  const totalScoped = useMemo(
    () => (scopeCounts ? Object.values(scopeCounts).reduce((sum, n) => sum + n, 0) : undefined),
    [scopeCounts]
  )

  function updateWhere(index: number, next: WhereCondition) {
    patch({where: state.where.map((item, i) => (i === index ? next : item))})
  }
  function addWhere() {
    const firstKey =
      propertyOptions.find((o) => !state.where.some((c) => c.key === o.key))?.key || propertyOptions[0]?.key || ''
    if (!firstKey) return
    const prop = propertyRuleFor(desk.schema, firstKey, state.nodeType)
    const defaultVal = prop?.type === 'boolean' ? 'true' : prop?.values?.[0] || ''
    patch({where: [...state.where, {key: firstKey, op: 'eq', value: defaultVal}]})
  }
  const hasFilters = !!(
    state.nodeType ||
    state.q.trim() ||
    state.folder ||
    state.tags.trim() ||
    state.treeScope.trim() ||
    state.maxDepth.trim() ||
    state.includeSuperseded ||
    state.where.length
  )

  return (
    <div className="card-rel-query">
      <div className="card-rel-controls">
        {quickViews.length > 0 && (
          <div className="quick-views-bar" role="group" aria-label="快捷视图">
            {quickViews.map((v) => (
              <button
                type="button"
                key={v.name}
                className="quick-view-chip"
                aria-pressed={activeView === v.name}
                title={v.description || v.name}
                onClick={() => {
                  const hydrated = stateFromSchemaView(v, note.path)
                  setActiveView(v.name)
                  setState({...hydrated, kind: 'relation', anchor: note.path, enrichAncestors: true})
                }}
              >
                <Icon name="funnel" />
                <span>{v.name}</span>
              </button>
            ))}
          </div>
        )}
        <div className="query-clause">
          <span className="query-label">沿着</span>
          <select
            aria-label="关联关系"
            value={activePreset}
            onChange={(e) => patch({preset: e.target.value, nodeType: '', where: []})}
          >
            {presets.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
        </div>
        <div className="query-clause">
          <span className="query-label">筛出</span>
          {(entityOptions.length > 0 || scopeCounts !== undefined) && (
            <select
              aria-label="目标实体"
              value={state.nodeType}
              onChange={(e) => patch({nodeType: e.target.value, where: []})}
            >
              <option value="">{totalScoped !== undefined ? `全部实体 (${totalScoped})` : '全部实体'}</option>
              {entityOptions.map((opt) => (
                <option key={opt.entity} value={opt.entity}>
                  {opt.count !== undefined ? `${nodeTypeLabel(opt.entity)} (${opt.count})` : nodeTypeLabel(opt.entity)}
                </option>
              ))}
            </select>
          )}
          <input
            type="search"
            aria-label="关键词过滤"
            placeholder="可选关键词…"
            value={state.q}
            onChange={(e) => patch({q: e.target.value})}
          />
          {hasFilters && (
            <button
              type="button"
              className="text-button"
              onClick={() => patch({...emptyQueryState('', 'relation', note.path), enrichAncestors: true})}
            >
              重置
            </button>
          )}
        </div>
        {(propertyOptions.length > 0 || state.where.length > 0) && (
          <div className="where-builder">
            {state.where.map((cond, idx) => {
              const prop = propertyRuleFor(desk.schema, cond.key, state.nodeType)
              const ops = operatorsForProperty(prop)
              return (
                <div className="flex-row where-row" key={idx}>
                  <select
                    aria-label="属性名"
                    value={cond.key}
                    onChange={(e) => {
                      const nextKey = e.target.value
                      const nextProp = propertyRuleFor(desk.schema, nextKey, state.nodeType)
                      const nextOps = operatorsForProperty(nextProp)
                      updateWhere(idx, {
                        key: nextKey,
                        op: nextOps.includes(cond.op) ? cond.op : 'eq',
                        value: nextProp?.type === 'boolean' ? 'true' : nextProp?.values?.[0] || '',
                      })
                    }}
                  >
                    {propertyOptions.map((opt) => (
                      <option key={opt.key} value={opt.key}>
                        {opt.count !== undefined ? `${opt.key} (${opt.count})` : opt.key}
                      </option>
                    ))}
                  </select>
                  <select
                    aria-label="操作符"
                    className="where-op"
                    value={ops.includes(cond.op) ? cond.op : 'eq'}
                    onChange={(e) => updateWhere(idx, {...cond, op: e.target.value as WhereOperator})}
                  >
                    {ops.map((op) => (
                      <option key={op} value={op}>
                        {operatorLabels[op]}
                      </option>
                    ))}
                  </select>
                  {prop?.type === 'enum' ? (
                    <select
                      aria-label="属性值"
                      value={cond.value}
                      onChange={(e) => updateWhere(idx, {...cond, value: e.target.value})}
                    >
                      <option value="">请选择</option>
                      {prop.values?.map((v) => (
                        <option key={v} value={v}>
                          {v}
                        </option>
                      ))}
                    </select>
                  ) : prop?.type === 'boolean' ? (
                    <select
                      aria-label="属性值"
                      value={cond.value}
                      onChange={(e) => updateWhere(idx, {...cond, value: e.target.value})}
                    >
                      <option value="true">true</option>
                      <option value="false">false</option>
                    </select>
                  ) : (
                    <input
                      aria-label="属性值"
                      type={
                        prop?.type === 'integer' || prop?.type === 'number'
                          ? 'number'
                          : prop?.type === 'date'
                            ? 'date'
                            : 'text'
                      }
                      step={prop?.type === 'integer' ? 1 : 'any'}
                      placeholder={prop?.type === 'datetime' ? '2026-01-01T00:00:00Z' : '值…'}
                      value={cond.value}
                      onChange={(e) => updateWhere(idx, {...cond, value: e.target.value})}
                    />
                  )}
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="移除条件"
                    onClick={() => patch({where: state.where.filter((_, i) => i !== idx)})}
                  >
                    <Icon name="close" />
                  </button>
                </div>
              )
            })}
            <button type="button" className="text-button" onClick={addWhere}>
              ＋ 添加属性条件
            </button>
          </div>
        )}
        <details className="query-more">
          <summary>更多范围（深度 / 目录 / 标签 / 树作用域）</summary>
          <div className="query-more-body">
            <div className="flex-row">
              <input
                type="number"
                min={1}
                max={10}
                placeholder="最大深度"
                aria-label="最大深度"
                value={state.maxDepth}
                onChange={(e) => patch({maxDepth: e.target.value})}
              />
              <input
                placeholder="tree_scope"
                aria-label="树作用域"
                value={state.treeScope}
                onChange={(e) => patch({treeScope: e.target.value})}
              />
            </div>
            <div className="flex-row">
              <select aria-label="目录范围" value={state.folder} onChange={(e) => patch({folder: e.target.value})}>
                <option value="">全部目录</option>
                {desk.info.folders.map((f) => (
                  <option key={f} value={f.replace(/\/+$/, '')}>
                    {f}
                  </option>
                ))}
              </select>
              <input
                placeholder="标签，空格分隔"
                aria-label="标签"
                value={state.tags}
                onChange={(e) => patch({tags: e.target.value})}
              />
            </div>
            <div className="flex-row query-toggles">
              <label>
                <input
                  type="checkbox"
                  checked={state.enrichAncestors}
                  onChange={(e) => patch({enrichAncestors: e.target.checked})}
                />
                显示层级路径
              </label>
              {desk.schema.supersession_relation && (
                <label>
                  <input
                    type="checkbox"
                    checked={state.includeSuperseded}
                    onChange={(e) => patch({includeSuperseded: e.target.checked})}
                  />
                  包含已替代旧笔记
                </label>
              )}
            </div>
          </div>
        </details>
      </div>
      <div className="note-scroll card-links-scroll">
        {response?.error ? (
          <p className="inline-error" role="alert">
            {response.error}
          </p>
        ) : loading && !response ? (
          <p className="empty-inline" role="status">
            正在查询…
          </p>
        ) : !items.length ? (
          <p className="empty-inline" role="status">
            当前条件下没有匹配的关联笔记。
          </p>
        ) : (
          <section className="edge-section">
            <h3>
              <Icon name="search" />
              查询结果
              <small>{format(items.length)}</small>
            </h3>
            <ul>
              {items.map((item) => {
                const linked = cards.get(item.path)
                const title = item.title || linked?.title || item.path
                const type = nodeTypeLabel(linked?.node_type || 'note')
                const trail = item.ancestors?.length
                  ? item.ancestors.map((a) => a.title || a.path).join(' ← ')
                  : ''
                return (
                  <li key={item.path}>
                    <button
                      className="card-rel-result"
                      title={type + ' · ' + item.path}
                      aria-label={title + '，' + type + '，' + item.path}
                      onClick={() => open(item.path)}
                    >
                      {linked ? (
                        <i className="note-dot" aria-hidden="true" style={{backgroundColor: nodeColor(linked)}} />
                      ) : (
                        <Icon name="file" />
                      )}
                      <span className="card-rel-meta">
                        <span className="edge-title">
                          {title}
                          {item.depth > 0 && <em className="card-rel-depth">第 {item.depth} 层</em>}
                        </span>
                        {(trail || item.snippet) && (
                          <small className="card-rel-sub">{trail || item.snippet}</small>
                        )}
                      </span>
                      <Icon name="right" />
                    </button>
                  </li>
                )
              })}
            </ul>
          </section>
        )}
      </div>
    </div>
  )
}
