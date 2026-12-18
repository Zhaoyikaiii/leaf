import {isAlias, isMap, isScalar, isSeq, parseDocument, stringify, visit} from 'yaml'
import type {WorkflowAction, WorkflowEdge, WorkflowPoint, WorkflowRecord, WorkflowRule} from './mygo'
import type {Schema} from './vault'
import {validModelId} from './agentModels.ts'
import {tr} from './i18n.ts'

export const nodeWidth = 216, nodeHeight = 88
export type Position = WorkflowPoint
export type Positions = Record<string, Position>
const actionTypes = ['scaffold', 'set_property', 'agent_prompt', 'exec'] as const
export type Block = 'trigger' | 'guard' | typeof actionTypes[number]
export type Action = WorkflowAction & {id: string}
export type Flow = Omit<WorkflowRule, 'actions' | 'ui'> & {
  actions: Action[]
  ui: {positions: Positions; edges: WorkflowEdge[]}
}
export type Draft = {max_depth?: number; workflows: Flow[]}
export type OpenDesignerTarget = {workflowId?: string; runId?: string; panel?: 'inspect' | 'activity'}
export type WorkflowFocusRequest = OpenDesignerTarget & {seq: number}

export type TraceSpan = {record: WorkflowRecord; children: TraceSpan[]}
export type WorkflowTrace = {
  causation_id: string; path: string; trigger: string; time: string
  total: number; running: number; failed: number; blocked: number; hints: number; planned: number; applied: number
  roots: TraceSpan[]
}

export function formatDuration(ms?: number): string {
  if (!ms || ms <= 0) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  const sec = ms / 1000
  if (sec < 60) return `${sec.toFixed(sec < 10 ? 1 : 0)}s`
  const mins = Math.floor(sec / 60)
  const rem = Math.round(sec % 60)
  return rem ? `${mins}m ${rem}s` : `${mins}m`
}

export function buildTraces(records: WorkflowRecord[]): WorkflowTrace[] {
  const groups = new Map<string, WorkflowRecord[]>()
  for (const [i, record] of records.entries()) {
    const key = record.causation_id || `legacy-${i}`
    const group = groups.get(key) ?? []
    group.push(record)
    // Move the trace to the end on each occurrence, even for interleaved events.
    groups.delete(key)
    groups.set(key, group)
  }
  return [...groups].reverse().map(([causation_id, group]) => {
    const root = group.find(r => !r.parent_id && r.depth === 0) ?? group[0]
    const trace: WorkflowTrace = {
      causation_id, path: root.path, trigger: root.trigger || '', time: root.time,
      total: group.length, running: 0, failed: 0, blocked: 0, hints: 0, planned: 0, applied: 0, roots: [],
    }
    const spans = new Map<string, TraceSpan>()
    for (const record of group) {
      const span: TraceSpan = {record, children: []}
      // A cause always precedes its effects. Missing or forward links start
      // new roots, so even cyclic input cannot create a recursive tree.
      const parent = record.parent_id && spans.get(record.parent_id)
      if (parent) parent.children.push(span)
      else trace.roots.push(span)
      if (record.id) spans.set(record.id, span)
      switch (record.status) {
        case 'paused':
        case 'running': trace.running++; break
        case 'failed': trace.failed++; break
        case 'blocked': trace.blocked++; break
        case 'hint': trace.hints++; break
        case 'planned': trace.planned++; break
        case 'applied': trace.applied++; break
      }
    }
    return trace
  })
}

export const hasTrigger = (r: Flow) => Boolean(r.trigger.entity || r.trigger.type === 'schedule')
export const ids = (r: Flow) => [...(hasTrigger(r) ? ['trigger'] : []), ...(r.guard ? ['guard'] : []), ...r.actions.map(a => a.id)]

export function isValidCron(expr?: string): boolean {
  return parseCronFields(expr) !== null
}

type CronSets = {min: Set<number>; hour: Set<number>; dom: Set<number>; mon: Set<number>; dow: Set<number>; domWild: boolean; dowWild: boolean}

function parseCronField(field: string, min: number, max: number, wrapZero = false): Set<number> | null {
  const out = new Set<number>()
  for (const item of field.split(',')) {
    if (!item) return null
    const [range, stepStr, extra] = item.split('/')
    if (extra !== undefined) return null
    let step = 1
    if (stepStr !== undefined) {
      if (!/^\d+$/.test(stepStr)) return null
      step = Number(stepStr)
      if (step <= 0) return null
    }
    let start = min, end = max
    if (range === '*') {
      // keep full range
    } else if (range.includes('-')) {
      const [a, b, rest] = range.split('-')
      if (rest !== undefined || !/^\d+$/.test(a) || !/^\d+$/.test(b)) return null
      start = Number(a); end = Number(b)
      if (start < min || end > max || start > end) return null
    } else {
      if (!/^\d+$/.test(range)) return null
      start = Number(range)
      if (start < min || start > max) return null
      end = stepStr !== undefined ? max : start
    }
    for (let v = start; v <= end; v += step) out.add(wrapZero && v === 7 ? 0 : v)
  }
  return out.size ? out : null
}

function parseCronFields(expr?: string): CronSets | null {
  const parts = (expr || '').trim().split(/\s+/).filter(Boolean)
  if (parts.length !== 5) return null
  const min = parseCronField(parts[0], 0, 59)
  const hour = parseCronField(parts[1], 0, 23)
  const dom = parseCronField(parts[2], 1, 31)
  const mon = parseCronField(parts[3], 1, 12)
  const dow = parseCronField(parts[4], 0, 7, true)
  if (!min || !hour || !dom || !mon || !dow) return null
  return {min, hour, dom, mon, dow, domWild: parts[2] === '*', dowWild: parts[4] === '*'}
}

export type ScheduleSpec =
  | {mode: 'interval'; unit: 'minute' | 'hour'; every: number; minute: number}
  | {mode: 'daily'; hour: number; minute: number}
  | {mode: 'weekly'; days: number[]; hour: number; minute: number}
  | {mode: 'monthly'; day: number; hour: number; minute: number}
  | {mode: 'custom'; raw: string}

const intRe = /^\d+$/

export function parseSchedule(expr?: string): ScheduleSpec {
  const raw = (expr || '').trim()
  const parts = raw.split(/\s+/).filter(Boolean)
  if (parts.length !== 5 || !isValidCron(raw)) return {mode: 'custom', raw}
  const [m, h, dom, mon, dow] = parts
  if (mon !== '*') return {mode: 'custom', raw}

  // Every N minutes: */N * * * *
  if (h === '*' && dom === '*' && dow === '*') {
    if (m === '*') return {mode: 'interval', unit: 'minute', every: 1, minute: 0}
    const step = /^\*\/(\d+)$/.exec(m)
    if (step) {
      const every = Number(step[1])
      if (every >= 1 && every <= 59) return {mode: 'interval', unit: 'minute', every, minute: 0}
    }
    if (intRe.test(m)) return {mode: 'interval', unit: 'hour', every: 1, minute: Number(m)}
    return {mode: 'custom', raw}
  }

  // Every N hours: M */N * * *
  if (intRe.test(m) && dom === '*' && dow === '*') {
    const hStep = /^\*\/(\d+)$/.exec(h)
    if (hStep) {
      const every = Number(hStep[1])
      if (every >= 1 && every <= 23) return {mode: 'interval', unit: 'hour', every, minute: Number(m)}
    }
  }

  if (!intRe.test(m) || !intRe.test(h)) return {mode: 'custom', raw}
  const minute = Number(m), hour = Number(h)

  // Daily: M H * * *
  if (dom === '*' && dow === '*') return {mode: 'daily', hour, minute}

  // Weekly: M H * * DOW
  if (dom === '*' && dow !== '*') {
    const set = parseCronField(dow, 0, 7, true)
    if (set && set.size > 0 && set.size < 7) {
      const order = [1, 2, 3, 4, 5, 6, 0]
      return {mode: 'weekly', days: order.filter(d => set.has(d)), hour, minute}
    }
    if (set && set.size === 7) return {mode: 'daily', hour, minute}
  }

  // Monthly: M H D * *
  if (intRe.test(dom) && dow === '*') return {mode: 'monthly', day: Number(dom), hour, minute}

  return {mode: 'custom', raw}
}

