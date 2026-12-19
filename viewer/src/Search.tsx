import {useLanguage} from './Language'
import {tr} from './i18n.ts'
import {useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode} from 'react'
import {useMutation} from '@tanstack/react-query'
import {errorText, native, post, readStorage, saveSharedView, type SearchItem, type Status} from './api'
import {categoryLabel, filterCommands, formatCombo, type CommandItem} from './commands'
import {fuzzyFindNotesByName} from './cardSpatial'
import {useView} from './store'
import {quickOpen} from './quickOpen'
import {format, nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {Icon} from './Icon'
import {useDesk} from './desk'
import {
  allPropertyKeys, buildQueryRequest, defaultRootAnchor, emptyQueryState, hasEntityFilters, isQueryReady,
  operatorLabels, operatorsForProperty, propertyRuleFor, relationPresetsFor, scopedEntityOptions,
  scopedPropertyOptions, stateFromSchemaView, sharedView, viewsForCard,
  type PropertyOption, type QueryBuilderState, type QueryKind, type TextMode, type WhereCondition, type WhereOperator,
} from './queryBuilder'
import type {QueryRequest} from './mygo'
import type {Schema, SchemaView} from './vault'

export function Modal({title, close, children, className = ''}: {title: string; close: () => void; children: ReactNode; className?: string}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => { ref.current!.showModal(); return () => ref.current?.close() }, [])
  return (
    <dialog className={'modal ' + className} ref={ref} aria-label={title} onCancel={(e) => { e.preventDefault(); close() }}
      onClick={(e) => { if (e.target === e.currentTarget) { const r = e.currentTarget.getBoundingClientRect(); if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close() } }}>
      {children}
    </dialog>
  )
}

interface QueryResponse { items: SearchItem[]; entity_counts?: Record<string, number>; property_counts?: Record<string, number>; error?: string }

function useQueryResults(requestBody: QueryRequest, ready: boolean, revision: number, delay = 130, extraKey: unknown = '') {
  const [response, setResponse] = useState<QueryResponse | null>(null), [loading, setLoading] = useState(false)
  useEffect(() => {
    if (!ready) { setResponse(null); setLoading(false); return }
    const ctl = new AbortController(); setLoading(true)
    const timer = setTimeout(async () => {
      try { const res = await post<QueryResponse>('query', requestBody, ctl.signal); if (!ctl.signal.aborted) setResponse(res) }
      catch (e) { if (!ctl.signal.aborted) setResponse({items: [], error: errorText(e)}) }
      finally { if (!ctl.signal.aborted) setLoading(false) }
    }, delay)
    return () => { clearTimeout(timer); ctl.abort() }
  }, [requestBody, ready, revision, delay, extraKey])
  return {response, loading}
}

const QuickViewChips = ({views, activeView, onSelect, className = ''}: {views: SchemaView[]; activeView: string; onSelect: (v: SchemaView) => void; className?: string}) =>
  !views.length ? null : (
    <div className={'quick-views-bar ' + className} role="group" aria-label={tr('快捷视图')}>
      {views.map((v) => <button type="button" key={v.name} className="quick-view-chip" aria-pressed={activeView === v.name} title={v.description || v.name} onClick={() => onSelect(v)}><Icon name="funnel" /><span>{v.name}</span></button>)}
    </div>
  )

function WhereBuilder({schema, entity, where, propertyOptions, showTypes = false, onChange}: {
  schema: Schema; entity: string; where: WhereCondition[]; propertyOptions: PropertyOption[]; showTypes?: boolean; onChange: (next: WhereCondition[]) => void
}) {
  if (!propertyOptions.length && !where.length) return null
  const update = (idx: number, next: WhereCondition) => onChange(where.map((item, i) => (i === idx ? next : item)))
  return (
    <div className="where-builder">
      {where.map((cond, idx) => {
        const prop = propertyRuleFor(schema, cond.key, entity), ops = operatorsForProperty(prop)
        return (
          <div className="flex-row where-row" key={idx}>
            <select aria-label={tr('属性名')} value={cond.key} onChange={(e) => {
              const key = e.target.value, np = propertyRuleFor(schema, key, entity), no = operatorsForProperty(np)
              update(idx, {key, op: no.includes(cond.op) ? cond.op : 'eq', value: np?.type === 'boolean' ? 'true' : np?.values?.[0] || ''})
            }}>
              {propertyOptions.map((opt) => {
                const meta = [showTypes ? propertyRuleFor(schema, opt.key, entity)?.type : '', opt.count !== undefined ? String(opt.count) : ''].filter(Boolean).join(' · ')
                return <option key={opt.key} value={opt.key}>{meta ? `${opt.key} (${meta})` : opt.key}</option>
              })}
            </select>
            <select aria-label={tr('操作符')} className="where-op" value={ops.includes(cond.op) ? cond.op : 'eq'} onChange={(e) => update(idx, {...cond, op: e.target.value as WhereOperator})}>
              {ops.map((op) => <option key={op} value={op}>{operatorLabels[op]}</option>)}
            </select>
            {prop?.type === 'enum' ? (
              <select aria-label={tr('属性值')} value={cond.value} onChange={(e) => update(idx, {...cond, value: e.target.value})}>
                <option value="">{tr('请选择')}</option>{prop.values?.map((v) => <option key={v} value={v}>{v}</option>)}
              </select>
            ) : prop?.type === 'boolean' ? (
              <select aria-label={tr('属性值')} value={cond.value} onChange={(e) => update(idx, {...cond, value: e.target.value})}><option value="true">true</option><option value="false">false</option></select>
            ) : (
              <input aria-label={tr('属性值')} type={prop?.type === 'date' ? 'date' : 'text'} inputMode={prop?.type === 'integer' ? 'numeric' : prop?.type === 'number' ? 'decimal' : undefined}
                placeholder={prop?.type === 'datetime' ? '2026-01-01T00:00:00Z' : tr('值…')} value={cond.value} onChange={(e) => update(idx, {...cond, value: e.target.value})} />
            )}
            <button type="button" className="icon-button" aria-label={tr('移除条件')} onClick={() => onChange(where.filter((_, i) => i !== idx))}><Icon name="close" /></button>
          </div>
        )
      })}
      <button type="button" className="text-button" onClick={() => {
        const key = propertyOptions.find((o) => !where.some((c) => c.key === o.key))?.key || propertyOptions[0]?.key || ''
        if (!key) return
        const prop = propertyRuleFor(schema, key, entity)
        onChange([...where, {key, op: 'eq', value: prop?.type === 'boolean' ? 'true' : prop?.values?.[0] || ''}])
      }}>{tr('＋ 添加属性条件')}</button>
    </div>
  )
}

