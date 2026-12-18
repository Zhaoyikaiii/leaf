import {useLayoutEffect, useMemo, useRef, useState} from 'react'
import {providerName} from './agentLabels'
import {AgentModelPicker} from './AgentModelPicker'
import {useDesk} from './desk'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {buildPromptRevision, latestPromptRevision, readPromptRevision} from './promptRevision'
import {useWorkflowTextAgent} from './useWorkflowTextAgent'

// Keep the session in the node editor so expanding the editor does not start a new turn.
export function usePromptAssistant(value: string) {
  const agent = useWorkflowTextAgent()
  const [input, setInput] = useState('')
  const [sources, setSources] = useState<Record<string, string>>({})
  const revision = useMemo(() => latestPromptRevision(agent.card.messages, sources, value), [agent.card.messages, sources, value])

  async function send() {
    const request = input.trim()
    const base = revision && !revision.stale ? revision.prompt : value
    const sent = await agent.send(request, buildPromptRevision(base, request, agent.card.messages), turn => {
      setSources(prev => ({...prev, [turn]: value}))
      setInput('')
    })
    if (!sent) setInput(prev => prev || request)
  }

  function reset(provider?: string) {
    if (agent.busy) return
    setSources({})
    agent.reset(provider)
  }

  return {...agent, revision, input, setInput, reset, send}
}

export function WorkflowPromptAI({chat, apply}: {
  chat: ReturnType<typeof usePromptAssistant>
  apply: (next: string) => void
}) {
  const {openSettings, root} = useDesk()
  const {providers, card, busy, input, setInput, error, revision, reset, send, cancel} = chat
  const feed = useRef<HTMLDivElement>(null)
  const composer = useRef<HTMLTextAreaElement>(null)
  const canSend = !!card.provider && !!input.trim() && !busy
  const continuing = !!revision && !revision.stale && !revision.applied
  useLayoutEffect(() => {
    const thread = feed.current
    if (!thread) return
    // Follow streaming text, then let the user read a long revision from its beginning.
    const last = thread.lastElementChild
    if (last && continuing && card.messages.at(-1)?.id === revision?.id) {
      thread.scrollTop += last.getBoundingClientRect().top - thread.getBoundingClientRect().top - 10
    } else thread.scrollTop = thread.scrollHeight
  }, [card.messages, continuing, revision?.id])

  function submit() {
    if (!canSend) return
    void send()
    composer.current?.focus({preventScroll: true})
  }

  return <section className="wf-prompt-ai" aria-label={tr('AI 修改提示词')}>
    <header>
      <span className="wf-prompt-title"><Icon name="sparkles" />{tr('AI 修改')}</span>
      {!!providers?.length && <select className="agent-select" aria-label={tr('选择 AI Agent')} value={card.provider}
        disabled={busy} onChange={e => reset(e.target.value)}>
        {providers.map(p => <option key={p.id} value={p.id}>{providerName(p)}</option>)}
      </select>}
      <AgentModelPicker root={root} provider={card.provider} disabled={busy} />
      {!!card.messages.length && <button type="button" className="icon-button" title={tr('新建对话')}
        aria-label={tr('新建对话')} disabled={busy} onClick={() => reset()}><Icon name="refresh" /></button>}
    </header>
    {!!card.messages.length && <div className="wf-prompt-thread" ref={feed} role="log">
      {card.messages.map(msg => {
        const change = readPromptRevision(msg)
        const text = change ? change.summary : msg.role === 'assistant' ? msg.text.replace(/<\/?wuwei_prompt>/g, '') : msg.text
        return <div key={msg.id} data-role={msg.role}>
          {text && <p>{text}</p>}
          {change && <details open={revision?.id === msg.id && !revision.applied}>
            <summary>{tr('修改预览')} · {tr('{0} 字', change.prompt.length)}</summary>
            <pre>{change.prompt}</pre>
          </details>}
          {!msg.done && <small>{tr('生成中…')}</small>}
          {msg.cancelled && <small>{tr('已停止生成')}</small>}
          {msg.error && <small role="alert">{msg.error}</small>}
          {msg.done && !text && !change && !msg.error && !msg.cancelled && <small>{tr('未收到文本回复，请重试')}</small>}
        </div>
      })}
    </div>}
    {revision && !busy && <div className="wf-prompt-decision">
      {revision.applied ? <span><Icon name="check" />{tr('已应用到提示词')}</span>
        : revision.stale ? <span role="status">{tr('原文已更改，下次修改将以当前内容为准。')}</span>
        : <>{revision.removed.length
          ? <span role="status">{tr('这版移除了变量 {0}', revision.removed.join(' '))}</span>
          : <span>{tr('可继续修改')}</span>}
          <button type="button" className="primary-button"
          onClick={() => apply(revision.prompt)}><Icon name="check" />{tr('应用修改')}</button></>}
    </div>}
    {error && <p role="alert">{error}</p>}
    {providers?.length === 0 && <div className="wf-prompt-decision">
      <span>{tr('未找到可用的 Herdr 智能体')}</span>
      <button className="text-button" type="button" onClick={() => openSettings('machines')}>{tr('AI 设置')}</button>
    </div>}
    <div className="wf-prompt-compose">
      <textarea ref={composer} aria-label={tr('提示词修改要求')} rows={2} value={input}
        placeholder={continuing ? tr('继续调整这版提示词…') : tr('告诉 AI 怎么改，例如精简步骤，最后用表格汇总…')}
        onChange={e => setInput(e.target.value)}
        onKeyDown={e => {
          if (e.key !== 'Enter' || e.shiftKey || e.nativeEvent.isComposing || e.keyCode === 229) return
          e.preventDefault()
          submit()
        }} />
      {busy ? <button type="button" className="agent-stop-btn" aria-label={tr('停止生成')} title={tr('停止生成')}
        disabled={card.status === 'cancelling'} onClick={() => void cancel()}><Icon name="stop" /></button>
        : <button type="button" className="primary-button agent-send-btn" disabled={!canSend}
          aria-label={tr('发送')} title={tr('Enter 发送，Shift + Enter 换行')} onClick={submit}><Icon name="arrowUp" /></button>}
    </div>
  </section>
}
