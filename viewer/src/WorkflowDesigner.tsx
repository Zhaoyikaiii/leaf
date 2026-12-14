import {useEffect, useEffectEvent, useMemo, useState} from 'react'
import {errorText, workflowApi} from './api'
import {useDesk} from './desk'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {Modal} from './Search'
import {WorkflowCanvas, blockIcon, blockLabel, blocks, type Selection} from './WorkflowCanvas'
import {WorkflowInspector, entities, Field, relations, values} from './WorkflowInspector'
import {buildTraces, freshID, ids, placeBlock, readDraft, removeNode, start, toFlow, writeDraft, type Block, type Draft, type Flow, type Position, type TraceSpan, type WorkflowTrace} from './workflows'
import type {WorkflowPlan, WorkflowRecord, WorkflowSimulation, WorkflowView} from './mygo'

type LocateAction = (record: WorkflowRecord) => (() => void) | undefined

function Trace({trace, newest, locate}: {trace: WorkflowTrace; newest: boolean; locate?: LocateAction}) {
  const [open, setOpen] = useState(newest || trace.failed > 0 || trace.blocked > 0)
  const labels: Record<string, string> = {applied: tr('已执行'), planned: tr('计划执行'), hint: tr('提示'), failed: tr('失败'), blocked: tr('已阻止')}
  function tree(spans: TraceSpan[]) {
    return <ul>{spans.map(({record: r, children}, i) => {
      const a = r.action, kind = a.type as Block, jump = locate?.(r)
      const detail = a.type === 'scaffold' ? r.target || a.title : a.field ? `${a.field} = ${a.value}` : a.prompt || a.command
      const content = <>
        <span className="wf-span-meta">
          <b>{r.workflow_id}</b>
          {!!r.duration_ms && <span>{r.duration_ms}ms</span>}
          <span data-status={r.status}>{labels[r.status] || r.status}</span>
        </span>
        <strong data-kind={kind}><Icon name={blockIcon[kind]} />{blockLabel(kind) || a.type}</strong>
        {detail && <span>{detail}</span>}
        {r.target && r.target !== r.path && r.target !== detail && <span>→ {r.target}</span>}
        {r.error && <span className="inline-error">{r.error}</span>}
      </>
      return <li key={r.id || i}>
        {jump ? <button className="wf-span" title={tr('在画布上定位')} onClick={jump}>{content}</button>
          : <div className="wf-span">{content}</div>}
        {children.length > 0 && tree(children)}
      </li>
    })}</ul>
  }
  return <details className="wf-trace" open={open} onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>
      <Icon name="right" /><b>{trace.path}</b>
      <time dateTime={trace.time}>{new Date(trace.time).toTimeString().slice(0, 8)}</time>
      <span className="wf-trace-meta">
        {trace.trigger && <span>{trace.trigger === 'created' ? tr('新建时') : trace.trigger}</span>}
        <span>{tr('{0} 步', trace.total)}</span>
        {trace.failed > 0 && <span data-status="failed">{labels.failed} {trace.failed}</span>}
        {trace.blocked > 0 && <span data-status="blocked">{labels.blocked} {trace.blocked}</span>}
      </span>
    </summary>
    {open && tree(trace.roots)}
  </details>
}

function Activity({traces, locate}: {traces: WorkflowTrace[]; locate?: LocateAction}) {
  return <div className="wf-traces">{traces.map((trace, i) =>
    <Trace key={trace.causation_id} trace={trace} newest={i === 0} locate={locate} />)}</div>
}

