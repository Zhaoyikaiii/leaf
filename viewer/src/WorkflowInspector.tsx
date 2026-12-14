import {useDesk} from './desk'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {propertyRuleFor} from './queryBuilder'
import {blockIcon, blockLabel, type Selection} from './WorkflowCanvas'
import {connect, ids, type Action, type Block, type Flow} from './workflows'
import type {Schema} from './vault'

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

type FieldProps = {label: string; value?: string; set: (v: string) => void; options?: string[]; empty?: string; placeholder?: string; multiline?: boolean}
export function Field({label, value = '', set, options, empty, placeholder, multiline}: FieldProps) {
  const props = {value, onChange: (e: {target: {value: string}}) => set(e.target.value)}
  return <label>{label}
    {options?.length ? <select {...props}>
      {(empty || !value) && <option value="">{empty || tr('请选择')}</option>}
      {value && !options.includes(value) && <option value={value}>{value}</option>}
      {options.map(o => <option key={o} value={o}>{o}</option>)}
    </select> : multiline ? <textarea rows={4} placeholder={placeholder} {...props} /> : <input placeholder={placeholder || empty} {...props} />}
  </label>
}

export function WorkflowInspector({flow, change, selected, remove, maxDepth, setDepth}: {
  flow: Flow; change: (next: Flow) => void; selected: Selection; remove: () => void; maxDepth: number; setDepth: (v: number) => void
}) {
  const {schema: s} = useDesk()
  const t = flow.trigger, g = flow.guard, a = flow.actions.find(a => a.id === selected)
  const guardEntity = g?.entity || (g?.type === 'all_related' ? '' : t.entity)
  const update = (props: Partial<Flow>) => change({...flow, ...props})
  const action = (props: Partial<Action>) => update({actions: flow.actions.map(item => item === a ? {...item, ...props} : item)})
  const via = s.relations?.find(r => r.name === a?.via), targets = list(via?.to)
  const target = a?.via ? a.target_entity || (targets.length === 1 ? targets[0] : '') : t.entity
  const kind = (a?.type || selected) as Block
  const field = t.field || 'status', guardField = g?.field || 'status'
  const optional = (v: string) => v || undefined
  const edge = typeof selected === 'object' ? selected : null
  const id = typeof selected === 'string' ? selected : ''
  const parent = flow.ui.edges.find(e => e.to === id)?.from
  const candidates = id && id !== 'trigger' ? ids(flow).filter(p => connect(flow, p, id)) : []
  return <section className="wf-inspector">
    <h3>{!selected ? tr('工作流设置') : edge ? tr('连线') : <><Icon name={blockIcon[kind]} />{blockLabel(kind)}</>}</h3>
    {!selected && <>
      <Field label={tr('工作流名称')} value={flow.name} set={name => update({name})} />
      <Field label="ID" value={flow.id} set={id => update({id})} />
      <Field label={tr('说明')} value={flow.description} set={description => update({description})} multiline />
      <label>{tr('执行方式')}<select value={flow.mode || 'auto'} onChange={e => update({mode: e.target.value})}>
        <option value="auto">{tr('自动执行')}</option><option value="preview">{tr('仅记录计划')}</option>
      </select></label>
      <label>{tr('全库最大级联深度')}<input type="number" min="1" max="32" value={maxDepth} onChange={e => setDepth(e.target.valueAsNumber || 1)} /></label>
      <p>{tr('节点间的连线决定执行顺序。动作产生的新变更会触发其他工作流。')}</p>
    </>}
    {edge && <><b>{edge.from} → {edge.to}</b><p>{tr('前一步成功后才会执行下一步。')}</p></>}
    {selected === 'trigger' && <>
      <Field label={tr('实体类型')} value={t.entity} options={entities(s)} set={entity => update({trigger: {entity, type: t.type}})} />
      <label>{tr('触发时机')}<select value={t.type || 'transition'} onChange={e => update({trigger: {entity: t.entity, type: e.target.value}})}>
        <option value="transition">{tr('属性变化时')}</option><option value="created">{tr('新建时')}</option>
      </select></label>
      {t.type !== 'created' && <>
        <Field label={tr('属性名')} value={field} options={fields(s, t.entity)} set={field => update({trigger: {...t, field, from: undefined, to: undefined}})} />
        <Field label={tr('原值')} value={t.from} options={values(s, t.entity, field)} empty={tr('任意')} set={v => update({trigger: {...t, from: optional(v)}})} />
        <Field label={tr('新值')} value={t.to} options={values(s, t.entity, field)} empty={tr('任意')} set={v => update({trigger: {...t, to: optional(v)}})} />
      </>}
    </>}
    {selected === 'guard' && g && <>
      <label>{tr('检查范围')}<select value={g.type} onChange={e => update({guard: {type: e.target.value, field: guardField, value: g.value,
        relation: e.target.value === 'property' ? undefined : relations(s, t.entity)[0]}})}>
        <option value="property">{tr('属性匹配')}</option><option value="all_siblings">{tr('全部同级笔记')}</option><option value="all_related">{tr('全部关联笔记')}</option>
      </select></label>
      {g.type !== 'property' && <>
        <Field label={tr('关系')} options={relations(s, t.entity)} value={g.relation} set={relation => update({guard: {...g, relation}})} />
        <Field label={tr('实体类型')} options={entities(s)} value={g.entity} empty={g.type === 'all_siblings' ? t.entity : tr('全部')} set={entity => update({guard: {...g, entity: optional(entity)}})} />
      </>}
      <Field label={tr('属性名')} value={guardField} options={fields(s, guardEntity)} set={field => update({guard: {...g, field, value: ''}})} />
      <Field label={tr('等于')} value={g.value} options={values(s, guardEntity, guardField)} set={value => update({guard: {...g, value}})} />
      {g.type === 'all_siblings' && <p>{tr('检查通过同一关系指向同一父笔记的所有笔记，包括触发笔记。')}</p>}
    </>}
    {a && <>
      {(a.type === 'set_property' || a.type === 'scaffold' || a.via) && <>
        <Field label={a.type === 'scaffold' ? tr('链接到') : tr('更新目标')} value={a.via} options={relations(s, t.entity)} empty={tr('触发笔记')}
          set={v => action({via: optional(v), target_entity: undefined})} />
        {a.via && <Field label={tr('目标实体')} options={targets.length ? targets : entities(s)} value={a.target_entity} empty={targets.length === 1 ? targets[0] : tr('任意')} set={v => action({target_entity: optional(v)})} />}
      </>}
      {a.type === 'set_property' && <>
        <Field label={tr('属性名')} value={a.field} options={fields(s, target)} set={field => action({field, value: ''})} />
        <Field label={tr('新值')} value={a.value} options={values(s, target, a.field || '')} set={value => action({value})} />
      </>}
      {a.type === 'scaffold' && <>
        <Field label={tr('新笔记实体')} options={entities(s)} value={a.entity} set={entity => action({entity, relation: relations(s, entity, target)[0], properties: {}})} />
        <Field label={tr('关系')} value={a.relation} options={relations(s, a.entity || '', target)} set={relation => action({relation})} />
        <Field label={tr('标题模板')} value={a.title} placeholder={'{{title}} - ' + a.entity} set={title => action({title})} />
        <Field label={tr('目标文件夹')} value={a.folder} placeholder="tasks" set={folder => action({folder})} />
        <h4>{tr('初始属性')}</h4>
        {Object.entries(a.properties || {}).map(([key, val]) => <div className="wf-prop" key={key}>
          <Field label={key} value={val} options={values(s, a.entity || '', key)} set={v => action({properties: {...a.properties, [key]: v}})} />
          <button className="icon-button" title={tr('移除')} onClick={() => { const properties = {...a.properties}; delete properties[key]; action({properties}) }}><Icon name="minus" /></button>
        </div>)}
        <select aria-label={tr('添加属性')} value="" onChange={e => {
          const key = e.target.value
          action({properties: {...a.properties, [key]: String(propertyRuleFor(s, key, a.entity)?.default ?? values(s, a.entity || '', key)[0] ?? '')}})
        }}>
          <option value="" disabled>＋ {tr('添加属性')}</option>
          {fields(s, a.entity || '').filter(k => k !== 'kind' && !Object.hasOwn(a.properties || {}, k)).map(k => <option key={k}>{k}</option>)}
        </select>
      </>}
      {a.type === 'agent_prompt' && <Field label={tr('提示内容')} multiline value={a.prompt} placeholder={tr('输入提示内容')} set={prompt => action({prompt})} />}
      {a.type === 'exec' && <><Field label={tr('命令钩子')} value={a.command} set={command => action({command})} /><p>{tr('需要本机授权')} · LEAF_WORKFLOW_EXEC</p></>}
      {['agent_prompt', 'scaffold'].includes(a.type) && <p>{tr('可用变量')}<br />{'{{title}} · {{path}} · {{entity}} · {{status}} · {{target}}'}</p>}
    </>}
    {!!candidates.length && <Field label={tr('上一步')} value={parent} options={candidates} set={p => {
      const edges = connect(flow, p, id)
      if (edges) update({ui: {...flow.ui, edges}})
    }} />}
    <button className="wf-delete plain-button" onClick={remove}><Icon name="trash" />{!selected ? tr('删除工作流') : edge ? tr('删除连线') : tr('删除节点')}</button>
  </section>
}
