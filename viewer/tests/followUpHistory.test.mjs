import test from 'node:test'
import assert from 'node:assert/strict'
import {decodeFollowUps, encodeFollowUps, mergeFollowUps, resumeFollowUpPrompt, retryRequest} from '../src/followUpHistory.ts'
import {followUpPlans} from '../src/followUpPlans.ts'
import {parseFollowUpIdeas} from '../src/workflowFollowUp.ts'
import {saveFollowUps} from '../src/useFollowUpHistory.ts'
import {workflowApi} from '../src/api.ts'

const pick = {id:'idea-1', label:'核实进度', reason:'待评审', draft:'核实评审进度', targets:['team/repo#17'], icon:'sparkles'}
const suggestions = {provider:'gemini', ideas:[pick], report:'not stored'}
const first = {id:'t1', request:'核实进度', reply:'**方案 A：推进**\n**方案 B：暂缓**', started:5, finished:9,
  status:'ok', tools:['查任务'], thought:'not stored', terminal:'not stored', activity:'not stored'}

test('restores multiple follow-ups by run and preserves selectable Markdown plans', () => {
  const raw = encodeFollowUps('a', suggestions, [
    {pick, turns:[first], sessionId:'not stored'},
    {turns:[{...first,id:'manual',reply:'自定义回复'}], draft:'not stored'},
    {turns:[]},
  ])
  assert.doesNotMatch(raw,/not stored/)
  const data = decodeFollowUps(raw,'a')
  assert.deepEqual(data.ideas,[pick])
  assert.equal(data.threads.length,2)
  assert.equal(data.threads[0].pick,data.ideas[0])
  assert.equal(data.threads[1].pick,undefined)
  assert.deepEqual(followUpPlans(data.threads[0].turns[0].reply).map(p=>p.id),['A','B'])
  assert.equal(encodeFollowUps('a',data,data.threads),raw)
  assert.throws(()=>decodeFollowUps(raw,'b'))
  assert.throws(()=>decodeFollowUps(raw.replace('idea-1','invalid'),'a'))
  assert.throws(()=>decodeFollowUps(raw.replace('"version":1','"version":9'),'a'))
})

test('legacy CLI errors become failures and retries preserve the exact follow-up scope', () => {
  const failure = {...first, request:'team/repo#17\n方案 B', tools:[],
    reply:'\n⚠ FAILED_PRECONDITION (code 400): User location is not supported for the API use.\n'}
  const retry = {...first, id:'retry',provider:'codex', scope:pick.targets}
  const data = decodeFollowUps(encodeFollowUps('a',suggestions,[{pick,turns:[failure,retry]}]),'a')
  const [old, next] = data.threads[0].turns
  assert.equal(old.status,'error')
  assert.equal(next.provider,'codex')
  assert.deepEqual(next.scope,pick.targets)
  assert.deepEqual(retryRequest(old,pick),{text:'方案 B',scope:pick.targets,direct:undefined})
  assert.equal(retryRequest({...old,request:pick.targets[0]+'\n'+pick.draft},pick).direct,pick)
  assert.equal(retryRequest({...old,tools:['write']},pick),undefined)
  assert.equal(retryRequest({...old,noRetry:true},pick),undefined)
  assert.equal(retryRequest({...old,scope:null,request:'only this'}).scope,null)
})

test('restored Codex model failures hide transport headers and keep the last request', () => {
  const reply = JSON.stringify({error:{code:'model_not_found',message:'unavailable'},status:400,type:'error',headers:{extra:'private'}})
  const turn = {...first,provider:'codex',tools:[],scope:[],reply}
  const [restored] = decodeFollowUps(encodeFollowUps('a', suggestions, [{pick,turns:[turn]}]),'a').threads[0].turns
  assert.equal(restored.status,'error')
  assert.equal(restored.reply,'HTTP 400 · model_not_found · unavailable')
  assert.equal(retryRequest(restored,pick).text,turn.request)
})

test('the suggestion and each subsequent turn retain their own model', () => {
  const turns = [{...first,provider:'gemini',model:'fast'}, {...first,id:'t2',provider:'codex',model:'pro'}]
  const data = decodeFollowUps(encodeFollowUps('a',{...suggestions,model:'initial'},[{pick,turns}]),'a')
  assert.equal(data.model,'initial')
  assert.deepEqual(data.threads[0].turns.map(t=>t.model),['fast','pro'])
})