function Simulation({flow, plan, run, busy, reset}: {
  flow: Flow; plan: WorkflowPlan | null; run: (event: WorkflowSimulation) => void; busy: boolean; reset: () => void
}) {
  const {nodes, schema} = useDesk()
  const t = flow.trigger, field = t.field || 'status', opts = values(schema, t.entity, field)
  const [path, setPath] = useState(''), [from, setFrom] = useState(t.from || ''), [to, setTo] = useState(t.to || '')
  const paths = nodes.filter(n => n.node_type === t.entity).map(n => n.path)
  return <section className="wf-inspector">
    <h3><Icon name="play" />{tr('模拟运行')}</h3>
    <p>{tr('使用当前草稿，只预览本次事件的动作，不写入笔记。')}</p>
    <b>{t.entity} · {t.type === 'created' ? tr('新建时') : field}</b>
    <Field label={tr('触发笔记')} options={paths} empty={tr('模拟笔记')} value={path} set={p => { setPath(p); reset() }} />
    {t.type !== 'created' && <>
      <Field label={tr('原值')} options={opts} empty={path ? tr('当前值') : tr('空值')} value={from} set={v => { setFrom(v); reset() }} />
      <Field label={tr('新值')} options={opts} value={to} set={v => { setTo(v); reset() }} />
    </>}
    {flow.guard?.relation && !path && <p>{tr('请选择真实笔记来检查关系。')}</p>}
    <button className="primary-button" disabled={busy || (t.type !== 'created' && !to)}
      onClick={() => run({...t, path, from, to})}><Icon name="play" />{tr('运行测试')}</button>
    {plan && <div role="status"><h4>{plan.matched.length ? tr('匹配的工作流') : tr('没有匹配的工作流')}</h4>
      {!plan.matched.length && <p>{tr('请检查启用状态、属性变化和条件。')}</p>}
      <Activity traces={buildTraces(plan.actions)} />
    </div>}
  </section>
}

