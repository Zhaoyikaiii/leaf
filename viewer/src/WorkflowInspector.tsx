import {useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject} from 'react'
import {createPortal} from 'react-dom'
import {agentApi, copyText, type HerdrInfo} from './api'
import {useDesk} from './desk'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {propertyRuleFor} from './queryBuilder'
import {blockIcon, blockLabel, type Selection} from './WorkflowCanvas'
import {buildCron, connect, describeCron, formatUpcomingRun, ids, nextCronRuns, nodeIssues, parseSchedule, type Action, type Block, type Flow, type ScheduleSpec} from './workflows'
import type {Schema} from './vault'

const templateVars = ['{{title}}', '{{path}}', '{{entity}}', '{{status}}', '{{target}}', '{{date}}', '{{time}}'] as const
const builtinAgents = ['claude', 'codex', 'gemini', 'agy'] as const
const modelPresets: Record<string, {value: string; label: string}[]> = {
  agy: [
    {value: 'gemini-4-neon-high', label: 'Neon High'},
    {value: 'gemini-4-neon-medium', label: 'Neon Med'},
    {value: 'gemini-4-carbon-high', label: 'Carbon High'},
    {value: 'claude-sonnet-5-5-high', label: 'Sonnet 5.5'},
    {value: 'claude-opus-5-5-high', label: 'Opus 5.5'},
  ],
  antigravity: [
    {value: 'gemini-4-neon-high', label: 'Neon High'},
    {value: 'gemini-4-neon-medium', label: 'Neon Med'},
    {value: 'claude-sonnet-5-5-high', label: 'Sonnet 5.5'},
    {value: 'claude-opus-5-5-high', label: 'Opus 5.5'},
  ],
  codex: [
    {value: 'gpt-5.4', label: 'GPT-5.4'},
    {value: 'gpt-5.3-codex', label: '5.3 Codex'},
    {value: 'gpt-5.2-codex', label: '5.2 Codex'},
    {value: 'o3', label: 'o3'},
  ],
  claude: [
    {value: 'sonnet', label: 'Sonnet'},
    {value: 'opus', label: 'Opus'},
    {value: 'haiku', label: 'Haiku'},
  ],
  gemini: [
    {value: 'gemini-2.5-pro', label: '2.5 Pro'},
    {value: 'gemini-2.5-flash', label: '2.5 Flash'},
  ],
}
function presetsForAgent(agent?: string) {
  const key = (agent || '').trim().toLowerCase().replace(/^herdr:/, '').replace(/\.exe$/, '')
  return modelPresets[key] || []
}
const weekOrder = [1, 2, 3, 4, 5, 6, 0] as const
const pad2 = (n: number) => String(n).padStart(2, '0')
const parseHHMM = (v: string): [number, number] => {
  const [h, m] = v.split(':').map(Number)
  return [Number.isFinite(h) ? Math.max(0, Math.min(23, h)) : 9, Number.isFinite(m) ? Math.max(0, Math.min(59, m)) : 0]
}
const weekdayLabel = (d: number) => [tr('日'), tr('一'), tr('二'), tr('三'), tr('四'), tr('五'), tr('六')][d] || ''