const ScopeMoreFields = ({state, patch, folders, tags, hasSupersession, showTree = true}: {
  state: QueryBuilderState; patch: (next: Partial<QueryBuilderState>) => void; folders: string[]; tags?: string[]; hasSupersession: boolean; showTree?: boolean
}) => (
  <div className="query-more-body">
    {showTree && (
      <>
        <div className="flex-row">
          <select aria-label={tr('目录范围')} value={state.folder} onChange={(e) => patch({folder: e.target.value})}><option value="">{tr('全部目录')}</option>{folders.map((f) => <option key={f} value={f.replace(/\/+$/, '')}>{f}</option>)}</select>
          <input placeholder={tr('标签，空格分隔')} aria-label={tr('标签')} list={tags ? 'known-tags' : undefined} value={state.tags} onChange={(e) => patch({tags: e.target.value})} />
          {tags && <datalist id="known-tags">{tags.map((t) => <option key={t}>{t}</option>)}</datalist>}
        </div>
        <div className="flex-row">
          <input placeholder={tr('tree_scope（可选）')} aria-label={tr('树作用域')} value={state.treeScope} onChange={(e) => patch({treeScope: e.target.value})} />
          <input type="number" min={1} max={10} placeholder={tr('最大深度')} aria-label={tr('最大深度')} value={state.maxDepth} onChange={(e) => patch({maxDepth: e.target.value})} />
        </div>
      </>
    )}
    <div className="flex-row query-toggles">
      <label><input type="checkbox" checked={state.enrichAncestors} onChange={(e) => patch({enrichAncestors: e.target.checked})} />{tr('显示层级路径')}</label>
      {hasSupersession && <label><input type="checkbox" checked={state.includeSuperseded} onChange={(e) => patch({includeSuperseded: e.target.checked})} />{tr('包含已替代旧笔记')}</label>}
    </div>
  </div>
)

