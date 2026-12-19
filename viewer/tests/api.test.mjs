import test from 'node:test'
import assert from 'node:assert/strict'
import {agentApi, api, deleteSharedView, onAgentEvent, onIndexEvent, openFolder, saveSharedView, workflowApi} from '../src/api.ts'
import {encodeFollowUps} from '../src/followUpHistory.ts'
import {saveFollowUps} from '../src/useFollowUpHistory.ts'

function mockWeb(t, handler) {
  globalThis.WUWEI_API_ORIGIN = ''
  t.after(() => { delete globalThis.WUWEI_API_ORIGIN })
  t.mock.method(globalThis, 'fetch', async (path, init) => handler(path, init.body && JSON.parse(init.body), init))
}

test('shared view writes pin the vault and return the updated list in both runtimes', async t => {
  const root = 'vault', view = {name: '重点', where: {priority: {gte: 4}}, q: 'cache'}
  const web = [], desktop = []
  mockWeb(t, (path, body, init) => {
    assert.equal(init.method, 'POST')
    assert.equal(init.headers['X-Wuwei-Request'], '1')
    web.push([path, body])
    return Response.json(body.view ? [body.view] : [])
  })
  assert.deepEqual(await saveSharedView(root, view), [view])
  assert.deepEqual(await deleteSharedView(root, view.name), [])
  assert.deepEqual(web, [['/api/views', {root, view}], ['/api/views/delete', {root, name: view.name}]])

  globalThis.mygo = {async callWith(method, args) {
    desktop.push([method, args])
    return method === 'Library.SaveSharedView' ? [args[1]] : []
  }}
  t.after(() => { delete globalThis.mygo })
  const native = await import('../src/api.ts?shared-views-desktop')
  assert.deepEqual(await native.saveSharedView(root, view), [view])
  assert.deepEqual(await native.deleteSharedView(root, view.name), [])
  assert.deepEqual(desktop, [['Library.SaveSharedView', [root, view]], ['Library.DeleteSharedView', [root, view.name]]])
})

test('web events recover after a closed subscription and stay connected when reopening the same vault', async t => {
  const sources = [], received = []
  const original = globalThis.EventSource
  globalThis.EventSource = class extends EventTarget {
    static CLOSED = 2
    readyState = 0
    constructor(url) {
      super()
      assert.equal(url, '/api/events')
      sources.push(this)
    }
    close() { this.readyState = 2 }
  }
  t.after(() => {
    if (original) globalThis.EventSource = original
    else delete globalThis.EventSource
  })
  let statusRoot = 'vault', pendingStatus, pendingOpen
  mockWeb(t, (path, body) => path === '/api/status'
    ? pendingStatus ?? Response.json({root:statusRoot})
    : pendingOpen ?? Response.json({root:body.root === 'other' ? 'other' : 'vault'}))
  const offAgent = onAgentEvent(event => received.push(event.card_id))
  t.after(offAgent)
  sources[0].close()
  const offIndex = onIndexEvent(() => {})
  t.after(offIndex)
  assert.equal(sources.length, 2)
  await api('/api/status')
  assert.equal(await openFolder('vault'), 'vault')
  assert.equal(sources.length, 2)
  sources[1].close()
  assert.equal(await openFolder('vault'), 'vault')
  assert.equal(sources.length, 3)
  sources[2].readyState = 1
  assert.equal(await openFolder('vault'), 'vault')
  assert.equal(await openFolder('./vault'), 'vault')
  assert.equal(sources.length, 3)
  assert.equal(sources[2].readyState, 1)
  sources[2].dispatchEvent(new MessageEvent('agent', {data:'{"card_id":"live"}'}))
  assert.deepEqual(received, ['live'])
  sources[2].close()
  assert.equal(await openFolder('vault'), 'vault')
  assert.equal(sources.length, 4)
  sources[3].readyState = 1
  assert.equal(await openFolder('other'), 'other')
  assert.equal(sources[3].readyState, globalThis.EventSource.CLOSED)
  assert.equal(sources.length, 5)
  sources[4].readyState = 1
  // Another tab switches back to the original vault.
  await api('/api/status')
  await openFolder('vault')
  assert.equal(sources.length, 5)
  assert.equal(sources[4].readyState, 1)

  // A status request made before or during a local switch cannot hide the
  // change or undo it when its response arrives late.
  let finishStatus, finishOpen
  pendingStatus = new Promise(resolve => { finishStatus = resolve })
  const stale = api('/api/status')
  pendingStatus = undefined
  pendingOpen = new Promise(resolve => { finishOpen = resolve })
  const switching = openFolder('other')
  statusRoot = 'other'
  await api('/api/status')
  finishOpen(Response.json({root:'other'}))
  await switching
  pendingOpen = undefined
  assert.equal(sources.length, 6)
  finishStatus(Response.json({root:'vault'}))
  await stale
  await openFolder('other')
  assert.equal(sources.length, 6)
  offAgent()
  offIndex()
  assert.equal(sources[5].readyState, globalThis.EventSource.CLOSED)
})

