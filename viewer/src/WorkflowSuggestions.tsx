import {herdrAgentId} from './agentModels'
import {memo, useEffect, useEffectEvent, useRef} from 'react'
import {Reading} from './Reading'
import {canFailOver} from './agentState'
import {AgentModelPicker} from './AgentModelPicker'
import type {AgentProvider} from './api'
import {useDesk} from './desk'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {useWorkflowTextAgent} from './useWorkflowTextAgent'
import {buildIdeaPrompt, followUpActivity, followUpNotePath, followUpSnapshot, parseFollowUpIdeas, previewFollowUpTitles, spanLabel, type FollowUpIdea, type FollowUpSpan} from './workflowFollowUp'
import {formatDuration} from './workflows'

export type RunSuggestions = {
  report: string
  started: number
  activity?: string
  preview?: string[]
  provider?: string
  model?: string
  initialProvider?: string
  ideas?: FollowUpIdea[]
  error?: string
}

// Each pending run owns its own temporary session, independent of the follow-up chat.
export function SuggestionRequest({report, initialProvider, backup, update}: {
  report: string
  initialProvider?: string
  backup: string
  update: (result: Partial<RunSuggestions>) => void
}) {
  const {providers, card, error, send, reset} = useWorkflowTextAgent(initialProvider)
  const started = useRef('')
  const alternate = useRef('')
  const publish = useEffectEvent(update)
  const sendRequest = useEffectEvent(send)
  const resetSession = useEffectEvent(reset)
  const activity = followUpActivity(card)
  const reply = card.messages.at(-1)
  const text = reply?.role === 'assistant' && !reply.done ? reply.text : ''
  const completed = reply?.role === 'assistant' && reply.done ? reply : undefined
  useEffect(() => {
    const preview = previewFollowUpTitles(text, report)
    publish(preview.length ? {activity, preview} : {activity})
  }, [activity, text, report])
  useEffect(() => {
    if (!providers) return
    if (error || !providers.length) {
      publish({error: error || tr('未找到可用的 Herdr 智能体')})
      return
    }
    if (started.current !== card.id && card.provider) {
      alternate.current = !started.current && backup !== card.provider ? backup : ''
      started.current = card.id
      publish({provider: card.provider, preview: []})
      void sendRequest(tr('AI 建议方向'), buildIdeaPrompt(report))
      return
    }
    if (!completed) return
    if (alternate.current && backup === alternate.current && providers.some(p => p.id === backup) && canFailOver(completed)) {
      resetSession(backup)
      return
    }
    const ideas = completed.error || completed.cancelled ? [] : parseFollowUpIdeas(completed.text, report)
    publish(ideas.length ? {ideas, provider: card.provider, model: completed.model} : {error: completed.error || tr('未能生成可用的方向，请重试。')})
  }, [report, providers, card.id, card.provider, completed, error, backup])
  return null
}

export interface FollowUpThread {
  runId: string
  report: string
  pick?: FollowUpIdea
  provider?: string
  attach: (node: HTMLDivElement | null) => void
  restored?: boolean
  turns: FollowUpSpan[]
}

type OpenNote = {onOpenNote?: (path: string) => void}

const FollowUpMarkdown = memo(function FollowUpMarkdown({text, onOpenNote}: OpenNote & {text: string}) {
  const {root, nodes} = useDesk()
  const content = /^\uFEFF?---[ \t]*\r?\n/.test(text) ? '\n' + text : text
  return <Reading doc={{path: 'FollowUp.md', title: '', content, content_hash: '', links: [], headings: []}}
    open={path => onOpenNote?.(path)} messageLink={target => {
      return onOpenNote && followUpNotePath(target, root, nodes)
    }} />
})

function SpanTurn({span, latest, now, onOpenNote}: OpenNote & {span: FollowUpSpan; latest: boolean; now: number}) {
  const output = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  useEffect(() => {
    if (follow.current && output.current && !span.finished) output.current.scrollTop = output.current.scrollHeight
  }, [span.reply, span.finished])
  const duration = formatDuration(Math.max(0, (span.finished ?? now) - span.started))
  return <details className="wf-follow-turn" data-status={span.status} open={latest || !span.finished}>
    <summary>
      <Icon name="right" /><time>{new Date(span.started).toLocaleTimeString()}</time>
      {span.provider && <code>{[span.provider, span.model].filter(Boolean).join(' · ')}</code>}
      {!latest && <b className="wf-outcome-badge" data-verdict={span.status}>{spanLabel(span)}</b>}
      <span>{span.request}</span><small>{duration}</small>
    </summary>
    <p className="wf-follow-request">{span.request}</p>
    {span.activity && <div className="wf-follow-activity" role="status">
      <i className="wf-live-dot" data-status={span.status} />{span.activity}
    </div>}
    {!!span.tools.length && <details className="wf-follow-tools">
      <summary>{tr('工具调用 {0} 次', span.tools.length)} · {span.tools.at(-1)}</summary>
      <ol>{span.tools.map((name, i) => <li key={i}>{name}</li>)}</ol>
    </details>}
    {span.terminal && <code>{span.terminal}</code>}
    {span.reply && <div className="wf-follow-answer agent-markdown" ref={output} onScroll={e => {
      const el = e.currentTarget
      follow.current = el.scrollHeight - el.clientHeight - el.scrollTop < 32
    }}><FollowUpMarkdown text={span.reply} onOpenNote={onOpenNote} /></div>}
  </details>
}

