import test from 'node:test'
import assert from 'node:assert/strict'
import {agentApi} from '../src/api.ts'
import {appendHostEvent, formatEventTime, groupAgentsByMachine, hostApi, summarizeHostEvent} from '../src/hostApi.ts'

function mockHost(t, handler) {
  globalThis.WUWEI_API_ORIGIN = ''
  t.after(() => { delete globalThis.WUWEI_API_ORIGIN })
  t.mock.method(globalThis, 'fetch', async (url, init = {}) => handler(url, init.body && JSON.parse(init.body), init))
}

test('machines stay visible without agents and the local group comes first', () => {
  const machines = [{name: 'remote'}, {name: 'desk', local: true}, {name: 'empty'}]
  const agents = [
    {agent_id: 'remote/1', machine: 'remote'},
    {agent_id: 'proc:desk:23', machine: 'desk', source: 'AGENT_SOURCE_UNMANAGED_PROCESS'},
    {agent_id: 't1'}, {agent_id: 'other/2', machine: 'other'},
  ]
  assert.deepEqual(groupAgentsByMachine(agents, machines), [
    {machine: 'desk', local: true, agents: [agents[1], agents[2]]},
    {machine: 'remote', local: false, agents: [agents[0]]},
    {machine: 'empty', local: false, agents: []},
    {machine: 'other', local: false, agents: [agents[3]]},
  ])
  assert.deepEqual(groupAgentsByMachine([], []), [])
})

test('lifecycle and status events retain the agent and reason for a block', () => {
  const layer = 'EVENT_SOURCE_LAYER_HERDR'
  const agent = {agent_id: 't1', kind: 'claude', name: 'Review', cwd: '/vault'}
  assert.deepEqual(summarizeHostEvent({layer, lifecycle: {action: 'created', agent}}),
    {layer: 'Herdr', summary: 'created · claude · Review', detail: '/vault'})
  const status = {state: 'blocked', kind: 'permission', message: 'Approve edit?'}
  assert.deepEqual(summarizeHostEvent({layer, status_changed: {status, turn: '10'}}),
    {layer: 'Herdr', summary: 'blocked · permission · Approve edit?', detail: 'Approve edit?'})
})

test('hook and protocol summaries fit one line and retain tool, message and permission detail', () => {
  const layer = 'EVENT_SOURCE_LAYER_HOOK'
  const tool = {phase: 'completed', tool_name: 'Read', input_json: '{}', output_json: '{"ok":true}'}
  assert.deepEqual(summarizeHostEvent({layer, tool}), {layer: 'Hook', summary: 'Read · completed', detail: tool.output_json})
  const message = {role: 'assistant', text: 'First\n  second'}
  assert.deepEqual(summarizeHostEvent({layer: 'EVENT_SOURCE_LAYER_PROTOCOL', message}),
    {layer: 'Protocol', summary: 'assistant · First second', detail: message.text})
  const permission = {tool_name: 'Edit', title: 'Apply changes?', input_json: '{"file":"notes"}'}
  const prompt = summarizeHostEvent({layer, permission})
  assert.match(prompt.summary, /Edit · Apply changes\?/)
  assert.equal(prompt.detail, permission.input_json)
})

test('events deduplicate positive sequences without losing uint64 precision, and bound history', () => {
  const original = [{seq: '1'}]
  assert.equal(appendHostEvent(original, {seq: 1}), original)
  assert.equal(appendHostEvent(original, {seq: '2', heartbeat: {live_agents: '4'}}), original)
  const first = {seq: '9007199254740992'}, next = {seq: '9007199254740993'}
  const list = appendHostEvent(appendHostEvent(original, first), next, 2)
  assert.deepEqual(list, [first, next])
  assert.deepEqual(original, [{seq: '1'}])
  assert.equal(appendHostEvent([{seq: 0}], {seq: '0'}).length, 2)
  assert.deepEqual(appendHostEvent(list, {}, 1), [{}])
  assert.deepEqual(appendHostEvent(list, {}, 0), [])
  const many = Array.from({length: 90}, (_, i) => ({seq: i + 1}))
  assert.deepEqual(many.reduce((list, ev) => appendHostEvent(list, ev), []), many.slice(-80))
})

test('event timestamps use local 24-hour time with stable widths', () => {
  const ms = new Date(2026, 4, 8, 3, 4, 9).getTime()
  assert.equal(formatEventTime(ms), '03:04:09')
  assert.equal(formatEventTime(String(ms)), '03:04:09')
  assert.equal(formatEventTime(), '--:--:--')
  assert.equal(formatEventTime('bad'), '--:--:--')
})

test('host reads encode filters, forward cancellation and return unwrapped protojson', async t => {
  const signal = new AbortController().signal
  const info = {machine_id: 'desk', installed_clis: [{name: 'codex', available: true}]}
  const agents = {agents: [{agent_id: 't1', turn: '25'}], machines: [{name: 'desk'}]}
  const events = {events: [{seq: '13', timestamp_ms: '1234567890123'}]}
  const paths = []
  mockHost(t, (path, body, init) => {
    assert.equal(init.method || 'GET', 'GET')
    assert.equal(init.signal, signal)
    assert.equal(body, undefined)
    paths.push(path)
    return Response.json([info, agents, events][paths.length - 1])
  })
  assert.deepEqual(await hostApi.info(signal), info)
  assert.deepEqual(await hostApi.agents({machine: 'a b', root: 'D:\\库', group: 'a&b', unmanaged: true, finished: false}, signal), agents)
  assert.deepEqual(await hostApi.recentEvents({machine: 'desk', agent_id: 'r/1', limit: 8, after_seq: 12}, signal), events)
  assert.deepEqual(paths, [
    '/api/host/info', '/api/host/agents?machine=a+b&root=D%3A%5C%E5%BA%93&group=a%26b&unmanaged=1&finished=0',
    '/api/host/events?machine=desk&agent_id=r%2F1&limit=8&after_seq=12',
  ])
})