test('web agent commands discard JSON acknowledgements and errors retain their status', async t => {
  mockWeb(t, (path, body) => body.card_id === 'conflict'
    ? Response.json({error:'changed'}, {status:409}) : Response.json({ok:true}))
  assert.equal(await agentApi.prompt({card_id:'a', text:'question'}), undefined)
  assert.equal(await agentApi.cancel('a','turn'), undefined)
  assert.equal(await agentApi.close('a'), undefined)
  assert.equal(await agentApi.unbindHerdr('t1'), undefined)
  assert.equal(await agentApi.killHerdr('t1'), undefined)
  assert.equal(await agentApi.removeHerdrMachine('m1'), undefined)
  assert.equal(await agentApi.focusHerdr('t1', 'focus'), undefined)
  assert.equal(await agentApi.sendHerdrKeys('t1', ['Enter']), undefined)
  await assert.rejects(agentApi.close('conflict'), {message:'changed',status:409})
})

test('ordinary follow-up saves request keepalive up to 60 KiB of serialized UTF-8', async t => {
  const calls = []
  mockWeb(t, (_, body, init) => {
    calls.push(init.keepalive)
    return Response.json({content_hash:'ok'})
  })
  const req = {root:'vault', causation_id:'run'}
  const space = 60 * 1024 - Buffer.byteLength(JSON.stringify({...req,content:''}))
  await workflowApi.followUp(req)
  await workflowApi.followUp({...req, content:'x'.repeat(space)})
  await workflowApi.followUp({...req, content:'字'.repeat(Math.ceil(space / 3) + 1)})
  assert.deepEqual(calls, [false, true, false])
})

test('409 recovery reloads the hash and retains concurrent turns across subsequent streaming saves', async t => {
  const turn = (id, started, reply = id) => ({id, started, finished:started + 1, status:'ok', tools:[], request:id, reply})
  const initial = turn('shared', 1)
  const pick = {id:'idea-a', label:'A', draft:'Review', reason:'Pending', targets:[]}
  const remote = encodeFollowUps('run', {ideas:[pick]}, [
    {turns:[{...initial, reply:'updated remotely'}, turn('other', 2)]},
    {pick, turns:[turn('branch', 3)]},
  ])
  const local = (...turns) => encodeFollowUps('run', undefined, [{turns:[initial, ...turns]}])
  const partial = {...turn('mine', 4), status:'running', finished:undefined}
  const entry = {hash:'old', saved:local(), latest:local(partial)}
  const writes = []
  mockWeb(t, (path, body, init) => {
    assert.equal(path, '/api/workflows/follow-up')
    if (!body.content) {
      assert.deepEqual(body, {root:'vault',causation_id:'run'})
      entry.latest = local({...partial,reply:'still streaming'})
      return Response.json({content_hash:'remote',content:remote})
    }
    assert.equal(init.keepalive, true)
    writes.push(body)
    if (body.expected_hash === 'old') return Response.json({error:'conflict'}, {status:409})
    return Response.json({content_hash:'saved-' + writes.length})
  })
  await saveFollowUps('vault','run',entry)
  assert.equal(entry.saved, entry.latest)
  const live = JSON.parse(writes[1].content).threads[0].turns.at(-1)
  assert.equal(live.status, 'running')
  assert.equal(live.reply, 'still streaming')
  entry.latest = local(turn('mine', 4, 'done'))
  await saveFollowUps('vault','run',entry)
  assert.deepEqual(writes.map(w => w.expected_hash), ['old','remote','saved-2'])
  const merged = JSON.parse(writes[2].content)
  assert.deepEqual(merged.threads[0].turns.map(turn => turn.reply), ['updated remotely','other','done'])
  assert.equal(merged.threads[1].ideaId, merged.ideas[0].id)
  assert.equal(merged.threads[1].turns[0].id, 'branch')
})

test('a repeated 409 stops after one automatic retry, and a manual retry can recover', async t => {
  const entry = {hash:'old', saved:encodeFollowUps('run',undefined,[]),
    latest:encodeFollowUps('run',undefined,[{turns:[{id:'a',started:1,finished:2,status:'ok',request:'a',reply:'b',tools:[]}]}])}
  let reads = 0
  mockWeb(t, (_, body) => {
    if (!body.content) return Response.json({content_hash:String(++reads),content:entry.saved})
    if (body.expected_hash !== '2') return Response.json({error:'conflict'}, {status:409})
    return Response.json({content_hash:'ok'})
  })
  await assert.rejects(saveFollowUps('vault','run',entry), {status:409})
  assert.equal(reads, 1)
  assert.notEqual(entry.saved, entry.latest)
  await saveFollowUps('vault','run',entry)
  assert.equal(entry.hash, 'ok')
  assert.equal(entry.saved, entry.latest)
})

test('409 recovery refuses to replace an invalid server snapshot', async t => {
  const entry = {hash:'old', saved:encodeFollowUps('run',undefined,[]), latest:encodeFollowUps('run',{ideas:[]},[])}
  let writes = 0
  mockWeb(t, (_, body) => {
    if (!body.content) return Response.json({content_hash:'invalid',content:'{"version":999}'})
    writes++
    return Response.json({error:'conflict'}, {status:409})
  })
  await assert.rejects(saveFollowUps('vault','run',entry), /跟进记录格式无效/)
  assert.equal(writes, 1)
  assert.equal(entry.hash, 'old')
})
