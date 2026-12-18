import {getLocale, tr} from './i18n.ts'
import type {QueryRequest, ScopeDirection, ScopeSpec} from './mygo'
import type {Property, Schema, SchemaView} from './vault'

const pathInDir = (p: string, dir = '') => (!dir ? true : !!p && (p === dir || p.startsWith(dir + '/')))

export function anchorFolder(anchor: string): string {
  const t = anchor.trim().replace(/\/+$/, ''), s = t.lastIndexOf('/')
  return s > 0 ? t.slice(0, s) : ''
}

export function allPropertyKeys(schema: Schema): string[] {
  const keys = new Set<string>(Object.keys(schema.properties || {}))
  for (const sp of schema.scoped_properties || []) for (const k of Object.keys(sp.properties || {})) keys.add(k)
  for (const e of schema.entities || []) for (const k of Object.keys(e.properties || {})) keys.add(k)
  return [...keys].sort()
}

export const templateFolder = (path = '') => path.match(/^([^*?{}[\]]+\/)\*\*$/)?.[1] || ''

export function propertyRuleFor(schema: Schema, rawKey: string, entity = '', notePath = ''): Property | undefined {
  const key = rawKey.trim().toLowerCase()
  if (!key) return undefined
  if (entity) {
    const matching = (schema.entities || [])
      .filter((e) => e.entity === entity && e.properties && pathInDir(notePath, e.scope_dir) && (!notePath || notePath.startsWith(templateFolder(e.match?.path))))
      .sort((a, b) => (b.scope_dir?.length || 0) - (a.scope_dir?.length || 0))
    for (const e of matching) { const hit = e.properties?.[key] ?? e.properties?.[rawKey]; if (hit) return hit }
    if (!notePath) for (const e of schema.entities || []) if (e.entity === entity && e.properties) { const hit = e.properties[key] ?? e.properties[rawKey]; if (hit) return hit }
  }
  if (notePath) {
    for (const sp of (schema.scoped_properties || []).filter((s) => pathInDir(notePath, s.scope_dir)).sort((a, b) => b.scope_dir.length - a.scope_dir.length)) {
      const hit = sp.properties[key] ?? sp.properties[rawKey]; if (hit) return hit
    }
  }
  if (entity) return schema.properties?.[key] ?? schema.properties?.[rawKey]
  const base = schema.properties?.[key] ?? schema.properties?.[rawKey], overrides: Property[] = []
  for (const sp of schema.scoped_properties || []) { const hit = sp.properties[key] ?? sp.properties[rawKey]; if (hit) overrides.push(hit) }
  for (const e of schema.entities || []) { const hit = e.properties?.[key] ?? e.properties?.[rawKey]; if (hit) overrides.push(hit) }
  if (!overrides.length) return base
  const primary = base ?? overrides[0]
  return primary.type !== 'enum' ? primary : {...primary, values: [...new Set([...(base?.values || []), ...overrides.flatMap((o) => o.values || [])])]}
}

export function defaultAIProperties(schema: Schema, entity: string, path: string, date: string, provider?: string) {
  const result: {key: string; value: string}[] = []
  const add = (key: string, value: string, type = 'string') => {
    const rule = propertyRuleFor(schema, key, entity, path)
    if ((!rule && !schema.keys?.includes(key)) || (rule && rule.type !== type && !(rule.type === 'enum' && rule.values?.includes(value)))) return false
    result.push({key, value}); return true
  }
  add('kind', 'ai_explanation')
  const status = propertyRuleFor(schema, 'status', entity, path)
  if (status?.default != null) result.push({key: 'status', value: String(status.default)})
  add('author', provider ? 'Wuwei AI (' + provider + ')' : 'Wuwei AI')
  if (!add('created', date, 'date')) add('created_at', date, 'date')
  return result
}

export type QueryKind = 'entity' | 'relation'
export type TextMode = 'keyword' | 'hybrid' | 'semantic' | 'grep'
export type WhereOperator = 'eq' | 'ne' | 'gt' | 'gte' | 'lt' | 'lte'
export interface WhereCondition { key: string; op: WhereOperator; value: string }
export interface RelationPreset { id: string; label: string; direction: ScopeDirection; relation?: string }
export interface QueryBuilderState {
  kind: QueryKind; q: string; textMode: TextMode; regex: boolean; nodeType: string; tags: string; folder: string
  anchor: string; preset: string; treeScope: string; maxDepth: string; includeSuperseded: boolean; enrichAncestors: boolean; where: WhereCondition[]
}

