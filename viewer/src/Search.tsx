import {useEffect, useId, useMemo, useRef, useState} from 'react'
import type {KeyboardEvent, ReactNode} from 'react'
import {native, post, errorText, type SearchItem, type Status} from './api'
import {quickOpen} from './quickOpen'
import {nodeTypeLabel, type GlobalNode} from './globalTypes'
import {Icon} from './Icon'
import {useDesk} from './desk'
import {
  allPropertyKeys,
  buildQueryRequest,
  defaultRootAnchor,
  emptyQueryState,
  hasEntityFilters,
  isQueryReady,
  operatorLabels,
  operatorsForProperty,
  propertyRuleFor,
  relationPresetsFor,
  scopedEntityOptions,
  scopedPropertyOptions,
  stateFromSchemaView,
  sharedView,
  type QueryBuilderState,
  type QueryKind,
  type TextMode,
  type WhereCondition,
  type WhereOperator,
} from './queryBuilder'
import type {SchemaView} from './vault'
import {stringify} from 'yaml'
import {Desktop} from './mygo'

export function Modal({
  title,
  close,
  children,
  className = '',
}: {
  title: string
  close: () => void
  children: ReactNode
  className?: string
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    return () => dialog.close()
  }, [])
  return (
    <dialog
      className={'modal ' + className}
      ref={ref}
      aria-label={title}
      onCancel={(e) => {
        e.preventDefault()
        close()
      }}
      onClick={(e) => {
        if (e.target !== e.currentTarget) return
        const r = e.currentTarget.getBoundingClientRect()
        if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close()
      }}
    >
      {children}
    </dialog>
  )
}

const textModes: {id: TextMode; name: string; hint: string; help: string}[] = [
  {id: 'keyword', name: '全文', hint: '搜索标题、路径或正文', help: '输入关键词，或按实体与 Schema 属性条件筛选笔记。'},
  {id: 'hybrid', name: '混合', hint: '输入关键词或描述要找的内容', help: '同时查找原文匹配和含义相近的笔记。'},
  {id: 'semantic', name: '语义', hint: '用自己的话描述要找的内容', help: '输入一个问题，查找含义相近的笔记。'},
  {id: 'grep', name: '实时', hint: '逐行查找原文，区分大小写', help: '保留空格和大小写。点按 .* 启用正则表达式。'},
]

interface SavedView {
  name: string
  state?: Partial<QueryBuilderState>
  // Legacy flat fields preserved for smooth reload of older saved views.
  q?: string
  mode?: TextMode | 'graph_only'
  regex?: boolean
  nodeType?: string
  tags?: string
  property?: string
  value?: string
}

function hydrateView(v: SavedView): QueryBuilderState {
  if (v.state) {
    const legacy = v.state as Partial<QueryBuilderState> & {mode?: string; direction?: string; relation?: string}
    const kind: QueryKind = legacy.kind || (legacy.anchor ? 'relation' : 'entity')
    const textMode: TextMode =
      legacy.textMode ||
      (legacy.mode === 'hybrid' || legacy.mode === 'semantic' || legacy.mode === 'grep' ? legacy.mode : 'keyword')
    const preset =
      legacy.preset ||
      (legacy.relation
        ? (legacy.direction === 'incoming' ? 'in:' : 'out:') + legacy.relation
        : legacy.direction || 'descendants')
    return {
      ...emptyQueryState('', kind),
      ...legacy,
      kind,
      textMode,
      preset,
      where: legacy.where || [],
    }
  }
  return {
    ...emptyQueryState(v.tags || '', 'entity'),
    q: v.q || '',
    textMode: v.mode && v.mode !== 'graph_only' ? v.mode : 'keyword',
    regex: !!v.regex,
    nodeType: v.nodeType || '',
    where: v.property && v.value ? [{key: v.property, op: 'eq', value: v.value}] : [],
  }
}

