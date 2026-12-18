import {useState} from 'react'
import {useMutation, useQuery, useQueryClient} from '@tanstack/react-query'
import {agentApi, errorText} from './api'
import {hostApi} from './hostApi'
import {useDesk} from './desk'
import {groupLabel} from './groupState'
import {CapabilityTargets, accessLabel, clients, modeLabel, scopeLabel, type TargetGroup} from './CapabilityTargets'
import {distributeRules, hasOverride, inheritedRule, scopeKey, updateRule, type Kind, type Scope} from './capabilities'
import {tr} from './i18n'
import type {CapabilityRule} from './mygo'

const configKey = ['agent-capabilities']
const splitNames = (s: string) => [...new Set(s.split(/[\s,，]+/).filter(Boolean))]
const validName = /^[a-zA-Z0-9_][a-zA-Z0-9_.:-]{0,127}$/

export function CapabilityPanel({kind, root, groups}: {kind: Kind; root: string; groups: TargetGroup[]}) {
  const [group, setGroup] = useState('')
  const config = useQuery({queryKey: configKey, queryFn: agentApi.config})
  const overrides = (config.data?.capabilities || []).filter(r => hasOverride(kind, r) && !r.node && (!r.group || r.root === root && groups.some(g => g.id === r.group)))
  const [agent, setAgent] = useState('')
  const scope: Scope = {...(root && groups.some(g => g.id === group) ? {root, group} : {}), agent: agent || undefined}
  return <section className="settings-section">
    <h3>{kind === 'mcp' ? 'MCP' : 'Skill'}</h3>
    <div className="settings-grid two">
      <label>{tr('生效范围')}
        <select value={scope.group || ''} onChange={e => setGroup(e.target.value)}>
          <option value="">{tr('全局')}</option>
          {root && groups.map(g => <option key={g.id} value={g.id}>{tr('工作组 · {0}', groupLabel(g))}</option>)}
        </select>
      </label>
      <label>{tr('智能体')}
        <select value={agent} onChange={e => setAgent(e.target.value)}>
          <option value="">{tr('全部支持的智能体')}</option>
          {Object.entries(clients).filter(([id]) => kind === 'mcp' || id !== 'agy')
            .map(([id, name]) => <option key={id} value={id}>{name}</option>)}
        </select>
      </label>
    </div>
    <Editor key={scopeKey(scope)} kind={kind} scope={scope} groups={groups} />
    {!!overrides.length && <details className="cap-saved">
      <summary>{tr('已配置的目标 · {0}', overrides.length)}</summary>
      {overrides.map(item => <button key={scopeKey(item)} type="button" aria-pressed={scopeKey(item) === scopeKey(scope)}
        onClick={() => {setGroup(item.group || ''); setAgent(item.agent || '')}}>{scopeLabel(item, groups)}</button>)}
    </details>}
  </section>
}

export function NodeCapabilities({root, workflow, node, agent}: Required<Pick<Scope, 'root' | 'workflow' | 'node' | 'agent'>>) {
  const [open, setOpen] = useState<Kind>()
  const id = agent.replace(/^herdr:/, '')
  if (!root || !workflow || !node || !Object.hasOwn(clients, id)) return null
  return <>{(['mcp', 'skill'] as const).filter(kind => id !== 'agy' || kind === 'mcp').map(kind =>
    <div key={kind} className="cap-node">
      <button type="button" aria-expanded={open === kind} onClick={() => setOpen(open === kind ? undefined : kind)}>
        {kind === 'mcp' ? 'MCP' : 'Skill'}<span aria-hidden>{open === kind ? '−' : '+'}</span>
      </button>
      {open === kind && <Editor kind={kind} scope={{root, workflow, node, agent: id}} />}
    </div>)}</>
}

