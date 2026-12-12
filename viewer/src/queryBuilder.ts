import type {QueryRequest, ScopeDirection, ScopeSpec} from './mygo'
import type {Property, Schema, SchemaView} from './vault'

function pathInDir(notePath: string, dir = '') {
  if (!dir) return true
  if (!notePath) return false
  return notePath === dir || notePath.startsWith(dir + '/')
}

export function anchorFolder(anchor: string): string {
  const trimmed = anchor.trim().replace(/\/+$/, '')
  const slash = trimmed.lastIndexOf('/')
  return slash > 0 ? trimmed.slice(0, slash) : ''
}

export function allPropertyKeys(schema: Schema): string[] {
  const keys = new Set<string>(Object.keys(schema.properties || {}))
  for (const sp of schema.scoped_properties || []) {
    for (const k of Object.keys(sp.properties || {})) keys.add(k)
  }
  for (const e of schema.entities || []) {
    for (const k of Object.keys(e.properties || {})) keys.add(k)
  }
  return [...keys].sort()
}

// 与新建表单使用相同的目录前缀。简单目录规则只在目标路径属于该目录时提供默认值。
export function templateFolder(path = '') {
  return path.match(/^([^*?{}[\]]+\/)\*\*$/)?.[1] || ''
}

export function propertyRuleFor(schema: Schema, rawKey: string, entity = '', notePath = ''): Property | undefined {
  const key = rawKey.trim().toLowerCase()
  if (!key) return undefined
  if (entity) {
    const matchingEntities = (schema.entities || [])
      .filter((e) =>
        e.entity === entity && e.properties && pathInDir(notePath, e.scope_dir) &&
        (!notePath || notePath.startsWith(templateFolder(e.match?.path)))
      )
      .sort((a, b) => (b.scope_dir?.length || 0) - (a.scope_dir?.length || 0))
    for (const e of matchingEntities) {
      const hit = e.properties?.[key] ?? e.properties?.[rawKey]
      if (hit) return hit
    }
    if (!notePath) {
      for (const e of schema.entities || []) {
        if (e.entity === entity && e.properties) {
          const hit = e.properties[key] ?? e.properties[rawKey]
          if (hit) return hit
        }
      }
    }
  }
  if (notePath) {
    const matchingScopes = (schema.scoped_properties || [])
      .filter((sp) => pathInDir(notePath, sp.scope_dir))
      .sort((a, b) => b.scope_dir.length - a.scope_dir.length)
    for (const sp of matchingScopes) {
      const hit = sp.properties[key] ?? sp.properties[rawKey]
      if (hit) return hit
    }
  }
  if (entity) {
    return schema.properties?.[key] ?? schema.properties?.[rawKey]
  }
  const base = schema.properties?.[key] ?? schema.properties?.[rawKey]
  const overrides: Property[] = []
  for (const sp of schema.scoped_properties || []) {
    const hit = sp.properties[key] ?? sp.properties[rawKey]
    if (hit) overrides.push(hit)
  }
  for (const e of schema.entities || []) {
    const hit = e.properties?.[key] ?? e.properties?.[rawKey]
    if (hit) overrides.push(hit)
  }
  if (!overrides.length) return base
  const primary = base ?? overrides[0]
  if (primary.type !== 'enum') return primary
  const values = [...new Set([...(base?.values || []), ...overrides.flatMap((o) => o.values || [])])]
  return {...primary, values}
}

// Scaffolding validates its own metadata even in a vault with enforcement off.
export function defaultAIProperties(schema: Schema, entity: string, path: string, date: string, provider?: string) {
  const result: {key: string; value: string}[] = []
  function add(key: string, value: string, type = 'string') {
    const rule = propertyRuleFor(schema, key, entity, path)
    if (!rule && !schema.keys?.includes(key)) return false
    if (rule && rule.type !== type && !(rule.type === 'enum' && rule.values?.includes(value))) return false
    result.push({key, value})
    return true
  }
  add('kind', 'ai_explanation')
  const status = propertyRuleFor(schema, 'status', entity, path)
  if (status?.default != null) result.push({key: 'status', value: String(status.default)})
  add('author', provider ? 'Leaf AI (' + provider + ')' : 'Leaf AI')
  if (!add('created', date, 'date')) add('created_at', date, 'date')
  return result
}

export type QueryKind = 'entity' | 'relation'
export type TextMode = 'keyword' | 'hybrid' | 'semantic' | 'grep'
export type WhereOperator = 'eq' | 'ne' | 'gt' | 'gte' | 'lt' | 'lte'

export interface WhereCondition {
  key: string
  op: WhereOperator
  value: string
}