export function buildCron(spec: ScheduleSpec): string {
  if (spec.mode === 'custom') return spec.raw.trim()
  if (spec.mode === 'interval') {
    if (spec.unit === 'minute') {
      const every = Math.max(1, Math.min(59, Math.round(spec.every) || 15))
      return every === 1 ? '* * * * *' : `*/${every} * * * *`
    }
    const every = Math.max(1, Math.min(23, Math.round(spec.every) || 1))
    const minute = Math.max(0, Math.min(59, Math.round(spec.minute) || 0))
    return every === 1 ? `${minute} * * * *` : `${minute} */${every} * * *`
  }
  const minute = Math.max(0, Math.min(59, Math.round(spec.minute) || 0))
  const hour = Math.max(0, Math.min(23, Math.round(spec.hour) || 0))
  if (spec.mode === 'daily') return `${minute} ${hour} * * *`
  if (spec.mode === 'monthly') {
    const day = Math.max(1, Math.min(31, Math.round(spec.day) || 1))
    return `${minute} ${hour} ${day} * *`
  }
  const uniq = [...new Set(spec.days.map(d => (d === 7 ? 0 : d)).filter(d => d >= 0 && d <= 6))]
  if (!uniq.length || uniq.length === 7) return `${minute} ${hour} * * *`
  const sorted = [...uniq].sort((a, b) => a - b)
  // Compact contiguous numeric runs (e.g. 1,2,3,4,5 -> 1-5) for clean YAML.
  const runs: string[] = []
  let start = sorted[0], prev = sorted[0]
  for (let i = 1; i <= sorted.length; i++) {
    const cur = sorted[i]
    if (cur === prev + 1) { prev = cur; continue }
    runs.push(prev - start >= 2 ? `${start}-${prev}` : prev > start ? `${start},${prev}` : `${start}`)
    start = cur; prev = cur
  }
  return `${minute} ${hour} * * ${runs.join(',')}`
}

const pad2 = (n: number) => String(n).padStart(2, '0')
const weekdayShort = (d: number) => [tr('日'), tr('一'), tr('二'), tr('三'), tr('四'), tr('五'), tr('六')][d] || ''

export function describeCron(expr?: string): string {
  const raw = (expr || '').trim()
  if (!raw) return tr('设置定时')
  const spec = parseSchedule(raw)
  if (spec.mode === 'custom') return raw
  if (spec.mode === 'interval') {
    if (spec.unit === 'minute') return spec.every === 1 ? tr('每分钟') : tr('每 {0} 分钟', spec.every)
    const base = spec.every === 1 ? tr('每小时') : tr('每 {0} 小时', spec.every)
    return spec.minute > 0 ? tr('{0}（:{1}）', base, pad2(spec.minute)) : base
  }
  const hhmm = `${pad2(spec.hour)}:${pad2(spec.minute)}`
  if (spec.mode === 'daily') return tr('每天 {0}', hhmm)
  if (spec.mode === 'monthly') return tr('每月 {0} 日 {1}', spec.day, hhmm)
  const key = [...spec.days].sort((a, b) => a - b).join(',')
  if (key === '1,2,3,4,5') return tr('工作日 {0}', hhmm)
  if (key === '0,6') return tr('周末 {0}', hhmm)
  const names = spec.days.map(weekdayShort).join(tr('、'))
  return tr('每周{0} {1}', names, hhmm)
}

export function nextCronRuns(expr?: string, count = 3, from = new Date()): Date[] {
  const parsed = parseCronFields(expr)
  if (!parsed || count <= 0) return []
  const out: Date[] = []
  const cur = new Date(from.getFullYear(), from.getMonth(), from.getDate(), from.getHours(), from.getMinutes() + 1, 0, 0)
  const limit = new Date(cur.getTime()); limit.setFullYear(limit.getFullYear() + 2)
  while (out.length < count && cur < limit) {
    if (!parsed.mon.has(cur.getMonth() + 1)) { cur.setMonth(cur.getMonth() + 1, 1); cur.setHours(0, 0, 0, 0); continue }
    const domMatch = parsed.dom.has(cur.getDate()), dowMatch = parsed.dow.has(cur.getDay())
    const dayOk = (!parsed.domWild && !parsed.dowWild) ? (domMatch || dowMatch) : (domMatch && dowMatch)
    if (!dayOk) { cur.setDate(cur.getDate() + 1); cur.setHours(0, 0, 0, 0); continue }
    if (!parsed.hour.has(cur.getHours())) { cur.setHours(cur.getHours() + 1, 0, 0, 0); continue }
    if (!parsed.min.has(cur.getMinutes())) { cur.setMinutes(cur.getMinutes() + 1, 0, 0); continue }
    out.push(new Date(cur.getTime()))
    cur.setMinutes(cur.getMinutes() + 1, 0, 0)
  }
  return out
}
export const start = (r: Flow) => r.guard ? 'guard' : 'trigger'
export function freshID(prefix: string, existing: string[]) {
  let n = 1
  while (existing.includes(prefix + '-' + n)) n++
  return prefix + '-' + n
}

// Each input has one prerequisite. Reconnecting it replaces the old wire.
export function connect(r: Flow, from: string, to: string): WorkflowEdge[] | null {
  if (!ids(r).includes(from) || !ids(r).includes(to) || to === 'trigger' || (r.guard && (from === 'trigger') !== (to === 'guard'))) return null
  const parents = new Map(r.ui.edges.map(e => [e.to, e.from]))
  const seen = new Set([to])
  for (let p: string | undefined = from; p; p = parents.get(p)) {
    if (seen.has(p)) return null
    seen.add(p)
  }
  return [...r.ui.edges.filter(e => e.to !== to), {from, to}]
}

// Action IDs can also be Object.prototype names. Keep copies prototype-free.
export function copyPositions(...sources: Positions[]): Positions {
  return Object.assign(Object.create(null), ...sources)
}

export function layout(r: Flow): Positions {
  const positions = copyPositions(), placed = new Set<string>()
  const children = new Map<string, string[]>()
  for (const {from, to} of r.ui.edges) {
    if (!children.has(from)) children.set(from, [])
    children.get(from)!.push(to)
  }
  let row = 0
  function place(id: string, depth: number) {
    if (placed.has(id)) return
    placed.add(id)
    const top = row
    for (const child of children.get(id) || []) place(child, depth + 1)
    if (row === top) row++
    positions[id] = {x: 36 + depth * (nodeWidth + 70), y: 40 + ((top + row - 1) / 2) * (nodeHeight + 42)}
  }
  for (const id of ids(r)) place(id, 0)
  return positions
}

// Preserve manually arranged nodes when a new block is added. Insert a
// condition between the trigger and its children without stacking the cards.
export function placeBlock(flow: Flow, id: string, point?: Position): Positions {
  if (point) return copyPositions(flow.ui.positions, {[id]: point})
  const positions = copyPositions(flow.ui.positions)
  const parent = flow.ui.edges.find(e => e.to === id)?.from
  const origin = parent && positions[parent]
  const step = nodeWidth + 70
  const pos = origin ? {x: origin.x + step, y: origin.y} : {x: 36, y: 40}
  if (id === 'guard' && origin) {
    for (const [key, p] of Object.entries(positions)) if (p.x > origin.x) positions[key] = {...p, x: p.x + step}
  }
  while (Object.values(positions).some(p => Math.abs(p.x - pos.x) < nodeWidth + 16 && Math.abs(p.y - pos.y) < nodeHeight + 16)) pos.y += nodeHeight + 42
  positions[id] = pos
  return positions
}

const actionID = (a: WorkflowAction, i: number) => a.id || 'action-' + (i + 1)

export function toFlow(raw: WorkflowRule): Flow {
  const actions = raw.actions.map((a, i) => ({...a, id: actionID(a, i)}))
  const edges = raw.ui?.edges ?? [
    ...(raw.guard ? [{from: 'trigger', to: 'guard'}] : []),
    ...actions.map(a => ({from: raw.guard ? 'guard' : 'trigger', to: a.id})),
  ]
  const rule = {...raw, actions, ui: {edges, positions: {}}}
  rule.ui.positions = Object.assign(layout(rule), raw.ui?.positions)
  return rule
}