export function Search({
  initialTag,
  initialView = null,
  activeNote = '',
  vectors,
  nodes,
  close,
  choose,
  openIndex,
  nodeTypes,
  revision,
}: {
  initialTag: string
  initialView?: SchemaView | null
  activeNote?: string
  vectors?: Status['vectors']
  nodes: GlobalNode[]
  close: () => void
  choose: (p: string) => void
  openIndex: () => void
  nodeTypes: string[]
  revision: number
}) {
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const listId = useId()
  const desk = useDesk()
  const storageKey = 'leaf.filters.' + desk.root
  const [activeSchemaView, setActiveSchemaView] = useState(initialView?.name || '')
  const [state, setState] = useState<QueryBuilderState>(() =>
    initialView ? stateFromSchemaView(initialView, activeNote) : emptyQueryState(initialTag, 'entity', activeNote)
  )
  const [expanded, setExpanded] = useState(
    () => !!initialTag || (!!initialView && stateFromSchemaView(initialView, activeNote).kind === 'entity')
  )
  const [name, setName] = useState('')
  const [shareMessage, setShareMessage] = useState('')
  const [saved, setSaved] = useState<SavedView[]>(() => {
    try {
      const data = JSON.parse(localStorage.getItem(storageKey) || '[]')
      return Array.isArray(data) ? data : []
    } catch {
      return []
    }
  })
  function persist(next: SavedView[]) {
    try {
      localStorage.setItem(storageKey, JSON.stringify(next))
      setSaved(next)
    } catch {
      desk.setIssue('无法保存筛选视图')
    }
  }
  const [composing, setComposing] = useState(false)
  const [active, setActive] = useState(0)
  const [response, setResponse] = useState<{
    items: SearchItem[]
    entity_counts?: Record<string, number>
    property_counts?: Record<string, number>
    error?: string
  } | null>(null)

  const patch = (next: Partial<QueryBuilderState>) => {
    setActiveSchemaView('')
    setState((prev) => ({...prev, ...next}))
  }
  const {
    kind,
    q,
    textMode,
    regex,
    nodeType: filter,
    tags,
    folder,
    anchor,
    preset,
    treeScope,
    maxDepth,
    includeSuperseded,
    enrichAncestors,
    where,
  } = state

  const nodeByPath = useMemo(() => new Map(nodes.map((n) => [n.path, n])), [nodes])
  const rootAnchor = useMemo(() => defaultRootAnchor(nodes), [nodes])
  const effectiveAnchor = anchor.trim() || rootAnchor
  const anchorNode = nodeByPath.get(effectiveAnchor)
  const anchorEntity = anchorNode?.node_type && anchorNode.node_type !== 'note' ? anchorNode.node_type : ''
  const presets = useMemo(
    () => relationPresetsFor(desk.schema, desk.info.relations, anchorEntity, effectiveAnchor, preset),
    [desk.schema, desk.info.relations, anchorEntity, effectiveAnchor, preset]
  )
  const activePreset = presets.some((p) => p.id === preset) ? preset : presets[0].id

  const term = textMode === 'grep' ? q : q.trim()
  const useRegex = textMode === 'grep' && regex
  const effectiveState = useMemo(() => ({...state, preset: activePreset}), [state, activePreset])
  const propertyKeys = useMemo(() => allPropertyKeys(desk.schema), [desk.schema])
  const available = !!(vectors?.enabled && vectors.indexed > 0)
  const partial = available && vectors && vectors.indexed < vectors.total && (textMode === 'hybrid' || textMode === 'semantic')
  const needsIndex = textMode === 'semantic' && !available
  const fallback = textMode === 'hybrid' && !available
  const tooLong = Array.from(term).length > 1000
  const ready = isQueryReady(effectiveState, rootAnchor) && !composing && (!needsIndex || !term) && !tooLong
  const hasAdvanced = kind === 'entity' && hasEntityFilters({...effectiveState, nodeType: ''})
  const shortcuts = useMemo(
    () =>
      kind === 'entity' && ready && !hasAdvanced && !!term && (textMode === 'keyword' || textMode === 'hybrid')
        ? quickOpen(nodes, term, filter)
        : [],
    [kind, ready, hasAdvanced, term, textMode, nodes, filter]
  )
  const scopeCounts = useMemo(() => {
    if (!ready || !response || response.error) return undefined
    if (kind === 'relation' || folder.trim()) return response.entity_counts || {}
    return undefined
  }, [ready, response, kind, folder])
  const propertyCounts = useMemo(() => {
    if (!ready || !response || response.error) return undefined
    if (kind === 'relation' || folder.trim() || filter) return response.property_counts || {}
    return undefined
  }, [ready, response, kind, folder, filter])
  const entityOptions = useMemo(
    () => scopedEntityOptions(nodeTypes, scopeCounts, filter, nodeTypeLabel),
    [nodeTypes, scopeCounts, filter]
  )
  const propertyOptions = useMemo(
    () =>
      scopedPropertyOptions(
        desk.schema,
        propertyKeys,
        propertyCounts,
        filter,
        where.map((c) => c.key)
      ),
    [desk.schema, propertyKeys, propertyCounts, filter, where]
  )
  const totalScoped = useMemo(
    () => (scopeCounts ? Object.values(scopeCounts).reduce((sum, n) => sum + n, 0) : undefined),
    [scopeCounts]
  )
  const results = ready && response ? response.items : []
  const items: SearchItem[] =
    shortcuts.length > 0
      ? [
          ...shortcuts.map((n) => ({path: n.path, title: n.title, snippet: '', score: 0, depth: 0})),
          ...results.filter((r) => !shortcuts.some((n) => n.path === r.path)),
        ]
      : results
  const currentTextMode = textModes.find((m) => m.id === textMode)!
  const hint =
    kind === 'relation'
      ? '可选：在关联结果中继续按关键词过滤'
      : useRegex
        ? '输入正则表达式'
        : currentTextMode.hint
  const help =
    kind === 'relation'
      ? '先选择起点笔记和关系（例如：从某项目出发 → 所有下级 → 目标实体 task + status ≠ done）。'
      : useRegex
        ? '使用 Go 正则表达式逐行匹配原文。'
        : fallback
          ? '向量索引尚未就绪，当前使用全文搜索。'
          : currentTextMode.help

  const requestBody = useMemo(
    () => buildQueryRequest(effectiveState, desk.schema, rootAnchor),
    [effectiveState, desk.schema, rootAnchor]
  )

  useEffect(() => {
    setActive(0)
    setResponse(null)
    if (!ready) return
    const controller = new AbortController()
    const timer = setTimeout(async () => {
      try {
        const result = await post<{
          items: SearchItem[]
          entity_counts?: Record<string, number>
          property_counts?: Record<string, number>
        }>('query', requestBody, controller.signal)
        if (!controller.signal.aborted) setResponse(result)
      } catch (e) {
        if (!controller.signal.aborted) {
          setResponse({items: [], error: errorText(e)})
        }
      }
    }, 140)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [requestBody, ready, fallback, revision])

  function navigate(e: KeyboardEvent<HTMLInputElement>) {
    // Safari may clear isComposing before sending the IME's final Enter.
    if (composing || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return
    if (e.key === 'Escape') {
      e.preventDefault()
      close()
    } else if (e.key === 'Enter' && items[active]) {
      e.preventDefault()
      choose(items[active].path)
    } else if (items.length && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault()
      const next = (active + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
      setActive(next)
      list.current?.children[next]?.scrollIntoView({block: 'nearest'})
    }
  }

  function switchKind(next: QueryKind) {
    if (next === kind) return
    patch({kind: next, ...(next === 'relation' && !anchor && activeNote ? {anchor: activeNote} : {})})
  }

  function updateWhere(index: number, next: WhereCondition) {
    patch({where: where.map((item, i) => (i === index ? next : item))})
  }
  function addWhere() {
    const firstKey =
      propertyOptions.find((o) => !where.some((c) => c.key === o.key))?.key || propertyOptions[0]?.key || ''
    if (!firstKey) return
    const prop = propertyRuleFor(desk.schema, firstKey, filter)
    const defaultVal = prop?.type === 'boolean' ? 'true' : prop?.values?.[0] || ''
    patch({where: [...where, {key: firstKey, op: 'eq', value: defaultVal}]})
  }

  // Only highlight literal text. User regexes run exclusively in Leaf's Go engine.
  const literal =
    term && items.length && !useRegex && textMode !== 'semantic'
      ? new RegExp(term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), textMode === 'grep' ? 'u' : 'iu')
      : null
  function highlight(text: string) {
    const match = literal?.exec(text)
    if (!match) return text
    return (
      <>
        {text.slice(0, match.index)}
        <mark>{match[0]}</mark>
        {text.slice(match.index + match[0].length)}
      </>
    )
  }

  const whereUI = (propertyOptions.length > 0 || where.length > 0) && (
    <div className="where-builder">
      {where.map((cond, idx) => {
        const prop = propertyRuleFor(desk.schema, cond.key, filter)
        const ops = operatorsForProperty(prop)
        return (
          <div className="flex-row where-row" key={idx}>
            <select
              aria-label="属性名"
              value={cond.key}
              onChange={(e) => {
                const nextKey = e.target.value
                const nextProp = propertyRuleFor(desk.schema, nextKey, filter)
                const nextOps = operatorsForProperty(nextProp)
                updateWhere(idx, {
                  key: nextKey,
                  op: nextOps.includes(cond.op) ? cond.op : 'eq',
                  value: nextProp?.type === 'boolean' ? 'true' : nextProp?.values?.[0] || '',
                })
              }}
            >
              {propertyOptions.map((opt) => {
                const typ = propertyRuleFor(desk.schema, opt.key, filter)?.type
                const meta = opt.count !== undefined ? `${typ} · ${opt.count}` : typ
                return (
                  <option key={opt.key} value={opt.key}>
                    {opt.key} ({meta})
                  </option>
                )
              })}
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
              onClick={() => patch({where: where.filter((_, i) => i !== idx)})}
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
  )

  async function copySharedView() {
    const yaml = stringify({views: [sharedView(name, requestBody)]})
    try {
      if (native) await Desktop.copyPath(yaml)
      else await navigator.clipboard.writeText(yaml)
      setShareMessage('已复制。请保存到 .leaf/views.yaml。已有文件时，仅追加 views 下的列表项。')
    } catch (err) {
      setShareMessage(errorText(err))
    }
  }

  const savedViewsUI = (
    <>
      <div className="flex-row">
        <input
          aria-label="视图名称"
          placeholder="保存为常用查询视图"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <button
          className="plain-button"
          disabled={!name.trim() || !ready}
          onClick={() => persist([...saved.filter((v) => v.name !== name.trim()), {name: name.trim(), state: effectiveState}])}
        >
          保存到本机
        </button>
        {(!term || textMode === 'keyword') && (
          <button
            type="button"
            className="plain-button"
            disabled={!name.trim() || !ready}
            title="复制 YAML，保存到知识库的 .leaf/views.yaml 即可共享"
            onClick={() => void copySharedView()}
          >
            复制共享视图
          </button>
        )}
      </div>
      {shareMessage && <p role="status" className="query-muted">{shareMessage}</p>}
      <div className="saved-filters">
        {saved.map((v) => (
          <span key={v.name}>
            <button
              onClick={() => {
                const hydrated = hydrateView(v)
                setActiveSchemaView('')
                setName(v.name)
                setState(hydrated)
                if (hydrated.kind === 'entity') setExpanded(true)
              }}
            >
              {v.name}
            </button>
            <button aria-label={'删除视图 ' + v.name} onClick={() => persist(saved.filter((item) => item !== v))}>
              ×
            </button>
          </span>
        ))}
      </div>
    </>
  )

  return (
    <Modal
      title="搜索笔记"
      close={() => {
        if (!composing) close()
      }}
      className="search-modal"
    >
      <div className="search-field">
        <Icon name="search" />
        <input
          ref={input}
          autoFocus
          aria-label="搜索笔记"
          placeholder={hint}
          value={q}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={!!items.length}
          aria-controls={items.length ? listId : undefined}
          aria-activedescendant={items[active] ? listId + '-' + active : undefined}
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          autoCapitalize="off"
          onChange={(e) => patch({q: e.currentTarget.value})}
          onKeyDown={navigate}
          onCompositionStart={() => setComposing(true)}
          onCompositionEnd={(e) => {
            patch({q: e.currentTarget.value})
            setComposing(false)
          }}
        />
        <button className="icon-button" onClick={close} aria-label="关闭搜索">
          <Icon name="close" />
        </button>
      </div>
      <div className="search-modes" role="group" aria-label="检索类型">
        <div className="query-kind-tabs" role="tablist" aria-label="查询方式">
          <button role="tab" aria-selected={kind === 'entity'} onClick={() => switchKind('entity')}>
            实体检索
          </button>
          <button role="tab" aria-selected={kind === 'relation'} onClick={() => switchKind('relation')}>
            关联检索
          </button>
        </div>
        {textModes.map((m) => (
          <button
            key={m.id}
            aria-pressed={textMode === m.id}
            title={m.hint}
            aria-label={m.name + '搜索'}
            onClick={() => {
              patch({textMode: m.id})
              input.current?.focus()
            }}
          >
            {m.name}
          </button>
        ))}
        {textMode === 'grep' && (
          <button
            className="search-regex"
            aria-pressed={regex}
            aria-label="正则表达式"
            title="使用正则表达式"
            onClick={() => {
              patch({regex: !regex})
              input.current?.focus()
            }}
          >
            .*
          </button>
        )}
        {kind === 'entity' && (
          <button aria-pressed={expanded} onClick={() => setExpanded(!expanded)}>
            条件{hasAdvanced ? ' ·' : ''}
          </button>
        )}
        {native && (
          <button
            onClick={() => {
              close()
              desk.file('replace', q)
            }}
          >
            全库替换
          </button>
        )}
      </div>
      {!!desk.info.views.length && (
        <div className="quick-views-bar search-quick-views" role="group" aria-label="库快捷视图">
          {desk.info.views.map((v) => (
            <button
              type="button"
              key={v.name}
              className="quick-view-chip"
              aria-pressed={activeSchemaView === v.name}
              title={v.description || v.name}
              onClick={() => {
                const hydrated = stateFromSchemaView(v, activeNote)
                setActiveSchemaView(v.name)
                setName(v.name)
                setState(hydrated)
                if (hydrated.kind === 'entity') setExpanded(true)
              }}
            >
              <Icon name="funnel" />
              <span>{v.name}</span>
            </button>
          ))}
        </div>
      )}

      {kind === 'relation' && (
        <div className="search-filters">
          <div className="query-clause">
            <span className="query-label">从</span>
            <input
              placeholder={rootAnchor ? `留空默认从根出发（${rootAnchor}），或输入起点笔记…` : '选择起点笔记（如 projects/README.md）'}
              aria-label="起点笔记"
              list="known-notes"
              value={anchor}
              onChange={(e) => patch({anchor: e.target.value, nodeType: '', where: []})}
            />
            <datalist id="known-notes">
              {nodes.map((n) => (
                <option key={n.path} value={n.path}>
                  {n.title}
                </option>
              ))}
            </datalist>
            {!anchor.trim() && rootAnchor && <span className="query-badge">默认根</span>}
            {anchor.trim() && rootAnchor && anchor.trim() !== rootAnchor && (
              <button type="button" className="plain-button" onClick={() => patch({anchor: '', nodeType: '', where: []})}>
                回到根
              </button>
            )}
            {activeNote && effectiveAnchor !== activeNote && (
              <button type="button" className="plain-button" onClick={() => patch({anchor: activeNote, nodeType: '', where: []})}>
                当前卡片
              </button>
            )}
            {anchorEntity && <span className="query-badge">{nodeTypeLabel(anchorEntity)}</span>}
          </div>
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
            {entityOptions.length > 0 || scopeCounts !== undefined ? (
              <select aria-label="目标实体" value={filter} onChange={(e) => patch({nodeType: e.target.value, where: []})}>
                <option value="">{totalScoped !== undefined ? `全部实体 (${totalScoped})` : '全部笔记'}</option>
                {entityOptions.map((opt) => (
                  <option value={opt.entity} key={opt.entity}>
                    {opt.count !== undefined ? `${nodeTypeLabel(opt.entity)} (${opt.count})` : nodeTypeLabel(opt.entity)}
                  </option>
                ))}
              </select>
            ) : (
              <span className="query-muted">全部匹配笔记</span>
            )}
            <button type="button" className="text-button" onClick={() => patch(emptyQueryState('', 'relation', ''))}>
              重置
            </button>
          </div>
          {whereUI}
          <details className="query-more">
            <summary>更多范围选项与保存视图</summary>
            <div className="query-more-body">
              <div className="flex-row">
                <select aria-label="目录范围" value={folder} onChange={(e) => patch({folder: e.target.value})}>
                  <option value="">全部目录</option>
                  {desk.info.folders.map((f) => (
                    <option key={f} value={f.replace(/\/+$/, '')}>
                      {f}
                    </option>
                  ))}
                </select>
                <input
                  placeholder="标签，用空格分隔"
                  aria-label="标签"
                  list="known-tags"
                  value={tags}
                  onChange={(e) => patch({tags: e.target.value})}
                />
                <datalist id="known-tags">
                  {desk.info.tags.map((t) => (
                    <option key={t}>{t}</option>
                  ))}
                </datalist>
              </div>
              <div className="flex-row">
                <input
                  placeholder="tree_scope（可选）"
                  aria-label="树作用域"
                  value={treeScope}
                  onChange={(e) => patch({treeScope: e.target.value})}
                />
                <input
                  type="number"
                  min={1}
                  max={10}
                  placeholder="最大深度"
                  aria-label="最大深度"
                  value={maxDepth}
                  onChange={(e) => patch({maxDepth: e.target.value})}
                />
              </div>
              <div className="flex-row query-toggles">
                <label>
                  <input
                    type="checkbox"
                    checked={enrichAncestors}
                    onChange={(e) => patch({enrichAncestors: e.target.checked})}
                  />
                  显示层级路径
                </label>
                {desk.schema.supersession_relation && (
                  <label>
                    <input
                      type="checkbox"
                      checked={includeSuperseded}
                      onChange={(e) => patch({includeSuperseded: e.target.checked})}
                    />
                    包含已替代旧笔记
                  </label>
                )}
              </div>
              {savedViewsUI}
            </div>
          </details>
        </div>
      )}

      {kind === 'entity' && expanded && (
        <div className="search-filters">
          <div className="query-clause">
            <span className="query-label">找</span>
            {entityOptions.length > 0 && (
              <select aria-label="笔记类型" value={filter} onChange={(e) => patch({nodeType: e.target.value, where: []})}>
                <option value="">{totalScoped !== undefined ? `全部实体 (${totalScoped})` : '全部实体'}</option>
                {entityOptions.map((opt) => (
                  <option value={opt.entity} key={opt.entity}>
                    {opt.count !== undefined ? `${nodeTypeLabel(opt.entity)} (${opt.count})` : nodeTypeLabel(opt.entity)}
                  </option>
                ))}
              </select>
            )}
            <select aria-label="目录范围" value={folder} onChange={(e) => patch({folder: e.target.value})}>
              <option value="">全部目录</option>
              {desk.info.folders.map((f) => (
                <option key={f} value={f.replace(/\/+$/, '')}>
                  {f}
                </option>
              ))}
            </select>
            <input
              placeholder="标签，用空格分隔"
              aria-label="标签"
              list="known-tags"
              value={tags}
              onChange={(e) => patch({tags: e.target.value})}
            />
            <datalist id="known-tags">
              {desk.info.tags.map((t) => (
                <option key={t}>{t}</option>
              ))}
            </datalist>
            <button type="button" className="text-button" onClick={() => patch(emptyQueryState('', 'entity'))}>
              重置
            </button>
          </div>
          {whereUI}
          <div className="flex-row query-toggles">
            <label>
              <input
                type="checkbox"
                checked={enrichAncestors}
                onChange={(e) => patch({enrichAncestors: e.target.checked})}
              />
              显示层级路径
            </label>
            {desk.schema.supersession_relation && (
              <label>
                <input
                  type="checkbox"
                  checked={includeSuperseded}
                  onChange={(e) => patch({includeSuperseded: e.target.checked})}
                />
                包含已替代旧笔记
              </label>
            )}
          </div>
          {savedViewsUI}
        </div>
      )}

      {needsIndex && term ? (
        <div className="search-message">
          语义搜索需要向量索引。
          <button className="text-button" onClick={openIndex}>
            查看索引
          </button>
        </div>
      ) : composing ? (
        <p className="search-message">等待输入完成…</p>
      ) : tooLong ? (
        <p className="search-message" role="alert">
          搜索内容最多可输入 1,000 个字符。
        </p>
      ) : !ready ? (
        <p className="search-message">{help}</p>
      ) : !response && !shortcuts.length ? (
        <p className="search-message" role="status">
          正在搜索…
        </p>
      ) : response?.error ? (
        <p className="search-message" role="alert" title={response.error}>
          {response.error.includes('invalid grep expression:')
            ? '正则表达式无效。请检查括号、转义字符和重复次数。'
            : response.error}
        </p>
      ) : !items.length ? (
        <p className="search-message" role="status">
          没有找到匹配的笔记。
        </p>
      ) : (
        <div ref={list} id={listId} className="search-results" role="listbox" aria-label="搜索结果">
          {items.map((item, i) => (
            <button
              className="search-result"
              key={item.path}
              id={listId + '-' + i}
              type="button"
              tabIndex={-1}
              role="option"
              aria-selected={i === active}
              onMouseDown={(e) => e.preventDefault()}
              onMouseMove={() => setActive(i)}
              onClick={() => choose(item.path)}
            >
              <Icon name="file" />
              <span>
                <strong>
                  {highlight(item.title || item.path)}
                  {i < shortcuts.length && <em>快速打开</em>}
                  {item.depth > 0 && <em>第 {item.depth} 层</em>}
                </strong>
                <small title={item.path}>
                  {highlight(item.path)}
                  {item.line ? ' · 第 ' + item.line + ' 行' : ''}
                  {item.ancestors?.length ? ' · ' + item.ancestors.map((a) => a.title || a.path).join(' ← ') : ''}
                </small>
                {item.snippet && <span className="snippet">{highlight(item.snippet)}</span>}
              </span>
              {i === active && (
                <kbd className="search-return" aria-hidden="true">
                  ↩
                </kbd>
              )}
            </button>
          ))}
        </div>
      )}
      <div className="search-footer">
        <span role="status">
          {items.length ? (response ? '显示 ' + items.length + ' 条结果' : '正在搜索正文…') : ''}
          {fallback && term ? ' 仅全文匹配' : ''}
        </span>
        {partial && (
          <button className="coverage" onClick={openIndex} title="语义检索仅覆盖已生成向量的文本块，点击查看索引">
            向量覆盖 {Math.min(99, Math.round((100 * vectors.indexed) / vectors.total))}%
          </button>
        )}
        <span>
          <kbd>↑</kbd>
          <kbd>↓</kbd> 选择
        </span>
        <span>
          <kbd>↩</kbd> 打开
        </span>
        <span>
          <kbd>esc</kbd> 关闭
        </span>
      </div>
    </Modal>
  )
}
