import {useEffect, useRef, useState} from 'react'
import {useMutation, useQuery, useQueryClient} from '@tanstack/react-query'
import {copyText, errorText} from './api'
import {
  appendHostEvent, formatEventTime, groupAgentsByMachine, hostApi, summarizeHostEvent,
  type HostAgent, type HostAgentsResponse, type HostEvent, type HostInfo,
} from './hostApi'
import {tr} from './i18n'

export function HostMonitorPanel({root}: {root: string}) {
  const [includeUnmanaged, setIncludeUnmanaged] = useState(true)
  const info = useQuery({queryKey: ['host-info'], queryFn: ({signal}) => hostApi.info(signal), gcTime: 0})
  const agents = useQuery({
    queryKey: ['host-agents', root, includeUnmanaged],
    queryFn: ({signal}) => hostApi.agents({root, unmanaged: includeUnmanaged}, signal),
    enabled: info.isSuccess, refetchInterval: 15000, gcTime: 0,
  })
  return <section className="settings-section host-monitor-panel">
    <div className="host-monitor-head">
      <h3>{tr('宿主机代理与实时事件')}</h3>
      <label><input type="checkbox" checked={includeUnmanaged} onChange={e => setIncludeUnmanaged(e.target.checked)} />
        {tr('包含外部进程')}</label>
      <button className="text-button" type="button" disabled={info.isFetching || agents.isFetching}
        onClick={() => {void info.refetch(); if (info.isSuccess) void agents.refetch()}}>{tr('刷新')}</button>
    </div>
    {info.isError ? <p className="host-monitor-offline" role="status">{tr('请启动 bin/wuwei-hostd 或设置 WUWEI_HOSTD_ADDR，然后刷新。')}</p>
      : !info.data ? <p role="status">{tr('正在读取状态…')}</p> : <>
        <HostDetails info={info.data} />
        {agents.isError && <p role="status">{tr('无法读取代理列表，请刷新重试。')}</p>}
        {agents.isPending && <p role="status">{tr('正在读取状态…')}</p>}
        <Agents key={root} root={root} data={agents.data} />
        <LiveEvents unmanaged={includeUnmanaged} refreshed={info.dataUpdatedAt} />
      </>}
  </section>
}

function HostDetails({info}: {info: HostInfo}) {
  const copy = useMutation({mutationFn: copyText})
  const host = [...new Set([info.machine_id, info.hostname].filter(Boolean))].join(' / ')
  const installed = (info.installed_clis || []).filter(cli => cli.available)
  const endpoint = info.hook_endpoint
  return <div className="host-monitor-info">
    <div className="host-monitor-line">
      <code className="host-monitor-fill" title={host}>{host}</code>
      <span>{info.herdr_embedded ? tr('内嵌 Herdr') : 'Herdr'} <code>{info.herdr_version || '—'}</code></span>
      <code title={installed.map(cli => cli.name).join(', ')}>CLI · {installed.length}</code>
    </div>
    {endpoint && <div className="host-monitor-line">
      <code className="host-monitor-fill" title={endpoint}>{endpoint}</code>
      <button type="button" className="text-button" disabled={copy.isPending} onClick={() => copy.mutate(endpoint)}
        onBlur={() => copy.reset()}>{copy.isSuccess ? tr('已复制') : copy.error ? tr('复制失败') : tr('复制')}</button>
    </div>}
  </div>
}

const agentName = (a: HostAgent) => a.name || a.address || a.title || a.agent_id

function MachineHeader({machine, local, count}: {machine: string; local: boolean; count: number}) {
  const cache = useQueryClient()
  const connect = useMutation({
    mutationFn: hostApi.connectMachine,
    onSuccess: () => Promise.all([
      ['host-info'], ['host-agents'], ['host-machines'], ['agent-catalog', machine], ['herdr'],
    ].map(queryKey => cache.invalidateQueries({queryKey}))),
  })
  return <>
    <div className="host-monitor-line">
      <strong className="host-monitor-fill" title={machine}>{local ? tr('本机 · {0}', machine) : machine}</strong>
      <code>{count}</code>
      {!local && <button type="button" className="text-button" disabled={connect.isPending}
        aria-label={tr('同步并重连 {0}', machine)} onClick={() => connect.mutate(machine)}>
        {connect.isPending ? tr('处理中…') : tr('同步/重连')}
      </button>}
    </div>
    {connect.error && <p role="alert">{errorText(connect.error)}</p>}
  </>
}