function Editor({kind, scope, groups = []}: {kind: Kind; scope: Scope; groups?: TargetGroup[]}) {
  const cache = useQueryClient()
  const config = useQuery({queryKey: configKey, queryFn: agentApi.config})
  const {root} = useDesk()
  const [machine, setMachine] = useState('')
  const machines = useQuery({
    queryKey: ['host-machines'], queryFn: ({signal}) => hostApi.machines(signal), retry: false,
  })
  const remotes = new Set((machines.data || []).flatMap(m => !m.local && m.name ? [m.name] : []))
  // Keep an explicitly selected peer visible even if it drops out of the list.
  if (machine) remotes.add(machine)
  const catalog = useQuery({
    queryKey: ['agent-catalog', machine, kind, root], queryFn: () => agentApi.capabilityCatalog(kind, machine),
    staleTime: 60000, retry: false,
  })
  const [draft, setDraft] = useState<CapabilityRule>()
  const [filter, setFilter] = useState('')
  const [toolInputs, setToolInputs] = useState<Record<string, string>>({})
  const [action, setAction] = useState<'distribute' | 'delete'>()
  const preview = useMutation({mutationFn: hostApi.previewLaunchPlan})
  const launch = scope.agent && Object.hasOwn(clients, scope.agent) ? {
    agent: scope.agent, root: scope.root || root || undefined, group: scope.group, workflow: scope.workflow, node: scope.node,
  } : undefined
  const current = launch && preview.variables && scopeKey(launch) === scopeKey(preview.variables)
  const plan = current && preview.data
  type Change = {value: CapabilityRule; targets?: Scope[]; remove?: boolean; saveSource?: boolean}
  const save = useMutation({
    scope: {id: 'default-agent'},
    mutationFn: async ({value, targets, remove, saveSource}: Change) => {
      const fresh = await agentApi.config()
      let next = targets && !saveSource ? fresh : updateRule(fresh, kind, remove ? scope : value)
      if (targets) next = distributeRules(next, kind, value, targets)
      await agentApi.saveConfig(next)
      return next
    },
    onSuccess: (next, change) => {
      preview.reset()
      cache.setQueryData(configKey, next)
      setAction(undefined)
      if (!change.targets || change.saveSource) {
        setDraft(undefined)
        setToolInputs({})
        setFilter('')
      }
    },
  })
  if (!config.data) return <p role="status">{config.error ? errorText(config.error) : tr('正在读取设置…')}</p>
  const rules = config.data.capabilities || []
  const own = rules.find(r => scopeKey(r) === scopeKey(scope))
  const parent = inheritedRule(rules, scope)
  const rule: CapabilityRule = draft || own || scope
  const mcp = kind === 'mcp'
  const mode = (mcp ? rule.mcp : rule.skills) || ''
  const fallback = mcp ? parent.mcp : parent.skills
  const selected = (mcp ? rule.servers : rule.skill_names) || []
  const inherited = (mcp ? parent.servers : parent.skill_names) || []
  const entries = Object.entries(catalog.data || {}).filter(([id]) => !scope.agent || scope.agent === id)
  const available = entries.flatMap(([, data]) => mcp ? data.servers : data.skills)
  const names = [...new Set([...available, ...selected, ...inherited])].sort()
  const query = filter.trim()
  const visible = names.filter(n => n.toLowerCase().includes(query.toLowerCase()))
  const choosing = mode === 'only' || mode === 'except'
  const canAdd = choosing && validName.test(query) && !names.includes(query)
  const change = (patch: CapabilityRule) => { save.reset(); setDraft({...rule, ...patch}) }
  const toggle = (name: string) => {
    const list = selected.includes(name) ? selected.filter(n => n !== name) : [...selected, name]
    if (mcp) {
      const tools = {...rule.tools}
      delete tools[name]
      setToolInputs(prev => Object.fromEntries(Object.entries(prev).filter(([key]) => key !== name)))
      change({servers: list, tools})
    } else change({skill_names: list})
  }
  const invalid = mcp && Object.values(rule.tools || {}).flat().some(name => !validName.test(name))
  const override = !!(scope.group || scope.agent || scope.workflow)
  const inherit = (value: string) => override ? tr('继承 · {0}', value) : value
  const success = save.variables?.remove ? tr('配置已删除，新会话将使用继承或默认设置。')
    : save.variables?.targets ? (draft ? tr('已下发到 {0} 个目标，来源修改尚未保存。', save.variables.targets.length)
      : tr('已下发到 {0} 个目标，新会话生效。', save.variables.targets.length)) : tr('已保存，新启动的会话生效。')
  return <fieldset className="cap-editor" disabled={save.isPending}>
    {scope.workflow && <p>{tr('单独保存到本机，按知识库、工作流和节点 ID 匹配。')}</p>}
    {mcp && !scope.agent && <label>{tr('Wuwei 工作组访问')}
      <select value={rule.workspace || ''} onChange={e => change({workspace: e.target.value || undefined})}>
        <option value="">{inherit(accessLabel(parent.workspace))}</option>
        {(scope.group || rule.workspace === 'read' ? ['read', 'metadata', 'off'] : ['metadata', 'off']).map(v => <option key={v} value={v}>{accessLabel(v)}</option>)}
      </select>
    </label>}
    <label>{mcp ? tr('外部 MCP 服务') : tr('用户 Skill')}
      <select value={mode} onChange={e => {
        const value = e.target.value || undefined
        setToolInputs({}); setFilter('')
        if (mcp) change({mcp: value, servers: value === 'only' ? parent.servers : undefined, tools: value === 'only' ? parent.tools : undefined})
        else change({skills: value, skill_names: value === parent.skills ? parent.skill_names : undefined})
      }}>
        <option value="">{inherit(modeLabel(fallback))}</option>
        {(override || mode === 'default') && <option value="default">{modeLabel()}</option>}
        {(mcp ? ['only'] : ['only', 'except', 'off']).map(v => <option key={v} value={v}>{modeLabel(v)}</option>)}
      </select>
    </label>
    <p>{mcp ? tr('仅筛选用户配置中的服务。工作组默认保留 Codex 的其他服务，Claude Code 和 Antigravity 默认不加载外部服务。')
      : tr('管理 Codex 和 Claude Code 的用户 Skill，不含插件或内置项。Claude Code 全部禁用时也会关闭斜杠命令。')}</p>
    {choosing && !selected.length && mode === 'only' && <p>{mcp ? tr('未选择服务，将不加载用户配置中的 MCP。') : tr('未选择 Skill，将禁用发现的用户 Skill。')}</p>}
    {mode !== 'off' && <div className="cap-picker">
      <div className="cap-head">
        {remotes.size > 0 && <select className="agent-select" aria-label={tr('发现来源')} value={machine} title={machine || tr('本机')}
          onChange={e => {setMachine(e.target.value); setFilter('')}}>
          <option value="">{tr('本机')}</option>
          {[...remotes].map(name => <option key={name} value={name}>{name}</option>)}
        </select>}
        <span>{choosing ? tr('已选 {0} 项', selected.length) : tr('已发现 {0} 项', new Set(available).size)}</span>
        <button type="button" className="text-button" disabled={catalog.isFetching}
          onClick={() => {void catalog.refetch(); void machines.refetch()}}>{tr('刷新列表')}</button>
      </div>
      {machine && <p>{tr('切换机器只改变列表来源，保存时仍使用当前生效范围。')}</p>}
      {catalog.error && <p role="alert">{errorText(catalog.error)}</p>}
      <div className="flex-row">
        <input type="search" aria-label={tr('按名称查找')} placeholder={choosing ? tr('查找或输入远端名称') : tr('按名称查找')} value={filter}
          onChange={e => setFilter(e.target.value)} onKeyDown={e => {
            if (e.key === 'Enter' && canAdd && !e.nativeEvent.isComposing) {e.preventDefault(); toggle(query); setFilter('')}
          }} />
        {choosing && <button type="button" className="plain-button" disabled={!canAdd} onClick={() => {toggle(query); setFilter('')}}>{tr('添加')}</button>}
      </div>
      <div className="cap-list">
        {visible.map(name => <div key={name}>
          <label className="cap-row">
            {choosing && <input type="checkbox" checked={selected.includes(name)} onChange={() => toggle(name)} />}
            <code>{name}</code>
            {!scope.agent && <small>{entries.filter(([, c]) => (mcp ? c.servers : c.skills).includes(name)).map(([id]) => id).join(', ')}</small>}
          </label>
          {mcp && scope.agent === 'codex' && selected.includes(name) &&
            <input aria-label={tr('{0} 的工具白名单', name)} placeholder={tr('工具名用逗号分隔，留空不限')} value={Object.hasOwn(toolInputs, name) ? toolInputs[name] : Array.isArray(rule.tools?.[name]) ? rule.tools[name].join(', ') : ''}
              onChange={e => {
                setToolInputs({...toolInputs, [name]: e.target.value})
                const tools = {...rule.tools}, list = splitNames(e.target.value)
                if (list.length) tools[name] = list
                else delete tools[name]
                change({tools})
              }} />}
        </div>)}
        {!visible.length && <p>{catalog.isFetching ? tr('正在读取设置…') : tr('没有匹配项')}</p>}
      </div>
      {!mode && inherited.length > 0 && <p>{tr('继承的选择 · {0}', inherited.join(', '))}</p>}
    </div>}
    {invalid && <p role="alert">{tr('请检查工具名称')}</p>}
    {launch && <div className="cap-preview-launch">
      <button type="button" className="plain-button" disabled={preview.isPending} onClick={() => preview.mutate(launch)}>
        {preview.isPending ? tr('处理中…') : machine ? tr('预览本机方案') : tr('预览生效方案')}
      </button>
      {draft && <p>{tr('预览仅使用已保存的配置。')}</p>}
      {current && preview.isError && <p role="status">{tr('无法预览，请检查 wuwei-hostd 是否正在运行。')}</p>}
      {plan && <dl className="cap-preview-plan">
        <dt>{tr('允许的 MCP')}</dt><dd>{plan.allowed_servers?.join(', ') || '—'}</dd>
        <dt>{tr('阻止的 MCP')}</dt><dd>{plan.blocked_servers?.join(', ') || '—'}</dd>
        <dt>{tr('禁用的 Skill')}</dt><dd>{plan.denied_skills?.join(', ') || '—'}</dd>
        <dt>{tr('stdio 桥接')}</dt><dd>{plan.uses_stdio_bridge ? tr('已启用') : tr('已停用')}</dd>
        <dt>{tr('额外参数')}</dt><dd>{plan.extra_args?.join('\n') || '—'}</dd>
      </dl>}
    </div>}
    <div className="cap-actions">
      {draft ? <button type="button" className="text-button" onClick={() => {setDraft(undefined); setToolInputs({}); save.reset()}}>{tr('取消')}</button>
        : hasOverride(kind, own) && <button type="button" className="text-button cap-delete" onClick={() => {save.reset(); setAction('delete')}}>{tr('删除配置')}</button>}
      {!scope.node && <button type="button" className="plain-button" disabled={!hasOverride(kind, rule) || invalid}
        onClick={() => {save.reset(); setAction('distribute')}}>{tr('下发配置')}</button>}
      <button type="button" className="primary-button" disabled={!draft || invalid} onClick={() => save.mutate({value: rule})}>{tr('保存')}</button>
    </div>
    {save.error && !action ? <p role="alert">{errorText(save.error)}</p> : <p role="status">{save.isSuccess ? success : tr('仅对新启动的会话生效。')}</p>}
    {action && <CapabilityTargets kind={kind} root={root || ''} groups={groups} rules={rules} source={rule} action={action}
      dirty={!!draft} busy={save.isPending} error={save.error ? errorText(save.error) : ''}
      cancel={() => {setAction(undefined); save.reset()}}
      confirm={(targets, saveSource) => save.mutate(action === 'delete' ? {value: rule, remove: true} : {value: rule, targets, saveSource})} />}
  </fieldset>
}