test('machine list forwards cancellation and machine changes use the host command routes', async t => {
  const signal = new AbortController().signal
  const request = {name: 'devbox', target: 'user@host', session: 'work', temporary: true}
  const added = {name: request.name, target: request.target, temporary: true}
  const connected = {...added, state: 'connected'}
  const machines = [{name: 'desk', local: true}, added]
  const calls = []
  mockHost(t, (path, body, init) => {
    if (!calls.length) {
      assert.equal(init.method || 'GET', 'GET')
      assert.equal(init.signal, signal)
    } else {
      assert.equal(init.method, 'POST')
      assert.equal(init.headers['Content-Type'], 'application/json')
      assert.equal(init.headers['X-Wuwei-Request'], '1')
    }
    calls.push([path, body])
    return Response.json([machines, added, connected, {ok: true}][calls.length - 1], {status: calls.length === 2 ? 201 : 200})
  })
  assert.deepEqual(await hostApi.machines(signal), machines)
  assert.deepEqual(await hostApi.addMachine(request), added)
  assert.deepEqual(await hostApi.connectMachine(request.name), connected)
  assert.equal(await hostApi.removeMachine(request.name), undefined)
  assert.deepEqual(calls, [
    ['/api/host/machines', undefined],
    ['/api/host/machines/add', request],
    ['/api/host/machines/connect', {name: request.name}],
    ['/api/host/machines/remove', {name: request.name}],
  ])
})

test('capability discovery omits the local machine and encodes remote names', async t => {
  const paths = []
  const catalog = {codex: {servers: ['docs'], skills: []}}
  mockHost(t, path => {
    paths.push(path)
    return Response.json(catalog)
  })
  assert.deepEqual(await agentApi.capabilityCatalog('mcp'), catalog)
  assert.deepEqual(await agentApi.capabilityCatalog('skill', 'dev box & lab'), catalog)
  assert.deepEqual(paths, ['/api/agent/capabilities?kind=mcp', '/api/agent/capabilities?kind=skill&machine=dev+box+%26+lab'])
})

test('host commands forward prompt and launch scope and discard kill acknowledgments', async t => {
  const prompt = {agent_id: 'codex-structured:/vault', text: 'hello', wait: true, force: false, model: 'm'}
  const reply = {accepted: true, turn: '7', reply_text: 'ok', conversation_id: 'c'}
  const scope = {agent: 'claude', root: 'vault', group: 'g', workflow: 'w', node: 'n'}
  const plan = {agent: 'claude', allowed_servers: ['docs'], denied_skills: ['publish'], extra_args: ['--settings', '{}']}
  const calls = []
  mockHost(t, (path, body, init) => {
    assert.equal(init.method, 'POST')
    assert.equal(init.headers['Content-Type'], 'application/json')
    assert.equal(init.headers['X-Wuwei-Request'], '1')
    calls.push([path, body])
    return Response.json([reply, plan, {ok: true}][calls.length - 1])
  })
  assert.deepEqual(await hostApi.sendPrompt(prompt), reply)
  assert.deepEqual(await hostApi.previewLaunchPlan(scope), plan)
  assert.equal(await hostApi.killAgent('t1'), undefined)
  assert.deepEqual(calls, [
    ['/api/host/prompt', prompt], ['/api/host/launch-plan', scope], ['/api/host/agents/kill', {agent_id: 't1'}],
  ])
})

test('host errors retain the status and support an undefined origin', async t => {
  t.mock.method(globalThis, 'fetch', async path => {
    assert.equal(path, '/api/host/info')
    return Response.json({error: 'wuwei-hostd unavailable'}, {status: 503})
  })
  await assert.rejects(hostApi.info(), {message: 'wuwei-hostd unavailable', status: 503})
})

test('host streams handle default and named frames, malformed JSON, errors and disposal', t => {
  const original = globalThis.EventSource
  let source, closed = false, errors = 0
  const received = []
  globalThis.WUWEI_API_ORIGIN = 'http://127.0.0.1:4317'
  globalThis.EventSource = class extends EventTarget {
    constructor(url) { super(); this.url = url; source = this }
    close() { closed = true }
  }
  t.after(() => {
    if (original) globalThis.EventSource = original
    else delete globalThis.EventSource
    delete globalThis.WUWEI_API_ORIGIN
  })
  const stop = hostApi.subscribeEvents({agent_id: 'a/1', unmanaged: true, after_seq: '9007199254740993'},
    ev => received.push(ev), () => errors++)
  assert.equal(source.url, 'http://127.0.0.1:4317/api/host/events?stream=1&agent_id=a%2F1&unmanaged=1&after_seq=9007199254740993')
  const frame = (name, data) => source.dispatchEvent(new MessageEvent(name, {data}))
  frame('message', '{"seq":"9007199254740994"}')
  frame('message', '{')
  frame('event', '{"seq":"9007199254740995"}')
  source.dispatchEvent(new Event('error'))
  // Automatic reconnect uses the original after_seq and may replay cleared events.
  frame('message', '{"seq":"9007199254740994"}')
  frame('event', '{"seq":"9007199254740995"}')
  frame('event', '{"seq":"9007199254740996"}')
  stop()
  frame('message', '{"seq":"9007199254740997"}')
  source.dispatchEvent(new Event('error'))
  assert.equal(closed, true)
  assert.equal(errors, 1)
  assert.deepEqual(received, [{seq: '9007199254740994'}, {seq: '9007199254740995'}, {seq: '9007199254740996'}])
})