export interface RelationPreset {
  id: string
  label: string
  direction: ScopeDirection
  relation?: string
}

export interface QueryBuilderState {
  kind: QueryKind
  q: string
  textMode: TextMode
  regex: boolean
  nodeType: string
  tags: string
  folder: string
  anchor: string
  preset: string
  treeScope: string
  maxDepth: string
  includeSuperseded: boolean
  enrichAncestors: boolean
  where: WhereCondition[]
}

export function emptyQueryState(initialTag = '', kind: QueryKind = 'entity', anchor = ''): QueryBuilderState {
  return {
    kind,
    q: '',
    textMode: 'keyword',
    regex: false,
    nodeType: '',
    tags: initialTag,
    folder: '',
    anchor,
    preset: 'descendants',
    treeScope: '',
    maxDepth: '',
    includeSuperseded: false,
    enrichAncestors: false,
    where: [],
  }
}

export const operatorLabels: Record<WhereOperator, string> = {
  eq: '=',
  ne: '≠',
  gt: '>',
  gte: '≥',
  lt: '<',
  lte: '≤',
}

export function operatorsForProperty(prop?: Property): WhereOperator[] {
  switch (prop?.type) {
    case 'integer':
    case 'number':
    case 'date':
    case 'datetime':
      return ['eq', 'ne', 'gt', 'gte', 'lt', 'lte']
    default:
      return ['eq', 'ne']
  }
}

function allowsEntity(allowed: string | string[] | undefined, entity: string) {
  if (!entity || !allowed || (Array.isArray(allowed) && !allowed.length)) return true
  return Array.isArray(allowed) ? allowed.includes(entity) : allowed === entity
}

export function projectTaskFolder(schema: Schema, path: string, entity?: string) {
  if (entity !== 'project') return ''
  const parent = schema.relations?.find((r) => r.name === 'belongs_to' && r.is_hierarchy)
  if (!parent || !allowsEntity(parent.from, 'task') || !allowsEntity(parent.to, 'project')) return ''
  const stem = path.replace(/\.(md|markdown|mdown|mkd)$/i, '')
  const folder = /^(readme|index)$/i.test(stem.split('/').at(-1)!)
    ? path.slice(0, path.lastIndexOf('/') + 1) + 'tasks/'
    : stem + '/tasks/'
  const task = schema.entities?.some((e) =>
    e.entity === 'task' && !e.match?.filename_regex && !e.match?.path && !e.match?.tag_prefix &&
    (!e.match?.frontmatter || e.match.frontmatter.equals === 'task')
  )
  return task ? folder : ''
}

export function relationPresetsFor(
  schema: Schema,
  observedRelations: string[],
  anchorEntity = '',
  anchorPath = '',
  selected = ''
): RelationPreset[] {
  const presets: RelationPreset[] = [
    {id: 'descendants', label: '所有下级（层级子孙）', direction: 'descendants'},
  ]
  if (anchorFolder(anchorPath)) {
    presets.push({id: 'folder_descendants', label: '当前目录下所有笔记（目录树）', direction: 'descendants'})
  }
  presets.push(
    {id: 'self', label: '当前笔记', direction: 'self'},
    {id: 'ancestors', label: '所属上级（层级祖先）', direction: 'ancestors'},
    {id: 'siblings', label: '同级笔记（兄弟）', direction: 'siblings'}
  )
  const declared = new Map((schema.relations || []).map((r) => [r.name, r]))
  const names = [...new Set([...declared.keys(), ...observedRelations])].filter((n) => n && n !== 'links_to')
  for (const name of names) {
    const rule = declared.get(name)
    const note = rule?.description ? ' · ' + rule.description : ''
    if (!rule || allowsEntity(rule.from, anchorEntity)) {
      presets.push({
        id: 'out:' + name,
        label: name + '（它指向的）' + note,
        direction: 'outgoing',
        relation: name,
      })
    }
    if (!rule || allowsEntity(rule.to, anchorEntity)) {
      presets.push({
        id: 'in:' + name,
        label: name + '（指向它的）' + note,
        direction: 'incoming',
        relation: name,
      })
    }
  }
  presets.push(
    {id: 'outgoing', label: '所有指向的笔记（出向）', direction: 'outgoing'},
    {id: 'incoming', label: '所有指向它的笔记（入向）', direction: 'incoming'},
    {id: 'neighbors', label: '所有关联笔记（双向）', direction: 'neighbors'}
  )
  // 保存的查询可能同时限制层级方向和关系，保留组合条件供用户查看或切换。
  if (selected.includes(':') && !presets.some((p) => p.id === selected)) {
    const {direction, relation} = resolvePreset(selected)
    const label = presets.find((p) => p.id === direction)?.label || direction
    presets.push({id: selected, direction, relation, label: label + ' · ' + relation})
  }
  return presets
}

