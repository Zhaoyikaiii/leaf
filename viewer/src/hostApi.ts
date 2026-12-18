import {tr} from './i18n.ts'
import type {AddMachineRequest} from './mygo.ts'

declare const WUWEI_API_ORIGIN: string

// protojson omits default values and serializes uint64 fields as decimal strings.
type UInt64 = string | number
export interface HostInstalledCli {
  name?: string; available?: boolean; path?: string; version?: string
}
export interface HostInfo {
  machine_id?: string; hostname?: string; os?: string; arch?: string; hostd_version?: string
  herdr_core_name?: string; herdr_version?: string; herdr_embedded?: boolean
  hook_endpoint?: string; installed_clis?: HostInstalledCli[]
}
export interface HostMachine {
  name?: string; host?: string; id?: string; target?: string; state?: string; version?: string
  session?: string; temporary?: boolean; via?: boolean; local?: boolean
}
export interface HostAgentStatus {
  state?: string; kind?: string; message?: string; title?: string; progress?: number; app?: string
}
export interface HostAgent {
  agent_id: string; machine?: string; kind?: string; address?: string; pid?: number
  source?: 'AGENT_SOURCE_UNSPECIFIED' | 'AGENT_SOURCE_MANAGED_HERDR' | 'AGENT_SOURCE_UNMANAGED_PROCESS' | 'AGENT_SOURCE_NATIVE_API'
  name?: string; title?: string; cwd?: string; state?: string; status?: HostAgentStatus
  turn?: UInt64; cols?: number; rows?: number; labels?: Record<string, string>
  vault_root?: string; group_id?: string; controllable?: boolean
  transport?: 'TRANSPORT_MODE_UNSPECIFIED' | 'TRANSPORT_MODE_HERDR_PTY' | 'TRANSPORT_MODE_CODEX_STRUCTURED' | 'TRANSPORT_MODE_AGY_CONVERSATION'
  created_ms?: UInt64; updated_ms?: UInt64; exit_code?: number; has_exit_code?: boolean; argv?: string[]
}
export interface HostAgentsResponse {
  agents?: HostAgent[]; machines?: HostMachine[]
}

const layers = {
  EVENT_SOURCE_LAYER_UNSPECIFIED: '—',
  EVENT_SOURCE_LAYER_HERDR: 'Herdr',
  EVENT_SOURCE_LAYER_PROCESS: 'Process',
  EVENT_SOURCE_LAYER_HOOK: 'Hook',
  EVENT_SOURCE_LAYER_TRANSCRIPT: 'Transcript',
  EVENT_SOURCE_LAYER_PROTOCOL: 'Protocol',
}
export interface HostEvent {
  seq?: UInt64; timestamp_ms?: UInt64; machine?: string; agent_id?: string; agent_kind?: string
  layer?: keyof typeof layers
  lifecycle?: {action?: string; agent?: HostAgent}
  status_changed?: {status?: HostAgentStatus; turn?: UInt64; title?: string}
  tool?: {
    phase?: string; tool_call_id?: string; tool_name?: string; input_json?: string
    output_json?: string; is_error?: boolean; hook_name?: string
  }
  message?: {role?: string; text?: string; delta?: boolean; final?: boolean; turn_id?: string}
  permission?: {request_id?: string; tool_name?: string; title?: string; input_json?: string; options?: string[]}
  heartbeat?: {live_agents?: UInt64}
}
export interface HostLaunchPlan {
  agent?: string; allowed_servers?: string[]; blocked_servers?: string[]; denied_skills?: string[]
  extra_args?: string[]; env_overrides?: Record<string, string>; uses_stdio_bridge?: boolean
}
export interface HostSendPromptResponse {
  accepted?: boolean; turn?: UInt64; reply_text?: string; conversation_id?: string
}

type AgentFilters = {machine?: string; root?: string; group?: string; unmanaged?: boolean; finished?: boolean}
type EventFilters = {machine?: string; agent_id?: string; after_seq?: UInt64}
type PromptRequest = {agent_id: string; text: string; wait?: boolean; force?: boolean; model?: string}
type PlanRequest = {agent: string; root?: string; group?: string; workflow?: string; node?: string}

function hostUrl(path: string, params: Record<string, string | number | boolean | undefined> = {}) {
  const origin = typeof WUWEI_API_ORIGIN !== 'undefined' ? WUWEI_API_ORIGIN : ''
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') query.set(key, typeof value === 'boolean' ? (value ? '1' : '0') : String(value))
  }
  return origin + '/api/host/' + path + (query.size ? '?' + query : '')
}

async function request<T>(url: string, init: RequestInit): Promise<T> {
  const res = await fetch(url, init)
  if (!res.ok) {
    const body = await res.json().catch(() => null)
    throw Object.assign(Error(body?.error || body?.message || tr('请求失败（HTTP {0}）', res.status)), {status: res.status})
  }
  return res.json()
}

function post<T>(path: string, data: object) {
  return request<T>(hostUrl(path), {
    method: 'POST', headers: {'Content-Type': 'application/json', 'X-Wuwei-Request': '1'}, body: JSON.stringify(data),
  })
}

