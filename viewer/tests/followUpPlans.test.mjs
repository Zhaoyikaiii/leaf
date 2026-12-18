import assert from 'node:assert/strict'
import test from 'node:test'
import {followUpPlans, planRequest} from '../src/followUpPlans.ts'
import {followUpNotePath, followUpSnapshot} from '../src/workflowFollowUp.ts'

test('extracts alternatives from the reply, excluding subordinate actions and open questions', () => {
  const text = [
    '### 推进与状态同步建议', '',
    '1. **方案 A：继续推进评审与合入**（若仍计划交付）',
    '   - **GitHub**：转为 Ready for Review',
    '   - **Wuwei**：同步状态',
    '2. **方案 B：暂缓评审，保留 Draft**',
    '3. **方案 C：收口**', '', '---', '', '### 待你确认', '',
    '1. 是否立即操作？', '2. 需要邀请谁？', '3. 是否同步笔记？',
  ].join('\n')
  const plans = followUpPlans(text)
  assert.deepEqual(plans.map(p => p.id), ['A', 'B', 'C'])
  assert.equal(plans[1].title,'暂缓评审，保留 Draft')
  const request = planRequest(plans[0], '先核实，不要更改')
  assert.match(request,/方案 A/)
  assert.ok(request.endsWith('先核实，不要更改'))
  assert.ok(request.includes(plans[0].title))
  assert.doesNotMatch(request,/暂缓评审|收口/)
})

test('Q/A after explicit options does not replace option A or add an option Q', () => {
  assert.deepEqual(followUpPlans('Option A: Keep\nOption B: Archive\n\nQ: Which?\nA: Please confirm.'),
    [{id:'A',title:'Keep'}, {id:'B',title:'Archive'}])
})

test('recognizes headings and tables, skips ambiguous, quoted or incomplete alternatives', () => {
  assert.equal(followUpPlans('## Option A: keep\n## Option B: archive').length,2)
  assert.deepEqual(followUpPlans('| 方案 | 描述 |\n| --- | --- |\n| A | 甲 |\n| B | 乙 |'),[{id:'A', title:'甲'},{id:'B',title:'乙'}])
  assert.deepEqual(followUpPlans('1. 第一步\n2. 第二步\n\n~~~\n方案 A：甲\n方案 B：乙\n~~~\n\n> 方案 C：丙\n> 方案 D：丁'),[])
  assert.deepEqual(followUpPlans('方案 A：甲\n方案 B：乙\n方案 A：丙'),[])
  assert.deepEqual(followUpPlans('方案 A：甲'),[])
})

test('only sequential bare alternatives starting at A offer execution buttons', () => {
  for (const text of ['Q: Proceed?\nA: Yes', 'Y: Yes\nN: No', 'A: First\nC: Third', 'B: Second\nA: First']) {
    assert.deepEqual(followUpPlans(text), [])
  }
  assert.deepEqual(followUpPlans('A: Keep\nB: Archive'), [{id:'A',title:'Keep'}, {id:'B',title:'Archive'}])
  assert.deepEqual(followUpPlans('Option X: Keep\nOption Y: Archive').map(p => p.id), ['X', 'Y'])
})

test('table alternatives accept prefixed Chinese numerals and reject ordinary row numbers', () => {
  const header = '| 方案 | 描述 |\n| --- | --- |\n'
  assert.deepEqual(followUpPlans(header + '| **方案 一** | 甲 |\n| 方案 二 | 乙 |'), [{id:'一',title:'甲'}, {id:'二',title:'乙'}])
  assert.deepEqual(followUpPlans(header + '| 1 | 甲 |\n| 2 | 乙 |'), [])
  assert.deepEqual(followUpPlans(header + '| 一 | 甲 |\n| 二 | 乙 |'), [])
})

test('file URLs are limited to vault Markdown paths', () => {
  const note = s => followUpNotePath(s,'D:\\demo')
  assert.equal(note('file:///D:/demo/a%20b/README.md#L5'),'a b/README.md')
  for (const invalid of ['file:///D:/demox/a.md','file:///D:/demo/%2e%2e/out.md','file://server/share.md','javascript:test.md','a.exe','%xx.md']) {
    assert.equal(note(invalid),undefined)
  }
})

test('follow-up export preserves turn order and status without draft text or tool data', () => {
  const pick = {label:'核实', id:'1', reason:'待检查', draft:'hidden'}
  const turn = {started:1000, status:'ok', request:'检查', reply:'**完成**', tools:['hidden']}
  const body = followUpSnapshot('巡检','12:00','警告',[pick],[{pick,turns:[turn,{...turn,request:'再查',status:'error',reply:'中断'}]}])
  assert.match(body,/巡检[\s\S]*警告[\s\S]*核实[\s\S]*已回复[\s\S]*\*\*完成\*\*[\s\S]*执行失败[\s\S]*中断/)
  assert.doesNotMatch(body,/hidden/)
})