function resolvePreset(presetId: string): {direction: ScopeDirection; relation?: string} {
  if (presetId.startsWith('out:')) return {direction: 'outgoing', relation: presetId.slice(4)}
  if (presetId.startsWith('in:')) return {direction: 'incoming', relation: presetId.slice(3)}
  const colon = presetId.indexOf(':')
  if (colon > 0) {
    const {direction} = resolvePreset(presetId.slice(0, colon))
    return {direction, relation: presetId.slice(colon + 1)}
  }
  switch (presetId) {
    case 'ancestors':
    case 'descendants':
    case 'siblings':
    case 'outgoing':
    case 'incoming':
    case 'neighbors':
    case 'self':
      return {direction: presetId}
    default:
      return {direction: 'descendants'}
  }
}

function coerceValue(raw: string, prop?: Property): unknown {
  if (prop?.type === 'boolean') return raw === 'true'
  if (prop?.type === 'integer' || prop?.type === 'number') {
    const n = Number(raw)
    return Number.isFinite(n) ? n : raw
  }
  return raw
}

export function hasEntityFilters(state: QueryBuilderState) {
  return !!(
    state.nodeType ||
    state.tags.trim() ||
    state.folder.trim() ||
    state.includeSuperseded ||
    state.where.some((c) => c.key && c.value.trim() !== '')
  )
}

export interface EntityOption {
  entity: string
  count?: number
}

export interface PropertyOption {
  key: string
  count?: number
}

export function scopedEntityOptions(
  allTypes: string[],
  entityCounts?: Record<string, number>,
  selected = '',
  sortLabel: (entity: string) => string = (e) => e
): EntityOption[] {
  if (!entityCounts) {
    const options: EntityOption[] = allTypes.map((entity) => ({entity}))
    if (selected && !allTypes.includes(selected)) options.push({entity: selected, count: 0})
    return options
  }
  const present = Object.entries(entityCounts)
    .filter(([, count]) => count > 0)
    .map(([entity, count]) => ({entity, count}))
    .sort((a, b) => sortLabel(a.entity).localeCompare(sortLabel(b.entity), 'zh-CN'))
  if (selected && !present.some((o) => o.entity === selected)) {
    present.push({entity: selected, count: 0})
  }
  return present
}

export function scopedPropertyOptions(
  schema: Schema,
  allKeys: string[],
  propertyCounts?: Record<string, number>,
  entity = '',
  selectedKeys: string[] = []
): PropertyOption[] {
  const required = new Set<string>()
  if (entity) {
    for (const rule of schema.entities || []) {
      if (rule.entity === entity) {
        for (const k of rule.required_keys || []) required.add(k)
      }
    }
  }
  const declared = new Set(allKeys)
  if (!propertyCounts) {
    return [...allKeys]
      .sort((a, b) => {
        const ra = required.has(a) ? 0 : 1
        const rb = required.has(b) ? 0 : 1
        return ra - rb || a.localeCompare(b)
      })
      .map((key) => ({key}))
  }
  const present = Object.entries(propertyCounts)
    .filter(([key, count]) => count > 0 && declared.has(key))
    .map(([key, count]) => ({key, count}))
    .sort((a, b) => {
      const ra = required.has(a.key) ? 0 : 1
      const rb = required.has(b.key) ? 0 : 1
      return ra - rb || b.count - a.count || a.key.localeCompare(b.key)
    })
  for (const key of selectedKeys) {
    if (key && declared.has(key) && !present.some((o) => o.key === key)) {
      present.push({key, count: 0})
    }
  }
  return present
}

export function defaultRootAnchor(nodes: {path: string}[]): string {
  const exact = nodes.find((n) => n.path === 'README.md')
  if (exact) return exact.path
  const lower = nodes.find((n) => n.path.toLowerCase() === 'readme.md')
  if (lower) return lower.path
  const index = nodes.find((n) => n.path.toLowerCase() === 'index.md')
  return index ? index.path : ''
}

export function isQueryReady(state: QueryBuilderState, defaultAnchor = '') {
  const term = state.textMode === 'grep' ? state.q : state.q.trim()
  if (state.kind === 'relation') return !!(state.anchor.trim() || defaultAnchor.trim())
  return !!term || hasEntityFilters(state)
}

const whereOps = new Set<WhereOperator>(['eq', 'ne', 'gt', 'gte', 'lt', 'lte'])