export const emptyQueryState = (initialTag = '', kind: QueryKind = 'entity', anchor = ''): QueryBuilderState => ({
  kind, q: '', textMode: 'keyword', regex: false, nodeType: '', tags: initialTag, folder: '',
  anchor, preset: 'descendants', treeScope: '', maxDepth: '', includeSuperseded: false, enrichAncestors: false, where: [],
})

export const operatorLabels: Record<WhereOperator, string> = {eq: '=', ne: '≠', gt: '>', gte: '≥', lt: '<', lte: '≤'}
export const operatorsForProperty = (prop?: Property): WhereOperator[] =>
  prop?.type === 'integer' || prop?.type === 'number' || prop?.type === 'date' || prop?.type === 'datetime' ? ['eq', 'ne', 'gt', 'gte', 'lt', 'lte'] : ['eq', 'ne']

const allowsEntity = (allowed: string | string[] | undefined, entity: string) =>
  !entity || !allowed || (Array.isArray(allowed) && !allowed.length) ? true : Array.isArray(allowed) ? allowed.includes(entity) : allowed === entity

export function projectTaskFolder(schema: Schema, path: string, entity?: string) {
  if (entity !== 'project') return ''
  const parent = schema.relations?.find((r) => r.name === 'belongs_to' && r.is_hierarchy)
  if (!parent || !allowsEntity(parent.from, 'task') || !allowsEntity(parent.to, 'project')) return ''
  const stem = path.replace(/\.(md|markdown|mdown|mkd)$/i, '')
  const folder = /^(readme|index)$/i.test(stem.split('/').at(-1)!) ? path.slice(0, path.lastIndexOf('/') + 1) + 'tasks/' : stem + '/tasks/'
  return schema.entities?.some((e) => e.entity === 'task' && !e.match?.filename_regex && !e.match?.path && !e.match?.tag_prefix && (!e.match?.frontmatter || e.match.frontmatter.equals === 'task')) ? folder : ''
}

function resolvePreset(id: string): {direction: ScopeDirection; relation?: string} {
  if (id.startsWith('out:')) return {direction: 'outgoing', relation: id.slice(4)}
  if (id.startsWith('in:')) return {direction: 'incoming', relation: id.slice(3)}
  const colon = id.indexOf(':')
  if (colon > 0) return {direction: resolvePreset(id.slice(0, colon)).direction, relation: id.slice(colon + 1)}
  const dirs = new Set<ScopeDirection>(['ancestors', 'descendants', 'siblings', 'outgoing', 'incoming', 'neighbors', 'self'])
  return {direction: dirs.has(id as ScopeDirection) ? (id as ScopeDirection) : 'descendants'}
}

export function relationPresetsFor(schema: Schema, observedRelations: string[], anchorEntity = '', anchorPath = '', selected = ''): RelationPreset[] {
  const presets: RelationPreset[] = [{id: 'descendants', label: tr('所有下级（层级子孙）'), direction: 'descendants'}]
  if (anchorFolder(anchorPath)) presets.push({id: 'folder_descendants', label: tr('当前目录下所有笔记（目录树）'), direction: 'descendants'})
  presets.push({id: 'self', label: tr('当前笔记'), direction: 'self'}, {id: 'ancestors', label: tr('所属上级（层级祖先）'), direction: 'ancestors'}, {id: 'siblings', label: tr('同级笔记（兄弟）'), direction: 'siblings'})
  const declared = new Map((schema.relations || []).map((r) => [r.name, r]))
  for (const name of [...new Set([...declared.keys(), ...observedRelations])].filter((n) => n && n !== 'links_to')) {
    const rule = declared.get(name), note = rule?.description ? ' · ' + rule.description : ''
    if (!rule || allowsEntity(rule.from, anchorEntity)) presets.push({id: 'out:' + name, label: tr('{0}（它指向的）{1}', name, note), direction: 'outgoing', relation: name})
    if (!rule || allowsEntity(rule.to, anchorEntity)) presets.push({id: 'in:' + name, label: tr('{0}（指向它的）{1}', name, note), direction: 'incoming', relation: name})
  }
  presets.push({id: 'outgoing', label: tr('所有指向的笔记（出向）'), direction: 'outgoing'}, {id: 'incoming', label: tr('所有指向它的笔记（入向）'), direction: 'incoming'}, {id: 'neighbors', label: tr('所有关联笔记（双向）'), direction: 'neighbors'})
  if (selected.includes(':') && !presets.some((p) => p.id === selected)) {
    const {direction, relation} = resolvePreset(selected)
    presets.push({id: selected, direction, relation, label: (presets.find((p) => p.id === direction)?.label || direction) + ' · ' + relation})
  }
  return presets
}