export function WorkflowDesigner({close}: {close: () => void}) {
  const {root, schema, revision} = useDesk()
  const [view, setView] = useState<WorkflowView>(), [draft, setDraft] = useState<Draft>({workflows: []})
  const [index, setIndex] = useState(0), [selected, setSelected] = useState<Selection>(null)
  const [canvasKey, setCanvasKey] = useState(0)
  const [source, setSource] = useState(''), [raw, setRaw] = useState(false)
  const [panel, setPanel] = useState<'inspect' | 'simulate' | 'activity'>('inspect')
  const [plan, setPlan] = useState<WorkflowPlan | null>(null), [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false), [error, setError] = useState(''), [saved, setSaved] = useState(false)
  const [confirm, setConfirm] = useState<'delete' | 'discard' | null>(null)
  const flow = draft.workflows[index]
  const recent = useMemo(() => buildTraces(view?.recent ?? []), [view?.recent])
  function showWorkflow(i: number, replaced = false) {
    if (i !== index || replaced) setCanvasKey(k => k + 1)
    setIndex(i); setSelected(null); setPlan(null)
  }
  function load(v: WorkflowView) {
    setConfirm(null); setView(v); setSource(v.yaml || 'workflows: []\n'); setError(v.error || '')
    if (v.error) { setRaw(true); return }
    setDraft({max_depth: v.max_depth, workflows: v.workflows.map(toFlow)})
    const i = Math.max(0, Math.min(index, v.workflows.length - 1))
    showWorkflow(i, flow?.id !== v.workflows[i]?.id)
    setDirty(false)
  }
  const refresh = useEffectEvent((v: WorkflowView) => {
    if (!view || (!dirty && !busy && (v.content_hash !== view.content_hash || v.error !== view.error))) load(v)
    else setView({...view, recent: v.recent})
  })
  useEffect(() => {
    const ctl = new AbortController()
    workflowApi.load(root, ctl.signal).then(v => { if (!ctl.signal.aborted) refresh(v) }).catch(e => { if (!ctl.signal.aborted) setError(errorText(e)) })
    return () => ctl.abort()
  }, [root, revision])

  function modified() { setDirty(true); setSaved(false); setPlan(null); setError('') }
  function edit(next: Draft) { modified(); setDraft(next); setSource('') }
  function change(next: Flow) { edit({...draft, workflows: draft.workflows.map((w, i) => i === index ? next : w)}) }
  function select(s: Selection) { setSelected(s); setPanel('inspect') }
  function choose(i: number) { showWorkflow(i); setPanel('inspect') }
  function locate(record: WorkflowRecord) {
    const i = draft.workflows.findIndex(w => w.id === record.workflow_id)
    if (i < 0) return
    return () => {
      showWorkflow(i, true)
      select(draft.workflows[i].actions.find(a => a.id === record.action.id)?.id ?? null)
    }
  }
  function create() {
    const id = freshID('workflow', draft.workflows.map(w => w.id))
    const rule = toFlow({id, name: tr('新工作流') + ' ' + id.split('-')[1], enabled: true, trigger: {entity: ''}, actions: []})
    edit({...draft, workflows: [...draft.workflows, rule]}); choose(draft.workflows.length)
  }
  function add(kind: Block, position?: Position) {
    if (!flow || (kind === 'trigger' && flow.trigger.entity) || (kind === 'guard' && flow.guard)) return
    const next = {...flow}
    let id: string = kind
    let edges = flow.ui.edges.slice()
    const entity = flow.trigger.entity || entities(schema)[0]
    if (kind === 'trigger') {
      next.trigger = {entity, type: values(schema, entity, 'status').length ? 'transition' : 'created'}
      const children = flow.guard ? ['guard'] : flow.actions.map(a => a.id)
      for (const to of children) if (!edges.some(e => e.to === to)) edges.push({from: 'trigger', to})
    } else if (kind === 'guard') {
      next.guard = {type: 'property', field: 'status', value: flow.trigger.to || values(schema, entity, 'status')[0] || ''}
      edges = edges.map(e => e.from === 'trigger' ? {...e, from: 'guard'} : e)
      edges.unshift({from: 'trigger', to: 'guard'})
    } else {
      id = freshID('action', ids(flow))
      const child = entities(schema).find(e => relations(schema, e, entity).length && e !== entity) || entity
      const props = kind === 'agent_prompt' ? {prompt: tr('请检查 {{path}} 并列出下一步。')}
        : kind === 'scaffold' ? {entity: child, relation: relations(schema, child, entity)[0], title: '{{title}} - ' + child}
          : {field: 'status', value: values(schema, entity, 'status').find(v => v !== flow.trigger.to) || ''}
      next.actions = [...flow.actions, {type: kind, id, ...props}]
      const from = typeof selected === 'string' && selected !== 'trigger' ? selected : start(flow)
      edges.push({from, to: id})
    }
    next.ui = {edges, positions: flow.ui.positions}
    next.ui.positions = placeBlock(next, id, position)
    change(next); select(id)
  }
  function remove() {
    if (!flow || busy) return
    if (typeof selected === 'string') change(removeNode(flow, selected))
    else if (selected) change({...flow, ui: {...flow.ui, edges: flow.ui.edges.filter(e => e !== selected)}})
    else setConfirm('delete')
    select(null)
  }
  function accept() {
    if (confirm === 'discard') return close()
    edit({...draft, workflows: draft.workflows.filter((_, i) => i !== index)})
    showWorkflow(Math.max(0, index - 1), true); setConfirm(null)
  }
  const yaml = () => raw ? source : source || writeDraft(draft)
  function toggleRaw() {
    try {
      if (raw) { const doc = readDraft(source); setDraft(doc); choose(Math.max(0, Math.min(index, doc.workflows.length - 1))) }
      else setSource(yaml())
      setRaw(!raw); setError(''); setPanel('inspect')
    } catch (e) { setError(errorText(e)) }
  }
  async function save() {
    if (busy || !view || !dirty) return
    setBusy(true); setError('')
    try {
      if (raw) readDraft(source)
      const result = await workflowApi.save({root, expected_hash: view.content_hash, yaml: yaml()})
      load(result); setSaved(true); setPanel('inspect')
    } catch (e) { setError(errorText(e)) } finally { setBusy(false) }
  }
  async function simulate(event: WorkflowSimulation) {
    setBusy(true); setPlan(null); setError('')
    try { setPlan(await workflowApi.simulate({...event, root, yaml: yaml()})) }
    catch (e) { setError(errorText(e)) } finally { setBusy(false) }
  }
  function dismiss() {
    if (confirm) setConfirm(null)
    else if (!busy) dirty ? setConfirm('discard') : close()
  }
  return <Modal title={tr('工作流设计器')} className="wf-modal" close={dismiss}>
    <div className="wf-designer" onKeyDown={e => {
      if (confirm) return
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') { e.preventDefault(); void save() }
      if (!raw && selected && ['Backspace', 'Delete'].includes(e.key) && !(e.target as HTMLElement).closest('textarea,input,select')) { e.preventDefault(); remove() }
    }}>
      <div className="modal-head wf-head" inert={!!confirm}>
        <div><Icon name="workflow" /><h2>{tr('工作流设计器')}</h2></div>
        <small role="status">{dirty ? tr('未保存') : saved ? tr('已保存') : ''}</small>
        <button className="plain-button" disabled={!view || busy} aria-pressed={raw} onClick={toggleRaw}>{raw ? tr('返回画布') : 'YAML'}</button>
        {!raw && <button className="plain-button" disabled={!flow?.trigger.entity || busy} aria-pressed={panel === 'simulate'}
          onClick={() => { setPanel(panel === 'simulate' ? 'inspect' : 'simulate'); setSelected(null) }}><Icon name="play" />{tr('模拟运行')}</button>}
        <button className="primary-button" disabled={!view || busy || !dirty} onClick={save}><Icon name="check" />{tr('保存')}</button>
        <button className="icon-button" title={tr('关闭')} onClick={dismiss}><Icon name="close" /></button>
      </div>
      {confirm && <div className="wf-confirm" role="alert">
        <span>{confirm === 'discard' ? tr('放弃未保存的工作流更改？') : tr('删除工作流“{0}”？', flow.name || flow.id)}</span>
        <button className="plain-button" autoFocus onClick={() => setConfirm(null)}>{tr('取消')}</button>
        <button className="plain-button" onClick={accept}>{confirm === 'discard' ? tr('放弃更改') : tr('删除工作流')}</button>
      </div>}
      {error && <div role="alert" className="inline-error wf-error">{error}</div>}
      {!view ? !error && <p className="wf-empty">{tr('正在读取工作流…')}</p>
        : raw ? <textarea className="wf-yaml" aria-label=".leaf/workflows.yaml" spellCheck={false} disabled={busy || !!confirm} value={source} onChange={e => { modified(); setSource(e.target.value) }} />
        : <div className="wf-workspace" inert={busy || !!confirm}>
          <aside className="wf-library">
            <h3>{tr('工作流')}<button className="icon-button" title={tr('新建工作流')} aria-label={tr('新建工作流')} onClick={create}><Icon name="plus" /></button></h3>
            <div className="wf-list">{draft.workflows.map((r, i) => <button key={i} aria-pressed={index === i} onClick={() => choose(i)}>
              <i data-enabled={r.enabled !== false} /><span>{r.name || r.id}</span>
            </button>)}</div>
            <hr /><h3>{tr('组件')}</h3>
            {blocks.map(kind => {
              const disabled = !flow || (kind === 'trigger' ? !!flow.trigger.entity : !flow.trigger.entity || (kind === 'guard' && !!flow.guard))
              return <button className="wf-block" key={kind} data-kind={kind} disabled={disabled} draggable={!disabled}
                onDragStart={e => { e.dataTransfer.setData('application/x-leaf-workflow', kind); e.dataTransfer.effectAllowed = 'copy' }}
                onClick={() => add(kind)}><Icon name={blockIcon[kind]} />{blockLabel(kind)}<i /></button>
            })}
            <p>{tr('点击或拖入左侧组件，然后从输出端口拖到输入端口。')}</p>
            <button className="wf-activity" aria-pressed={panel === 'activity'} onClick={() => setPanel(panel === 'activity' ? 'inspect' : 'activity')}>
              <Icon name="list" />{tr('最近活动')}<small title={tr('{0} 次追踪', recent.length)}>{recent.length}</small>
            </button>
          </aside>
          <main className="wf-main">
            {flow ? <>
              <header><button onClick={() => select(null)}><Icon name="settings" /><b>{flow.name || flow.id || tr('新工作流')}</b></button>
                <label><input type="checkbox" checked={flow.enabled !== false} onChange={e => change({...flow, enabled: e.target.checked})} />{tr('启用')}</label>
              </header>
              <WorkflowCanvas key={canvasKey} flow={flow} change={change} selected={selected} select={select} add={add} plan={plan} warn={setError} />
            </> : <div className="wf-empty"><Icon name="workflow" /><b>{tr('创建第一个工作流')}</b><p>{tr('选择一个实体变化，连接要自动执行的动作。')}</p>
              <button className="primary-button" onClick={create}><Icon name="plus" />{tr('新建工作流')}</button></div>}
          </main>
          <aside className="wf-details">
            {panel !== 'inspect' && <button className="icon-button wf-back" title={tr('关闭')} onClick={() => setPanel('inspect')}><Icon name="close" /></button>}
            {panel === 'activity' ? <section className="wf-inspector">
              <h3>{tr('最近活动')}</h3>
              {recent.length ? <Activity traces={recent} locate={locate} /> : <p>{tr('暂无执行记录')}</p>}
            </section>
              : !flow ? <section className="wf-inspector"><h3>{tr('工作流设置')}</h3><p>{tr('选择工作流或节点以查看设置。')}</p></section>
              : panel === 'simulate' ? <Simulation flow={flow} plan={plan} busy={busy} run={simulate} reset={() => setPlan(null)} />
              : <WorkflowInspector flow={flow} change={change} selected={selected} remove={remove} maxDepth={draft.max_depth ?? 5} setDepth={max_depth => edit({...draft, max_depth})} />}
          </aside>
        </div>}
    </div>
  </Modal>
}