export function WorkflowSuggestions({result, threads, current, choose, dismiss, retry, now, onOpenNote, run, choices, backup, chooseBackup}: OpenNote & {
  choices: AgentProvider[]
  backup: string
  chooseBackup: (provider: string) => void
  run: {name: string; time: string; status: string; sourcePath?: string}
  result?: RunSuggestions
  threads: [string, FollowUpThread][]
  current: string
  choose: (idea?: FollowUpIdea, resume?: string) => void
  dismiss: () => void
  retry: () => void
  now: number
}) {
  const {ideas, error} = result ?? {}
  const {saveAINote, root} = useDesk()
  function saveSnapshot() {
    const timestamp = new Date(run.time).toLocaleString()
    saveAINote({
      title: tr('保存跟进到知识库'),
      sourcePath: run.sourcePath,
      suggestedPath: tr('工作流跟进 {0}.md', timestamp.replace(/[^0-9]+/g, '-')),
      body: followUpSnapshot(run.name, timestamp, run.status, ideas ?? [], threads.map(([, thread]) => thread)),
    })
  }
  const branches: (FollowUpIdea | undefined)[] = [...(ideas ?? [])]
  if (threads.some(([, t]) => !t.pick)) branches.push(undefined)
  return <ol className="wf-atree wf-follow-trace" aria-label={tr('AI 跟进')}>
    <li className="wf-atree-item">
      <span className="wf-atree-rail"><span className="wf-atree-node"><Icon name="workflow" /></span></span>
      <div>
        <div className="wf-atree-leaf">
          <b>{tr('AI 跟进')}</b>
          {!ideas && result?.provider && <code>{result.provider}</code>}
          {ideas && <span className="wf-atree-meta">{tr('{0} 个方向', ideas.length)}</span>}
          {ideas && result?.model && <code>{tr('建议来自 {0}', result.model)}</code>}
          {ideas && result?.provider && <div className="wf-model-pair">
            {tr('新跟进')} · {herdrAgentId(choices, result.provider) || tr('默认智能体')}
            <AgentModelPicker root={root} provider={herdrAgentId(choices, result.provider)} />
          </div>}
          {(ideas || threads.some(([, t]) => t.turns.length)) &&
            <button type="button" className="text-button" onClick={saveSnapshot}><Icon name="file" />{tr('保存跟进到知识库')}</button>}
          {ideas && !threads.some(([, thread]) => thread.pick) &&
            <button type="button" className="icon-button" aria-label={tr('关闭建议')} onClick={dismiss}><Icon name="close" /></button>}
          {result && !ideas && <>
            <span role={error ? 'alert' : 'status'}>{error || tr('正在根据本次运行结果生成跟进方向…')}</span>
            {!error && <span className="wf-follow-activity">
              <i className="wf-live-dot" data-status="running" />{result.activity}
              <time>{formatDuration(Math.max(0, now - result.started))}</time>
            </span>}
            {error && <button type="button" className="text-button" onClick={retry}>{tr('重试')}</button>}
            <button type="button" className="icon-button" aria-label={error ? tr('关闭建议') : tr('停止生成')} onClick={dismiss}>
              <Icon name={error ? 'close' : 'stop'} />
            </button>
          </>}
          {(choices.length > 1 || backup || error) && <label className="wf-backup"
            title={tr('仅在生成建议或首次只读调查建议方向遇到地区限制、限流或服务不可用时，自动将请求和上下文交给备用智能体一次。后续对话、执行方案和自定义跟进需手动重试。')}>
            {tr('备用智能体')}
            <select className="agent-select" value={backup} onChange={e => chooseBackup(e.target.value)}>
              <option value="">{tr('不自动切换')}</option>
              {backup && !choices.some(p => p.id === backup) && <option disabled value={backup}>{backup} · {tr('不可用')}</option>}
              {choices.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          </label>}
          {backup && choices.some(p => p.id === backup) && <AgentModelPicker root={root} provider={backup} />}
        </div>
        <ol className="wf-follow-spans">
          {!ideas && !error && result?.preview?.map((title, i) =>
            <li key={i} className="wf-follow-preview"><Icon name="check" />{title}</li>)}
          {branches.map(idea => {
            const thread = threads.find(([, t]) => t.pick?.id === idea?.id)
            const session = thread?.[0]
            const history = thread?.[1].turns ?? []
            const last = history.at(-1)
            const status = last?.status
            const label = last ? spanLabel(last) : !idea ? tr('草稿') : !session ? tr('开始跟进')
              : choices.length ? tr('待跟进') : tr('不可用')
            return <li key={idea?.id ?? 'manual'} data-current={!!session && current === session}>
              <button type="button" className="wf-follow-branch" onClick={() => choose(idea, session)}>
                <i className="wf-live-dot" data-status={status} />
                <strong>{idea?.label || tr('自定义跟进')}</strong>
                <span className="wf-outcome-badge" data-verdict={status}>{label}</span>
                <Icon name={!session ? 'play' : current === session ? 'down' : 'right'} />
              </button>
              {idea && <p>{idea.reason}</p>}
              {history.map(span => <SpanTurn key={span.id} span={idea && !span.provider ? {...span, provider: result?.provider} : span}
                latest={last === span} now={now} onOpenNote={onOpenNote} />)}
              {thread && <div className="wf-follow-inline" ref={thread[1].attach} />}
            </li>
          })}
        </ol>
      </div>
    </li>
  </ol>
}