export const hostApi = {
  info: (signal?: AbortSignal) => request<HostInfo>(hostUrl('info'), {signal}),
  machines: (signal?: AbortSignal) => request<HostMachine[]>(hostUrl('machines'), {signal}),
  addMachine: (req: AddMachineRequest) => post<HostMachine>('machines/add', req),
  connectMachine: (name: string) => post<HostMachine>('machines/connect', {name}),
  async removeMachine(name: string): Promise<void> { await post('machines/remove', {name}) },
  agents: (params: AgentFilters, signal?: AbortSignal) => request<HostAgentsResponse>(hostUrl('agents', params), {signal}),
  recentEvents: (params: EventFilters & {limit?: number}, signal?: AbortSignal) =>
    request<{events?: HostEvent[]}>(hostUrl('events', params), {signal}),
  subscribeEvents(params: EventFilters & {unmanaged?: boolean}, onEvent: (ev: HostEvent) => void, onError?: () => void) {
    if (typeof EventSource === 'undefined') {
      onError?.()
      return () => {}
    }
    const source = new EventSource(hostUrl('events', {stream: 1, ...params}))
    // EventSource retries the original URL. Ignore replay even after the UI clears its history.
    let lastSeq = BigInt(params.after_seq || 0)
    const receive = (frame: Event) => {
      let ev: HostEvent
      try {
        ev = JSON.parse((frame as MessageEvent).data)
        if (!ev || typeof ev !== 'object' || Array.isArray(ev)) return
        const seq = BigInt(ev.seq || 0)
        if (seq > 0n && seq <= lastSeq) return
        if (seq > 0n) lastSeq = seq
      } catch { return }
      onEvent(ev)
    }
    source.addEventListener('message', receive)
    source.addEventListener('event', receive)
    if (onError) source.addEventListener('error', onError)
    return () => {
      source.removeEventListener('message', receive)
      source.removeEventListener('event', receive)
      if (onError) source.removeEventListener('error', onError)
      source.close()
    }
  },
  sendPrompt: (req: PromptRequest) => post<HostSendPromptResponse>('prompt', req),
  async killAgent(agent_id: string): Promise<void> { await post('agents/kill', {agent_id}) },
  previewLaunchPlan: (req: PlanRequest) => post<HostLaunchPlan>('launch-plan', req),
}

export function groupAgentsByMachine(agents: HostAgent[], machines: HostMachine[]) {
  const groups = new Map<string, {machine: string; local: boolean; agents: HostAgent[]}>()
  const name = (m: HostMachine) => m.name || m.id || m.host || 'local'
  const local = machines.find(m => m.local)
  const localName = local ? name(local) : 'local'
  for (const m of machines) {
    const machine = name(m)
    groups.set(machine, {machine, local: !!m.local, agents: []})
  }
  for (const agent of agents) {
    const machine = agent.machine || localName
    const group = groups.get(machine)
    if (group) group.agents.push(agent)
    else groups.set(machine, {machine, local: machine === localName, agents: [agent]})
  }
  return [...groups.values()].sort((a, b) => Number(b.local) - Number(a.local))
}

export function summarizeHostEvent(ev: HostEvent): {layer: string; summary: string; detail?: string} {
  const layer = layers[ev.layer || 'EVENT_SOURCE_LAYER_UNSPECIFIED'] || '—'
  const {lifecycle, status_changed, tool, message, permission, heartbeat} = ev
  const join = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(' · ')
  if (lifecycle) {
    const {agent, action} = lifecycle
    return {layer, summary: join(action, agent?.kind || ev.agent_kind, agent?.name || agent?.address), detail: agent?.cwd}
  }
  if (status_changed) {
    const {status, title} = status_changed
    return {layer, summary: join(status?.state, status?.kind, title || status?.title || status?.message), detail: status?.message}
  }
  if (tool) {
    const phase = tool.phase || (tool.is_error ? 'failed' : tool.hook_name)
    return {layer, summary: join(tool.tool_name, phase), detail: tool.output_json || tool.input_json}
  }
  if (message) return {layer, summary: join(message.role, message.text?.replace(/\s+/g, ' ').trim()), detail: message.text}
  if (permission) return {layer, summary: join(tr('权限请求'), permission.tool_name, permission.title), detail: permission.input_json}
  if (heartbeat) return {layer, summary: tr('心跳 · {0}', heartbeat.live_agents || 0)}
  return {layer, summary: ev.agent_kind || '—'}
}

export function appendHostEvent(list: HostEvent[], ev: HostEvent, max = 80): HostEvent[] {
  if (max <= 0) return []
  if (ev.heartbeat || (Number(ev.seq) > 0 && list.some(item => String(item.seq) === String(ev.seq)))) return list
  return [...list, ev].slice(-max)
}

export function formatEventTime(tsMs?: number | string): string {
  const date = new Date(Number(tsMs))
  if (tsMs === '' || !Number.isFinite(date.getTime())) return '--:--:--'
  return [date.getHours(), date.getMinutes(), date.getSeconds()].map(n => String(n).padStart(2, '0')).join(':')
}