test('interrupted turns keep partial replies, never restore permissions and cannot restart', () => {
  for (const status of ['blocked','running']) {
    const raw = encodeFollowUps('a',undefined,[{turns:[{...first,status,finished:undefined,permissions:['do not restore']}]}])
    const [turn] = decodeFollowUps(raw,'a').threads[0].turns
    assert.equal(turn.status,'stopped')
    assert.ok(turn.finished)
    assert.equal(turn.reply,first.reply)
    assert.doesNotMatch(raw,/do not restore/)
    assert.equal(encodeFollowUps('a',undefined,[{turns:[turn]}]),raw)
  }
})

test('a lost save acknowledgement cannot replace a completed or longer local reply with a stale snapshot', () => {
  const saved = encodeFollowUps('a', undefined, [])
  const encode = turn => encodeFollowUps('a', undefined, [{turns:[turn]}])
  const merge = (local, server) => decodeFollowUps(mergeFollowUps('a', saved, encode(local), encode(server)), 'a', false).threads[0].turns[0]
  for (const status of ['running', 'blocked']) {
    const partial = {...first, status, finished:undefined, reply:'partial response'}
    for (const terminal of ['ok', 'error', 'stopped']) {
      const turn = merge({...first, status:terminal, reply:'done'}, partial)
      assert.equal(turn.status, terminal)
      assert.equal(turn.finished, first.finished)
      assert.equal(turn.reply, 'done')
      assert.equal(merge(partial, {...first, status:terminal, reply:''}).status, terminal)
    }
    assert.equal(merge(partial, {...partial, reply:'part'}).reply, 'partial response')
    assert.equal(merge(partial, first).status, 'ok')
  }
  assert.equal(merge(first, {...first,reply:''}).reply, first.reply)
})

test('same-title suggestions for different PRs keep separate identities and threads across writers', () => {
  const idea = {title:'Check CI', reason:'Pending', draft:'Review the checks', targets:[1]}
  const parse = report => parseFollowUpIdeas(JSON.stringify({directions:[idea]}), report)[0]
  const a = parse('PR #17'), b = parse('PR #18')
  assert.notEqual(a.id, b.id)
  const both = parseFollowUpIdeas(JSON.stringify({directions:[idea, {...idea, targets:[2]}, idea]}), 'PR #17 and PR #18')
  assert.deepEqual(both.map(i => i.id), [a.id, b.id])
  const encode = pick => encodeFollowUps('a', {ideas:[pick]}, [{pick, turns:[{...first,reply:pick.targets[0]}]}])
  const merged = mergeFollowUps('a', encodeFollowUps('a',undefined,[]), encode(a), encode(b))
  const {threads} = decodeFollowUps(merged, 'a')
  assert.equal(threads.length, 2)
  for (const thread of threads) assert.deepEqual(thread.turns.map(t => t.reply), thread.pick.targets)
})

test('native hash conflicts without HTTP status rebase the local save on the new server hash', async t => {
  const saved = encodeFollowUps('a', undefined, [])
  const entry = {hash:'old', saved, latest:encodeFollowUps('a', undefined, [{turns:[first]}])}
  const remote = encodeFollowUps('a', undefined, [{turns:[{...first,id:'other',started:1}]}])
  const calls = []
  t.mock.method(workflowApi, 'followUp', async req => {
    calls.push(req)
    if (req.expected_hash === 'old') throw new Error('content hash 冲突')
    if (!req.content) return {content_hash:'new',content:remote}
    return {content_hash:'saved'}
  })
  await saveFollowUps('vault', 'a', entry)
  assert.deepEqual(calls.map(req => req.expected_hash), ['old', undefined, 'new'])
  assert.deepEqual(decodeFollowUps(calls[2].content,'a').threads[0].turns.map(t => t.id), ['other',first.id])
  assert.equal(entry.hash, 'saved')
  assert.equal(entry.saved, entry.latest)
})

