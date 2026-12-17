import {useMemo} from 'react'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {followUpTargets, toggleFollowUp, type FollowUpIdea} from './workflowFollowUp'

export function WorkflowFollowUpMap({report, focus, options, selected: selection, includeContext, chooseTargets, chooseDirections}: {
  report: string
  includeContext: boolean
  focus: string[]
  options: Pick<FollowUpIdea, 'label' | 'id' | 'icon'>[]
  selected: string[]
  chooseTargets: (targets: string[]) => void
  chooseDirections: (directions: string[]) => void
}) {
  const targets = useMemo(() => followUpTargets(report), [report])
  const selected = selection.filter(id => options.some(option => option.id === id))
  const title = report.split('\n', 1)[0]
  return <section className="wf-follow-map" aria-label={tr('跟进脑图')}>
    <div className="wf-follow-root">
      <Icon name="workflow" /><strong>{title}</strong>
    </div>
    <div className="wf-follow-branches">
      <div role="group" aria-label={tr('跟进对象')}>
        <strong>{tr('跟进对象')} · {includeContext ? focus.length || 1 : 0}</strong>
        <button type="button" disabled={!includeContext} aria-pressed={includeContext && !focus.length} onClick={() => chooseTargets([])}>
          <Icon name={includeContext && !focus.length ? 'check' : 'layers'} /><span>{tr('本次运行')}</span>
        </button>
        {targets.map(node => <button key={node.value} type="button" title={node.value}
          disabled={!includeContext} aria-pressed={includeContext && focus.includes(node.value)} onClick={() => chooseTargets(toggleFollowUp(focus, node.value))}>
          <Icon name={includeContext && focus.includes(node.value) ? 'check' : node.icon} /><span>{node.label}</span>
        </button>)}
      </div>
      <div role="group" aria-label={tr('跟进方向')}>
        <strong>{tr('跟进方向')} · {selected.length}</strong>
        {options.map(node => <button key={node.id} type="button"
          aria-pressed={selected.includes(node.id)} onClick={() => chooseDirections(toggleFollowUp(selected, node.id))}>
          <Icon name={selected.includes(node.id) ? 'check' : node.icon} /><span>{node.label}</span>
        </button>)}
      </div>
    </div>
    <p>{tr('对象和方向均可多选，编辑草稿后一起发送。')}</p>
  </section>
}