const coerceValue = (raw: string, prop?: Property): unknown =>
  prop?.type === 'boolean' ? raw === 'true' : prop?.type === 'integer' || prop?.type === 'number' ? (Number.isFinite(Number(raw)) ? Number(raw) : raw) : raw

export const hasEntityFilters = (s: QueryBuilderState) =>
  !!(s.nodeType || s.tags.trim() || s.folder.trim() || s.includeSuperseded || s.where.some((c) => c.key && c.value.trim() !== ''))

export interface EntityOption { entity: string; count?: number }
export interface PropertyOption { key: string; count?: number }

export function scopedEntityOptions(allTypes: string[], entityCounts?: Record<string, number>, selected = '', sortLabel: (e: string) => string = (e) => e): EntityOption[] {
  if (!entityCounts) {
    const opts: EntityOption[] = allTypes.map((entity) => ({entity}))
    if (selected && !allTypes.includes(selected)) opts.push({entity: selected, count: 0})
    return opts
  }
  const present = Object.entries(entityCounts).filter(([, c]) => c > 0).map(([entity, count]) => ({entity, count})).sort((a, b) => sortLabel(a.entity).localeCompare(sortLabel(b.entity), getLocale()))
  if (selected && !present.some((o) => o.entity === selected)) present.push({entity: selected, count: 0})
  return present
}

export function scopedPropertyOptions(schema: Schema, allKeys: string[], propertyCounts?: Record<string, number>, entity = '', selectedKeys: string[] = []): PropertyOption[] {
  const req = new Set<string>(), declared = new Set(allKeys)
  if (entity) for (const rule of schema.entities || []) if (rule.entity === entity) for (const k of rule.required_keys || []) req.add(k)
  if (!propertyCounts) return [...allKeys].sort((a, b) => (req.has(a) ? 0 : 1) - (req.has(b) ? 0 : 1) || a.localeCompare(b)).map((key) => ({key}))
  const present = Object.entries(propertyCounts).filter(([k, c]) => c > 0 && declared.has(k)).map(([key, count]) => ({key, count}))
    .sort((a, b) => (req.has(a.key) ? 0 : 1) - (req.has(b.key) ? 0 : 1) || b.count - a.count || a.key.localeCompare(b.key))
  for (const key of selectedKeys) if (key && declared.has(key) && !present.some((o) => o.key === key)) present.push({key, count: 0})
  return present
}

export const defaultRootAnchor = (nodes: {path: string}[]): string =>
  nodes.find((n) => n.path === 'README.md')?.path || nodes.find((n) => n.path.toLowerCase() === 'readme.md')?.path || nodes.find((n) => n.path.toLowerCase() === 'index.md')?.path || ''

export const isQueryReady = (state: QueryBuilderState, defaultAnchor = '') =>
  state.kind === 'relation' ? !!(state.anchor.trim() || defaultAnchor.trim()) : !!(state.textMode === 'grep' ? state.q : state.q.trim()) || hasEntityFilters(state)

const whereOps = new Set<WhereOperator>(['eq', 'ne', 'gt', 'gte', 'lt', 'lte'])