function ScheduleBuilder({cron, set}: {cron?: string; set: (cron: string) => void}) {
  const spec = useMemo(() => parseSchedule(cron), [cron])
  const [showAdvanced, setShowAdvanced] = useState(false)
  const mode = spec.mode === 'custom' ? 'custom' : spec.mode
  const preview = useMemo(() => {
    const now = new Date()
    return nextCronRuns(cron, 2, now).map(d => formatUpcomingRun(d.toISOString(), now)).filter((x): x is {clock: string; relative: string} => !!x)
  }, [cron])
  const summary = describeCron(cron)

  const switchMode = (next: 'interval' | 'daily' | 'weekly' | 'monthly') => {
    setShowAdvanced(false)
    if (next === 'interval') set(buildCron({mode: 'interval', unit: 'hour', every: 4, minute: 0}))
    else if (next === 'daily') set(buildCron({mode: 'daily', hour: 'hour' in spec ? spec.hour : 9, minute: 'minute' in spec ? spec.minute : 0}))
    else if (next === 'weekly') set(buildCron({mode: 'weekly', days: spec.mode === 'weekly' ? spec.days : [1, 2, 3, 4, 5], hour: 'hour' in spec ? spec.hour : 9, minute: 'minute' in spec ? spec.minute : 0}))
    else set(buildCron({mode: 'monthly', day: spec.mode === 'monthly' ? spec.day : 1, hour: 'hour' in spec ? spec.hour : 9, minute: 'minute' in spec ? spec.minute : 0}))
  }

  const toggleDay = (day: number) => {
    if (spec.mode !== 'weekly') return
    const has = spec.days.includes(day)
    const nextDays = has ? spec.days.filter(d => d !== day) : [...spec.days, day]
    if (!nextDays.length) return
    set(buildCron({...spec, days: nextDays}))
  }

  const setTime = (hhmm: string) => {
    const [hour, minute] = parseHHMM(hhmm)
    if (spec.mode === 'daily' || spec.mode === 'weekly' || spec.mode === 'monthly') {
      set(buildCron({...spec, hour, minute} as ScheduleSpec))
    }
  }

  const timeVal = 'hour' in spec ? `${pad2(spec.hour)}:${pad2(spec.minute)}` : '09:00'

  return <div className="wf-sched-builder">
    <Segmented label={tr('执行频率')} value={mode === 'custom' ? '' : mode}
      options={[
        {value: 'interval', label: tr('按间隔')},
        {value: 'daily', label: tr('每天')},
        {value: 'weekly', label: tr('每周')},
        {value: 'monthly', label: tr('每月')},
      ]}
      set={v => switchMode(v as 'interval' | 'daily' | 'weekly' | 'monthly')} />

    {spec.mode === 'interval' && <>
      <div className="wf-interval-row">
        <span className="wf-interval-prefix">{tr('每隔')}</span>
        <input type="number" min={1} max={spec.unit === 'minute' ? 59 : 23} value={spec.every}
          aria-label={tr('间隔数值')}
          onChange={e => {
            const n = Math.max(1, Math.min(spec.unit === 'minute' ? 59 : 23, e.target.valueAsNumber || 1))
            set(buildCron({...spec, every: n}))
          }} />
        <div className="wf-seg wf-unit-seg" role="radiogroup" aria-label={tr('间隔单位')}>
          <button type="button" role="radio" aria-checked={spec.unit === 'minute'}
            onClick={() => set(buildCron({mode: 'interval', unit: 'minute', every: Math.min(59, spec.every === 1 ? 30 : spec.every), minute: 0}))}>{tr('分钟')}</button>
          <button type="button" role="radio" aria-checked={spec.unit === 'hour'}
            onClick={() => set(buildCron({mode: 'interval', unit: 'hour', every: Math.min(23, spec.every > 12 ? 4 : spec.every), minute: 0}))}>{tr('小时')}</button>
        </div>
      </div>
      <div className="wf-vars">
        <div>
          {([
            [tr('15 分钟'), '*/15 * * * *'],
            [tr('30 分钟'), '*/30 * * * *'],
            [tr('1 小时'), '0 * * * *'],
            [tr('4 小时'), '0 */4 * * *'],
            [tr('12 小时'), '0 */12 * * *'],
          ] as [string, string][]).map(([label, expr]) => (
            <button key={expr} type="button" className="wf-var-chip" data-active={cron === expr}
              onClick={() => set(expr)}>{label}</button>
          ))}
        </div>
      </div>
    </>}

    {spec.mode === 'daily' && <>
      <label className="wf-field">
        <span>{tr('执行时间')}</span>
        <input type="time" value={timeVal} onChange={e => setTime(e.target.value)} />
      </label>
      <div className="wf-vars">
        <div>
          {(['09:00', '12:00', '18:00', '21:00'] as const).map(tm => (
            <button key={tm} type="button" className="wf-var-chip" data-active={timeVal === tm}
              onClick={() => setTime(tm)}>{tm}</button>
          ))}
        </div>
      </div>
    </>}

    {spec.mode === 'weekly' && <>
      <div className="wf-field">
        <div className="wf-weekday-head">
          <span>{tr('重复星期')}</span>
          <div className="wf-weekday-quick">
            <button type="button" className="text-button" onClick={() => set(buildCron({...spec, days: [1, 2, 3, 4, 5]}))}>{tr('工作日')}</button>
            <button type="button" className="text-button" onClick={() => set(buildCron({...spec, days: [6, 0]}))}>{tr('周末')}</button>
          </div>
        </div>
        <div className="wf-weekday-row" role="group" aria-label={tr('重复星期')}>
          {weekOrder.map(d => (
            <button key={d} type="button" aria-pressed={spec.days.includes(d)} onClick={() => toggleDay(d)}>
              {weekdayLabel(d)}
            </button>
          ))}
        </div>
      </div>
      <label className="wf-field">
        <span>{tr('执行时间')}</span>
        <input type="time" value={timeVal} onChange={e => setTime(e.target.value)} />
      </label>
    </>}

    {spec.mode === 'monthly' && (
      <div className="wf-field-grid">
        <label className="wf-field">
          <span>{tr('每月日期')}</span>
          <select value={spec.day} onChange={e => set(buildCron({...spec, day: Number(e.target.value) || 1}))}>
            {Array.from({length: 31}, (_, i) => i + 1).map(day => (
              <option key={day} value={day}>{tr('{0} 日', day)}</option>
            ))}
          </select>
        </label>
        <label className="wf-field">
          <span>{tr('执行时间')}</span>
          <input type="time" value={timeVal} onChange={e => setTime(e.target.value)} />
        </label>
      </div>
    )}

    <div className="wf-sched-preview">
      <div className="wf-sched-preview-top">
        <Icon name="clock" />
        <strong>{summary}</strong>
      </div>
      {preview.length > 0 ? (
        <div className="wf-sched-preview-runs">
          <span>{tr('接下来')}</span>
          <div>
            {preview.map((p, i) => (
              <em key={i}>{p.clock}{i === 0 && p.relative ? ` · ${p.relative}` : ''}</em>
            ))}
          </div>
        </div>
      ) : (
        <span className="wf-sched-muted">{tr('请选择有效的定时规则')}</span>
      )}
    </div>

    <div className="wf-cron-adv">
      <button type="button" className="wf-cron-adv-toggle" aria-expanded={showAdvanced || mode === 'custom'}
        onClick={() => setShowAdvanced(v => !v)}>
        <Icon name="right" />
        <span>{tr('高级 Cron')}</span>
        <code>{cron || '—'}</code>
      </button>
      {(showAdvanced || mode === 'custom') && (
        <div className="wf-cron-adv-body">
          <Field label={tr('Cron 表达式')} value={cron} placeholder="0 9 * * 1-5" set={set} />
          <p className="wf-hint">{tr('标准 5 段 Cron（分 时 日 月 周），按本机时区每分钟检查一次。')}</p>
        </div>
      )}
    </div>
  </div>
}

