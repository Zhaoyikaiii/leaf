import {useState} from 'react'
import {createPortal} from 'react-dom'
import {canDistribute, hasOverride, scopeKey, type Kind, type Scope} from './capabilities'
import {groupLabel} from './groupState'
import {tr} from './i18n'
import type {CapabilityRule} from './mygo'
import {Modal} from './Search'

export const clients = {codex: 'Codex', claude: 'Claude Code', agy: 'Antigravity'}
export type TargetGroup = {id: string; name: string}
export const clientName = (id?: string) => id ? clients[id as keyof typeof clients] || id : tr('全部支持的智能体')
export const modeLabel = (v?: string) => v === 'only' ? tr('仅使用所选') : v === 'except' ? tr('禁用所选') : v === 'off' ? tr('全部禁用') : tr('默认行为')
export const accessLabel = (v?: string) => v === 'off' ? tr('关闭') : v === 'metadata' ? tr('仅卡片信息') : tr('卡片信息与正文')

export function scopeLabel(scope: Scope, groups: TargetGroup[]) {
  const group = groups.find(g => g.id === scope.group)
  const area = scope.workflow ? [scope.workflow, scope.node].join(' / ') : scope.group
    ? tr('工作组 · {0}', group ? groupLabel(group) : scope.group) : tr('全局')
  return [area, clientName(scope.agent)].join(' · ')
}

function summary(kind: Kind, source: CapabilityRule) {
  const mode = kind === 'mcp' ? source.mcp : source.skills
  const names = kind === 'mcp' ? source.servers : source.skill_names
  return [kind === 'mcp' && source.workspace && accessLabel(source.workspace),
    mode && modeLabel(mode), names?.join(', ')].filter(Boolean).join(' · ')
}

type Props = {
  kind: Kind; root: string; groups: TargetGroup[]; rules: CapabilityRule[]; source: CapabilityRule
  action: 'delete' | 'distribute'; dirty: boolean; busy: boolean; error: string
  cancel: () => void; confirm: (targets: Scope[], saveSource: boolean) => void
}

export function CapabilityTargets({kind, root, groups, rules, source, action, dirty, busy, error, cancel, confirm}: Props) {
  const [checked, setChecked] = useState<string[]>([])
  const [saveSource, setSaveSource] = useState(false)
  const deleting = action === 'delete'
  const title = deleting ? tr('删除 {0} 配置', kind === 'mcp' ? 'MCP' : 'Skill') : tr('下发 {0} 配置', kind === 'mcp' ? 'MCP' : 'Skill')
  const columns = ['', 'codex', 'claude', ...(kind === 'mcp' ? ['agy'] : [])]
    .filter(agent => kind !== 'mcp' || (source.mcp || !agent) && (!Object.keys(source.tools || {}).length || agent === 'codex'))
  const rows = [{name: tr('全局'), scope: {} as Scope}, ...(root ? groups.map(g => ({name: groupLabel(g), scope: {root, group: g.id}})) : [])]
  const existing = new Set(rules.filter(r => hasOverride(kind, r)).map(scopeKey))
  const targets = rows.flatMap(row => columns.map(agent => ({...row.scope, agent: agent || undefined})))
    .filter(target => canDistribute(kind, source, target) && checked.includes(scopeKey(target)))
  const replaced = targets.filter(s => existing.has(scopeKey(s))).length
  const close = () => { if (!busy) cancel() }
  const toggle = (keys: string[], on: boolean) =>
    setChecked(prev => on ? [...new Set([...prev, ...keys])] : prev.filter(k => !keys.includes(k)))
  const submit = deleting ? tr('确认删除') : saveSource ? tr('保存并下发') : tr('确认下发')
  return createPortal(<Modal title={title} className="cap-targets" close={close}>
    <div onKeyDown={e => e.stopPropagation()}>
      <div className="modal-head"><h2>{title}</h2>
        <button type="button" className="text-button" disabled={busy} onClick={close}>{tr('取消')}</button>
      </div>
      <p className="cap-source">{scopeLabel(source, groups)}</p>
      <p>{summary(kind, source)}</p>
      {dirty && !deleting && <label className="cap-save-source">
        <input type="checkbox" checked={saveSource} disabled={busy} onChange={e => setSaveSource(e.target.checked)} />
        {tr('同时保存来源配置')}
      </label>}
      {deleting ? <p className="cap-warning">{tr('删除后将继承上级配置，没有上级时恢复默认。其他目标和本机文件保持不变。')}</p> : <>
        <div className="cap-head">
          <h3>{tr('选择下发目标')}</h3>
          <button type="button" className="text-button" disabled={!checked.length || busy} onClick={() => setChecked([])}>{tr('清空选择')}</button>
        </div>
        <div className="cap-matrix">
          <table>
            <thead><tr><th scope="col">{tr('生效范围')}</th>
              {columns.map(agent => {
                const keys = rows.map(row => ({...row.scope, agent: agent || undefined}))
                  .filter(t => t.group && canDistribute(kind, source, t)).map(scopeKey)
                const all = keys.every(key => checked.includes(key))
                return <th scope="col" key={agent}>
                  <span>{agent ? clientName(agent) : tr('默认配置')}</span>
                  {!!keys.length && <button type="button" className="text-button" disabled={busy}
                    onClick={() => toggle(keys, !all)}>{all ? tr('取消全选') : tr('全选工作组')}</button>}
                </th>
              })}
            </tr></thead>
            <tbody>{rows.map(row => <tr key={scopeKey(row.scope)}>
              <th scope="row">{row.name}</th>
              {columns.map(agent => {
                const target = {...row.scope, agent: agent || undefined}
                const key = scopeKey(target)
                return <td key={key}>{canDistribute(kind, source, target)
                  ? <label><input type="checkbox" aria-label={scopeLabel(target, groups)} disabled={busy}
                    checked={checked.includes(key)} onChange={e => toggle([key], e.target.checked)} />
                    {existing.has(key) && <small>{tr('已配置')}</small>}</label>
                  : <span>{tr('来源')}</span>}</td>
              })}
            </tr>)}</tbody>
          </table>
        </div>
        <p>{tr('默认配置适用于未单独配置的智能体。全局行影响所有知识库。')}</p>
        {kind === 'mcp' && !!source.workspace && <p>{tr('工作组访问权限仅下发到默认列。')}</p>}
        {kind === 'mcp' && !!Object.keys(source.tools || {}).length && <p>{tr('带有工具白名单的配置只能下发到 Codex。')}</p>}
        <p>{tr('仅复制当前页显式设置的选项，新会话生效。')}</p>
      </>}
      {error && <p role="alert">{error}</p>}
      <div className="modal-actions">
        {!deleting && <span role="status">{tr('已选 {0} 个目标，其中 {1} 个已有配置', targets.length, replaced)}</span>}
        <button type="button" className="primary-button" data-danger={deleting} disabled={busy || (!deleting && !targets.length)}
          onClick={() => confirm(targets, saveSource)}>{busy ? tr('处理中…') : submit}</button>
      </div>
    </div>
  </Modal>, document.body)
}