export function stateFromSchemaView(view: SchemaView, fallbackAnchor = ''): QueryBuilderState {
  const isRelation = !!(view.anchor || view.direction || view.relation || view.tree_scope || (view.max_depth && !view.folder))
  const where: WhereCondition[] = []
  for (const [key, cond] of Object.entries(view.where || {})) {
    if (cond && typeof cond === 'object' && !Array.isArray(cond)) {
      for (const [op, val] of Object.entries(cond as Record<string, unknown>)) if (whereOps.has(op as WhereOperator) && val != null) where.push({key, op: op as WhereOperator, value: String(val)})
    } else if (cond != null) where.push({key, op: 'eq', value: String(cond)})
  }
  const dir = view.direction || 'outgoing'
  const preset = view.relation ? (dir === 'incoming' ? 'in' : dir === 'outgoing' ? 'out' : dir) + ':' + view.relation : view.direction || 'descendants'
  return {
    ...emptyQueryState((view.tags || []).join(' '), isRelation ? 'relation' : 'entity', view.anchor || (isRelation ? fallbackAnchor : '')),
    q: view.q || '', nodeType: view.entity || '', folder: view.folder || '', preset,
    treeScope: view.tree_scope || '', maxDepth: view.max_depth ? String(view.max_depth) : '',
    includeSuperseded: !!view.include_superseded, enrichAncestors: !!view.ancestors, where,
  }
}

export const viewsForCard = (views: SchemaView[] | undefined, notePath: string): SchemaView[] =>
  (views || []).filter((v) => (v.anchor ? v.anchor === notePath : !!(v.direction || v.relation || v.entity || (v.where && Object.keys(v.where).length))))

export function buildQueryRequest(state: QueryBuilderState, schema: Schema, defaultAnchor = ''): QueryRequest {
  const term = state.textMode === 'grep' ? state.q : state.q.trim(), mode = term ? state.textMode : 'graph_only'
  const tags = state.tags.split(/[,，\s]+/).map((t) => t.trim()).filter(Boolean), where: Record<string, unknown> = {}
  for (const cond of state.where) {
    const key = cond.key.trim(), raw = cond.value.trim()
    if (!key || raw === '') continue
    const prop = propertyRuleFor(schema, key, state.nodeType), ops = operatorsForProperty(prop)
    const op: WhereOperator = ops.includes(cond.op) ? cond.op : 'eq', coerced = coerceValue(raw, prop), existing = where[key]
    if (op === 'eq' && existing === undefined) where[key] = coerced
    else if (existing !== undefined && typeof existing === 'object' && existing !== null && !Array.isArray(existing)) where[key] = {...(existing as Record<string, unknown>), [op]: coerced}
    else if (existing !== undefined) where[key] = {eq: existing, [op]: coerced}
    else where[key] = {[op]: coerced}
  }
  const scope: ScopeSpec = {}, effectiveAnchor = state.anchor.trim() || defaultAnchor.trim()
  if (state.kind === 'relation' && effectiveAnchor) {
    if (state.preset === 'folder_descendants' && anchorFolder(effectiveAnchor)) {
      scope.anchors = [anchorFolder(effectiveAnchor)]; scope.direction = 'descendants'; scope.tree_scope = 'folder_tree'
    } else {
      const {direction, relation} = resolvePreset(state.preset)
      scope.anchors = [effectiveAnchor]; scope.direction = direction
      if (relation) scope.include_relations = [relation]
      if (state.treeScope.trim()) scope.tree_scope = state.treeScope.trim()
    }
  }
  const folder = state.folder.trim().replace(/\/+$/, '')
  if (folder) scope.folder = folder
  const depth = Number(state.maxDepth)
  if ((scope.anchors || folder) && Number.isInteger(depth) && depth > 0) scope.max_depth = depth
  const req: QueryRequest = {mode, limit: 100}
  if (mode !== 'graph_only' && term) req.q = term
  if (mode === 'grep' && state.regex) req.regex = true
  if (state.nodeType) req.include_entities = [state.nodeType]
  if (tags.length) req.tags = tags
  if (Object.keys(where).length) req.where = where
  if (Object.keys(scope).length) req.scope = scope
  if (state.includeSuperseded) req.include_superseded = true
  if (state.enrichAncestors) req.enrich = {ancestors: true}
  return req
}

export const sharedView = (name: string, req: QueryRequest): SchemaView => ({
  name: name.trim(), q: req.q, entity: req.include_entities?.[0], anchor: req.scope?.anchors?.[0], direction: req.scope?.direction,
  relation: req.scope?.include_relations?.[0], tree_scope: req.scope?.tree_scope, folder: req.scope?.folder, max_depth: req.scope?.max_depth,
  tags: req.tags, where: req.where, include_superseded: req.include_superseded, ancestors: req.enrich?.ancestors,
})
