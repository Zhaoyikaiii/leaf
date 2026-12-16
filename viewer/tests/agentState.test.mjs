import assert from 'node:assert/strict'
import test from 'node:test'
import {applyAgentEvent, beginAgentTurn, promptContext, canFailOver} from '../src/agentState.ts'
import {defaultAIProperties} from '../src/queryBuilder.ts'

const card = {id: 'card', provider: 'gemini', policy: 'ask', status: 'idle', messages: [], permissions: []}
const first = beginAgentTurn(card, 't1', 'explain', 'A.md')
const event = {card_id: 'card', generation: 1, session_id: 's', turn_id: 't1'}
const emit = (s, type, extra = {}) => applyAgentEvent(s, {...event, type, ...extra})

test('the actual model belongs to the response, even if the next turn switches models', () => {
  const running = emit(first,'status',{status:'running',model:'fast'})
  const done = emit(emit(running,'message_chunk',{text:'ok'}),'turn_done')
  assert.equal(done.messages.at(-1).model,'fast')
  const next = beginAgentTurn(done, 't2','continue')
  const switched = applyAgentEvent(next, {...event, turn_id:'t2', type:'turn_done', model:'pro'})
  assert.deepEqual(switched.messages.filter(m=>m.role==='assistant').map(m=>m.model),['fast','pro'])
})

test('ACP can report a provider rejection as a streamed answer with end_turn', () => {
  const message = 'FAILED_PRECONDITION (code 400): User location is not supported for the API use.'
  const partial = emit(first, 'message_chunk', {text:'\n⚠️ FAILED_'})
  const stream = emit(partial, 'message_chunk', {text:message.slice(7) + '\n'})
  assert.equal(stream.turnId, 't1')
  const done = emit(stream, 'turn_done', {stop_reason:'end_turn'})
  assert.equal(done.status,'error')
  assert.equal(done.error,message)
  assert.equal(done.messages.at(-1).text,'')
  assert.ok(canFailOver(done.messages.at(-1)))
  for (const text of ['诊断结果\n'+message, message+'\n可以换智能体', '示例 '+message]) {
    const answer = emit(emit(first,'message_chunk',{text}), 'turn_done')
    assert.equal(answer.status,'ready')
    assert.equal(answer.messages.at(-1).text,text)
  }
})

test('Codex websocket model errors are failures, including with the metadata warning', () => {
  const envelope = JSON.stringify({type:'error',status:400,headers:{test:'private'},
    error:{type:'invalid_request_error',code:'model_not_found',message:'Unsupported model'}})
  for (const prefix of ['', 'Warning: Model metadata for `test` not found. Defaulting to fallback metadata; this can degrade performance and cause issues.\n\n']) {
    const streamed = emit(first,'message_chunk',{text:prefix + envelope + '\n'})
    const message = emit(streamed,'turn_done',{stop_reason:'end_turn'}).messages.at(-1)
    assert.equal(message.error,'HTTP 400 · model_not_found · Unsupported model')
    assert.equal(message.text,'')
    assert.ok(canFailOver(message))
  }
  for (const text of ['Here is an example\n'+envelope, '{"error":"example"}', envelope + '\nSome other result']) {
    assert.equal(emit(emit(first,'message_chunk',{text}),'turn_done').status,'ready')
  }
})

test('only a clean provider rejection can be retried automatically', () => {
  const fail = (state, error = 'HTTP 429 Too Many Requests') => emit(state,'error',{error}).messages.at(-1)
  assert.ok(canFailOver(fail(first)))
  assert.ok(canFailOver(fail(first,'UNAVAILABLE (code 503): Try later')))
  assert.ok(!canFailOver(fail(first,'FAILED_PRECONDITION (code 400): Bad request')))
  assert.ok(!canFailOver(fail(first,'connection lost')))
  assert.ok(!canFailOver(fail(emit(first,'message_chunk',{text:'partial'}))))
  assert.ok(!canFailOver(fail(emit(first,'tool_call',{tool:{id:'x',status:'completed'}}))))
  assert.ok(!canFailOver(fail(emit(first,'permission',{permission:{request_id:'p'}}))))
  assert.ok(!canFailOver({...fail(first),cancelled:true}))
})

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