export function stateFromSchemaView(view: SchemaView, fallbackAnchor = ''): QueryBuilderState {
  const isRelation = !!(view.anchor || view.direction || view.relation || view.tree_scope || (view.max_depth && !view.folder))
  const where: WhereCondition[] = []
  for (const [key, cond] of Object.entries(view.where || {})) {
    if (cond && typeof cond === 'object' && !Array.isArray(cond)) {
      for (const [op, val] of Object.entries(cond as Record<string, unknown>)) {
        if (whereOps.has(op as WhereOperator) && val != null) {
          where.push({key, op: op as WhereOperator, value: String(val)})
        }
      }
    } else if (cond != null) {
      where.push({key, op: 'eq', value: String(cond)})
    }
  }
  let preset = 'descendants'
  if (view.relation) {
    const dir = view.direction || 'outgoing'
    preset = (dir === 'incoming' ? 'in' : dir === 'outgoing' ? 'out' : dir) + ':' + view.relation
  } else if (view.direction) {
    preset = view.direction
  }
  return {
    ...emptyQueryState((view.tags || []).join(' '), isRelation ? 'relation' : 'entity', view.anchor || (isRelation ? fallbackAnchor : '')),
    q: view.q || '',
    nodeType: view.entity || '',
    folder: view.folder || '',
    preset,
    treeScope: view.tree_scope || '',
    maxDepth: view.max_depth ? String(view.max_depth) : '',
    includeSuperseded: !!view.include_superseded,
    enrichAncestors: !!view.ancestors,
    where,
  }
}

export function viewsForCard(views: SchemaView[] | undefined, notePath: string): SchemaView[] {
  if (!views?.length) return []
  return views.filter((v) => {
    if (v.anchor) return v.anchor === notePath
    return !!(v.direction || v.relation || v.entity || (v.where && Object.keys(v.where).length))
  })
}

export function buildQueryRequest(state: QueryBuilderState, schema: Schema, defaultAnchor = ''): QueryRequest {
  const term = state.textMode === 'grep' ? state.q : state.q.trim()
  const mode = term ? state.textMode : 'graph_only'
  const tags = state.tags
    .split(/[,，\s]+/)
    .map((t) => t.trim())
    .filter(Boolean)

  const where: Record<string, unknown> = {}
  for (const cond of state.where) {
    const key = cond.key.trim()
    const raw = cond.value.trim()
    if (!key || raw === '') continue
    const prop = propertyRuleFor(schema, key, state.nodeType)
    const ops = operatorsForProperty(prop)
    const op: WhereOperator = ops.includes(cond.op) ? cond.op : 'eq'
    const coerced = coerceValue(raw, prop)
    const existing = where[key]
    if (op === 'eq' && existing === undefined) {
      where[key] = coerced
    } else if (existing !== undefined && typeof existing === 'object' && existing !== null && !Array.isArray(existing)) {
      where[key] = {...(existing as Record<string, unknown>), [op]: coerced}
    } else if (existing !== undefined) {
      where[key] = {eq: existing, [op]: coerced}
    } else {
      where[key] = {[op]: coerced}
    }
  }

  const scope: ScopeSpec = {}
  const effectiveAnchor = state.anchor.trim() || defaultAnchor.trim()
  if (state.kind === 'relation' && effectiveAnchor) {
    if (state.preset === 'folder_descendants' && anchorFolder(effectiveAnchor)) {
      scope.anchors = [anchorFolder(effectiveAnchor)]
      scope.direction = 'descendants'
      scope.tree_scope = 'folder_tree'
    } else {
      const {direction, relation} = resolvePreset(state.preset)
      scope.anchors = [effectiveAnchor]
      scope.direction = direction
      if (relation) scope.include_relations = [relation]
      if (state.treeScope.trim()) scope.tree_scope = state.treeScope.trim()
    }
  }
  const folder = state.folder.trim().replace(/\/+$/, '')
  if (folder) scope.folder = folder
  const depth = Number(state.maxDepth)
  if ((scope.anchors || folder) && Number.isInteger(depth) && depth > 0) scope.max_depth = depth

  const req: QueryRequest = {
    mode,
    limit: 100,
  }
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

export function sharedView(name: string, req: QueryRequest): SchemaView {
  const scope = req.scope
  return {
    name: name.trim(),
    q: req.q,
    entity: req.include_entities?.[0],
    anchor: scope?.anchors?.[0],
    direction: scope?.direction,
    relation: scope?.include_relations?.[0],
    tree_scope: scope?.tree_scope,
    folder: scope?.folder,
    max_depth: scope?.max_depth,
    tags: req.tags,
    where: req.where,
    include_superseded: req.include_superseded,
    ancestors: req.enrich?.ancestors,
  }
}