export const entities = (s: Schema) => [...new Set([...(s.entities || []).map(e => e.entity), 'note'])]
export const fields = (s: Schema, entity: string) => [...new Set([
  ...Object.keys(s.properties || {}), ...(s.scoped_properties || []).flatMap(p => Object.keys(p.properties)),
  ...(s.entities || []).filter(e => !entity || e.entity === entity).flatMap(e => [...Object.keys(e.properties || {}), ...(e.required_keys || [])]),
  ...(s.keys || []),
])].filter(k => !s.relations?.some(r => r.name === k))
export function values(s: Schema, entity: string, field: string, path = '') {
  const prop = propertyRuleFor(s, field, entity, path)
  return prop?.type === 'boolean' ? ['true', 'false'] : prop?.values || []
}
const list = (items?: string | string[]) => typeof items === 'string' ? [items] : items || []
export function relations(s: Schema, entity: string, target = '') {
  return (s.relations || []).filter(r => (!entity || !list(r.from).length || list(r.from).includes(entity))
    && (!target || !list(r.to).length || list(r.to).includes(target))).map(r => r.name)
}

function AutoTextarea({value = '', onChange, placeholder, minHeight = 76, maxHeight = 200, className, textareaRef}: {
  value?: string
  onChange: (v: string) => void
  placeholder?: string
  minHeight?: number
  maxHeight?: number
  className?: string
  textareaRef?: RefObject<HTMLTextAreaElement | null>
}) {
  const localRef = useRef<HTMLTextAreaElement>(null)
  const ref = textareaRef || localRef
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    el.style.height = '0px'
    const next = Math.max(minHeight, Math.min(maxHeight, el.scrollHeight))
    el.style.height = next + 'px'
  }, [value, minHeight, maxHeight, ref])
  return <textarea ref={ref} className={className} value={value} placeholder={placeholder}
    onChange={e => onChange(e.target.value)} />
}

