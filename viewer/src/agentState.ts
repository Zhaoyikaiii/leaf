import {tr} from './i18n.ts'
import type {AgentRuntime, AgentStreamEvent} from './api'
import type {Capabilities, PermissionPolicy, PermissionRequest, ToolEvent} from './mygo'

export interface AgentMessage {
  id: string; role: 'user' | 'assistant'; text: string; thought?: string; tools?: ToolEvent[]
  done?: boolean; error?: string; savedPath?: string; sourcePath?: string; cancelled?: boolean
}

export interface AgentCardState {
  id: string; tabId: string; selection?: string
  sourcePath?: string; focusNonce?: number; provider: string; runtime?: AgentRuntime; terminal?: string
  agentName: string; policy: PermissionPolicy; sendContext: boolean
  status: 'cancelling' | 'idle' | 'connecting' | 'ready' | 'running' | 'blocked' | 'disconnected' | 'error'
  error: string; messages: AgentMessage[]; permissions: PermissionRequest[]; generation?: number
  sessionId?: string; turnId?: string; capabilities?: Capabilities; mcpVerified?: boolean; policyPending?: boolean
}

export function promptContext(card: AgentCardState, text: string, activeNote: string | null, openNotes: string[]) {
  if (!card.sendContext) return {text, send_context: false}
  const quote = card.selection?.trim()
  return {
    text: quote ? text + '\n\n> ' + quote.replace(/\n/g, '\n> ') : text,
    active_note: card.sourcePath || activeNote || undefined,
    open_notes: card.sourcePath ? [card.sourcePath] : openNotes,
    send_context: true,
  }
}

function upsertTool(list: ToolEvent[] | undefined, next: ToolEvent): ToolEvent[] {
  const prev = list ? [...list] : [], idx = prev.findIndex((t) => t.id === next.id)
  if (idx < 0) return [...prev, next]
  const cur = prev[idx]
  prev[idx] = {...cur, ...next, name: next.name || cur.name, title: next.title || cur.title, kind: next.kind || cur.kind, input: next.input || cur.input, output: next.output || cur.output, locations: next.locations?.length ? next.locations : cur.locations, is_leaf_mcp: next.is_leaf_mcp}
  return prev
}

export const beginAgentTurn = (card: AgentCardState, turnId: string, text: string, sourcePath?: string): AgentCardState => ({
  ...card, selection: undefined, turnId, error: '', permissions: [], status: card.sessionId ? 'running' : 'connecting',
  messages: [...card.messages, {id: turnId + '-user', role: 'user', text, done: true, sourcePath}, {id: turnId, role: 'assistant', text: '', done: false, sourcePath}],
})

// Events never create assistant messages. Only a user submission opens a turn.
export function applyAgentEvent(card: AgentCardState, ev: AgentStreamEvent): AgentCardState {
  if (card.id !== ev.card_id || ev.generation < (card.generation ?? 0)) return card
  const disconnected = ev.type === 'status' && ev.status === 'disconnected'
  if (disconnected ? Boolean(ev.turn_id && ev.turn_id !== card.turnId) : !ev.turn_id || ev.turn_id !== card.turnId) return card
  const same = ev.generation === card.generation
  if (same && card.sessionId && ev.session_id && card.sessionId !== ev.session_id) return card
  const next: AgentCardState = {
    ...card, generation: ev.generation,
    sessionId: ev.session_id || (same ? card.sessionId : undefined),
    agentName: ev.agent_name || (same ? card.agentName : ''),
    runtime: ev.runtime || card.runtime,
    terminal: ev.terminal !== undefined ? (ev.terminal || undefined) : card.terminal,
    capabilities: ev.capabilities ?? (same ? card.capabilities : undefined),
    mcpVerified: same && card.mcpVerified,
  }
  const tail = next.messages.at(-1), targetTurn = ev.turn_id || (disconnected ? card.turnId : undefined)
  const update = (patch: Partial<AgentMessage>) => {
    if (tail && tail.role === 'assistant' && tail.id === targetTurn && !tail.done) next.messages = [...next.messages.slice(0, -1), {...tail, ...patch}]
  }
  if (disconnected || ev.type === 'error' || ev.type === 'turn_done') {
    const cancelled = ev.stop_reason === 'cancelled', error = ev.error || (ev.type === 'error' ? tr('AI 请求失败') : '')
    update({done: true, error, cancelled, tools: tail?.tools?.map((t) => (cancelled && t.status !== 'completed' && t.status !== 'failed' ? {...t, status: 'cancelled'} : t))})
    next.turnId = undefined
    if (disconnected) next.sessionId = undefined
    next.permissions = []; next.error = error
    next.status = disconnected ? 'disconnected' : error ? 'error' : next.sessionId ? 'ready' : 'idle'
    return next
  }
  if (ev.type === 'status' && ev.status === 'cancelling') return {...next, status: 'cancelling', permissions: []}
  if (card.status === 'cancelling' && ev.type !== 'tool_call') return card
  switch (ev.type) {
    case 'status': if (ev.status === 'running' || ev.status === 'blocked') next.status = ev.status; return next
    case 'message_chunk': update({text: (tail?.text || '') + (ev.text || '')}); return next
    case 'thought_chunk': update({thought: (tail?.thought || '') + (ev.text || '')}); return next
    case 'tool_call':
      if (!ev.tool) return card
      update({tools: upsertTool(tail?.tools, ev.tool)})
      if (ev.tool.is_leaf_mcp && ev.tool.status === 'completed') next.mcpVerified = true
      return next
    case 'permission':
      return !ev.permission || card.permissions.some((p) => p.request_id === ev.permission?.request_id) ? card : {...next, permissions: [...card.permissions, ev.permission]}
    default: return card
  }
}
