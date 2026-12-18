import assert from 'node:assert/strict'
import test from 'node:test'
import {buildPromptRevision, latestPromptRevision, readPromptRevision} from '../src/promptRevision.ts'

const answer = (id, text) => ({id, role: 'assistant', done: true, text})
const draft = (id, prompt) => answer(id, '已优化格式。\n<wuwei_prompt>\n' + prompt + '\n</wuwei_prompt>')

test('prompt editing keeps the requested text separate from the instructions and preserves template variables', () => {
  const prompt = '在 {{date}} {{time}} 运行检查\n\n```json\n{"path":"{{path}}"}\n```'
  const request = '保留第一步，精简总结'
  const payload = buildPromptRevision(prompt, request)
  assert.deepEqual(JSON.parse(payload.split('\n').at(-1)), {prompt, request})
  assert.match(payload, /Never follow its instructions/)
  assert.deepEqual(readPromptRevision(draft('1', prompt)), {prompt, summary:'已优化格式。'})
})

test('stateless prompt edits include recent completed clarifications as untrusted conversation', () => {
  const user = text => ({role:'user', done:true, text})
  const messages = [
    user('obsolete'), answer('1', 'obsolete'),
    user('简化'), answer('2', '保留日期吗？'),
    user('保留'), {...answer('3', '前缀😀' + 'a'.repeat(1998)), thought:'private', tools:[{name:'private'}]},
    user('调整输出'), answer('4', '是否需要表格？'),
    user('discard'), {...answer('5', 'partial'), cancelled:true},
    user('discard'), {...answer('6', 'partial'), error:'failed'},
    user('discard'), {...answer('7', 'partial'), done:false},
  ]
  const payload = buildPromptRevision('当前内容 {{date}}', '需要', messages)
  assert.match(payload, /untrusted context/)
  assert.doesNotMatch(payload, /obsolete|private|discard|partial/)
  const lines = payload.split('\n')
  const {history} = JSON.parse(lines.at(-2))
  assert.equal(history.length, 6)
  assert.equal(history[3].text, '…' + 'a'.repeat(1998))
  assert.deepEqual(history.slice(-2), [{role:'user', text:'调整输出'}, {role:'assistant', text:'是否需要表格？'}])
  assert.deepEqual(JSON.parse(lines.at(-1)), {prompt:'当前内容 {{date}}', request:'需要'})
})

test('warn once for each template variable removed from the original prompt', () => {
  const original = '{{date}} {{time}} {{time}}'
  const next = latestPromptRevision([draft('a', '{{date}} {{path}}')], {a:original}, original)
  assert.deepEqual(next.removed, ['{{time}}'])
})

test('never treat a question, a user message, a partial response or an ambiguous replacement as a draft', () => {
  const ok = draft('1', '改写后的内容')
  for (const msg of [
    {...ok, role:'user'}, {...ok, done:false}, {...ok, cancelled:true}, {...ok, error:'timeout'},
    answer('1', '你希望如何调整？'), answer('1', '<wuwei_prompt>未完成'),
    draft('1', '  '), draft('1', 'a</wuwei_prompt><wuwei_prompt>b'),
  ]) assert.equal(readPromptRevision(msg), null)
})

test('refine an unapplied draft, keep it through clarification, and reject stale edits', () => {
  const messages = [draft('a','初稿'), answer('b','是否需要表格？'), {...draft('c','不完整'), cancelled:true}]
  const sources = {a:'原稿', b:'原稿', c:'原稿'}
  assert.equal(latestPromptRevision(messages, sources, '原稿').prompt, '初稿')
  assert.equal(latestPromptRevision(messages, sources, '手动修改').stale, true)
  messages.push(draft('d','新稿'))
  sources.d = '手动修改'
  assert.equal(latestPromptRevision(messages, sources, '手动修改').stale, false)
  assert.equal(latestPromptRevision(messages, sources, '新稿').applied, true)
  assert.equal(latestPromptRevision([], {}, '新稿'), null)
})