function Agents({root, data}: {root: string; data?: HostAgentsResponse}) {
  const agents = data?.agents || []
  const groups = groupAgentsByMachine(agents, data?.machines || [])
  const codex = 'codex-structured:' + root
  const [target, setTarget] = useState(codex)
  const [conversation, setConversation] = useState('')
  const [text, setText] = useState('')
  const input = useRef<HTMLInputElement>(null)
  const targets = agents.filter(a => a.controllable && a.agent_id)
  const available = target === codex || target === 'agy-conv:' || target === conversation || targets.some(a => a.agent_id === target)
  const send = useMutation({
    mutationFn: hostApi.sendPrompt,
    onSuccess: (result, req) => {
      if (!result.accepted) return
      setText('')
      if (req.agent_id.startsWith('agy-conv:') && result.conversation_id) {
        const id = 'agy-conv:' + result.conversation_id
        setConversation(id)
        setTarget(id)
      }
    },
  })
  const select = (id: string) => {send.reset(); setTarget(id)}
  const canSend = available && !!text.trim() && !send.isPending
  return <>
    {!!groups.length && <div className="host-monitor-list">
      {groups.map(({machine, local, agents}) => <div key={machine}>
        <MachineHeader machine={machine} local={local} count={agents.length} />
        {agents.map(a => <div className="host-monitor-agent" key={a.agent_id}>
          <div className="host-monitor-line">
            <strong>{a.kind || '—'}</strong>
            <code className="host-monitor-fill" title={a.agent_id}>{agentName(a)}</code>
            <span>{a.source === 'AGENT_SOURCE_UNMANAGED_PROCESS' ? tr('外部') : a.source === 'AGENT_SOURCE_NATIVE_API' ? 'API' : tr('托管')}</span>
            {a.controllable && a.agent_id && <button type="button" className="text-button" disabled={send.isPending}
              onClick={() => {select(a.agent_id); input.current?.focus()}}>{tr('发消息')}</button>}
          </div>
          <div className="host-monitor-line">
            <code>PID {a.pid || '—'}</code>
            <span title={a.status?.message}>{a.status?.state || a.state || '—'}</span>
            <code className="host-monitor-fill" title={a.cwd}>{a.cwd || '—'}</code>
          </div>
        </div>)}
      </div>)}
    </div>}
    {data && !agents.length && <p>{tr('暂无运行中的代理')}</p>}
    <form className="host-monitor-prompt" onSubmit={e => {
      e.preventDefault()
      if (canSend) send.mutate({agent_id: target, text: text.trim()})
    }}>
      <select aria-label={tr('目标代理')} title={target} value={target} disabled={send.isPending} onChange={e => select(e.target.value)}>
        {!available && <option disabled value={target}>{target}</option>}
        {targets.map(a => <option key={a.agent_id} value={a.agent_id}>{a.kind} · {a.agent_id}</option>)}
        <option value={codex}>Codex · structured</option>
        <option value="agy-conv:">{tr('agy · 新会话')}</option>
        {conversation && <option value={conversation}>{conversation}</option>}
      </select>
      <input ref={input} aria-label={tr('输入消息')} placeholder={tr('输入消息')} value={text}
        disabled={send.isPending} onChange={e => setText(e.target.value)} />
      <button className="primary-button" type="submit" disabled={!canSend}>{tr('发送')}</button>
    </form>
    {!available && data && <p role="status">{tr('目标代理已不可用，请重新选择。')}</p>}
    {!send.isIdle && <p className="host-monitor-reply" role="status">
      {send.isPending ? tr('发送中…') : send.error ? errorText(send.error) : send.data?.reply_text ||
        (!send.data?.accepted ? tr('消息未被接受') : send.data.turn ? tr('已接受 · 第 {0} 轮', send.data.turn) : tr('已发送'))}
    </p>}
  </>
}

function LiveEvents({unmanaged, refreshed}: {unmanaged: boolean; refreshed: number}) {
  const [paused, setPaused] = useState(false)
  const [disconnected, setDisconnected] = useState(false)
  const [events, setEvents] = useState<HostEvent[]>([])
  const cursor = useRef<HostEvent['seq']>(undefined)
  const lastSnapshot = useRef(0)
  useEffect(() => {
    if (paused) return
    const controller = new AbortController()
    const {signal} = controller
    let close: (() => void) | undefined
    const receive = (ev: HostEvent) => {
      setDisconnected(false)
      if (ev.seq) cursor.current = ev.seq
      if (!ev.heartbeat) setEvents(list => appendHostEvent(list, ev))
    }
    async function connect() {
      // A subscription replays all retained events. Start with just the latest window.
      if (lastSnapshot.current !== refreshed) {
        const recent = await hostApi.recentEvents({limit: 80}, signal).catch(() => undefined)
        if (signal.aborted) return
        if (recent) {
          lastSnapshot.current = refreshed
          // A restarted daemon has a new sequence space. Drop the previous cursor on refresh.
          if (BigInt(recent.events?.at(-1)?.seq || 0) < BigInt(cursor.current || 0)) {
            cursor.current = undefined
            setEvents([])
          }
          if (cursor.current === undefined) recent.events?.forEach(receive)
        }
      }
      close = hostApi.subscribeEvents({unmanaged, after_seq: cursor.current}, receive, () => setDisconnected(true))
    }
    void connect().catch(() => {if (!signal.aborted) setDisconnected(true)})
    return () => {controller.abort(); close?.()}
  }, [paused, unmanaged, refreshed])

  const visible = unmanaged ? events : events.filter(ev => ev.layer !== 'EVENT_SOURCE_LAYER_PROCESS'
    && ev.lifecycle?.agent?.source !== 'AGENT_SOURCE_UNMANAGED_PROCESS')
  return <div className="host-monitor-stream">
    <div className="host-monitor-head">
      <strong>{tr('实时事件流')}</strong><code>{visible.length}</code>
      <button type="button" className="text-button" onClick={() => setPaused(!paused)}>{paused ? tr('继续') : tr('暂停')}</button>
      <button type="button" className="text-button" disabled={!events.length} onClick={() => setEvents([])}>{tr('清空')}</button>
    </div>
    {disconnected && !paused && <p role="status">{tr('事件流已断开，可刷新重试。')}</p>}
    {!visible.length && !disconnected && <p>{paused ? tr('已暂停') : tr('等待事件…')}</p>}
    <div className="host-monitor-list">
      {visible.slice().reverse().map((ev, i) => {
        const {layer, summary, detail} = summarizeHostEvent(ev)
        return <div className="host-monitor-event" key={Number(ev.seq) > 0 ? ev.seq : 'unsequenced-' + i}>
          <span title={String(ev.seq || '—')}>#{ev.seq || '—'}</span>
          <time>{formatEventTime(ev.timestamp_ms)}</time>
          <span>{layer}</span>
          <span title={ev.agent_id}>{ev.agent_id || ev.agent_kind || '—'}</span>
          <span title={detail || summary}>{summary}</span>
        </div>
      })}
    </div>
  </div>
}