export function removeNode(r: Flow, id: string): Flow {
  const positions = copyPositions(r.ui.positions)
  delete positions[id]
  const edges = r.ui.edges.filter(e => e.to !== id && (id === 'guard' || e.from !== id))
    .map(e => id === 'guard' && e.from === 'guard' ? {...e, from: 'trigger'} : e)
  return {...r, ...(id === 'trigger' && {trigger: {entity: ''}}), ...(id === 'guard' && {guard: undefined}),
    actions: r.actions.filter(a => a.id !== id), ui: {edges, positions}}
}

export function readDraft(source: string): Draft {
  const yaml = parseDocument(source, {stringKeys: true})
  if (yaml.errors.length) throw yaml.errors[0]
  const options = {maxAliasCount: 30}
  const doc = yaml.toJS(options)
  const invalid = () => Error(tr('请检查工作流的 ID、触发器、动作和连线'))
  const isObject = (value: unknown): value is Record<string, unknown> =>
    value !== null && typeof value === 'object' && Object.getPrototypeOf(value) === Object.prototype
  const stringFields = (value: unknown, nested: string[] = []) => isObject(value)
    && Object.entries(value).every(([key, v]) => nested.includes(key) || typeof v === 'string')
  if (!Array.isArray(doc?.workflows)) throw Error(tr('请提供 workflows 列表'))
  if (doc.max_depth !== undefined && !Number.isInteger(doc.max_depth)) throw invalid()
  // Go reads text fields from the original scalar, including leading zeroes and
  // integers beyond JS precision. Resolve the same YAML tree both ways because
  // an anchor can supply both a text field and a typed flag or position.
  visit(yaml, {Scalar(_, node) {
    if (typeof node.value === 'number' || typeof node.value === 'boolean') node.value = node.source ?? String(node.value)
  }})
  const {workflows} = yaml.toJS(options)
  for (const [index, r] of workflows.entries()) {
    const typed = doc.workflows[index]
    if (r?.enabled !== undefined) r.enabled = typed.enabled
    if (r?.ui?.positions !== undefined) r.ui.positions = typed.ui.positions
    if (!stringFields(r, ['enabled', 'trigger', 'actions', 'guard', 'record', 'ui']) || !stringFields(r.trigger)
      || (r.guard !== undefined && !stringFields(r.guard)) || (r.record !== undefined && !stringFields(r.record))
      || (r.enabled !== undefined && typeof r.enabled !== 'boolean')
      || typeof r.id !== 'string'
      || (r.trigger?.type === 'schedule' ? typeof r.trigger?.cron !== 'string' : typeof r.trigger?.entity !== 'string')
      || !Array.isArray(r.actions)
      || (r.ui !== undefined && !isObject(r.ui)) || (r.ui?.positions !== undefined && !isObject(r.ui.positions))
      || Object.values(r.ui?.positions ?? {}).some(p => !Number.isFinite((p as Position)?.x) || !Number.isFinite((p as Position)?.y))
      || (r.ui?.edges != null && (!Array.isArray(r.ui.edges) || r.ui.edges.some((e: WorkflowEdge) => !stringFields(e) || !e.from || !e.to)))) {
      throw invalid()
    }
    const seen = new Set(['trigger', 'guard'])
    for (const [i, a] of r.actions.entries()) {
      if (!stringFields(a, ['properties']) || !actionTypes.includes(a.type)
        || (a.properties !== undefined && !stringFields(a.properties))) throw invalid()
      const id = actionID(a, i)
      if (seen.has(id)) throw invalid()
      seen.add(id)
    }
  }
  return {...doc, workflows: workflows.map(toFlow)}
}
export const writeDraft = (draft: Draft) => stringify(draft, {lineWidth: 0})