test('an unchanged hash after a conflict rethrows the original save error without retrying', async t => {
  const saved = encodeFollowUps('a', undefined, [])
  const entry = {hash:'old', saved, latest:encodeFollowUps('a', undefined, [{turns:[first]}])}
  const failure = new Error('conflict')
  const api = t.mock.method(workflowApi, 'followUp', async req => {
    if (req.content) throw failure
    return {content_hash:'old',content:saved}
  })
  await assert.rejects(saveFollowUps('vault', 'a', entry), e => e === failure)
  assert.equal(api.mock.callCount(), 2)
  assert.equal(entry.saved, saved)
})

test('a concurrent restore of a partial reply cannot discard its eventual completion', () => {
  const encode = turns => encodeFollowUps('a', suggestions, [{pick, turns}])
  const saved = encode([{...first, status:'running', finished:undefined, reply:'partial'}])
  const interrupted = decodeFollowUps(saved, 'a').threads[0].turns[0]
  const remote = encode([interrupted, {...first,id:'other',started:10,finished:12,reply:'other reply'}])
  const merged = mergeFollowUps('a', saved, encode([first]), remote)
  assert.deepEqual(decodeFollowUps(merged, 'a').threads[0].turns.map(t => t.reply), [first.reply, 'other reply'])
})

test('a second tab saving its own turn after streaming progresses preserves both replies', async t => {
  const encode = turns => encodeFollowUps('a', suggestions, [{pick, turns}])
  let content = encode([]), hash = 0
  t.mock.method(workflowApi, 'followUp', async req => {
    if (req.content === undefined) return {content, content_hash:String(hash)}
    if (req.expected_hash !== String(hash)) throw Object.assign(new Error('conflict'), {status:409})
    content = req.content
    return {content_hash:String(++hash)}
  })
  const a = {hash:'0', saved:content, latest:content}
  const partial = {...first, status:'running', finished:undefined, reply:'P1'}
  const progress = {...partial, reply:'P1 and P2'}
  const complete = {...first, finished:15, reply:'P1 and P2 complete'}
  const other = {...first, id:'t2', started:10, finished:12, request:'B asks', reply:'B reply'}

  a.latest = encode([partial])
  await saveFollowUps('vault', 'a', a)
  const [restored] = decodeFollowUps(content, 'a').threads[0].turns
  assert.equal(restored.status, 'stopped')
  const b = {hash:String(hash), saved:encode([restored]), latest:encode([restored])}

  a.latest = encode([progress])
  await saveFollowUps('vault', 'a', a)
  b.latest = encode([restored, other])
  await saveFollowUps('vault', 'a', b)
  assert.equal(content, encode([progress, other]))

  a.latest = encode([complete])
  await saveFollowUps('vault', 'a', a)
  assert.equal(content, encode([complete, other]))
  assert.deepEqual(decodeFollowUps(content, 'a').threads[0].turns.map(t => [t.status, t.reply]),
    [['ok', complete.reply], ['ok', other.reply]])
})

test('a real stop wins even in the same millisecond and a partial cannot regress', () => {
  const encode = turn => encodeFollowUps('a', undefined, [{turns:[turn]}])
  const partial = encode({...first, status:'running', finished:undefined, reply:'part'})
  const longer = encode({...first, status:'blocked', finished:undefined, reply:'partial'})
  const stop = encode({...first, status:'stopped', finished:first.started, reply:'part'})
  assert.equal(mergeFollowUps('a', partial, longer, stop), stop)
  assert.equal(mergeFollowUps('a', stop, longer, stop), stop)
  assert.equal(mergeFollowUps('a', longer, partial, longer), longer)
})

test('only prior turns of the selected branch inform a new session, without old tool history', () => {
  const prompt = resumeFollowUpPrompt([first],'执行方案 A')
  assert.match(prompt,/方案 A：推进/)
  assert.doesNotMatch(prompt,/查任务|not stored/)
  assert.ok(prompt.endsWith('执行方案 A'))
  assert.equal(resumeFollowUpPrompt([], '继续'),'继续')
})

test('resuming a long reply keeps the plans at its start and the confirmations at its end', () => {
  const reply = first.reply + '\n' + 'x'.repeat(7500) + '\nNeeds approval'
  const prompt = resumeFollowUpPrompt([{...first,reply}], '执行方案 B')
  const [context] = JSON.parse(prompt.split('\n\n')[1])
  assert.equal(context.reply, reply.slice(0,2000) + '\n…\n' + reply.slice(-4000))
  assert.deepEqual(followUpPlans(context.reply).map(p => p.id), ['A','B'])
})
