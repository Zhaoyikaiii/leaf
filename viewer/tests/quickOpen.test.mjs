import assert from 'node:assert/strict'
import test from 'node:test'
import {quickOpen} from '../src/quickOpen.ts'

const notes = [
  {path: 'reading/京城/路线.md', title: '路线', node_type: 'note'},
  {path: 'Reading/路线/目录.md', title: '目录', node_type: 'note'},
  {path: '项目/规划.md', title: '路线与 Reading', node_type: 'project'},
  {path: '树.md', title: 'Reading 路线', node_type: 'note'},
]

test('preserve literal titles first, require all words and a title match', () => {
  assert.deepEqual(quickOpen(notes, 'READING 路线', ''), [notes[3], notes[2], notes[0]])
  assert.deepEqual(quickOpen(notes, '路线  reading', 'note'), [notes[3], notes[0]])
  assert.deepEqual(quickOpen(notes, '路线 缺少', ''), [])
})
test('keep single terms with the backend and cap multi-word suggestions', () => {
  assert.deepEqual(quickOpen(notes, '路线', ''), [])
  assert.deepEqual(quickOpen(notes, '路线 路线', ''), [])
  assert.equal(quickOpen([...notes, {...notes[0], path: 'Reading/2.md'}], 'reading 路线', '').length, 3)
})