function PromptEditor({value = '', placeholder, set}: {value?: string; placeholder?: string; set: (v: string) => void}) {
  const [expanded, setExpanded] = useState(false)
  const [copied, setCopied] = useState(false)
  const inlineRef = useRef<HTMLTextAreaElement>(null)
  const modalRef = useRef<HTMLTextAreaElement>(null)
  const lineCount = value ? value.split(/\r?\n/).length : 0

  useEffect(() => {
    if (!expanded) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setExpanded(false) }
    }
    window.addEventListener('keydown', onKey, true)
    const raf = requestAnimationFrame(() => modalRef.current?.focus())
    return () => { window.removeEventListener('keydown', onKey, true); cancelAnimationFrame(raf) }
  }, [expanded])

  const insertAtCursor = (token: string, targetRef: RefObject<HTMLTextAreaElement | null>) => {
    const el = targetRef.current
    if (el) {
      const start = el.selectionStart ?? value.length
      const end = el.selectionEnd ?? value.length
      const before = value.slice(0, start)
      const after = value.slice(end)
      const padBefore = before && !/[\s\-_/:(\[{「【]$/.test(before) ? ' ' : ''
      const next = before + padBefore + token + after
      set(next)
      const pos = start + padBefore.length + token.length
      requestAnimationFrame(() => {
        el.focus()
        el.setSelectionRange(pos, pos)
      })
      return
    }
    const base = value || ''
    set(!base || /[\s\-_/:]$/.test(base) ? base + token : `${base} ${token}`)
  }

  const copyPrompt = async () => {
    if (!value) return
    try {
      await copyText(value)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    } catch {}
  }

  const renderVarChips = (targetRef: RefObject<HTMLTextAreaElement | null>) => (
    <div className="wf-prompt-foot">
      <span className="wf-prompt-foot-label">{tr('插入变量')}</span>
      <div className="wf-prompt-vars">
        {templateVars.map(token => (
          <button key={token} type="button" className="wf-var-chip" data-used={value.includes(token)}
            title={tr('在光标处插入 {0}', token)}
            onMouseDown={e => e.preventDefault()}
            onClick={() => insertAtCursor(token, targetRef)}>{token}</button>
        ))}
      </div>
    </div>
  )

  return <>
    <div className="wf-prompt-box">
      <div className="wf-prompt-head">
        <span className="wf-prompt-title">
          <Icon name="sparkles" />
          <span>{tr('提示内容')}</span>
          {value.length > 0 && <small>{tr('{0} 字', value.length)}</small>}
        </span>
        <div className="wf-prompt-tools">
          <button type="button" className="icon-button" disabled={!value} title={copied ? tr('已复制') : tr('复制提示词')} aria-label={tr('复制提示词')}
            onClick={() => void copyPrompt()}><Icon name={copied ? 'check' : 'copy'} /></button>
          <button type="button" className="icon-button" title={tr('放大编辑')} aria-label={tr('放大编辑')}
            onClick={() => setExpanded(true)}><Icon name="expand" /></button>
        </div>
      </div>
      <AutoTextarea textareaRef={inlineRef} className="wf-prompt-input" value={value} placeholder={placeholder}
        minHeight={116} maxHeight={280} onChange={set} />
      {renderVarChips(inlineRef)}
    </div>

    {expanded && createPortal(
      <div className="wf-prompt-scrim" role="dialog" aria-modal="true" aria-label={tr('编辑提示内容')}
        onMouseDown={e => { if (e.target === e.currentTarget) setExpanded(false) }}>
        <div className="wf-prompt-modal">
          <header className="wf-prompt-modal-head">
            <div className="wf-prompt-title">
              <span className="wf-node-badge" data-kind="agent_prompt"><Icon name="sparkles" /></span>
              <div>
                <strong>{tr('编辑提示内容')}</strong>
                <small>{tr('{0} 字 · {1} 行', value.length, lineCount)}</small>
              </div>
            </div>
            <div className="wf-prompt-tools">
              <button type="button" className="plain-button" disabled={!value} onClick={() => void copyPrompt()}>
                <Icon name={copied ? 'check' : 'copy'} /><span>{copied ? tr('已复制') : tr('复制')}</span>
              </button>
              <button type="button" className="primary-button" onClick={() => setExpanded(false)}>
                <Icon name="check" /><span>{tr('完成')}</span>
              </button>
            </div>
          </header>
          <textarea ref={modalRef} className="wf-prompt-modal-input" value={value} placeholder={placeholder}
            onChange={e => set(e.target.value)} />
          {renderVarChips(modalRef)}
        </div>
      </div>,
      document.body,
    )}
  </>
}

type FieldProps = {label: string; value?: string; set: (v: string) => void; options?: string[]; empty?: string; placeholder?: string; multiline?: boolean}
export function Field({label, value = '', set, options, empty, placeholder, multiline}: FieldProps) {
  const props = {value, onChange: (e: {target: {value: string}}) => set(e.target.value)}
  if (multiline) {
    return <div className="wf-field">
      <div className="wf-field-head">
        <span>{label}</span>
        {value.length > 0 && <small>{tr('{0} 字', value.length)}</small>}
      </div>
      <div className="wf-textarea-box">
        <AutoTextarea className="wf-textarea-input" value={value} placeholder={placeholder} minHeight={72} maxHeight={168} onChange={set} />
      </div>
    </div>
  }
  return <label className="wf-field"><span>{label}</span>
    {options?.length ? <select {...props}>
      {(empty || !value) && <option value="">{empty || tr('请选择')}</option>}
      {value && !options.includes(value) && <option value={value}>{value}</option>}
      {options.map(o => <option key={o} value={o}>{o}</option>)}
    </select> : <input placeholder={placeholder || empty} {...props} />}
  </label>
}

function Segmented({label, value, options, set}: {
  label: string
  value: string
  options: {value: string; label: string}[]
  set: (v: string) => void
}) {
  return <div className="wf-field">
    <span>{label}</span>
    <div className="wf-seg" role="radiogroup" aria-label={label}>
      {options.map(opt => (
        <button key={opt.value} type="button" role="radio" aria-checked={value === opt.value}
          onClick={() => set(opt.value)}>{opt.label}</button>
      ))}
    </div>
  </div>
}

function VarChips({insert}: {insert: (token: string) => void}) {
  return <div className="wf-vars">
    <span>{tr('可用变量')}</span>
    <div>
      {templateVars.map(token => (
        <button key={token} type="button" className="wf-var-chip" title={tr('点击插入变量')}
          onClick={() => insert(token)}>{token}</button>
      ))}
    </div>
  </div>
}

export function WorkflowInspector({flow, change, selected, remove, duplicate, maxDepth, setDepth}: {
  flow: Flow
  change: (next: Flow) => void
  selected: Selection
  remove: () => void
  duplicate: () => void
  maxDepth: number
  setDepth: (v: number) => void
}) {
  const {root, schema: s, nodes} = useDesk()
  const [herdr, setHerdr] = useState<HerdrInfo | null>(null)
  const refreshHerdr = () => {
    if (!root) return
    agentApi.herdr(root).then(info => setHerdr(info)).catch(() => {})
  }
  useEffect(() => {
    if (!root) return
    let alive = true
    agentApi.herdr(root).then(info => { if (alive) setHerdr(info) }).catch(() => {})
    return () => { alive = false }
  }, [root])
  const t = flow.trigger, g = flow.guard, a = flow.actions.find(item => item.id === selected)
  const guardEntity = g?.entity || (g?.type === 'all_related' ? '' : t.entity || '')
  const update = (props: Partial<Flow>) => change({...flow, ...props})
  const action = (props: Partial<Action>) => update({actions: flow.actions.map(item => item === a ? {...item, ...props} : item)})
  const via = s.relations?.find(r => r.name === a?.via), targets = list(via?.to)
  const target = a?.via ? a.target_entity || (targets.length === 1 ? targets[0] : '') : (t.entity || '')
  const kind = (a?.type || selected) as Block
  const field = t.field || 'status', guardField = g?.field || 'status'
  const optional = (v: string) => v || undefined
  const edge = typeof selected === 'object' ? selected : null
  const id = typeof selected === 'string' ? selected : ''
  const parent = flow.ui.edges.find(e => e.to === id)?.from
  const candidates = id && id !== 'trigger' ? ids(flow).filter(p => connect(flow, p, id)) : []
  const issues = useMemo(() => nodeIssues(flow), [flow])
  const selectedIssues = id ? issues[id] : undefined
  const agentOptions = useMemo(() => {
    const names = new Set<string>(builtinAgents)
    for (const tpl of herdr?.templates || []) if (tpl.name) names.add(tpl.name)
    if (a?.agent) names.add(a.agent)
    return [...names]
  }, [herdr?.templates, a?.agent])
  const machineOptions = useMemo(() => {
    const out: {value: string; label: string}[] = []
    const seen = new Set<string>()
    for (const m of herdr?.machines || []) {
      const name = m.name || m.host
      if (!name || seen.has(name)) continue
      seen.add(name)
      const tag = m.local ? tr('本机') : m.state === 'connected' ? tr('已连接') : m.state || ''
      out.push({value: m.local ? '' : name, label: tag ? `${name} (${tag})` : name})
    }
    if (a?.machine && !seen.has(a.machine)) out.push({value: a.machine, label: a.machine})
    return out
  }, [herdr?.machines, a?.machine])

  const entityNoteGroups = useMemo(() => {
    const priority: Record<string, number> = {project: 0, moc: 1, task: 2, idea: 3, evidence: 4}
    const grouped = new Map<string, typeof nodes>()
    for (const n of nodes) {
      const key = n.node_type || 'note'
      if (!grouped.has(key)) grouped.set(key, [])
      grouped.get(key)!.push(n)
    }
    return [...grouped.entries()]
      .sort(([a], [b]) => (priority[a] ?? 9) - (priority[b] ?? 9) || a.localeCompare(b))
      .map(([kindName, list]) => ({
        kind: kindName,
        items: [...list].sort((a, b) => (a.title || a.path).localeCompare(b.title || b.path)),
      }))
  }, [nodes])
  const allRelations = useMemo(() => {
    const list = (s.relations || []).map(r => r.name).filter(Boolean)
    return list.length ? list : ['belongs_to']
  }, [s.relations])
  const recordPreviewFolder = useMemo(() => {
    const rec = flow.record
    if (!rec?.note) return ''
    if (rec.folder?.trim()) return rec.folder.trim().replace(/^\/+|\/+$/g, '')
    const parts = rec.note.split('/')
    parts.pop()
    const sub = rec.entity === 'evidence' ? 'evidence' : 'runs'
    return parts.length ? `${parts.join('/')}/${sub}` : sub
  }, [flow.record])
  const appendVar = (current: string | undefined, token: string) => {
    const base = current || ''
    return !base || /[\s\-_/:]$/.test(base) ? base + token : `${base} ${token}`
  }

  const switchToSchedule = (cron = t.cron || '0 9 * * 1-5') => {
    const edges = flow.ui.edges.filter(e => e.to !== 'guard').map(e => e.from === 'guard' ? {...e, from: 'trigger'} : e)
    const positions = {...flow.ui.positions}; delete positions.guard
    update({trigger: {type: 'schedule', cron}, guard: undefined, ui: {edges, positions}})
  }

  return <section className="wf-inspector">
    <div className="wf-inspect-head" data-kind={!selected || edge ? undefined : kind}>
      {!selected ? <>
        <span className="wf-node-badge neutral"><Icon name="settings" /></span>
        <div><h3>{tr('工作流设置')}</h3><small>{flow.id}</small></div>
      </> : edge ? <>
        <span className="wf-node-badge neutral"><Icon name="link" /></span>
        <div><h3>{tr('连线')}</h3><small>{edge.from} → {edge.to}</small></div>
      </> : <>
        <span className="wf-node-badge"><Icon name={blockIcon[kind]} /></span>
        <div><h3>{blockLabel(kind)}</h3><small>{id}</small></div>
      </>}
    </div>

    {!!selectedIssues?.length && <div className="wf-notice" role="status">
      <Icon name="alert" />
      <div>{selectedIssues.map((msg, i) => <span key={i}>{msg}</span>)}</div>
    </div>}

    {!selected && <>
      <div className="wf-section">
        <Field label={tr('工作流名称')} value={flow.name} set={name => update({name})} />
        <Field label="ID" value={flow.id} set={nextId => update({id: nextId})} />
        <Field label={tr('说明')} value={flow.description} set={description => update({description})} multiline />
      </div>
      <div className="wf-section">
        <h4>{tr('触发与定时')}</h4>
        <Segmented label={tr('触发方式')} value={t.type === 'schedule' ? 'schedule' : 'event'}
          options={[{value: 'event', label: tr('事件触发')}, {value: 'schedule', label: tr('定时执行')}]}
          set={mode => {
            if (mode === 'schedule') switchToSchedule()
            else update({trigger: {entity: t.entity || entities(s)[0], type: 'transition'}})
          }} />
        {t.type === 'schedule' ? (
          <ScheduleBuilder cron={t.cron} set={cron => update({trigger: {type: 'schedule', cron}})} />
        ) : (
          <p className="wf-hint">{tr('当前按笔记事件触发；切换为「定时执行」可按间隔、每天、每周或每月定时运行。')}</p>
        )}
      </div>
      <div className="wf-section">
        <h4>{tr('知识库记录')}</h4>
        <label className="wf-field">
          <span>{tr('关联实体笔记')}</span>
          <select
            value={flow.record?.note || ''}
            onChange={e => {
              const note = e.target.value
              if (!note) update({record: undefined})
              else update({record: {...flow.record, note, relation: flow.record?.relation || allRelations[0] || 'belongs_to'}})
            }}
          >
            <option value="">{tr('不保存到知识库（仅保留运行历史）')}</option>
            {flow.record?.note && !nodes.some(n => n.path === flow.record?.note) && (
              <option value={flow.record.note}>{flow.record.note}</option>
            )}
            {entityNoteGroups.map(group => (
              <optgroup key={group.kind} label={group.kind}>
                {group.items.map(n => (
                  <option key={n.path} value={n.path}>{n.title || n.path} ({n.path})</option>
                ))}
              </optgroup>
            ))}
          </select>
        </label>
        {flow.record?.note ? <>
          <div className="wf-field-grid">
            <Field label={tr('关联关系')} value={flow.record.relation || allRelations[0] || 'belongs_to'} options={allRelations}
              set={relation => update({record: {...flow.record!, relation}})} />
            <Field label={tr('记录类型')} value={flow.record.entity} options={entities(s)} empty={tr('普通笔记')}
              set={entity => update({record: {...flow.record!, entity: optional(entity)}})} />
          </div>
          <Field label={tr('保存目录')} value={flow.record.folder} placeholder={recordPreviewFolder}
            set={folder => update({record: {...flow.record!, folder: optional(folder)}})} />
          <p className="wf-hint">
            {tr('每次运行结束后自动生成 Markdown 笔记至 {0}/，并通过 {1} 关联到该实体。', recordPreviewFolder, flow.record.relation || 'belongs_to')}
          </p>
        </> : (
          <p className="wf-hint">{tr('运行历史会自动持久保存；绑定实体笔记后，每次执行结论还会自动归档为知识库笔记并挂到该实体下。')}</p>
        )}
      </div>
      <div className="wf-section">
        <Segmented label={tr('执行方式')} value={flow.mode || 'auto'}
          options={[{value: 'auto', label: tr('自动执行')}, {value: 'preview', label: tr('仅记录计划')}]}
          set={mode => update({mode})} />
        <label className="wf-field">
          <span>{tr('全库最大级联深度')}</span>
          <input type="number" min="1" max="32" value={maxDepth} onChange={e => setDepth(e.target.valueAsNumber || 1)} />
        </label>
        <p className="wf-hint">{tr('节点间的连线决定执行顺序。动作产生的新变更会触发其他工作流。')}</p>
      </div>
    </>}

    {edge && <div className="wf-section">
      <div className="wf-edge-pill"><code>{edge.from}</code><span>→</span><code>{edge.to}</code></div>
      <p className="wf-hint">{tr('前一步成功后才会执行下一步。')}</p>
    </div>}

    {selected === 'trigger' && <div className="wf-section">
      <Segmented label={tr('触发时机')} value={t.type || 'transition'}
        options={[
          {value: 'transition', label: tr('属性变化')},
          {value: 'created', label: tr('新建时')},
          {value: 'schedule', label: tr('定时执行')},
        ]}
        set={type => {
          if (type === 'schedule') switchToSchedule()
          else update({trigger: {entity: t.entity || entities(s)[0], type}})
        }} />
      {t.type === 'schedule' ? (
        <ScheduleBuilder cron={t.cron} set={cron => update({trigger: {type: 'schedule', cron}})} />
      ) : <>
        <Field label={tr('实体类型')} value={t.entity} options={entities(s)} set={entity => update({trigger: {entity, type: t.type}})} />
        {t.type !== 'created' && <>
          <Field label={tr('属性名')} value={field} options={fields(s, t.entity || '')} set={nextField => update({trigger: {...t, field: nextField, from: undefined, to: undefined}})} />
          <div className="wf-field-grid">
            <Field label={tr('原值')} value={t.from} options={values(s, t.entity || '', field)} empty={tr('任意')} set={v => update({trigger: {...t, from: optional(v)}})} />
            <Field label={tr('新值')} value={t.to} options={values(s, t.entity || '', field)} empty={tr('任意')} set={v => update({trigger: {...t, to: optional(v)}})} />
          </div>
        </>}
      </>}
    </div>}

    {selected === 'guard' && g && <div className="wf-section">
      <Segmented label={tr('检查范围')} value={g.type}
        options={[
          {value: 'property', label: tr('当前属性')},
          {value: 'all_siblings', label: tr('同级')},
          {value: 'all_related', label: tr('关联项')},
        ]}
        set={type => update({guard: {type, field: guardField, value: g.value, relation: type === 'property' ? undefined : g.relation || relations(s, t.entity || '')[0]}})} />
      {g.type !== 'property' && <>
        <Field label={tr('关系')} options={relations(s, t.entity || '')} value={g.relation} set={relation => update({guard: {...g, relation}})} />
        <Field label={tr('实体类型')} options={entities(s)} value={g.entity} empty={g.type === 'all_siblings' ? (t.entity || '') : tr('全部')} set={entity => update({guard: {...g, entity: optional(entity)}})} />
      </>}
      <div className="wf-field-grid">
        <Field label={tr('属性名')} value={guardField} options={fields(s, guardEntity)} set={nextField => update({guard: {...g, field: nextField, value: ''}})} />
        <Field label={tr('等于')} value={g.value} options={values(s, guardEntity, guardField)} set={value => update({guard: {...g, value}})} />
      </div>
      {g.type === 'all_siblings' && <p className="wf-hint">{tr('检查通过同一关系指向同一父笔记的所有笔记，包括触发笔记。')}</p>}
    </div>}

    {a && <>
      {(a.type === 'set_property' || a.type === 'scaffold' || a.via) && <div className="wf-section">
        <Field label={a.type === 'scaffold' ? tr('链接到') : tr('更新目标')} value={a.via} options={relations(s, t.entity || '')} empty={tr('触发笔记')}
          set={v => action({via: optional(v), target_entity: undefined})} />
        {a.via && <Field label={tr('目标实体')} options={targets.length ? targets : entities(s)} value={a.target_entity} empty={targets.length === 1 ? targets[0] : tr('任意')} set={v => action({target_entity: optional(v)})} />}
      </div>}

      {a.type === 'set_property' && <div className="wf-section">
        <div className="wf-field-grid">
          <Field label={tr('属性名')} value={a.field} options={fields(s, target)} set={nextField => action({field: nextField, value: ''})} />
          <Field label={tr('新值')} value={a.value} options={values(s, target, a.field || '')} set={value => action({value})} />
        </div>
      </div>}

      {a.type === 'scaffold' && <>
        <div className="wf-section">
          <div className="wf-field-grid">
            <Field label={tr('新笔记实体')} options={entities(s)} value={a.entity} set={entity => action({entity, relation: relations(s, entity, target)[0], properties: {}})} />
            <Field label={tr('关系')} value={a.relation} options={relations(s, a.entity || '', target)} set={relation => action({relation})} />
          </div>
          <Field label={tr('标题模板')} value={a.title} placeholder={'{{title}} - ' + a.entity} set={title => action({title})} />
          <VarChips insert={token => action({title: appendVar(a.title, token)})} />
          <Field label={tr('目标文件夹')} value={a.folder} placeholder="tasks" set={folder => action({folder})} />
        </div>
        <div className="wf-section">
          <h4>{tr('初始属性')}</h4>
          {Object.entries(a.properties || {}).map(([key, val]) => <div className="wf-prop" key={key}>
            <Field label={key} value={val} options={values(s, a.entity || '', key)} set={v => action({properties: {...a.properties, [key]: v}})} />
            <button className="icon-button" title={tr('移除')} onClick={() => { const properties = {...a.properties}; delete properties[key]; action({properties}) }}><Icon name="minus" /></button>
          </div>)}
          <select className="wf-add-prop" aria-label={tr('添加属性')} value="" onChange={e => {
            const key = e.target.value
            action({properties: {...a.properties, [key]: String(propertyRuleFor(s, key, a.entity)?.default ?? values(s, a.entity || '', key)[0] ?? '')}})
          }}>
            <option value="" disabled>＋ {tr('添加属性')}</option>
            {fields(s, a.entity || '').filter(k => k !== 'kind' && !Object.hasOwn(a.properties || {}, k)).map(k => <option key={k}>{k}</option>)}
          </select>
        </div>
      </>}

      {a.type === 'agent_prompt' && <>
        <div className="wf-section">
          <PromptEditor value={a.prompt} placeholder={tr('输入提示内容，支持自然语言步骤与下方变量…')} set={prompt => action({prompt})} />
        </div>
        <div className="wf-section">
          <div className="wf-section-head">
            <h4>{tr('Herdr 智能体执行')}</h4>
            <button type="button" className="icon-button" title={tr('刷新 Herdr 机器列表')} aria-label={tr('刷新 Herdr 机器列表')}
              onClick={refreshHerdr}><Icon name="refresh" /></button>
          </div>
          <Segmented label={tr('处理方式')} value={a.agent ? 'herdr' : 'hint'}
            options={[{value: 'hint', label: tr('仅记录提示')}, {value: 'herdr', label: tr('Herdr 机器执行')}]}
            set={mode => {
              if (mode === 'herdr') action({agent: a.agent || agentOptions[0] || 'claude'})
              else action({agent: undefined, machine: undefined, model: undefined, cwd: undefined, permission: undefined})
            }} />
          {a.agent ? <>
            <label className="wf-field">
              <span>{tr('Herdr 目标机器')}</span>
              {machineOptions.length > 0 ? (
                <select value={a.machine || ''} onChange={e => action({machine: optional(e.target.value)})}>
                  {!machineOptions.some(m => m.value === '') && <option value="">{tr('本机（默认）')}</option>}
                  {machineOptions.map(m => <option key={m.value || '__local__'} value={m.value}>{m.label}</option>)}
                </select>
              ) : (
                <input placeholder={tr('留空为本机，或填写 Herdr 机器名如 workspace')} value={a.machine || ''}
                  onChange={e => action({machine: optional(e.target.value)})} />
              )}
            </label>
            <Field label={tr('执行智能体')} value={a.agent} options={agentOptions}
              set={v => {
                const nextAgent = optional(v)
                const oldPresets = presetsForAgent(a.agent)
                const clearOldPreset = a.model && oldPresets.some(p => p.value === a.model) && !presetsForAgent(nextAgent).some(p => p.value === a.model)
                action({agent: nextAgent, ...(clearOldPreset ? {model: undefined} : {})})
              }} />
            <div className="wf-field">
              <span>{tr('指定模型（可选）')}</span>
              <input
                value={a.model || ''}
                placeholder={tr('留空使用智能体默认模型，或输入模型名…')}
                onChange={e => action({model: optional(e.target.value)})}
              />
              {presetsForAgent(a.agent).length > 0 && (
                <div className="wf-sched-presets" role="group" aria-label={tr('常用模型')}>
                  <button type="button" className="wf-chip-btn" aria-pressed={!a.model}
                    onClick={() => action({model: undefined})}>{tr('默认')}</button>
                  {presetsForAgent(a.agent).map(m => (
                    <button key={m.value} type="button" className="wf-chip-btn"
                      aria-pressed={a.model === m.value} title={m.value}
                      onClick={() => action({model: a.model === m.value ? undefined : m.value})}>
                      {m.label}
                    </button>
                  ))}
                </div>
              )}
            </div>
            <Field label={tr('工作目录（可选）')} value={a.cwd} placeholder="/data/workspace/..." set={v => action({cwd: optional(v)})} />
            <Segmented label={tr('权限审批')} value={a.permission === 'yolo' ? 'yolo' : 'ask'}
              options={[{value: 'ask', label: tr('人工审批')}, {value: 'yolo', label: tr('YOLO 自动允许')}]}
              set={p => action({permission: p === 'yolo' ? 'yolo' : undefined})} />
            <p className="wf-hint">
              {a.permission === 'yolo'
                ? tr('启动时自动附加免审批参数，自动放行工具权限请求（适合无人值守定时巡检）。')
                : tr('遇到目录信任或工具权限确认时暂停，并在实时 Trace 中展示审批按钮。')}
            </p>
          </> : (
            <p className="wf-hint">{tr('切换为「Herdr 机器执行」可指定本机或远端机器上的 Agent 自动处理此提示。')}</p>
          )}
        </div>
      </>}

      {a.type === 'exec' && <div className="wf-section">
        <Field label={tr('命令钩子')} value={a.command} set={command => action({command})} />
        <p className="wf-hint">{tr('需要本机授权')} · LEAF_WORKFLOW_EXEC</p>
      </div>}
    </>}

    {!!candidates.length && <div className="wf-section">
      <Field label={tr('上一步')} value={parent} options={candidates} set={p => {
        const edges = connect(flow, p, id)
        if (edges) update({ui: {...flow.ui, edges}})
      }} />
    </div>}

    <div className="wf-inspect-foot">
      {!selected && <button className="plain-button" onClick={duplicate}><Icon name="copy" />{tr('复制工作流')}</button>}
      <button className="wf-delete plain-button" onClick={remove}><Icon name="trash" />{!selected ? tr('删除工作流') : edge ? tr('删除连线') : tr('删除节点')}</button>
    </div>
  </section>
}
