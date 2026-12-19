import assert from 'node:assert/strict'
import test from 'node:test'
import {buildQuickViewTree} from '../src/quickViewTree.ts'

test('buildQuickViewTree groups view items by folder, surfaces open notes first, and filters fuzzily', () => {
  const nodes = new Map([
    ['projects/a.md', {path: 'projects/a.md', title: 'Alpha Plan', node_type: 'project'}],
    ['projects/b.md', {path: 'projects/b.md', title: 'Beta Plan', node_type: 'project'}],
    ['tasks/t1.md', {path: 'tasks/t1.md', title: 'Ship Quick Views', node_type: 'task'}],
  ])
  const items = [
    {path: 'projects/a.md', title: 'Alpha Plan', snippet: '', score: 1, depth: 0},
    {path: 'projects/b.md', title: 'Beta Plan', snippet: '', score: 1, depth: 0},
    {path: 'tasks/t1.md', title: 'Ship Quick Views', snippet: '', score: 1, depth: 0},
  ]
  const open = new Set(['projects/b.md'])

  const tree = buildQuickViewTree(items, nodes, '', open)
  assert.equal(tree.total, 3)
  assert.deepEqual(tree.groups.map(g => g.label), ['projects/', 'tasks/'])
  assert.equal(tree.groups[0].entries[0].node.path, 'projects/b.md')
  assert.equal(tree.groups[0].entries[0].isOpen, true)
  assert.equal(tree.groups[0].entries[0].isLastInGroup, false)
  assert.equal(tree.groups[0].entries[1].isLastInGroup, true)

  const filtered = buildQuickViewTree(items, nodes, 'Quick', open)
  assert.equal(filtered.flat.length, 1)
  assert.equal(filtered.flat[0].node.path, 'tasks/t1.md')
})