export function setScheduleEnabled(source: string, workflowId: string, enabled: boolean): string {
  const doc = parseDocument(source)
  if (doc.errors.length) throw doc.errors[0]
  const rules = doc.get('workflows', true)
  const resolve = (node: unknown) => isAlias(node) ? node.resolve(doc) : node
  const index = isSeq(rules) ? rules.items.findIndex(rule => {
    if (!isMap(rule)) return false
    const id = resolve(rule.get('id', true))
    // Plain IDs such as 007 and integers beyond Number.MAX_SAFE_INTEGER must match literally.
    if (!isScalar(id) || (id.source ?? String(id.value)) !== workflowId) return false
    const trigger = resolve(rule.get('trigger', true))
    const type = isMap(trigger) && resolve(trigger.get('type', true))
    return isScalar(type) && type.value === 'schedule'
  }) : -1
  const rule = doc.getIn(['workflows', index], true)
  if (index < 0 || !isMap(rule) || !rule.range) throw Error(tr('找不到该定时计划，请刷新后重试'))
  const field = rule.get('enabled', true)
  const invalid = () => Error(tr('请检查工作流的 ID、触发器、动作和连线'))
  // Replacing an alias is local. Changing the definition of a shared anchor is not.
  if (rule.anchor || (isScalar(field) && field.anchor)) {
    visit(doc, {Alias(_, alias) {
      const target = alias.resolve(doc)
      if (target && (target === rule || target === field)) throw Error(tr('该计划定义了共享锚点，请先在 YAML 中解除引用'))
    }})
  }
  let [start, end] = rule.range
  let replacement = String(enabled)
  if (field !== undefined) {
    if ((!isScalar(field) && !isAlias(field)) || !field.range) throw invalid()
    start = field.range[0]
    end = field.range[1]
    if (start === end) {
      if (source[start - 1] === ':') replacement = ' ' + replacement
      if (source[start] === '#') replacement += ' '
    } else if (isScalar(field) && (field.type === 'BLOCK_LITERAL' || field.type === 'BLOCK_FOLDED')) {
      // A block scalar's range includes its header comment and final line break.
      const block = source.slice(start, end)
      replacement += block.match(/^[^\r\n#]*?([ \t]+#[^\r\n]*)/)?.[1] ?? ''
      replacement += block.match(/(?:\r?\n)+$/)?.[0] ?? ''
    }
  } else if (rule.flow) {
    start++ // Just inside the opening brace, even if there is a trailing comma.
    end = start
    replacement = 'enabled: ' + replacement + ', '
  } else {
    const newline = source.includes('\r\n') ? '\r\n' : '\n'
    const indent = ' '.repeat(start - source.lastIndexOf('\n', start - 1) - 1)
    start = end
    const line = indent + 'enabled: ' + replacement
    replacement = source[end - 1] === '\n' ? line + newline : newline + line
  }
  const yaml = source.slice(0, start) + replacement + source.slice(end)
  const updated = parseDocument(yaml)
  if (updated.errors.length) throw updated.errors[0]
  if (updated.getIn(['workflows', index, 'enabled']) !== enabled) throw invalid()
  return yaml
}

export function fitView(positions: Positions, width: number, height: number) {
  const points = Object.values(positions)
  if (!points.length) return {x: 0, y: 0, zoom: 1}
  const xs = points.map(p => p.x), ys = points.map(p => p.y), x = Math.min(...xs), y = Math.min(...ys)
  const w = Math.max(...xs) + nodeWidth - x, h = Math.max(...ys) + nodeHeight - y
  const zoom = Math.max(0.1, Math.min(1, (width - 88) / w, (height - 148) / h))
  return {x: (width - w * zoom) / 2 - x * zoom, y: (height - h * zoom) / 2 - y * zoom, zoom}
}

export function nodeIssues(r: Flow): Record<string, string[]> {
  const issues: Record<string, string[]> = Object.create(null)
  const add = (id: string, msg: string) => { (issues[id] ??= []).push(msg) }
  const all = ids(r)
  if (!all.length) return issues
  const children = new Map<string, string[]>()
  for (const e of r.ui.edges) {
    if (!children.has(e.from)) children.set(e.from, [])
    children.get(e.from)!.push(e.to)
  }
  const reachable = new Set<string>()
  if (hasTrigger(r)) {
    const queue = ['trigger']
    while (queue.length) {
      const cur = queue.shift()!
      if (reachable.has(cur)) continue
      reachable.add(cur)
      for (const next of children.get(cur) || []) queue.push(next)
    }
  }
  if (r.trigger.type === 'schedule' && !isValidCron(r.trigger.cron)) {
    add('trigger', tr('请输入有效的 5 段 Cron 表达式'))
  }
  for (const id of all) {
    if (id !== 'trigger' && !reachable.has(id)) add(id, tr('尚未连接到触发流程'))
  }
  if (r.guard) {
    if ((r.guard.type === 'all_siblings' || r.guard.type === 'all_related') && !r.guard.relation) {
      add('guard', tr('请选择检查关系'))
    }
    if (!r.guard.value?.trim()) add('guard', tr('请填写匹配值'))
  }
  for (const a of r.actions) {
    if (r.trigger.type === 'schedule' && (a.type === 'scaffold' || a.type === 'set_property')) {
      add(a.id, tr('定时触发仅支持智能体提示或命令钩子'))
    }
    if (a.type === 'scaffold' && (!a.entity || !a.relation)) add(a.id, tr('请选择实体和关系'))
    else if (a.type === 'set_property' && (!a.field || !a.value)) add(a.id, tr('请填写属性名和新值'))
    else if (a.type === 'agent_prompt') {
      if (!a.prompt?.trim()) add(a.id, tr('请输入提示内容'))
      if (!validModelId(a.model ?? '')) add(a.id, tr('请输入有效的模型 ID'))
      if ((a.machine?.trim() || a.model || a.cwd?.trim()) && !a.agent?.trim()) add(a.id, tr('配置机器、模型或目录时需指定智能体'))
    }
    else if (a.type === 'exec' && !a.command?.trim()) add(a.id, tr('请输入命令路径'))
  }
  return issues
}

export function duplicateFlow(r: Flow, existingIDs: string[]): Flow {
  const base = r.id.replace(/-\d+$/, '') || 'workflow'
  const id = freshID(base, existingIDs)
  return {
    ...r,
    id,
    name: r.name ? tr('{0} 副本', r.name) : id,
    trigger: {...r.trigger},
    guard: r.guard ? {...r.guard} : undefined,
    record: r.record ? {...r.record} : undefined,
    actions: r.actions.map(a => ({...a, properties: a.properties ? {...a.properties} : undefined})),
    ui: {
      edges: r.ui.edges.map(e => ({...e})),
      positions: copyPositions(Object.fromEntries(Object.entries(r.ui.positions).map(([k, p]) => [k, {...p}]))),
    },
  }
}

export interface WindowFrame { x: number; y: number; w: number; h: number }
export type ResizeEdge = 'n' | 's' | 'e' | 'w' | 'ne' | 'nw' | 'se' | 'sw'
export const minWindowWidth = 480, minWindowHeight = 360

export function defaultWindowFrame(vw: number, vh: number, rightInset = 0): WindowFrame {
  const pad = 12
  const availW = Math.max(320, vw - rightInset)
  const w = Math.min(1240, Math.max(Math.min(minWindowWidth, availW - pad * 2), availW - (rightInset > 0 ? pad * 2 : 80)))
  const h = Math.min(820, Math.max(Math.min(minWindowHeight, vh - pad * 2), vh - 88))
  const x = rightInset > 0
    ? Math.max(pad, Math.round((availW - w) / 2))
    : Math.max(pad, Math.round((vw - w) / 2))
  const y = Math.max(pad, Math.round((vh - h) / 2))
  return {x, y, w: Math.round(w), h: Math.round(h)}
}

export function clampWindowFrame(frame: WindowFrame, vw: number, vh: number): WindowFrame {
  const pad = 8
  const maxW = Math.max(300, vw - pad * 2)
  const maxH = Math.max(260, vh - pad * 2)
  const w = Math.round(Math.min(maxW, Math.max(Math.min(minWindowWidth, maxW), frame.w)))
  const h = Math.round(Math.min(maxH, Math.max(Math.min(minWindowHeight, maxH), frame.h)))
  const x = Math.round(Math.max(pad, Math.min(vw - w - pad, frame.x)))
  const y = Math.round(Math.max(pad, Math.min(vh - h - pad, frame.y)))
  return {x, y, w, h}
}

export function dragWindowFrame(base: WindowFrame, dx: number, dy: number, vw: number, vh: number): WindowFrame {
  const minVisibleX = Math.min(160, base.w)
  const x = Math.round(Math.max(minVisibleX - base.w, Math.min(vw - minVisibleX, base.x + dx)))
  const y = Math.round(Math.max(6, Math.min(vh - 52, base.y + dy)))
  return {...base, x, y}
}

export function resizeWindowFrame(base: WindowFrame, edge: ResizeEdge, dx: number, dy: number, vw: number, vh: number): WindowFrame {
  const pad = 8
  const minW = Math.min(minWindowWidth, vw - pad * 2)
  const minH = Math.min(minWindowHeight, vh - pad * 2)
  let left = base.x, right = base.x + base.w, top = base.y, bottom = base.y + base.h
  if (edge.includes('w')) left = Math.max(pad, Math.min(right - minW, base.x + dx))
  if (edge.includes('e')) right = Math.min(vw - pad, Math.max(left + minW, base.x + base.w + dx))
  if (edge.includes('n')) top = Math.max(pad, Math.min(bottom - minH, base.y + dy))
  if (edge.includes('s')) bottom = Math.min(vh - pad, Math.max(top + minH, base.y + base.h + dy))
  return {x: Math.round(left), y: Math.round(top), w: Math.round(right - left), h: Math.round(bottom - top)}
}

export function formatUpcomingRun(iso?: string, now = new Date()): {clock: string; relative: string} | null {
  if (!iso) return null
  const target = new Date(iso)
  if (Number.isNaN(target.getTime())) return null
  const pad = (n: number) => String(n).padStart(2, '0')
  const hhmm = `${pad(target.getHours())}:${pad(target.getMinutes())}`
  const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  const dayDiff = Math.round((startOfDay(target) - startOfDay(now)) / 86400000)
  const day = dayDiff === 0 ? tr('今天') : dayDiff === 1 ? tr('明天') : `${pad(target.getMonth() + 1)}-${pad(target.getDate())}`
  const mins = Math.max(0, Math.round((target.getTime() - now.getTime()) / 60000))
  const relative = mins <= 1 ? tr('即将执行')
    : mins < 60 ? tr('{0} 分钟后', mins)
    : mins < 1440 ? (mins % 60 === 0 ? tr('{0} 小时后', Math.floor(mins / 60)) : tr('{0} 小时 {1} 分后', Math.floor(mins / 60), mins % 60))
    : tr('{0} 天后', Math.round(mins / 1440))
  return {clock: `${day} ${hhmm}`, relative}
}

export interface AgentTraceNode {
  id: string
  kind: 'thought' | 'command' | 'file' | 'mcp' | 'tool' | 'approval' | 'result'
  title: string
  meta?: string
  detail?: string
  children?: string[]
}

const isRuleLine = (s: string) => {
  const t = s.trim()
  return t.length >= 6 && /^[─━═-]+$/.test(t)
}

const isFooterChrome = (s: string) => {
  const t = s.trim()
  if (!t) return true
  if (isRuleLine(t)) return true
  if (t === '>' || t === '›' || t === '❯' || t === '?') return true
  if (/^\?\s*for shortcuts/i.test(t)) return true
  if (/^esc to cancel/i.test(t)) return true
  if (/↑\/↓\s*Navigate/i.test(t)) return true
  if (/^Gemini\s+\d+.*·\s*(low|medium|high|max)/i.test(t)) return true
  return false
}

const stepStartRe = /^([○●◉]|[\u2800-\u28ff])\s+/
const cliBannerRe = /^[\s│┃║|>\u2580-\u259f]*(?:Antigravity CLI|Claude Code|(?:OpenAI )?Codex)(?:\s+\(?v?\d[\w.-]*\)?)?\s*[│┃║|]?$/i
const agentMarkerRe = /^(?:○\s*Thought\b|●\s*(?:Ran|Explored|Called|Read|Edited|Updated|Created|Wrote|Deleted|Searched|Used|Found|Checked|Listed)\b|Requesting permission for:|Do you trust the contents of this project|[\u2800-\u28ff]\s*\d+\/\d+\s*steps)/i

function splitParenthesized(text: string): {head: string; inner: string} {
  const cleaned = text.replace(/\s*\(ctrl\+o to expand\)\s*$/i, '').trim()
  const open = cleaned.indexOf('(')
  const close = cleaned.lastIndexOf(')')
  if (open > 0 && close > open) {
    return {head: cleaned.slice(0, open).trim(), inner: cleaned.slice(open + 1, close).trim()}
  }
  return {head: cleaned, inner: ''}
}

export function parseAgentTrace(output?: string, prompt?: string): AgentTraceNode[] {
  const raw = (output || '').trim()
  if (!raw) return []

  const allLines = raw.split(/\r?\n/)

  // 1. Trim trailing TUI chrome (status bar, input prompt, dividers)
  let end = allLines.length
  while (end > 0 && isFooterChrome(allLines[end - 1])) end--
  // Collapsed timing rows can occur between the tool list and the report.
  const bodyLines = allLines.slice(0, end).map(line =>
    /^\s*[▸▹▾▶]\s*Thought for \d[^,]*,\s*[\d.,]+[km]?\s+tokens?\s*$/i.test(line) ? '' : line)

  // 2. Skip CLI ASCII banner & echoed user prompt.
  let start = bodyLines.findIndex(l => agentMarkerRe.test(l.trim()))
  if (start < 0) {
    const logoIdx = bodyLines.findIndex(l => cliBannerRe.test(l))
    if (logoIdx >= 0) {
      const ruleAfterLogo = bodyLines.findIndex((l, i) => i > logoIdx && (isRuleLine(l) || /^\s*[╰└]─+[╯┘]\s*$/.test(l)))
      if (ruleAfterLogo >= 0) start = ruleAfterLogo + 1
      else return []
    }
    if (start < 0) start = 0

    // Strip echoed prompt block (when agent is booting or replied without tool markers).
    const promptLines = (prompt || '').split(/\r?\n/).map(l => l.trim()).filter(Boolean)
    const firstPrompt = promptLines[0]?.slice(0, 28) || ''
    const echoIdx = bodyLines.findIndex((l, i) => i >= start && /^[>›❯]\s+/.test(l.trim()) && (!firstPrompt || l.includes(firstPrompt)))
    if (echoIdx >= 0) {
      // Advance past every line that belongs to the echoed prompt (wrapped or verbatim).
      const promptCorpus = (prompt || '').replace(/\s+/g, '')
      let cur = echoIdx + 1
      while (cur < bodyLines.length) {
        const t = bodyLines[cur].trim()
        if (!t) { cur++; continue }
        const compact = t.replace(/\s+/g, '')
        if (compact.length >= 4 && promptCorpus.includes(compact)) {
          cur++
          continue
        }
        // Check if this wrapped line is a prefix/fragment of a prompt line
        const isEchoedFrag = promptLines.some(pl => pl.includes(t) || t.includes(pl.slice(0, 24)))
        if (isEchoedFrag) {
          cur++
          continue
        }
        break
      }
      start = cur
    }
  }

  const lines = bodyLines.slice(start)
  if (!lines.some(l => l.trim() && !isRuleLine(l))) return []
  const nodes: AgentTraceNode[] = []
  const nextId = () => `n${nodes.length + 1}`

  // Detect trailing approval prompt block so it shows as an approval leaf node
  const approvalStart = lines.findIndex(l => /^(Requesting permission for:|Do you trust the contents of this project)/i.test(l.trim()))
  const mainLines = approvalStart >= 0 ? lines.slice(0, approvalStart) : lines

  // 3. Parse consecutive step markers (○ Thought ..., ● Ran ..., ● Explored ..., ● Called ...)
  let idx = 0
  while (idx < mainLines.length) {
    const trimmed = mainLines[idx].trim()
    if (!trimmed || isRuleLine(trimmed)) { idx++; continue }
    if (!stepStartRe.test(trimmed)) break

    // Collect wrapped continuation lines belonging to this marker (until blank line or next marker)
    const parts = [trimmed]
    idx++
    while (idx < mainLines.length) {
      const next = mainLines[idx].trim()
      if (!next || isRuleLine(next) || stepStartRe.test(next)) break
      parts.push(next)
      idx++
    }
    const joined = parts.join(' ')
    const isSpinner = /^[\u2800-\u28ff]\s+/.test(joined)
    const noBullet = joined.replace(stepStartRe, '').trim()
    const {head, inner} = splitParenthesized(noBullet)

    if (isSpinner) {
      const stepsSpinner = /^(\d+\/\d+\s+steps?)\s*·\s*(.+)$/i.exec(noBullet)
      if (stepsSpinner) {
        nodes.push({
          id: nextId(),
          kind: 'command',
          title: tr('执行步骤'),
          meta: stepsSpinner[1],
          detail: stepsSpinner[2].trim(),
        })
        continue
      }
      const durTail = /\s+(\d+(?:\.\d+)?s)$/.exec(noBullet)
      const dur = durTail?.[1]
      const thoughtText = durTail ? noBullet.slice(0, durTail.index).trim() : noBullet
      nodes.push({
        id: nextId(),
        kind: 'thought',
        title: tr('思考中'),
        meta: dur,
        detail: thoughtText || undefined,
      })
      continue
    }

    const thoughtMatch = /^Thought\s+for\s+([^\s(]+)/i.exec(head)
    if (thoughtMatch) {
      nodes.push({
        id: nextId(),
        kind: 'thought',
        title: tr('思考'),
        meta: thoughtMatch[1],
        detail: inner || undefined,
      })
      continue
    }

    const ranMatch = /^Ran\s+(\d+)\s+commands?/i.exec(head)
    if (ranMatch) {
      const children = inner ? inner.split(/\s*·\s*/).map(s => s.trim()).filter(Boolean) : undefined
      nodes.push({
        id: nextId(),
        kind: 'command',
        title: tr('执行命令'),
        meta: tr('{0} 条', ranMatch[1]),
        children,
      })
      continue
    }

    const mcpMatch = /^Called\s+(\d+)\s+MCP\s+tools?/i.exec(head)
    if (mcpMatch) {
      const children = inner ? inner.split(/\s*·\s*/).map(s => s.trim()).filter(Boolean) : undefined
      nodes.push({
        id: nextId(),
        kind: 'mcp',
        title: tr('调用 MCP'),
        meta: children?.length === 1 ? children[0] : tr('{0} 个', mcpMatch[1]),
        children: children && children.length > 1 ? children : undefined,
      })
      continue
    }

    const fileMatch = /^(Explored|Read|Edited|Updated|Created|Wrote|Searched)\s+(.+)$/i.exec(head)
    if (fileMatch) {
      const children = inner ? inner.split(/\s*·\s*/).map(s => s.trim()).filter(Boolean) : undefined
      nodes.push({
        id: nextId(),
        kind: 'file',
        title: tr('文件操作'),
        meta: fileMatch[2],
        children,
      })
      continue
    }

    const children = inner && inner.includes('·') ? inner.split(/\s*·\s*/).map(s => s.trim()).filter(Boolean) : undefined
    nodes.push({
      id: nextId(),
      kind: 'tool',
      title: head,
      detail: children ? undefined : (inner || undefined),
      children,
    })
  }

  // 4. Remaining lines after the tool/thought steps are the final summary / output
  const restText = mainLines.slice(idx).join('\n').trim()
  if (restText) {
    // Strip leading "Command" header if immediately before approval
    const cleanedRest = approvalStart >= 0 ? restText.replace(/\n*Command\s*$/i, '').trim() : restText
    if (cleanedRest) {
      nodes.push({
        id: nextId(),
        kind: 'result',
        title: tr('执行结论'),
        detail: cleanedRest,
      })
    }
  }

  // 5. If approval prompt exists at tail, add an explicit approval node
  if (approvalStart >= 0) {
    const appr = parseApprovalPrompt(lines.slice(approvalStart).join('\n'))
    nodes.push({
      id: nextId(),
      kind: 'approval',
      title: appr.title,
      meta: appr.selected || undefined,
      detail: appr.subject || appr.question,
    })
  }

  return nodes
}

export const runLevels = ['ok', 'info', 'warning', 'error'] as const
export type RunLevel = typeof runLevels[number]
export const levelLabel = (level: RunLevel) => ({
  ok: tr('正常'), info: tr('提醒'), warning: tr('警告'), error: tr('异常'),
})[level]

export interface TraceOutcome {
  verdict: RunLevel | 'running' | 'blocked' | 'paused'
  badge: string
  headline: string
  highlights: string[]
  stepsCount: number
}

const cleanInlineMarkdown = (s: string) => s
  .replace(/\[([^\]]+)\]\((https?:\/\/[^)]+)\)/g, '$1')
  .replace(/https?:\/\/github\.com\/([^/\s]+)\/([^/\s]+)\/pull\/(\d+)/g, '$2#$3')
  .replace(/https?:\/\/\S+/g, '')
  .replace(/\*\*(.+?)\*\*/g, '$1')
  .replace(/`([^`]+)`/g, '$1')
  .replace(/\s+/g, ' ')
  .trim()

const conclusionRe = /^(?:结论|总结|结果|Summary|Conclusion|Result)\s*[:：]\s*(.+)$/i
// Score each finding independently. "无失败 CI，但有阻塞" still needs a warning.
export function findingLevel(line: string): RunLevel {
  const text = cleanInlineMarkdown(line)
    .replace(/(?:没有|未发现|未检测到|不存在|不需要|无需|无|未|(?<!\d)0\s*(?:个|项|条)?)\s*(?:新增|任何|明显|出现|发生|发现|CI\s*)?\s*(?:失败|错误|异常|阻塞|警告|风险|提醒|需关注|待确认|待跟进|待处理|关注|跟进|处理)(?:\s*[和或及、]\s*(?:失败|错误|异常|阻塞|警告|风险|提醒))*/gi, '')
    .replace(/(?:失败|错误|异常|阻塞|警告|风险|提醒)\s*[:：]\s*0\b/g, '')
    .replace(/\b(?:no\s+action\s+required|(?:errors?|warnings?)\s*[:：]\s*0)\b/gi, '')
    .replace(/\b(?:no|not|without|zero|0)\s+(?:new\s+)?(?:(?:critical|fatal)\s+)?(?:failed|failures?|errors?|exceptions?|vulnerabilit(?:y|ies)|warnings?|blocked|blockers?|reminders?|alerts?)\b(?:\s+(?:or|and)\s+(?:errors?|warnings?|failures?|blockers?)\b)*/gi, '')
  if (/异常|严重错误|致命错误|\b(?:fatal|exception|critical)\b/i.test(text)) return 'error'
  if (/警告|阻塞|失败|错误|未同步|超时|冲突|风险|\b(?:unauthorized|failed|failures?|errors?|warnings?|blocked|blockers?|timeout)\b/i.test(text)) return 'warning'
  if (/提醒|需关注|待确认|待跟进|待处理|待合入|待验收|需要跟进|请复核|\b(?:reminders?|needs attention|action required)\b/i.test(text)) return 'info'
  return 'ok'
}

export function liveRun(r: Pick<WorkflowRecord, 'status' | 'terminal' | 'finished_at'>): boolean {
  return !r.finished_at && (r.status === 'running' || r.status === 'paused' || (r.status === 'blocked' && !!r.terminal))
}

// One trigger can start multiple workflows. Count each workflow execution
// once, even while several steps in the same run are live.
export function liveWorkflowRuns(records: WorkflowRecord[]) {
  const byRun = new Map<string, WorkflowRecord>()
  const priority = (r: WorkflowRecord) => r.status === 'blocked' ? 2 : r.status === 'running' ? 1 : 0
  for (const [i, record] of records.entries()) {
    if (!liveRun(record)) continue
    const key = JSON.stringify([record.causation_id || i, record.workflow_id])
    const prev = byRun.get(key)
    if (!prev || priority(record) >= priority(prev)) byRun.set(key, record)
  }
  return [...byRun.values()].sort((a, b) => priority(b) - priority(a) || b.time.localeCompare(a.time))
}

// Paused runs still need polling, but should never show a running pulse.
export function liveRunIndicator(records: WorkflowRecord[]) {
  const live = records.filter(liveRun)
  if (live.some(r => r.status === 'blocked')) return 'blocked'
  if (live.some(r => r.status === 'running')) return 'running'
  return live.length ? 'paused' : undefined
}

export function describeRun(trace: WorkflowTrace) {
  const records: WorkflowRecord[] = []
  function visit(span: TraceSpan) {
    records.push(span.record)
    span.children.forEach(visit)
  }
  trace.roots.forEach(visit)
  const {record, outcome} = primaryStep(records)
  const live = liveRun(record)
  const alert = !live && outcome.verdict !== 'ok'
  return {trace, records, main: record, outcome, alert, rank: outcome.verdict === 'blocked' ? 2 : live ? 1 : 0}
}

function primaryStep(records: WorkflowRecord[]) {
  // A live approval always takes precedence over reviewing an earlier step.
  const steps = records.map(record => ({record, outcome: extractTraceOutcome(record)}))
  return steps.find(s => s.outcome.verdict === 'blocked')
    ?? steps.find(s => liveRun(s.record))
    ?? steps.find(s => s.outcome.verdict === 'error')
    ?? steps.find(s => s.outcome.verdict === 'warning')
    ?? steps.find(s => s.outcome.verdict === 'info')
    ?? steps.find(s => s.record.action?.type === 'agent_prompt') ?? steps[0]
}

// In nested JSON a delimiter includes its leading escapes. Each literal backslash
// before a closing quote adds two delimiter widths, and an embedded quote adds one.
function quotedValueEnd(text: string, start: number, delimiter: string, limit = text.length) {
  const quote = delimiter.at(-1)!, width = delimiter.length
  let slashes = 0
  for (let i = start; i < limit; i++) {
    if (text[i] === quote && (slashes + 1) % (2 * width) === width) return i + 1
    slashes = text[i] === '\\' ? slashes + 1 : 0
  }
  return -1
}

// A sensitive field can contain arrays or objects, including in a JSON-encoded
// log line. Scan once, skipping strings at their own escape depth so brackets
// in a credential cannot end the container. Drop object contents, including
// potentially sensitive keys, and keep array nesting and element counts.
function redactContainer(text: string, start: number, quote: string) {
  const token = /(?:\s|\\+[rnt])+|\\*["']|[[\]{}:,]|[^,\]}]+/gy
  token.lastIndex = start
  let masked = '', arrays = 0, objects = 0
  for (let match; (match = token.exec(text));) {
    const part = match[0]
    if (/^\\*["']$/.test(part)) {
      const end = quotedValueEnd(text, token.lastIndex, part)
      if (end < 0) break
      token.lastIndex = end
      if (!objects) masked += part + '***' + part
    } else if (part === '{') {
      if (!objects) masked += '{}'
      objects++
    } else if (part === '}') {
      objects--
    } else if (!objects) {
      if (part === '[') arrays++
      if (part === ']') arrays--
      if (/^(?:[[\],]|\s|\\+[rnt])/.test(part)) masked += part
      else masked += quote ? quote + '***' + quote : '***'
    }
    if (!arrays && !objects) return {masked, end: token.lastIndex}
  }
  // A truncated value must never put the unscanned tail back in the report.
  return {masked: text[start] === '[' ? '[]' : '{}', end: text.length}
}

// A header can start a JSON string or follow an encoded newline/tab in one.
// A literal backslash before "n" is not a line break at that escaping depth.
function headerStringEnd(text: string, headerAt: number, start: number) {
  let prev = headerAt - 1
  while (text[prev] === ' ' || text[prev] === '\t') prev--
  let open = prev
  while (text[open - 1] === '\\') open--
  const width = text[prev] === '"' ? prev - open + 1 : /[rnt]/.test(text[prev] ?? '') ? prev - open : 0
  if (!width) return
  const boundary = /[\r\n]|\\+[rn]|\\*"/g
  boundary.lastIndex = start
  for (let match; (match = boundary.exec(text));) {
    const token = match[0]
    if (token === '\r' || token === '\n') return match.index
    const length = token.endsWith('"') ? token.length : token.length - 1
    if (length % (2 * width) === width) return match.index + length - width
  }
  return text.length
}

// Skip quoted auth parameters (e.g. Digest), but never search another line
// for a missing closing quote.
function headerValueEnd(text: string, start: number, quotedKey: boolean) {
  const lineBreak = /[\r\n]|\\+[rn]/g
  lineBreak.lastIndex = start
  const limit = lineBreak.exec(text)?.index ?? text.length
  const boundary = /[\r\n]|\\+[rn]|\\*["']|[}\]]|,(?=(?:\s|\\+[rnt])*\\*["'])/g
  boundary.lastIndex = start
  for (let match; (match = boundary.exec(text)) && match.index < limit;) {
    const delimiter = match[0]
    if (/^[,}\]]$/.test(delimiter)) {
      if (quotedKey) return match.index
      continue
    }
    if (!/(?:[= \t]|\\t)$/.test(text.slice(match.index - 2, match.index))) return match.index
    const end = quotedValueEnd(text, boundary.lastIndex, delimiter, limit)
    if ((end < 0 || (end < limit && !/[\s,;\\'"]/.test(text[end])))
      && /^[ \t]*(?:[,}\]]|$)/.test(text.slice(boundary.lastIndex, limit))) return match.index
    if (end < 0) return limit
    boundary.lastIndex = end
  }
  return limit
}

function redactCredentials(raw: string) {
  // After JSON escaping, the last character of a line break or tab is a word
  // character. Recognize that boundary at any level of escaping.
  const text = raw
    .replace(/(?:\b|(?<=\\+[rnt]))([a-z][a-z\d+.-]*:(?:\\*\/){2})[^\s/?#"]+@/gi, '$1***@')
    .replace(/(?:\b|(?<=\\+[rnt]))(?:gh[pousr]_|github_pat_|sk-)[\w-]{12,}/g, '***')
  const space = /(?:[ \t]|\\+t)*/.source
  const jsonSpace = /(?:\s|\\+[rnt])*/.source
  const separator = String.raw`(?:\\*["']${jsonSpace}[:=]${jsonSpace}|${space}[:=](?:${jsonSpace}(?=\[)|${space}))`
  const bearer = /Bearer(?:[ \t]|\\+t)+/.source
  const key = /(?:key|[\w-]*(?:token|password|secret|api[_-]?key)s?)/.source
  const prefixPattern = `((?:proxy-)?authorization)${separator}|${key}${separator}(?:${bearer})?|${bearer}`
  const credential = new RegExp(String.raw`(?:\b|(?<=\\+[rnt]))(${prefixPattern})(\\*["'])?`, 'gi')
  const primitive = /(?:true|false|null|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)(?=(?:\s|\\+[rnt])*[,}\]])/y
  const tokenEnd = /[\s,;]|\\+[rnt]|\\*["']/g
  let result = '', offset = 0
  for (let match; (match = credential.exec(text));) {
    const [, prefix, header, delimiter] = match
    result += text.slice(offset, match.index) + prefix
    const quote = prefix.match(/\\*["']/)?.[0] ?? ''
    primitive.lastIndex = credential.lastIndex
    const stringEnd = header && !quote ? headerStringEnd(text, match.index, match.index + prefix.length) : undefined
    if (stringEnd !== undefined) {
      result += '***'
      credential.lastIndex = stringEnd
    } else if (delimiter) {
      const start = credential.lastIndex
      const keepBearer = header && /^Bearer\s/i.test(text.slice(start, start + 7))
      result += delimiter + (keepBearer ? 'Bearer ***' : '***') + delimiter
      const lineBreak = /[\r\n]/g
      lineBreak.lastIndex = start
      const limit = header ? lineBreak.exec(text)?.index ?? text.length : text.length
      const end = quotedValueEnd(text, start, delimiter, limit)
      credential.lastIndex = end < 0 ? limit : end
    } else if (text[credential.lastIndex] === '[' || text[credential.lastIndex] === '{') {
      const {masked, end} = redactContainer(text, credential.lastIndex, quote)
      result += masked
      credential.lastIndex = end
    } else if (quote && primitive.test(text)) {
      result += quote + '***' + quote
      credential.lastIndex = primitive.lastIndex
    } else {
      result += header && quote ? quote + '***' + quote : '***'
      tokenEnd.lastIndex = credential.lastIndex
      credential.lastIndex = header ? headerValueEnd(text, credential.lastIndex, !!quote) : tokenEnd.exec(text)?.index ?? text.length
    }
    offset = credential.lastIndex
  }
  return result + text.slice(offset)
}

export function runFollowUpContext(name: string, records: WorkflowRecord[]) {
  const report = records.map(r => {
    const result = parseAgentTrace(r.output, r.action.prompt).find(n => n.kind === 'result')?.detail
    const header = [r.workflow_id, r.action.id || r.action.type, new Date(r.time).toLocaleString(), extractTraceOutcome(r).badge].filter(Boolean).join(' · ')
    const paths = new Set([r.path, r.target, r.note_path].filter(p => p && /\.md$/i.test(p)))
    return [header, ...paths, r.error, result].filter(Boolean).join('\n')
  }).join('\n\n')
  const text = redactCredentials([name, report].join('\n'))
  return text.length > 6000 ? text.slice(0, 3000) + '\n…\n' + text.slice(-2990) : text
}

export function latestRuns(records: WorkflowRecord[]) {
  const map = new Map<string, WorkflowRecord>()
  const groups = new Map<string, WorkflowRecord[]>()
  for (const record of records) {
    if (record.causation_id) {
      const group = groups.get(record.causation_id) ?? []
      group.push(record)
      groups.set(record.causation_id, group)
    }
    const prev = map.get(record.workflow_id)
    if (!prev || (liveRun(record) && !liveRun(prev)) ||
      (liveRun(record) === liveRun(prev) && Date.parse(record.time) >= Date.parse(prev.time))) {
      map.set(record.workflow_id, record)
    }
  }
  // A later successful step must not hide an earlier issue in the same run.
  for (const [workflowId, record] of map) {
    const group = groups.get(record.causation_id)
    if (!group || group.length < 2) continue
    const steps = group.filter(r => r.workflow_id === workflowId)
    if (steps.length > 1) map.set(workflowId, primaryStep(steps).record)
  }
  return map
}

export function extractTraceOutcome(record: Pick<WorkflowRecord, 'status' | 'output' | 'error' | 'terminal' | 'finished_at' | 'acknowledged'> & {action?: {prompt?: string}}): TraceOutcome {
  const nodes = parseAgentTrace(record.output, record.action?.prompt)
  const stepsCount = nodes.filter(n => n.kind !== 'result' && n.kind !== 'approval').length
  const live = liveRun(record)

  if (live && record.status === 'blocked') {
    const appr = parseApprovalPrompt(record.output)
    return {
      verdict: 'blocked',
      badge: tr('待审批'),
      headline: appr.subject ? `${appr.title}：${cleanInlineMarkdown(appr.subject)}` : appr.title,
      highlights: appr.selected ? [appr.selected] : [],
      stepsCount,
    }
  }
  if (live && record.status === 'paused') {
    return {verdict: 'paused', badge: tr('执行已暂停'), headline: tr('执行已暂停'), highlights: [], stepsCount}
  }
  if (live && record.status === 'running') {
    const lastStep = [...nodes].reverse().find(n => n.kind !== 'result')
    const headline = lastStep
      ? `${lastStep.title}${lastStep.meta ? ` · ${lastStep.meta}` : ''}`
      : tr('正在执行工作流…')
    return {verdict: 'running', badge: tr('执行中'), headline, highlights: [], stepsCount}
  }
  // Existing acknowledgements resolve the alert without rewriting the execution log.
  if (record.acknowledged) {
    return {verdict: 'ok', badge: levelLabel('ok'), headline: tr('本次问题已解决'), highlights: [], stepsCount}
  }
  if (record.status === 'planned') {
    return {verdict: 'info', badge: tr('仅预览'), headline: tr('预览模式，未执行实际动作'), highlights: [], stepsCount}
  }
  if (record.status === 'failed' || record.status === 'error' || record.status === 'blocked' || record.error) {
    return {
      verdict: 'error',
      badge: levelLabel('error'),
      headline: cleanInlineMarkdown(record.error || tr('执行未能完成，请查看详情')),
      highlights: [],
      stepsCount,
    }
  }
  if (record.status === 'hint') {
    return {verdict: 'info', badge: levelLabel('info'), headline: record.action?.prompt || tr('提示'), highlights: [], stepsCount}
  }
  if (record.status === 'stopped') {
    return {
      verdict: 'warning',
      badge: levelLabel('warning'),
      headline: tr('上次执行在完成前已停止，可查看已捕获的 Trace'),
      highlights: [],
      stepsCount,
    }
  }

  const resultNode = [...nodes].reverse().find(n => n.kind === 'result')
  const resultText = resultNode?.detail || ''
  const rawLines = resultText.split(/\r?\n/).map(l => l.trim()).filter(l => l && !isRuleLine(l) && !/^[│├┼─]+$/.test(l) && !/^\[\d+\]:\s/.test(l))

  let headline = ''
  const highlights: string[] = []
  let verdict: RunLevel = 'ok'

  for (const line of rawLines) {
    const level = findingLevel(line)
    if (runLevels.indexOf(level) > runLevels.indexOf(verdict)) verdict = level
    const m = conclusionRe.exec(line)
    if (m) {
      headline = cleanInlineMarkdown(m[1])
      continue
    }
    if (/^[•\-*]\s+/.test(line)) {
      const item = cleanInlineMarkdown(line.replace(/^[•\-*]\s+/, ''))
      if (item && highlights.length < 3) highlights.push(item)
    }
  }

  if (!headline) {
    const candidate = rawLines.find(l => !l.includes('│') && !/^\d+\.\s/.test(l) && cleanInlineMarkdown(l).length >= 6)
      || rawLines.find(l => !l.includes('│'))
      || ''
    headline = cleanInlineMarkdown(candidate.replace(/^[•\-*]\s+/, ''))
  }
  if (!headline) {
    headline = stepsCount > 0 ? tr('已完成全部 {0} 个执行步骤', stepsCount) : tr('工作流执行完成')
  }

  return {verdict, badge: levelLabel(verdict), headline, highlights, stepsCount}
}

export interface ApprovalSummary {
  kind: 'command' | 'trust' | 'permission'
  title: string
  subject: string
  question: string
  selected: string
  signature: string
}

export function parseApprovalPrompt(output?: string): ApprovalSummary {
  const raw = (output || '').trim()
  if (!raw) {
    return {kind: 'permission', title: tr('等待权限确认'), subject: '', question: tr('智能体正在等待人工确认'), selected: '', signature: 'empty'}
  }
  const lines = raw.split(/\r?\n/).map(l => l.trimEnd())
  const tail = lines.slice(-36)
  const nonEmpty = tail.map(l => l.trim()).filter(Boolean)

  // Detect currently highlighted choice (e.g. "> 1. Yes, run command" or "> Yes, I trust this folder")
  let selected = ''
  for (let i = nonEmpty.length - 1; i >= 0; i--) {
    const m = /^[>›❯]\s*(.+)$/.exec(nonEmpty[i])
    if (m && !m[1].startsWith('[定时巡检')) {
      selected = m[1].trim()
      break
    }
  }

  // Detect workspace trust prompt
  const trustIdx = tail.findIndex(l => /do you trust the contents of this project/i.test(l))
  if (trustIdx >= 0) {
    let dir = ''
    for (let i = trustIdx - 1; i >= Math.max(0, trustIdx - 5); i--) {
      const s = tail[i].trim()
      if (s && !/^accessing workspace/i.test(s) && !/^─+$/.test(s)) { dir = s; break }
    }
    return {
      kind: 'trust',
      title: tr('请求信任工作目录'),
      subject: dir,
      question: tr('确认信任此目录以允许读取、编辑和执行命令？'),
      selected,
      signature: `trust:${dir}:${selected}`,
    }
  }

  // Detect command / tool permission prompt ("Requesting permission for:" ... "Run this command?")
  const reqIdx = tail.findIndex(l => /requesting permission for:/i.test(l))
  if (reqIdx >= 0) {
    const cmdLines: string[] = []
    let question = ''
    for (let i = reqIdx + 1; i < tail.length; i++) {
      const s = tail[i].trim()
      if (!s) {
        if (cmdLines.length) break
        continue
      }
      if (/^(run this command|allow this|do you want|approve)/i.test(s) || /^[>›❯]?\s*1\.\s/.test(s)) {
        if (/^(run this command|allow this|do you want|approve)/i.test(s)) question = s
        break
      }
      cmdLines.push(s)
    }
    if (!question) {
      question = nonEmpty.find(l => /\?$/.test(l)) || tr('是否允许执行该命令？')
    }
    const subject = cmdLines.join('\n').trim()
    return {
      kind: 'command',
      title: tr('请求执行命令'),
      subject,
      question,
      selected,
      signature: `cmd:${subject.slice(0, 120)}:${selected}`,
    }
  }

  // Generic approval prompt fallback: find the last question line + preceding context
  let qIdx = -1
  for (let i = nonEmpty.length - 1; i >= 0; i--) {
    if (/[?？]$/.test(nonEmpty[i]) && !/↑\/↓|esc to cancel/i.test(nonEmpty[i])) {
      qIdx = i
      break
    }
  }
  const question = qIdx >= 0 ? nonEmpty[qIdx] : tr('智能体正在等待人工确认')
  const contextLines = nonEmpty
    .slice(Math.max(0, (qIdx >= 0 ? qIdx : nonEmpty.length) - 4), qIdx >= 0 ? qIdx : nonEmpty.length)
    .filter(l => !/^─+$/.test(l) && !/↑\/↓|esc to cancel|navigate/i.test(l))
  const subject = contextLines.join('\n').trim()
  return {
    kind: 'permission',
    title: tr('等待权限确认'),
    subject,
    question,
    selected,
    signature: `perm:${question}:${subject.slice(0, 80)}:${selected}`,
  }
}

export function buildWorkflowAIPrompt(opts: {root: string; schema: Schema; flow?: Flow; error?: string}): string {
  const entityList = [...new Set([...(opts.schema.entities || []).map(e => e.entity), 'note'])]
  const relList = (opts.schema.relations || []).map(r => {
    const from = Array.isArray(r.from) ? r.from.join('|') : r.from || '*'
    const to = Array.isArray(r.to) ? r.to.join('|') : r.to || '*'
    return `${r.name} (${from} -> ${to})`
  })
  const propList = Object.entries(opts.schema.properties || {}).map(([k, p]) => (
    p.values?.length ? `${k}: [${p.values.join(', ')}]` : `${k}: ${p.type || 'string'}`
  ))
  const lines = [
    '请帮我设计/修改当前 Wuwei 知识库的工作流配置（`.wuwei/workflows.yaml`）。',
    opts.root ? `知识库路径：${opts.root}` : '',
    `可用实体：${entityList.join(', ')}`,
    relList.length ? `已声明关系：${relList.join('；')}` : '',
    propList.length ? `全局属性：${propList.join('；')}` : '',
    opts.flow ? `当前正在查看的工作流：${opts.flow.name || opts.flow.id} (id: ${opts.flow.id})` : '',
    opts.error ? `当前校验报错：${opts.error}` : '',
    '操作建议：如已接入 Wuwei MCP，请先调用 `describe_schema` 和 `inspect_workflows`，使用 `save_workflows` 保存并用 `simulate_workflow` 验证；否则直接编辑 `.wuwei/workflows.yaml`，左侧工作流窗口会自动热更新。',
    '支持能力：trigger.type 支持 transition / created / schedule（需 5 段 cron）；agent_prompt 支持可选 agent / model / machine / cwd / permission（ask|yolo，指定哪台 Herdr 机器上的哪个 agent 与模型执行）；record 支持 note / relation / folder / entity（运行结束后自动归档为关联实体笔记），模板变量支持 {{title}} / {{path}} / {{entity}} / {{status}} / {{target}} / {{date}} / {{time}}。',
    '我的需求：',
  ]
  return lines.filter(Boolean).join('\n')
}
