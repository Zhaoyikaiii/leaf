import type {Capabilities, Event as AgentEvent, PermissionPolicy, PermissionRequest, ToolEvent} from './mygo'

export interface AgentMessage {
  id: string
  role: 'user' | 'assistant'
  text: string
  thought?: string
  tools?: ToolEvent[]
  done?: boolean
  error?: string
  savedPath?: string
  sourcePath?: string
  cancelled?: boolean
}

export interface AgentCardState {
  id: string
  x: number
  y: number
  w: number
  h: number
  minimized?: boolean
  originalSize?: {w: number; h: number}
  sourcePath?: string
  focusNonce?: number
  provider: string
  agentName: string
  policy: PermissionPolicy
  sendContext: boolean
  status: 'cancelling' | 'idle' | 'connecting' | 'ready' | 'running' | 'disconnected' | 'error'
  error: string
  messages: AgentMessage[]
  permissions: PermissionRequest[]
  generation?: number
  sessionId?: string
  turnId?: string
  capabilities?: Capabilities
  mcpVerified?: boolean
  policyPending?: boolean
}

function upsertTool(list: ToolEvent[] | undefined, next: ToolEvent): ToolEvent[] {
  const prev = list ? [...list] : []
  const idx = prev.findIndex((t) => t.id === next.id)
  if (idx < 0) {
    prev.push(next)
    return prev
  }
  const cur = prev[idx]
  prev[idx] = {
    ...cur,
    ...next,
    name: next.name || cur.name,
    title: next.title || cur.title,
    kind: next.kind || cur.kind,
    input: next.input || cur.input,
    output: next.output || cur.output,
    locations: next.locations?.length ? next.locations : cur.locations,
    is_leaf_mcp: next.is_leaf_mcp,
  }
  return prev
}

export function beginAgentTurn(card: AgentCardState, turnId: string, text: string, sourcePath?: string): AgentCardState {
  return {
    ...card, turnId, error: '', permissions: [],
    status: card.sessionId ? 'running' : 'connecting',
    messages: [
      ...card.messages,
      {id: turnId + '-user', role: 'user', text, done: true, sourcePath},
      {id: turnId, role: 'assistant', text: '', done: false, sourcePath},
    ],
  }
}

// Events never create assistant messages. Only a user submission opens a turn.
export function applyAgentEvent(card: AgentCardState, ev: AgentEvent): AgentCardState {
  if (card.id !== ev.card_id || ev.generation < (card.generation ?? 0)) return card
  const disconnected = ev.type === 'status' && ev.status === 'disconnected'
  if (ev.turn_id !== card.turnId || (!ev.turn_id && !disconnected)) return card
  const same = ev.generation === card.generation
  if (same && card.sessionId && ev.session_id && card.sessionId !== ev.session_id) return card
  const next: AgentCardState = {
    ...card,
    generation: ev.generation,
    sessionId: ev.session_id || (same ? card.sessionId : undefined),
    agentName: ev.agent_name || (same ? card.agentName : ''),
    capabilities: ev.capabilities ?? (same ? card.capabilities : undefined),
    mcpVerified: same && card.mcpVerified,
  }
  const tail = next.messages.at(-1)
  const update = (patch: Partial<AgentMessage>) => {
    if (tail && tail.role === 'assistant' && tail.id === ev.turn_id && !tail.done) {
      next.messages = [...next.messages.slice(0, -1), {...tail, ...patch}]
    }
  }
  if (disconnected || ev.type === 'error' || ev.type === 'turn_done') {
    const cancelled = ev.stop_reason === 'cancelled'
    const error = ev.error || (ev.type === 'error' ? 'ACP 请求失败' : '')
    update({
      done: true, error, cancelled,
      tools: tail?.tools?.map((t) => cancelled && t.status !== 'completed' && t.status !== 'failed'
        ? {...t, status: 'cancelled'} : t),
    })
    next.turnId = undefined
    next.sessionId = disconnected ? undefined : ev.session_id
    next.permissions = []
    next.error = error
    next.status = disconnected ? 'disconnected' : error ? 'error' : next.sessionId ? 'ready' : 'idle'
    return next
  }
  if (ev.type === 'status' && ev.status === 'cancelling') {
    return {...next, status: 'cancelling', permissions: []}
  }
  if (card.status === 'cancelling' && ev.type !== 'tool_call') return card
  switch (ev.type) {
    case 'status':
      // session/new can succeed while the first prompt is still in flight.
      if (ev.status === 'running') next.status = 'running'
      return next
    case 'message_chunk':
      update({text: (tail?.text || '') + (ev.text || '')})
      return next
    case 'thought_chunk':
      update({thought: (tail?.thought || '') + (ev.text || '')})
      return next
    case 'tool_call':
      if (!ev.tool) return card
      update({tools: upsertTool(tail?.tools, ev.tool)})
      if (ev.tool.is_leaf_mcp && ev.tool.status === 'completed') next.mcpVerified = true
      return next
    case 'permission':
      if (!ev.permission || card.permissions.some((p) => p.request_id === ev.permission?.request_id)) return card
      return {...next, permissions: [...card.permissions, ev.permission]}
    default:
      return card
  }
}
