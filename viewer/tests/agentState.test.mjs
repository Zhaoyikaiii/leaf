import assert from 'node:assert/strict'
import test from 'node:test'
import {applyAgentEvent, beginAgentTurn, promptContext} from '../src/agentState.ts'
import {defaultAIProperties} from '../src/queryBuilder.ts'

const card = {id: 'card', provider: 'gemini', policy: 'ask', status: 'idle', messages: [], permissions: []}
const first = beginAgentTurn(card, 't1', 'explain', 'A.md')
const event = {card_id: 'card', generation: 1, session_id: 's', turn_id: 't1'}
const emit = (s, type, extra = {}) => applyAgentEvent(s, {...event, type, ...extra})

test('note tabs stay scoped to their source and quote the selection once', () => {
  const tab = {...card, sendContext: true, sourcePath: 'Study.md', selection: '一\n二'}
  const draft = promptContext(tab, '解释', 'Other.md', ['Other.md', 'Study.md'])
  assert.deepEqual(draft, {text: '解释\n\n> 一\n> 二', active_note: 'Study.md', open_notes: ['Study.md'], send_context: true})
  const sent = beginAgentTurn(tab, 'turn', draft.text, draft.active_note)
  assert.equal(sent.selection, undefined)
  assert.equal(promptContext(sent, '继续', null, []).text, '继续')
  assert.equal(sent.messages.at(-1).sourcePath, 'Study.md')
})

test('disabling context omits the note paths and quote, canvas sessions follow the active note', () => {
  const off = {...card, sourcePath: 'A.md', selection: 'private', sendContext: false}
  assert.deepEqual(promptContext(off, 'question', 'B.md', ['B.md']), {text: 'question', send_context: false})
  const on = {...card, sendContext: true}
  assert.deepEqual(promptContext(on, 'question', 'B.md', ['A.md', 'B.md']),
    {text: 'question', send_context: true, active_note: 'B.md', open_notes: ['A.md', 'B.md']})
})

test('a ready handshake does not end a pending turn or assert MCP success', () => {
  const ready = emit(first, 'status', {status: 'ready', capabilities: {image: true}})
  assert.equal(ready.turnId, 't1')
  assert.equal(ready.status, 'connecting')
  assert.equal(ready.capabilities.image, true)
  assert.ok(!ready.mcpVerified)
  const running = emit(ready, 'status', {status: 'running'})
  const tool = {id: 'tc', is_leaf_mcp: true, name: 'edit_note', status: 'in_progress'}
  const started = emit(running, 'tool_call', {tool})
  const updated = emit(started, 'tool_call', {tool: {...tool, status: 'completed'}})
  assert.equal(updated.messages.at(-1).tools.length, 1)
  assert.equal(updated.mcpVerified, true)
  const done = emit(updated, 'turn_done')
  assert.equal(done.status, 'ready')
  assert.equal(done.turnId, undefined)
  assert.equal(emit(done, 'message_chunk', {text: 'late'}), done)
  assert.equal(emit(done, 'permission', {permission: {request_id: 'old'}}), done)
})

test('late, foreign and cancelled events do not change subsequent messages or their source notes', () => {
  const running = emit(first, 'status', {status: 'running'})
  const writing = emit(running, 'message_chunk', {text: 'partial'})
  const stopping = emit(writing, 'status', {status: 'cancelling'})
  assert.equal(emit(stopping, 'message_chunk', {text: 'late'}), stopping)
  const done = emit(stopping, 'turn_done', {stop_reason: 'cancelled'})
  assert.ok(done.messages.at(-1).cancelled)
  const next = beginAgentTurn(done, 't2', 'again', 'B.md')
  assert.equal(emit(next, 'turn_done'), next)
  assert.equal(emit(next, 'turn_done', {turn_id: 't2', session_id: 'foreign'}), next)
  assert.equal(emit(next, 'turn_done', {turn_id: 't2', generation: 0}), next)
  const second = emit(next, 'message_chunk', {turn_id: 't2', text: 'new'})
  assert.deepEqual(second.messages.filter(m => m.role === 'assistant').map(m => [m.text, m.sourcePath]),
    [['partial', 'A.md'], ['new', 'B.md']])
  assert.equal(emit({...card, id: 'reset'}, 'turn_done').status, 'idle')
})

test('permission events deduplicate and disconnection clears both pending approval and turn', () => {
  const extra = {permission: {request_id: 'p'}}
  const waiting = emit(first, 'permission', extra)
  assert.equal(emit(waiting, 'permission', extra), waiting)
  const lost = emit(waiting, 'status', {status: 'disconnected', error: 'offline'})
  assert.equal(lost.permissions.length, 0)
  assert.equal(lost.turnId, undefined)
  assert.equal(lost.messages.at(-1).error, 'offline')
})

test('AI defaults use declared keys and applicable schema even when enforcement is off', () => {
  const schema = {
    lint: {enforce: false}, keys: ['created_at'],
    properties: {status: {type: 'enum', default: 'draft'}, kind: {type: 'enum', values: ['doc']}},
    entities: [{entity: 'moc', properties: {status: {type: 'enum', default: 'published'}}}],
    scoped_properties: [{scope_dir: 'docs', properties: {author: {type: 'string'}}}],
  }
  const props = (entity, path) => Object.fromEntries(defaultAIProperties(schema, entity, path, '2026-12-12', 'Gemini')
    .map(({key, value}) => [key, value]))
  assert.deepEqual(props('note', 'x.md'), {status: 'draft', created_at: '2026-12-12'})
  assert.deepEqual(props('moc', 'docs/x.md'), {status: 'published', author: 'Leaf AI (Gemini)', created_at: '2026-12-12'})
})

test('preserves sessionId when turn_done omits session_id, propagates Herdr fields, and clears turn on session-level disconnect', () => {
  const started = applyAgentEvent(first, {card_id: 'card', generation: 1, session_id: 'herdr-1', turn_id: 't1', type: 'status', status: 'blocked', runtime: 'herdr', terminal: 't1k'})
  assert.equal(started.sessionId, 'herdr-1')
  assert.equal(started.runtime, 'herdr')
  assert.equal(started.terminal, 't1k')
  assert.equal(started.status, 'blocked')

  const doneNoSession = applyAgentEvent(started, {card_id: 'card', generation: 1, turn_id: 't1', type: 'turn_done'})
  assert.equal(doneNoSession.sessionId, 'herdr-1')
  assert.equal(doneNoSession.status, 'ready')

  const second = beginAgentTurn(doneNoSession, 't2', 'follow up', 'A.md')
  const waiting = applyAgentEvent(second, {card_id: 'card', generation: 1, turn_id: 't2', type: 'permission', permission: {request_id: 'p2'}})
  const sessionLost = applyAgentEvent(waiting, {card_id: 'card', generation: 1, type: 'status', status: 'disconnected', error: 'terminal closed'})
  assert.equal(sessionLost.sessionId, undefined)
  assert.equal(sessionLost.turnId, undefined)
  assert.equal(sessionLost.permissions.length, 0)
  assert.equal(sessionLost.status, 'disconnected')
  assert.equal(sessionLost.messages.at(-1).done, true)
  assert.equal(sessionLost.messages.at(-1).error, 'terminal closed')
})