export function CardRelationQuery({note, cards, revision, open}: {note: GlobalNode; cards: Map<string, GlobalNode>; revision: number; open: (path: string) => void}) {
  const desk = useDesk()
  const [state, setState] = useState<QueryBuilderState>(() => ({...emptyQueryState('', 'relation', note.path), enrichAncestors: true}))
  const [activeView, setActiveView] = useState('')
  const patch = (next: Partial<QueryBuilderState>) => { setActiveView(''); setState((prev) => ({...prev, ...next})) }
  const anchorEntity = note.node_type && note.node_type !== 'note' ? note.node_type : ''
  const quickViews = useMemo(() => viewsForCard(desk.info.views, note.path), [desk.info.views, note.path])
  const {locale} = useLanguage()
  const presets = useMemo(() => relationPresetsFor(desk.schema, desk.info.relations, anchorEntity, note.path, state.preset), [desk.schema, desk.info.relations, anchorEntity, note.path, state.preset, locale])
  const activePreset = presets.some((p) => p.id === state.preset) ? state.preset : presets[0].id
  const nodeTypes = useMemo(() => {
    const types = new Set<string>()
    for (const e of desk.schema.entities || []) if (e.entity) types.add(e.entity)
    for (const n of cards.values()) if (n.node_type) types.add(n.node_type)
    return [...types].sort((a, b) => nodeTypeLabel(a).localeCompare(nodeTypeLabel(b), locale))
  }, [desk.schema.entities, cards, locale])
  const propertyKeys = useMemo(() => allPropertyKeys(desk.schema), [desk.schema])
  const effectiveState = useMemo(() => ({...state, kind: 'relation' as const, anchor: note.path, preset: activePreset}), [state, note.path, activePreset])
  const {response, loading} = useQueryResults(useMemo(() => buildQueryRequest(effectiveState, desk.schema), [effectiveState, desk.schema]), true, revision, 120)
  const items = response?.items || [], scopeCounts = response && !response.error ? response.entity_counts || {} : undefined
  const propertyCounts = response && !response.error ? response.property_counts || {} : undefined
  const entityOptions = useMemo(() => scopedEntityOptions(nodeTypes, scopeCounts, state.nodeType, nodeTypeLabel), [nodeTypes, scopeCounts, state.nodeType, locale])
  const propertyOptions = useMemo(() => scopedPropertyOptions(desk.schema, propertyKeys, propertyCounts, state.nodeType, state.where.map((c) => c.key)), [desk.schema, propertyKeys, propertyCounts, state.nodeType, state.where])
  const totalScoped = scopeCounts ? Object.values(scopeCounts).reduce((s, n) => s + n, 0) : undefined
  const hasFilters = !!(state.nodeType || state.q.trim() || state.folder || state.tags.trim() || state.treeScope.trim() || state.maxDepth.trim() || state.includeSuperseded || state.where.length)

  return (
    <div className="card-rel-query">
      <div className="card-rel-controls">
        <QuickViewChips views={quickViews} activeView={activeView} onSelect={(v) => { setActiveView(v.name); setState({...stateFromSchemaView(v, note.path), kind: 'relation', anchor: note.path, enrichAncestors: true}) }} />
        <div className="query-clause"><span className="query-label">{tr('沿着')}</span><select aria-label={tr('关联关系')} value={activePreset} onChange={(e) => patch({preset: e.target.value, nodeType: '', where: []})}>{presets.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}</select></div>
        <div className="query-clause">
          <span className="query-label">{tr('筛出')}</span>
          {(entityOptions.length > 0 || scopeCounts !== undefined) && (
            <select aria-label={tr('目标实体')} value={state.nodeType} onChange={(e) => patch({nodeType: e.target.value, where: []})}>
              <option value="">{totalScoped !== undefined ? tr('全部实体 ({0})', totalScoped) : tr('全部实体')}</option>
              {entityOptions.map((o) => <option key={o.entity} value={o.entity}>{o.count !== undefined ? `${nodeTypeLabel(o.entity)} (${o.count})` : nodeTypeLabel(o.entity)}</option>)}
            </select>
          )}
          <input type="search" aria-label={tr('关键词过滤')} placeholder={tr('可选关键词…')} value={state.q} onChange={(e) => patch({q: e.target.value})} />
          {hasFilters && <button type="button" className="text-button" onClick={() => patch({...emptyQueryState('', 'relation', note.path), enrichAncestors: true})}>{tr('重置')}</button>}
        </div>
        <WhereBuilder schema={desk.schema} entity={state.nodeType} where={state.where} propertyOptions={propertyOptions} onChange={(where) => patch({where})} />
        <details className="query-more">
          <summary>{tr('更多范围（深度 / 目录 / 标签 / 树作用域）')}</summary>
          <ScopeMoreFields state={state} patch={patch} folders={desk.info.folders} hasSupersession={!!desk.schema.supersession_relation} />
        </details>
      </div>
      <div className="note-scroll card-links-scroll">
        {response?.error ? <p className="inline-error" role="alert">{response.error}</p>
          : loading && !response ? <p className="empty-inline" role="status">{tr('正在查询…')}</p>
          : !items.length ? <p className="empty-inline" role="status">{tr('当前条件下没有匹配的关联笔记。')}</p>
          : (
            <section className="edge-section">
              <h3><Icon name="search" />{tr('查询结果')}<small>{format(items.length)}</small></h3>
              <ul>
                {items.map((item) => {
                  const linked = cards.get(item.path), title = item.title || linked?.title || item.path, type = nodeTypeLabel(linked?.node_type || 'note')
                  const trail = item.ancestors?.length ? item.ancestors.map((a) => a.title || a.path).join(' ← ') : ''
                  return (
                    <li key={item.path}>
                      <button className="card-rel-result" title={type + ' · ' + item.path} aria-label={title + '，' + type + '，' + item.path} onClick={() => open(item.path)}>
                        {linked ? <i className="note-dot" aria-hidden="true" style={{backgroundColor: nodeColor(linked)}} /> : <Icon name="file" />}
                        <span className="card-rel-meta">
                          <span className="edge-title">{title}{item.depth > 0 && <em className="card-rel-depth">{tr('第 {0} 层', item.depth)}</em>}</span>
                          {(trail || item.snippet) && <small className="card-rel-sub">{trail || item.snippet}</small>}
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

const searchModes = (): {id: TextMode; name: string; hint: string; help: string}[] => [
  {id: 'keyword', name: tr('全文'), hint: tr('搜索标题、路径或正文'), help: tr('输入关键词，或按实体与 Schema 属性条件筛选笔记。')},
  {id: 'hybrid', name: tr('混合'), hint: tr('输入关键词或描述要找的内容'), help: tr('同时查找原文匹配和含义相近的笔记。')},
  {id: 'semantic', name: tr('语义'), hint: tr('用自己的话描述要找的内容'), help: tr('输入一个问题，查找含义相近的笔记。')},
  {id: 'grep', name: tr('实时'), hint: tr('逐行查找原文，区分大小写'), help: tr('保留空格和大小写。点按 .* 启用正则表达式。')},
]

interface SavedView { name: string; state?: Partial<QueryBuilderState>; q?: string; mode?: TextMode | 'graph_only'; regex?: boolean; nodeType?: string; tags?: string; property?: string; value?: string }
function hydrateView(v: SavedView): QueryBuilderState {
  if (v.state) {
    const l = v.state as Partial<QueryBuilderState> & {mode?: string; direction?: string; relation?: string}
    const kind: QueryKind = l.kind || (l.anchor ? 'relation' : 'entity')
    const textMode: TextMode = l.textMode || (l.mode === 'hybrid' || l.mode === 'semantic' || l.mode === 'grep' ? l.mode : 'keyword')
    const preset = l.preset || (l.relation ? (l.direction === 'incoming' ? 'in:' : 'out:') + l.relation : l.direction || 'descendants')
    return {...emptyQueryState('', kind), ...l, kind, textMode, preset, where: l.where || []}
  }
  return {...emptyQueryState(v.tags || '', 'entity'), q: v.q || '', textMode: v.mode && v.mode !== 'graph_only' ? v.mode : 'keyword', regex: !!v.regex, nodeType: v.nodeType || '', where: v.property && v.value ? [{key: v.property, op: 'eq', value: v.value}] : []}
}

export interface WorkflowBanner {
  summary: string
  tone: 'neutral' | 'running' | 'warn' | 'danger'
  detail?: string
  onOpen: () => void
}

export type PaletteMode = 'search' | 'commands' | 'files'

export function Search({
  initialTag, initialView = null, initialExpanded = false, initialMode = 'search', initialTextMode, activeNote = '',
  openPaths, vectors, nodes, commands = [], workflowBanner, close, choose, openIndex, nodeTypes, revision,
}: {
  initialTag: string; initialView?: SchemaView | null; initialExpanded?: boolean; initialMode?: PaletteMode; initialTextMode?: TextMode
  activeNote?: string; openPaths?: ReadonlySet<string>; vectors?: Status['vectors']; nodes: GlobalNode[]; commands?: CommandItem[]; workflowBanner?: WorkflowBanner
  close: () => void; choose: (p: string) => void; openIndex: () => void; nodeTypes: string[]; revision: number
}) {
  const input = useRef<HTMLInputElement>(null), list = useRef<HTMLDivElement>(null), listId = useId(), desk = useDesk()
  const leaderKey = useView(s => s.leaderKey)
  const storageKey = 'wuwei.filters.' + desk.root, legacyStorageKey = 'leaf.filters.' + desk.root
  const [paletteMode, setPaletteMode] = useState<PaletteMode>(initialMode)
  const [activeSchemaView, setActiveSchemaView] = useState(initialView?.name || '')
  const [state, setState] = useState<QueryBuilderState>(() => {
    const base = initialView ? stateFromSchemaView(initialView, activeNote) : emptyQueryState(initialTag, 'entity', activeNote)
    return initialTextMode ? {...base, textMode: initialTextMode} : base
  })
  const [expanded, setExpanded] = useState(() => initialExpanded || !!initialTag || (!!initialView && stateFromSchemaView(initialView, activeNote).kind === 'entity'))
  const [name, setName] = useState(initialView?.name || ''), [composing, setComposing] = useState(false), [active, setActive] = useState(0)
  const [saved, setSaved] = useState<SavedView[]>(() => {
    const d = readStorage<SavedView[]>(storageKey, [])
    if (Array.isArray(d) && d.length) return d
    const legacy = readStorage<SavedView[]>(legacyStorageKey, [])
    return Array.isArray(legacy) ? legacy : []
  })
  const existing = desk.info.views.find(v => v.name === name.trim())
  const share = useMutation({
    networkMode: 'always',
    mutationFn: (view: SchemaView) => saveSharedView(desk.root, view),
    onSuccess: desk.refresh,
  })

  const persist = (next: SavedView[]) => { try { localStorage.setItem(storageKey, JSON.stringify(next)); setSaved(next) } catch { desk.setIssue(tr('无法保存筛选视图')) } }
  const patch = (next: Partial<QueryBuilderState>) => { setActiveSchemaView(''); setState((prev) => ({...prev, ...next})) }
  const {kind, q, textMode, regex, nodeType: filter, tags, folder, anchor, preset, where} = state

  const nodeByPath = useMemo(() => new Map(nodes.map((n) => [n.path, n])), [nodes]), rootAnchor = useMemo(() => defaultRootAnchor(nodes), [nodes])
  const effectiveAnchor = anchor.trim() || rootAnchor, anchorNode = nodeByPath.get(effectiveAnchor)
  const anchorEntity = anchorNode?.node_type && anchorNode.node_type !== 'note' ? anchorNode.node_type : ''
  const {locale} = useLanguage()
  const presets = useMemo(() => relationPresetsFor(desk.schema, desk.info.relations, anchorEntity, effectiveAnchor, preset), [desk.schema, desk.info.relations, anchorEntity, effectiveAnchor, preset, locale])
  const activePreset = presets.some((p) => p.id === preset) ? preset : presets[0].id
  const term = textMode === 'grep' ? q : q.trim(), useRegex = textMode === 'grep' && regex
  const effectiveState = useMemo(() => ({...state, preset: activePreset}), [state, activePreset]), propertyKeys = useMemo(() => allPropertyKeys(desk.schema), [desk.schema])
  const commandOnly = paletteMode === 'commands' || q.trimStart().startsWith('>')
  const fileOnly = !commandOnly && paletteMode === 'files'
  const enabledCommands = useMemo(() => commands.filter(c => !c.disabled), [commands])
  const available = !!(vectors?.enabled && vectors.indexed > 0), partial = available && vectors && vectors.indexed < vectors.total && (textMode === 'hybrid' || textMode === 'semantic')
  const needsIndex = !commandOnly && !fileOnly && textMode === 'semantic' && !available, fallback = textMode === 'hybrid' && !available, tooLong = Array.from(term).length > 1000
  const ready = !commandOnly && !fileOnly && isQueryReady(effectiveState, rootAnchor) && !composing && (!needsIndex || !term) && !tooLong
  const hasAdvanced = kind === 'entity' && hasEntityFilters({...effectiveState, nodeType: ''})
  const shortcuts = useMemo(() => (!commandOnly && !fileOnly && kind === 'entity' && ready && !hasAdvanced && !!term && (textMode === 'keyword' || textMode === 'hybrid') ? quickOpen(nodes, term, filter) : []), [commandOnly, fileOnly, kind, ready, hasAdvanced, term, textMode, nodes, filter])
  const namedMatches = useMemo(() => (fileOnly ? fuzzyFindNotesByName(nodes, q, openPaths) : []), [fileOnly, nodes, q, openPaths])
  const matchedCommands = useMemo(() => {
    if (!enabledCommands.length || fileOnly) return []
    if (commandOnly) return filterCommands(enabledCommands, q)
    if (kind === 'entity' && !hasAdvanced && (textMode === 'keyword' || textMode === 'hybrid')) {
      if (term) return filterCommands(enabledCommands, term).slice(0, 5)
      if (!expanded) return enabledCommands.slice(0, 6)
    }
    return []
  }, [enabledCommands, fileOnly, commandOnly, q, kind, hasAdvanced, textMode, term, expanded])
  const requestBody = useMemo(() => buildQueryRequest(effectiveState, desk.schema, rootAnchor), [effectiveState, desk.schema, rootAnchor])
  const viewToSave = useMemo(() => ({...sharedView(name, requestBody), description: existing?.description}), [name, requestBody, existing?.description])
  const {response} = useQueryResults(requestBody, ready, revision, 130, fallback)
  useEffect(() => setActive(0), [requestBody, ready, commandOnly, fileOnly, q])

  const scopeCounts = ready && response && !response.error && (kind === 'relation' || folder.trim()) ? response.entity_counts || {} : undefined
  const propertyCounts = ready && response && !response.error && (kind === 'relation' || folder.trim() || filter) ? response.property_counts || {} : undefined
  const entityOptions = useMemo(() => scopedEntityOptions(nodeTypes, scopeCounts, filter, nodeTypeLabel), [nodeTypes, scopeCounts, filter, locale])
  const propertyOptions = useMemo(() => scopedPropertyOptions(desk.schema, propertyKeys, propertyCounts, filter, where.map((c) => c.key)), [desk.schema, propertyKeys, propertyCounts, filter, where])
  const totalScoped = scopeCounts ? Object.values(scopeCounts).reduce((s, n) => s + n, 0) : undefined, results = ready && response ? response.items : []
  const noteItems: SearchItem[] = commandOnly || fileOnly ? [] : (shortcuts.length ? [...shortcuts.map((n) => ({path: n.path, title: n.title, snippet: '', score: 0, depth: 0})), ...results.filter((r) => !shortcuts.some((n) => n.path === r.path))] : results)
  type PaletteEntry =
    | {type: 'command'; key: string; cmd: CommandItem}
    | {type: 'file'; key: string; node: GlobalNode; isOpen: boolean}
    | {type: 'note'; key: string; item: SearchItem; isShortcut: boolean}
  const entries: PaletteEntry[] = useMemo(() => (
    fileOnly
      ? namedMatches.map(m => ({type: 'file' as const, key: 'file:' + m.node.path, node: m.node, isOpen: m.isOpen}))
      : [
          ...matchedCommands.map(cmd => ({type: 'command' as const, key: 'cmd:' + cmd.id, cmd})),
          ...noteItems.map((item, idx) => ({type: 'note' as const, key: 'note:' + item.path, item, isShortcut: idx < shortcuts.length})),
        ]
  ), [fileOnly, namedMatches, matchedCommands, noteItems, shortcuts.length])
  const textModes = searchModes()
  const currentTextMode = textModes.find((m) => m.id === textMode)!
  const hint = commandOnly ? tr('模糊搜索快捷命令（界面、工作区、工作流…）') : fileOnly ? tr('按笔记名称或路径模糊查找…') : kind === 'relation' ? tr('可选：在关联结果中继续按关键词过滤') : useRegex ? tr('输入正则表达式') : tr('搜索笔记或输入命令（> 仅搜命令）')
  const help = kind === 'relation' ? tr('先选择起点笔记和关系（例如：从某项目出发 → 所有下级 → 目标实体 task + status ≠ done）。') : useRegex ? tr('使用 Go 正则表达式逐行匹配原文。') : fallback ? tr('向量索引尚未就绪，当前使用全文搜索。') : currentTextMode.help

  const runEntry = (entry: PaletteEntry) => {
    if (entry.type === 'command') {
      close()
      entry.cmd.run()
    } else if (entry.type === 'file') {
      choose(entry.node.path)
    } else {
      choose(entry.item.path)
    }
  }
  const navigate = (e: KeyboardEvent<HTMLInputElement>) => {
    if (composing || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return
    const mod = e.ctrlKey || e.metaKey
    if (e.key === 'Escape') { e.preventDefault(); close() }
    else if (e.key === 'Enter' && entries[active]) { e.preventDefault(); runEntry(entries[active]) }
    else if (entries.length && (e.key === 'ArrowDown' || e.key === 'ArrowUp' || (mod && (e.key === 'j' || e.key === 'k' || e.key === 'n' || e.key === 'p')))) {
      e.preventDefault()
      const delta = (e.key === 'ArrowDown' || e.key === 'j' || e.key === 'n') ? 1 : -1
      const next = (active + delta + entries.length) % entries.length
      setActive(next); list.current?.children[next]?.scrollIntoView({block: 'nearest'})
    }
  }
  const highlightTerm = commandOnly ? q.replace(/^>\s*/, '').trim() : term
  const literal = highlightTerm && entries.length && !useRegex && textMode !== 'semantic' ? new RegExp(highlightTerm.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), textMode === 'grep' ? 'u' : 'iu') : null
  const highlight = (text: string) => { const m = literal?.exec(text); return m ? <>{text.slice(0, m.index)}<mark>{m[0]}</mark>{text.slice(m.index + m[0].length)}</> : text }

  const savedViewsUI = (
    <>
      <div className="flex-row view-save">
        <input aria-label={tr('视图名称')} placeholder={tr('视图名称')} value={name} onChange={(e) => setName(e.target.value)} />
        <button className="plain-button" disabled={!name.trim() || !ready} onClick={() => persist([...saved.filter((v) => v.name !== name.trim()), {name: name.trim(), state: effectiveState}])}>{tr('保存到本机')}</button>
        {(!term || textMode === 'keyword') && (
          <button type="button" className="primary-button" disabled={!viewToSave.name || !ready || share.isPending} onClick={() => share.mutate(viewToSave)}>
            {share.isPending ? tr('保存中…') : existing ? tr('更新共享视图') : tr('保存为共享视图')}
          </button>
        )}
      </div>
      {share.variables === viewToSave && share.isSuccess && <p role="status" className="query-muted">{tr('已保存共享视图「{0}」', viewToSave.name)}</p>}
      {share.variables === viewToSave && share.isError && <p role="alert" className="inline-error">{errorText(share.error)}</p>}
      <div className="saved-filters">
        {saved.map((v) => (
          <span key={v.name}>
            <button onClick={() => { const h = hydrateView(v); setActiveSchemaView(''); setName(v.name); setState(h); if (h.kind === 'entity') setExpanded(true) }}>{v.name}</button>
            <button aria-label={tr('删除视图 {0}', v.name)} onClick={() => persist(saved.filter((item) => item !== v))}>×</button>
          </span>
        ))}
      </div>
    </>
  )

  return (
    <Modal title={commandOnly ? tr('快捷命令') : fileOnly ? tr('按名称查找笔记') : tr('搜索笔记')} close={() => { if (!composing) close() }} className="search-modal">
      <div className="search-field">
        <Icon name={commandOnly ? 'bolt' : fileOnly ? 'file' : 'search'} />
        <input ref={input} autoFocus aria-label={commandOnly ? tr('快捷命令') : fileOnly ? tr('按名称查找笔记') : tr('搜索笔记')} placeholder={hint} value={q} role="combobox" aria-autocomplete="list" aria-expanded={!!entries.length}
          aria-controls={entries.length ? listId : undefined} aria-activedescendant={entries[active] ? listId + '-' + active : undefined}
          autoComplete="off" autoCorrect="off" spellCheck={false} autoCapitalize="off" onChange={(e) => patch({q: e.currentTarget.value})} onKeyDown={navigate}
          onCompositionStart={() => setComposing(true)} onCompositionEnd={(e) => { patch({q: e.currentTarget.value}); setComposing(false) }} />
        <button className="icon-button" onClick={close} aria-label={tr('关闭搜索')}><Icon name="close" /></button>
      </div>
      <div className="search-modes" role="group" aria-label={tr('检索类型')}>
        <div className="query-kind-tabs" role="tablist" aria-label={tr('查询方式')}>
          <button role="tab" aria-selected={fileOnly} onClick={() => { setPaletteMode('files'); if (q.trimStart().startsWith('>')) patch({q: q.replace(/^>\s*/, '')}); input.current?.focus() }}>{tr('按名称')}</button>
          <button role="tab" aria-selected={!commandOnly && !fileOnly && kind === 'entity'} onClick={() => { setPaletteMode('search'); if (q.trimStart().startsWith('>')) patch({q: q.replace(/^>\s*/, ''), kind: 'entity'}); else if (kind !== 'entity') patch({kind: 'entity'}); input.current?.focus() }}>{tr('实体检索')}</button>
          <button role="tab" aria-selected={!commandOnly && !fileOnly && kind === 'relation'} onClick={() => { setPaletteMode('search'); const nextQ = q.trimStart().startsWith('>') ? q.replace(/^>\s*/, '') : q; patch({q: nextQ, kind: 'relation', ...(!anchor && activeNote ? {anchor: activeNote} : {})}); input.current?.focus() }}>{tr('关联检索')}</button>
          {enabledCommands.length > 0 && (
            <button role="tab" aria-selected={commandOnly} onClick={() => { setPaletteMode('commands'); input.current?.focus() }}>{tr('快捷命令')}</button>
          )}
        </div>
        {!commandOnly && !fileOnly && (
          <>
            <div className="mode-pills">
              {textModes.map((m) => <button key={m.id} aria-pressed={textMode === m.id} title={m.hint} aria-label={tr('{0}搜索', m.name)} onClick={() => { patch({textMode: m.id}); input.current?.focus() }}>{m.name}</button>)}
              {textMode === 'grep' && <button className="search-regex" aria-pressed={regex} aria-label={tr('正则表达式')} title={tr('使用正则表达式')} onClick={() => { patch({regex: !regex}); input.current?.focus() }}>.*</button>}
            </div>
            {kind === 'entity' && <button className="mode-pill-btn" aria-pressed={expanded} onClick={() => setExpanded(!expanded)}>{tr('条件{0}', hasAdvanced ? ' ·' : '')}</button>}
            {native && <button className="mode-pill-btn" onClick={() => { close(); desk.file('replace', q) }}>{tr('全库替换')}</button>}
          </>
        )}
      </div>
      {!commandOnly && !fileOnly && (
        <QuickViewChips views={desk.info.views} activeView={activeSchemaView} className="search-quick-views"
          onSelect={(v) => { const h = stateFromSchemaView(v, activeNote); setActiveSchemaView(v.name); setName(v.name); setState(h); if (h.kind === 'entity') setExpanded(true) }} />
      )}
      {commandOnly && workflowBanner && (
        <button type="button" className="palette-wf-strip" data-tone={workflowBanner.tone} onClick={() => { close(); workflowBanner.onOpen() }}>
          <i className="palette-wf-dot" aria-hidden="true" />
          <strong>{tr('工作流状态')}</strong>
          <span>{workflowBanner.summary}</span>
          {workflowBanner.detail && <small>{workflowBanner.detail}</small>}
        </button>
      )}

      {!commandOnly && !fileOnly && kind === 'relation' && (
        <div className="search-filters">
          <div className="query-clause">
            <span className="query-label">{tr('从')}</span>
            <input placeholder={rootAnchor ? tr('留空默认从根出发（{0}），或输入起点笔记…', rootAnchor) : tr('选择起点笔记（如 projects/README.md）')} aria-label={tr('起点笔记')} list="known-notes" value={anchor} onChange={(e) => patch({anchor: e.target.value, nodeType: '', where: []})} />
            <datalist id="known-notes">{nodes.map((n) => <option key={n.path} value={n.path}>{n.title}</option>)}</datalist>
            {!anchor.trim() && rootAnchor && <span className="query-badge">{tr('默认根')}</span>}
            {anchor.trim() && rootAnchor && anchor.trim() !== rootAnchor && <button type="button" className="plain-button" onClick={() => patch({anchor: '', nodeType: '', where: []})}>{tr('回到根')}</button>}
            {activeNote && effectiveAnchor !== activeNote && <button type="button" className="plain-button" onClick={() => patch({anchor: activeNote, nodeType: '', where: []})}>{tr('当前卡片')}</button>}
            {anchorEntity && <span className="query-badge">{nodeTypeLabel(anchorEntity)}</span>}
          </div>
          <div className="query-clause"><span className="query-label">{tr('沿着')}</span><select aria-label={tr('关联关系')} value={activePreset} onChange={(e) => patch({preset: e.target.value, nodeType: '', where: []})}>{presets.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}</select></div>
          <div className="query-clause">
            <span className="query-label">{tr('筛出')}</span>
            {entityOptions.length > 0 || scopeCounts !== undefined ? (
              <select aria-label={tr('目标实体')} value={filter} onChange={(e) => patch({nodeType: e.target.value, where: []})}>
                <option value="">{totalScoped !== undefined ? tr('全部实体 ({0})', totalScoped) : tr('全部笔记')}</option>
                {entityOptions.map((o) => <option value={o.entity} key={o.entity}>{o.count !== undefined ? `${nodeTypeLabel(o.entity)} (${o.count})` : nodeTypeLabel(o.entity)}</option>)}
              </select>
            ) : <span className="query-muted">{tr('全部匹配笔记')}</span>}
            <button type="button" className="text-button" onClick={() => patch(emptyQueryState('', 'relation', ''))}>{tr('重置')}</button>
          </div>
          <WhereBuilder schema={desk.schema} entity={filter} where={where} propertyOptions={propertyOptions} showTypes onChange={(w) => patch({where: w})} />
          <details className="query-more">
            <summary>{tr('更多范围（深度 / 目录 / 标签 / 树作用域）')}</summary>
            <ScopeMoreFields state={state} patch={patch} folders={desk.info.folders} tags={desk.info.tags} hasSupersession={!!desk.schema.supersession_relation} />
          </details>
          {savedViewsUI}
        </div>
      )}

      {!commandOnly && !fileOnly && kind === 'entity' && expanded && (
        <div className="search-filters">
          <div className="query-clause">
            <span className="query-label">{tr('找')}</span>
            {entityOptions.length > 0 && (
              <select aria-label={tr('笔记类型')} value={filter} onChange={(e) => patch({nodeType: e.target.value, where: []})}>
                <option value="">{totalScoped !== undefined ? tr('全部实体 ({0})', totalScoped) : tr('全部实体')}</option>
                {entityOptions.map((o) => <option value={o.entity} key={o.entity}>{o.count !== undefined ? `${nodeTypeLabel(o.entity)} (${o.count})` : nodeTypeLabel(o.entity)}</option>)}
              </select>
            )}
            <select aria-label={tr('目录范围')} value={folder} onChange={(e) => patch({folder: e.target.value})}><option value="">{tr('全部目录')}</option>{desk.info.folders.map((f) => <option key={f} value={f.replace(/\/+$/, '')}>{f}</option>)}</select>
            <input placeholder={tr('标签，用空格分隔')} aria-label={tr('标签')} list="known-tags" value={tags} onChange={(e) => patch({tags: e.target.value})} />
            <datalist id="known-tags">{desk.info.tags.map((t) => <option key={t}>{t}</option>)}</datalist>
            <button type="button" className="text-button" onClick={() => patch(emptyQueryState('', 'entity'))}>{tr('重置')}</button>
          </div>
          <WhereBuilder schema={desk.schema} entity={filter} where={where} propertyOptions={propertyOptions} showTypes onChange={(w) => patch({where: w})} />
          <ScopeMoreFields state={state} patch={patch} folders={desk.info.folders} hasSupersession={!!desk.schema.supersession_relation} showTree={false} />
          {savedViewsUI}
        </div>
      )}

      <div className="search-body">
        {needsIndex && term ? <div className="search-message">{tr('语义搜索需要向量索引。')}<button className="text-button" onClick={openIndex}>{tr('查看索引')}</button></div>
          : composing ? <p className="search-message">{tr('等待输入完成…')}</p>
          : tooLong ? <p className="search-message" role="alert">{tr('搜索内容最多可输入 1,000 个字符。')}</p>
          : !commandOnly && !fileOnly && !ready && !entries.length ? <p className="search-message">{help}</p>
          : !commandOnly && !fileOnly && ready && !response && !entries.length ? <p className="search-message" role="status">{tr('正在搜索…')}</p>
          : !commandOnly && !fileOnly && response?.error ? <p className="search-message" role="alert" title={response.error}>{response.error.includes('invalid grep expression:') ? tr('正则表达式无效。请检查括号、转义字符和重复次数。') : response.error}</p>
          : !entries.length ? <p className="search-message" role="status">{commandOnly ? tr('没有找到匹配的快捷命令。') : tr('没有找到匹配的笔记。')}</p>
          : (
            <div ref={list} id={listId} className="search-results" role="listbox" aria-label={commandOnly ? tr('快捷命令') : tr('搜索结果')}>
              {entries.map((entry, i) => {
                if (entry.type === 'command') {
                  const {cmd} = entry
                  const keyLabel = cmd.shortcut ? formatCombo(cmd.shortcut, leaderKey) : ''
                  return (
                    <button className="search-result command-result" key={entry.key} id={listId + '-' + i} type="button" tabIndex={-1} role="option" aria-selected={i === active}
                      onMouseDown={(e) => e.preventDefault()} onMouseMove={() => setActive(i)} onClick={() => runEntry(entry)}>
                      <Icon name={cmd.icon} />
                      <span>
                        <strong>
                          {highlight(cmd.title)}
                          <em>{categoryLabel(cmd.category)}</em>
                          {cmd.badge && <em className="cmd-badge" data-tone={cmd.badgeTone || 'neutral'}>{cmd.badge}</em>}
                        </strong>
                        {cmd.description && <small>{highlight(cmd.description)}</small>}
                      </span>
                      {keyLabel && <kbd className="cmd-shortcut">{keyLabel}</kbd>}
                      {i === active && <kbd className="search-return" aria-hidden="true">↩</kbd>}
                    </button>
                  )
                }
                if (entry.type === 'file') {
                  const {node, isOpen} = entry
                  return (
                    <button className="search-result file-result" key={entry.key} id={listId + '-' + i} type="button" tabIndex={-1} role="option" aria-selected={i === active}
                      onMouseDown={(e) => e.preventDefault()} onMouseMove={() => setActive(i)} onClick={() => runEntry(entry)}>
                      <i className="note-dot file-result-dot" aria-hidden="true" style={{backgroundColor: nodeColor(node)}} />
                      <span>
                        <strong>
                          {highlight(node.title || node.path)}
                          <em>{nodeTypeLabel(node.node_type || 'note')}</em>
                          {isOpen && <em className="cmd-badge" data-tone="accent">{tr('已打开')}</em>}
                        </strong>
                        <small title={node.path}>{highlight(node.path)}</small>
                      </span>
                      {i === active && <kbd className="search-return" aria-hidden="true">↩</kbd>}
                    </button>
                  )
                }
                const {item, isShortcut} = entry
                return (
                  <button className="search-result" key={entry.key} id={listId + '-' + i} type="button" tabIndex={-1} role="option" aria-selected={i === active}
                    onMouseDown={(e) => e.preventDefault()} onMouseMove={() => setActive(i)} onClick={() => runEntry(entry)}>
                    <Icon name="file" />
                    <span>
                      <strong>{highlight(item.title || item.path)}{isShortcut && <em>{tr('快速打开')}</em>}{item.depth > 0 && <em>{tr('第 {0} 层', item.depth)}</em>}</strong>
                      <small title={item.path}>{highlight(item.path)}{item.line ? tr(' · 第 {0} 行', item.line) : ''}{item.ancestors?.length ? ' · ' + item.ancestors.map((a) => a.title || a.path).join(' ← ') : ''}</small>
                      {item.snippet && <span className="snippet">{highlight(item.snippet)}</span>}
                    </span>
                    {i === active && <kbd className="search-return" aria-hidden="true">↩</kbd>}
                  </button>
                )
              })}
            </div>
          )}
      </div>
      <div className="search-footer">
        <span role="status">
          {commandOnly
            ? tr('共 {0} 条命令', entries.length)
            : fileOnly
              ? tr('匹配 {0} / {1} 篇笔记', entries.length, format(nodes.length))
              : entries.length
                ? (response || !ready ? tr('显示 {0} 条结果', entries.length) : tr('正在搜索正文…'))
                : ''}
          {!commandOnly && !fileOnly && fallback && term ? tr(' 仅全文匹配') : ''}
        </span>
        {!commandOnly && partial && <button className="coverage" onClick={openIndex} title={tr('语义检索仅覆盖已生成向量的文本块，点击查看索引')}>{tr('向量覆盖 {0}%', Math.min(99, Math.round((100 * vectors.indexed) / vectors.total)))}</button>}
        <span><kbd>↑</kbd><kbd>↓</kbd>{tr(' 选择')}</span><span><kbd>↩</kbd>{entries[active]?.type === 'command' ? tr(' 执行') : tr(' 打开')}</span><span><kbd>esc</kbd>{tr(' 关闭')}</span>
      </div>
    </Modal>
  )
}
